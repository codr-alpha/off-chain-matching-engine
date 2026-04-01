package engine

import (
	"fmt"
	"time"

	"go.uber.org/zap"
	"sequencer/internal/state"
)

// EngineEvent is the union type emitted by the engine after processing each order.
// Consumers (WebSocket broadcaster, state updater) receive these events via channel.
type EngineEvent struct {
	OrderUpdate *OrderUpdateEvent
	Trades      []*Trade
	BookUpdate  *BookUpdateEvent
}

// OrderUpdateEvent signals a change in an order's status.
type OrderUpdateEvent struct {
	Order *Order
}

// BookUpdateEvent carries the updated top-of-book depth snapshot.
type BookUpdateEvent struct {
	Market string
	Bids   []PriceLevel
	Asks   []PriceLevel
}

// CancelRequest asks the engine to cancel a resting order.
type CancelRequest struct {
	OrderID string
	Owner   string // must match the order's owner
}

// engineCommand is the internal tagged union delivered through the command channel.
type engineCommand struct {
	order  *Order         // non-nil for order submission
	cancel *CancelRequest // non-nil for cancel request
}

// MatchingEngine is the deterministic, single-threaded core of the system.
// It owns the order books and delegates balance/nonce management to state.Manager.
//
// All mutations happen in Run(), which must be called in exactly one goroutine.
// The engine communicates with the outside world exclusively through channels.
type MatchingEngine struct {
	commandChan chan engineCommand // inbound: orders and cancels
	eventChan   chan *EngineEvent  // outbound: results for broadcasting / persistence

	books    map[string]*OrderBook // market → book
	stateMgr *state.Manager

	sequence uint64 // monotonically increasing global sequence number
	logger   *zap.Logger
}

// NewMatchingEngine creates a ready-to-run engine.
// bufferSize controls how many commands can be queued before senders block.
func NewMatchingEngine(stateMgr *state.Manager, bufferSize int, logger *zap.Logger) *MatchingEngine {
	return &MatchingEngine{
		commandChan: make(chan engineCommand, bufferSize),
		eventChan:   make(chan *EngineEvent, bufferSize*4),
		books:       make(map[string]*OrderBook),
		stateMgr:    stateMgr,
		logger:      logger,
	}
}

// EventChan returns the read-only event channel for downstream consumers.
func (me *MatchingEngine) EventChan() <-chan *EngineEvent {
	return me.eventChan
}

// Submit enqueues an order for processing. It does not block the caller beyond
// filling the command buffer. Signature and nonce validation must be done before
// calling Submit.
func (me *MatchingEngine) Submit(order *Order) {
	me.commandChan <- engineCommand{order: order}
}

// Cancel enqueues a cancel request.
func (me *MatchingEngine) Cancel(req *CancelRequest) {
	me.commandChan <- engineCommand{cancel: req}
}

// Run is the engine loop. It must be called in a dedicated goroutine and runs
// until the command channel is closed.
//
// All order book mutations, balance updates, and nonce increments happen here,
// sequentially and without any additional goroutines.
func (me *MatchingEngine) Run() {
	me.logger.Info("matching engine started")

	for cmd := range me.commandChan {
		if cmd.order != nil {
			me.processOrder(cmd.order)
		} else if cmd.cancel != nil {
			me.processCancel(cmd.cancel)
		}
	}

	me.logger.Info("matching engine stopped")
}

// SetSequence allows the recovery path to restore the last known sequence
// number before replaying WAL entries.
func (me *MatchingEngine) SetSequence(seq uint64) {
	me.sequence = seq
}

// ---- order processing ------------------------------------------------------

