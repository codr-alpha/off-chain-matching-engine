package state

// Manager is the single access point for in-memory balance and nonce state.
// It is intentionally not thread-safe; all calls must come from the matching
// engine goroutine.
type Manager struct {
	balances *balanceLedger
	nonces   *nonceLedger
}

// NewManager creates an empty state manager.
func NewManager() *Manager {
	return &Manager{
		balances: newBalanceLedger(),
		nonces:   newNonceLedger(),
	}
}

// ---- balance operations ----------------------------------------------------

// GetBalance returns the current balance for (address, asset).
func (m *Manager) GetBalance(address, asset string) uint64 {
	return m.balances.Get(address, asset)
}

// Credit adds amount to the balance.
func (m *Manager) Credit(address, asset string, amount uint64) {
	m.balances.Credit(address, asset, amount)
}

// Debit subtracts amount from the balance.
// The caller must ensure sufficient balance exists before calling Debit.
func (m *Manager) Debit(address, asset string, amount uint64) {
	// The error is intentionally ignored here because the API layer must check
	// sufficient funds before submitting to the engine. If this panics in
	// testing it indicates a logic bug in the pre-check.
	if err := m.balances.Debit(address, asset, amount); err != nil {
		panic(err)
	}
}

// HasSufficientBalance returns true if the address holds at least amount of asset.
func (m *Manager) HasSufficientBalance(address, asset string, amount uint64) bool {
	return m.balances.HasSufficientBalance(address, asset, amount)
}

// BalanceSnapshot returns all non-zero balances in a deterministic order.
func (m *Manager) BalanceSnapshot() []BalanceSnapshot {
	return m.balances.Snapshot()
}

// LoadBalanceSnapshot replaces balance state (used during startup recovery).
func (m *Manager) LoadBalanceSnapshot(snapshots []BalanceSnapshot) {
	m.balances.LoadSnapshot(snapshots)
}

// ---- nonce operations ------------------------------------------------------

// ValidateNonce returns an error if nonce is not strictly greater than the
// last accepted nonce for address.
func (m *Manager) ValidateNonce(address string, nonce uint64) error {
	return m.nonces.Validate(address, nonce)
}

// AdvanceNonce records nonce as accepted for address.
func (m *Manager) AdvanceNonce(address string, nonce uint64) {
	m.nonces.Advance(address, nonce)
}

// LatestNonce returns the latest accepted nonce for address.
func (m *Manager) LatestNonce(address string) uint64 {
	return m.nonces.Latest(address)
}

// NonceSnapshot returns all nonce entries in a deterministic order.
func (m *Manager) NonceSnapshot() []NonceSnapshot {
	return m.nonces.Snapshot()
}

// LoadNonceSnapshot replaces nonce state (used during startup recovery).
func (m *Manager) LoadNonceSnapshot(snapshots []NonceSnapshot) {
	m.nonces.LoadSnapshot(snapshots)
}
