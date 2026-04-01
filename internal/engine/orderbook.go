package engine

import (
	"container/list"
	"fmt"
)

// priceLevel holds a FIFO queue of orders at a single price point.
// Using container/list gives O(1) front dequeue and O(1) append.
type priceLevel struct {
	price  uint64
	orders *list.List // elements are *Order
}

func newPriceLevel(price uint64) *priceLevel {
	return &priceLevel{
		price:  price,
		orders: list.New(),
	}
}

// OrderBook maintains the resting bid and ask sides for a single market.
//
// Bids are sorted descending (highest price first).
// Asks are sorted ascending  (lowest  price first).
//
// Both sides are stored as slices of *priceLevel kept in sorted order.
// Slice-based storage means iteration is cache-friendly and deterministic.
// Insertion and removal are O(n) in the number of distinct price levels,
// which is acceptable for an MVP where the number of levels is bounded.
type OrderBook struct {
	market string

	// bids[0] is the best (highest) bid price level.
	bids []*priceLevel
	// asks[0] is the best (lowest) ask price level.
	asks []*priceLevel

	// orderIndex allows O(1) lookup of the list element for cancel operations.
	orderIndex map[string]*list.Element
}

func NewOrderBook(market string) *OrderBook {
	return &OrderBook{
		market:     market,
		orderIndex: make(map[string]*list.Element),
	}
}

// AddOrder inserts a limit order into the book at the correct price level,
// maintaining sorted order and registering it in the index.
func (ob *OrderBook) AddOrder(order *Order) {
	var element *list.Element

	if order.Side == SideBuy {
		level := ob.getOrCreateBidLevel(order.Price)
		element = level.orders.PushBack(order)
	} else {
		level := ob.getOrCreateAskLevel(order.Price)
		element = level.orders.PushBack(order)
	}

	ob.orderIndex[order.ID] = element
}

// RemoveOrder removes an order from the book by ID.
// Returns an error if the order is not found.
func (ob *OrderBook) RemoveOrder(orderID string) error {
	element, ok := ob.orderIndex[orderID]
	if !ok {
		return fmt.Errorf("order %s not found in book", orderID)
	}

	order := element.Value.(*Order)
	delete(ob.orderIndex, orderID)

	if order.Side == SideBuy {
		ob.removeFromBids(order.Price, element)
	} else {
		ob.removeFromAsks(order.Price, element)
	}

	return nil
}

// BestBid returns the highest bid price level, or nil if the book has no bids.
func (ob *OrderBook) BestBid() *priceLevel {
	if len(ob.bids) == 0 {
		return nil
	}
	return ob.bids[0]
}

// BestAsk returns the lowest ask price level, or nil if the book has no asks.
func (ob *OrderBook) BestAsk() *priceLevel {
	if len(ob.asks) == 0 {
		return nil
	}
	return ob.asks[0]
}

// Depth returns a snapshot of up to maxLevels bid and ask price levels
// for publishing as market data. It does not modify the book.
func (ob *OrderBook) Depth(maxLevels int) (bids, asks []PriceLevel) {
	bids = make([]PriceLevel, 0, min(maxLevels, len(ob.bids)))
	asks = make([]PriceLevel, 0, min(maxLevels, len(ob.asks)))

	for i, level := range ob.bids {
		if i >= maxLevels {
			break
		}
		bids = append(bids, PriceLevel{
			Price:    level.price,
			Quantity: levelTotalQuantity(level),
		})
	}

	for i, level := range ob.asks {
		if i >= maxLevels {
			break
		}
		asks = append(asks, PriceLevel{
			Price:    level.price,
			Quantity: levelTotalQuantity(level),
		})
	}

	return bids, asks
}

// PriceLevel is a read-only snapshot used for market data publication.
type PriceLevel struct {
	Price    uint64 `json:"price"`
	Quantity uint64 `json:"quantity"`
}

// ---- private helpers -------------------------------------------------------

func (ob *OrderBook) getOrCreateBidLevel(price uint64) *priceLevel {
	// Bids are descending; find insertion point.
	for i, level := range ob.bids {
		if level.price == price {
			return level
		}
		if level.price < price {
			// Insert before index i.
			newLevel := newPriceLevel(price)
			ob.bids = append(ob.bids, nil)
			copy(ob.bids[i+1:], ob.bids[i:])
			ob.bids[i] = newLevel
			return newLevel
		}
	}
	// Append at the end (lowest bid so far).
	newLevel := newPriceLevel(price)
	ob.bids = append(ob.bids, newLevel)
	return newLevel
}

func (ob *OrderBook) getOrCreateAskLevel(price uint64) *priceLevel {
	// Asks are ascending; find insertion point.
	for i, level := range ob.asks {
		if level.price == price {
			return level
		}
		if level.price > price {
			// Insert before index i.
			newLevel := newPriceLevel(price)
			ob.asks = append(ob.asks, nil)
			copy(ob.asks[i+1:], ob.asks[i:])
			ob.asks[i] = newLevel
			return newLevel
		}
	}
	newLevel := newPriceLevel(price)
	ob.asks = append(ob.asks, newLevel)
	return newLevel
}

func (ob *OrderBook) removeFromBids(price uint64, element *list.Element) {
	for i, level := range ob.bids {
		if level.price == price {
			level.orders.Remove(element)
			if level.orders.Len() == 0 {
				ob.bids = append(ob.bids[:i], ob.bids[i+1:]...)
			}
			return
		}
	}
}

func (ob *OrderBook) removeFromAsks(price uint64, element *list.Element) {
	for i, level := range ob.asks {
		if level.price == price {
			level.orders.Remove(element)
			if level.orders.Len() == 0 {
				ob.asks = append(ob.asks[:i], ob.asks[i+1:]...)
			}
			return
		}
	}
}

func levelTotalQuantity(level *priceLevel) uint64 {
	var total uint64
	for e := level.orders.Front(); e != nil; e = e.Next() {
		order := e.Value.(*Order)
		total += order.Remaining()
	}
	return total
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