func (me *MatchingEngine) processOrder(order *Order) {
	me.sequence++
	order.SequenceNumber = me.sequence
	order.Timestamp = time.Now()

	book := me.getOrCreateBook(order.Market)

	trades, err := me.matchOrder(order, book)
	if err != nil {
		order.Status = OrderStatusRejected
		me.logger.Warn("order rejected", zap.String("orderID", order.ID), zap.Error(err))
		me.emitEvent(&EngineEvent{OrderUpdate: &OrderUpdateEvent{Order: order}})
		return
	}

	// Apply balance changes for all resulting trades.
	for _, trade := range trades {
		me.applyTrade(trade)
	}

	// Rest any unfilled portion of a limit order on the book.
	if order.Type == OrderTypeLimit && !order.IsFilled() {
		order.Status = OrderStatusOpen
		book.AddOrder(order)
	} else if order.IsFilled() {
		order.Status = OrderStatusFilled
	} else {
		// Market order that couldn't be fully filled — whatever executed is kept,
		// the remainder is discarded (market orders do not rest).
		if order.Filled > 0 {
			order.Status = OrderStatusPartial
		} else {
			order.Status = OrderStatusRejected
		}
	}

	bids, asks := book.Depth(20)
	event := &EngineEvent{
		OrderUpdate: &OrderUpdateEvent{Order: order},
		Trades:      trades,
		BookUpdate: &BookUpdateEvent{
			Market: order.Market,
			Bids:   bids,
			Asks:   asks,
		},
	}
	me.emitEvent(event)
}

// matchOrder attempts to fill the incoming taker order against resting orders.
// It returns the list of trades produced and leaves partial fills on the book.
func (me *MatchingEngine) matchOrder(taker *Order, book *OrderBook) ([]*Trade, error) {
	var trades []*Trade

	for {
		if taker.IsFilled() {
			break
		}

		var bestLevel *priceLevel

		if taker.Side == SideBuy {
			bestLevel = book.BestAsk()
			if bestLevel == nil {
				break
			}
			// Buy order crosses if its limit price >= best ask (or market order).
			if taker.Type == OrderTypeLimit && taker.Price < bestLevel.price {
				break
			}
		} else {
			bestLevel = book.BestBid()
			if bestLevel == nil {
				break
			}
			// Sell order crosses if its limit price <= best bid (or market order).
			if taker.Type == OrderTypeLimit && taker.Price > bestLevel.price {
				break
			}
		}

		// Walk the FIFO queue at this price level.
		for bestLevel.orders.Len() > 0 && !taker.IsFilled() {
			makerElement := bestLevel.orders.Front()
			maker := makerElement.Value.(*Order)

			matchQty := min64(taker.Remaining(), maker.Remaining())

			trade := me.buildTrade(taker, maker, bestLevel.price, matchQty)
			trades = append(trades, trade)

			taker.Filled += matchQty
			maker.Filled += matchQty

			if maker.IsFilled() {
				maker.Status = OrderStatusFilled
				// Remove fully filled maker from book.
				delete(book.orderIndex, maker.ID)
				bestLevel.orders.Remove(makerElement)
			} else {
				maker.Status = OrderStatusPartial
			}
		}

		// Clean up the price level if it became empty.
		if bestLevel.orders.Len() == 0 {
			if taker.Side == SideBuy {
				book.asks = book.asks[1:]
			} else {
				book.bids = book.bids[1:]
			}
		}
	}

	if taker.Filled > 0 && !taker.IsFilled() {
		taker.Status = OrderStatusPartial
	}

	return trades, nil
}

// buildTrade constructs a trade record from the matching pair.
func (me *MatchingEngine) buildTrade(taker, maker *Order, price, quantity uint64) *Trade {
	me.sequence++
	return &Trade{
		ID:             fmt.Sprintf("%d", me.sequence),
		Market:         taker.Market,
		TakerOrderID:   taker.ID,
		MakerOrderID:   maker.ID,
		TakerOwner:     taker.Owner,
		MakerOwner:     maker.Owner,
		Side:           taker.Side,
		Price:          price,
		Quantity:       quantity,
		SequenceNumber: me.sequence,
		Timestamp:      time.Now(),
	}
}

