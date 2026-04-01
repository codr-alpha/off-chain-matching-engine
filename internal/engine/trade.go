package engine

import "time"

// Trade represents an executed match between a taker order and a maker order.
// The price is always the maker's price (price-time priority convention).
type Trade struct {
	ID             string
	Market         string
	TakerOrderID   string
	MakerOrderID   string
	TakerOwner     string
	MakerOwner     string
	Side           Side   // taker's side
	Price          uint64 // maker's resting price
	Quantity       uint64 // matched quantity
	SequenceNumber uint64
	Timestamp      time.Time
}
