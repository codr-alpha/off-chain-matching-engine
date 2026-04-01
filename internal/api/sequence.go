package api

import "sync/atomic"

// atomicSequence is a thread-safe monotonically increasing counter used by the
// API layer to assign WAL sequence numbers. The engine has its own internal
// sequence counter for trade IDs and book events.
type atomicSequence struct {
	value uint64
}

func newAtomicSequence(initial uint64) *atomicSequence {
	return &atomicSequence{value: initial}
}

// Next increments the counter and returns the new value.
func (s *atomicSequence) Next() uint64 {
	return atomic.AddUint64(&s.value, 1)
}

// Current returns the current value without incrementing.
func (s *atomicSequence) Current() uint64 {
	return atomic.LoadUint64(&s.value)
}
