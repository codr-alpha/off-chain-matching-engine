package engine

import (
	"fmt"
	"time"
)

// Side represents whether an order is a buy or sell.
type Side int8

const (
	SideBuy  Side = 1
	SideSell Side = -1
)

func (s Side) String() string {
	if s == SideBuy {
		return "buy"
	}
	return "sell"
}

// OrderType distinguishes limit orders (rest on the book) from market orders (immediate fill).
type OrderType int8

const (
	OrderTypeLimit  OrderType = 0
	OrderTypeMarket OrderType = 1
)

func (ot OrderType) String() string {
	if ot == OrderTypeLimit {
		return "limit"
	}
	return "market"
}

// OrderStatus tracks the lifecycle of an order.
type OrderStatus int8

const (
	OrderStatusOpen      OrderStatus = 0
	OrderStatusPartial   OrderStatus = 1
	OrderStatusFilled    OrderStatus = 2
	OrderStatusCancelled OrderStatus = 3
	OrderStatusRejected  OrderStatus = 4
)

func (os OrderStatus) String() string {
	switch os {
	case OrderStatusOpen:
		return "open"
	case OrderStatusPartial:
		return "partial"
	case OrderStatusFilled:
		return "filled"
	case OrderStatusCancelled:
		return "cancelled"
	case OrderStatusRejected:
		return "rejected"
	default:
		return "unknown"
	}
}

// Order represents a single order submitted to the matching engine.
// All monetary values are in the smallest unit (e.g. satoshis / wei equivalents)
// to avoid floating-point non-determinism.
type Order struct {
	// Identity
	ID        string
	Owner     string // Ethereum address (lowercase hex, 0x-prefixed)
	Market    string // e.g. "BTC-USDC"
	Signature string // hex-encoded ECDSA signature

	// Semantics
	Side     Side
	Type     OrderType
	Price    uint64 // 0 for market orders
	Quantity uint64 // total original quantity
	Filled   uint64 // how much has been filled so far
	Nonce    uint64 // monotonically increasing per-user nonce

	// Sequencing — set by the engine when the order enters the book
	SequenceNumber uint64
	Timestamp      time.Time

	// Derived
	Status OrderStatus
}

// Remaining returns the unfilled quantity.
func (o *Order) Remaining() uint64 {
	return o.Quantity - o.Filled
}

// IsFilled returns true when the order has been completely filled.
func (o *Order) IsFilled() bool {
	return o.Filled >= o.Quantity
}

// Validate performs basic sanity checks on the order fields.
// It does not verify signatures or balances — those happen in the API layer.
func (o *Order) Validate() error {
	if o.ID == "" {
		return fmt.Errorf("order id is required")
	}
	if o.Owner == "" {
		return fmt.Errorf("owner address is required")
	}
	if o.Market == "" {
		return fmt.Errorf("market is required")
	}
	if o.Quantity == 0 {
		return fmt.Errorf("quantity must be greater than zero")
	}
	if o.Type == OrderTypeLimit && o.Price == 0 {
		return fmt.Errorf("limit order must have a price greater than zero")
	}
	return nil
}
