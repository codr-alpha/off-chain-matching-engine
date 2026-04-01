package state

import "fmt"

// balanceKey uniquely identifies an (address, asset) balance entry.
type balanceKey struct {
	address string
	asset   string
}

// BalanceSnapshot is a portable copy of a single balance entry used for
// snapshotting and Merkle tree updates.
type BalanceSnapshot struct {
	Address string
	Asset   string
	Amount  uint64
}

// balanceLedger manages the in-memory balance state.
// It is not safe for concurrent access; all mutations must happen inside
// the matching engine goroutine.
type balanceLedger struct {
	balances map[balanceKey]uint64
}

func newBalanceLedger() *balanceLedger {
	return &balanceLedger{
		balances: make(map[balanceKey]uint64),
	}
}

// Get returns the current balance for address/asset (zero if not present).
func (bl *balanceLedger) Get(address, asset string) uint64 {
	return bl.balances[balanceKey{address, asset}]
}

// Credit adds amount to the balance. It never underflows.
func (bl *balanceLedger) Credit(address, asset string, amount uint64) {
	key := balanceKey{address, asset}
	bl.balances[key] += amount
}

// Debit subtracts amount from the balance.
// Returns an error if the balance would go negative; the caller is responsible
// for performing a sufficient-funds check before calling Debit.
func (bl *balanceLedger) Debit(address, asset string, amount uint64) error {
	key := balanceKey{address, asset}
	current := bl.balances[key]
	if current < amount {
		return fmt.Errorf("insufficient balance: address=%s asset=%s have=%d want=%d",
			address, asset, current, amount)
	}
	bl.balances[key] = current - amount
	return nil
}

// HasSufficientBalance returns true when the address holds at least amount of asset.
func (bl *balanceLedger) HasSufficientBalance(address, asset string, amount uint64) bool {
	return bl.Get(address, asset) >= amount
}

// Snapshot returns all non-zero balances as a deterministically ordered slice.
// The slice is sorted by (address, asset) to ensure consistent Merkle inputs.
func (bl *balanceLedger) Snapshot() []BalanceSnapshot {
	// Collect keys first so we can sort them.
	type entry struct {
		key    balanceKey
		amount uint64
	}
	entries := make([]entry, 0, len(bl.balances))
	for k, v := range bl.balances {
		if v > 0 {
			entries = append(entries, entry{k, v})
		}
	}

	// Sort deterministically.
	sortEntries(entries)

	snapshots := make([]BalanceSnapshot, len(entries))
	for i, e := range entries {
		snapshots[i] = BalanceSnapshot{
			Address: e.key.address,
			Asset:   e.key.asset,
			Amount:  e.amount,
		}
	}
	return snapshots
}

// LoadSnapshot replaces the ledger contents with the provided snapshots.
// Intended for startup recovery only.
func (bl *balanceLedger) LoadSnapshot(snapshots []BalanceSnapshot) {
	bl.balances = make(map[balanceKey]uint64, len(snapshots))
	for _, s := range snapshots {
		bl.balances[balanceKey{s.Address, s.Asset}] = s.Amount
	}
}

// sortEntries sorts the entries slice in-place by (address, asset) using a
// simple insertion sort. The number of entries is expected to be small enough
// that an O(n²) sort is fine; replace with sort.Slice for production scale.
func sortEntries(entries []struct {
	key    balanceKey
	amount uint64
}) {
	for i := 1; i < len(entries); i++ {
		j := i
		for j > 0 {
			a := entries[j-1].key
			b := entries[j].key
			if a.address > b.address || (a.address == b.address && a.asset > b.asset) {
				entries[j-1], entries[j] = entries[j], entries[j-1]
				j--
			} else {
				break
			}
		}
	}
}
