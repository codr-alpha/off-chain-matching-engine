package storage

import (
	"database/sql"
	"fmt"

	"sequencer/internal/state"
)

// StateSnapshot is a complete point-in-time capture of the engine state
// needed to reconstruct the in-memory ledger after a restart.
type StateSnapshot struct {
	SnapshotID       int64
	LastProcessedSeq uint64
	MerkleRoot       string
	Balances         []state.BalanceSnapshot
	Nonces           []state.NonceSnapshot
}

// SaveSnapshot persists a full state snapshot in a single transaction so that
// it is atomic — either the entire snapshot is visible or none of it is.
func SaveSnapshot(db *sql.DB, snap StateSnapshot) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("begin snapshot transaction: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	// Insert the snapshot header and get the generated ID.
	var snapshotID int64
	err = tx.QueryRow(
		`INSERT INTO snapshots (last_processed_sequence, merkle_root) VALUES ($1, $2) RETURNING id`,
		snap.LastProcessedSeq, snap.MerkleRoot,
	).Scan(&snapshotID)
	if err != nil {
		return fmt.Errorf("insert snapshot header: %w", err)
	}

	// Persist balance rows.
	for _, b := range snap.Balances {
		_, err = tx.Exec(
			`INSERT INTO balance_snapshots (address, asset, amount, snapshot_id) VALUES ($1, $2, $3, $4)`,
			b.Address, b.Asset, b.Amount, snapshotID,
		)
		if err != nil {
			return fmt.Errorf("insert balance snapshot: %w", err)
		}
	}

	// Persist nonce rows.
	for _, n := range snap.Nonces {
		_, err = tx.Exec(
			`INSERT INTO nonce_snapshots (address, nonce, snapshot_id) VALUES ($1, $2, $3)`,
			n.Address, n.Nonce, snapshotID,
		)
		if err != nil {
			return fmt.Errorf("insert nonce snapshot: %w", err)
		}
	}

	// Record the Merkle root separately for historical tracking.
	_, err = tx.Exec(
		`INSERT INTO merkle_roots (root, snapshot_id) VALUES ($1, $2)`,
		snap.MerkleRoot, snapshotID,
	)
	if err != nil {
		return fmt.Errorf("insert merkle root: %w", err)
	}

	return tx.Commit()
}

// LoadLatestSnapshot reads the most recent snapshot from the database.
// Returns nil, nil if no snapshots exist yet.
func LoadLatestSnapshot(db *sql.DB) (*StateSnapshot, error) {
	var snapshotID int64
	var lastSeq uint64
	var merkleRoot string

	err := db.QueryRow(
		`SELECT id, last_processed_sequence, merkle_root FROM snapshots ORDER BY id DESC LIMIT 1`,
	).Scan(&snapshotID, &lastSeq, &merkleRoot)

	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load snapshot header: %w", err)
	}

	balances, err := loadBalanceSnapshot(db, snapshotID)
	if err != nil {
		return nil, err
	}

	nonces, err := loadNonceSnapshot(db, snapshotID)
	if err != nil {
		return nil, err
	}

	return &StateSnapshot{
		SnapshotID:       snapshotID,
		LastProcessedSeq: lastSeq,
		MerkleRoot:       merkleRoot,
		Balances:         balances,
		Nonces:           nonces,
	}, nil
}

func loadBalanceSnapshot(db *sql.DB, snapshotID int64) ([]state.BalanceSnapshot, error) {
	rows, err := db.Query(
		`SELECT address, asset, amount FROM balance_snapshots WHERE snapshot_id = $1 ORDER BY address, asset`,
		snapshotID,
	)
	if err != nil {
		return nil, fmt.Errorf("load balance snapshot: %w", err)
	}
	defer rows.Close()

	var result []state.BalanceSnapshot
	for rows.Next() {
		var b state.BalanceSnapshot
		if err := rows.Scan(&b.Address, &b.Asset, &b.Amount); err != nil {
			return nil, fmt.Errorf("scan balance row: %w", err)
		}
		result = append(result, b)
	}
	return result, rows.Err()
}

func loadNonceSnapshot(db *sql.DB, snapshotID int64) ([]state.NonceSnapshot, error) {
	rows, err := db.Query(
		`SELECT address, nonce FROM nonce_snapshots WHERE snapshot_id = $1 ORDER BY address`,
		snapshotID,
	)
	if err != nil {
		return nil, fmt.Errorf("load nonce snapshot: %w", err)
	}
	defer rows.Close()

	var result []state.NonceSnapshot
	for rows.Next() {
		var n state.NonceSnapshot
		if err := rows.Scan(&n.Address, &n.Nonce); err != nil {
			return nil, fmt.Errorf("scan nonce row: %w", err)
		}
		result = append(result, n)
	}
	return result, rows.Err()
}
