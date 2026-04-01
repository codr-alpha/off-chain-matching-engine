package state

import "fmt"

// NonceSnapshot is a portable copy of a single nonce entry.
type NonceSnapshot struct {
	Address string
	Nonce   uint64
}

// nonceLedger tracks the last accepted nonce per address.
// Nonces must be strictly increasing; this prevents replay attacks.
// Not safe for concurrent access.
type nonceLedger struct {
	nonces map[string]uint64
}

func newNonceLedger() *nonceLedger {
	return &nonceLedger{
		nonces: make(map[string]uint64),
	}
}

// Validate returns an error if the provided nonce is not strictly greater than
// the last recorded nonce for the address.
func (nl *nonceLedger) Validate(address string, nonce uint64) error {
	last := nl.nonces[address]
	if nonce <= last {
		return fmt.Errorf("invalid nonce for %s: got %d, expected > %d", address, nonce, last)
	}
	return nil
}

// Advance records nonce as the latest accepted nonce for address.
// It must only be called after Validate has returned nil.
func (nl *nonceLedger) Advance(address string, nonce uint64) {
	nl.nonces[address] = nonce
}

// Latest returns the last accepted nonce for address (zero if none).
func (nl *nonceLedger) Latest(address string) uint64 {
	return nl.nonces[address]
}

// Snapshot returns all nonce entries as a deterministically ordered slice.
func (nl *nonceLedger) Snapshot() []NonceSnapshot {
	snapshots := make([]NonceSnapshot, 0, len(nl.nonces))
	for addr, nonce := range nl.nonces {
		snapshots = append(snapshots, NonceSnapshot{Address: addr, Nonce: nonce})
	}
	sortNonces(snapshots)
	return snapshots
}

// LoadSnapshot replaces the nonce ledger contents with the provided snapshots.
func (nl *nonceLedger) LoadSnapshot(snapshots []NonceSnapshot) {
	nl.nonces = make(map[string]uint64, len(snapshots))
	for _, s := range snapshots {
		nl.nonces[s.Address] = s.Nonce
	}
}

func sortNonces(s []NonceSnapshot) {
	for i := 1; i < len(s); i++ {
		j := i
		for j > 0 && s[j-1].Address > s[j].Address {
			s[j-1], s[j] = s[j], s[j-1]
			j--
		}
	}
}