// applyTrade updates in-memory balances for a completed trade.
// The base asset flows from seller to buyer; the quote asset flows from buyer to seller.
func (me *MatchingEngine) applyTrade(trade *Trade) {
	quoteAmount := trade.Price * trade.Quantity

	market, err := parseMarket(trade.Market)
	if err != nil {
		me.logger.Error("failed to parse market for trade", zap.String("market", trade.Market), zap.Error(err))
		return
	}

	if trade.Side == SideBuy {
		// Taker is buyer: spend quote, receive base.
		// Maker is seller: spend base, receive quote.
		me.stateMgr.Debit(trade.TakerOwner, market.Quote, quoteAmount)
		me.stateMgr.Credit(trade.TakerOwner, market.Base, trade.Quantity)
		me.stateMgr.Debit(trade.MakerOwner, market.Base, trade.Quantity)
		me.stateMgr.Credit(trade.MakerOwner, market.Quote, quoteAmount)
	} else {
		// Taker is seller: spend base, receive quote.
		// Maker is buyer: spend quote, receive base.
		me.stateMgr.Debit(trade.TakerOwner, market.Base, trade.Quantity)
		me.stateMgr.Credit(trade.TakerOwner, market.Quote, quoteAmount)
		me.stateMgr.Debit(trade.MakerOwner, market.Quote, quoteAmount)
		me.stateMgr.Credit(trade.MakerOwner, market.Base, trade.Quantity)
	}
}

// ---- cancel processing -----------------------------------------------------

func (me *MatchingEngine) processCancel(req *CancelRequest) {
	// We need to find the order across all books to verify ownership.
	for _, book := range me.books {
		element, ok := book.orderIndex[req.OrderID]
		if !ok {
			continue
		}

		order := element.Value.(*Order)
		if order.Owner != req.Owner {
			me.logger.Warn("cancel rejected: owner mismatch",
				zap.String("orderID", req.OrderID),
				zap.String("requester", req.Owner),
				zap.String("owner", order.Owner),
			)
			return
		}

		// Release the reserved balance back to the owner before removing.
		me.releaseOrderReserve(order)

		if err := book.RemoveOrder(req.OrderID); err != nil {
			me.logger.Error("failed to remove order during cancel", zap.Error(err))
			return
		}

		order.Status = OrderStatusCancelled

		bids, asks := book.Depth(20)
		me.emitEvent(&EngineEvent{
			OrderUpdate: &OrderUpdateEvent{Order: order},
			BookUpdate: &BookUpdateEvent{
				Market: order.Market,
				Bids:   bids,
				Asks:   asks,
			},
		})
		return
	}

	me.logger.Warn("cancel request for unknown order", zap.String("orderID", req.OrderID))
}

// releaseOrderReserve returns the remaining reserved balance to the order owner.
// When a buy limit order is placed, quote currency is reserved; when sell, base is reserved.
func (me *MatchingEngine) releaseOrderReserve(order *Order) {
	market, err := parseMarket(order.Market)
	if err != nil {
		me.logger.Error("failed to parse market for reserve release", zap.Error(err))
		return
	}

	if order.Side == SideBuy {
		reserved := order.Price * order.Remaining()
		me.stateMgr.Credit(order.Owner, market.Quote, reserved)
	} else {
		me.stateMgr.Credit(order.Owner, market.Base, order.Remaining())
	}
}

// ---- utilities -------------------------------------------------------------

func (me *MatchingEngine) getOrCreateBook(market string) *OrderBook {
	book, ok := me.books[market]
	if !ok {
		book = NewOrderBook(market)
		me.books[market] = book
		me.logger.Info("created order book", zap.String("market", market))
	}
	return book
}

// emitEvent sends an event to the output channel without blocking the engine loop.
// If the channel is full the event is dropped with a warning — back-pressure
// should be handled by the consuming goroutine.
func (me *MatchingEngine) emitEvent(event *EngineEvent) {
	select {
	case me.eventChan <- event:
	default:
		me.logger.Warn("event channel full; dropping event")
	}
}

func min64(a, b uint64) uint64 {
	if a < b {
		return a
	}
	return b
}
