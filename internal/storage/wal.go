package storage

import (
	"database/sql"
	"fmt"
	"time"

	"sequencer/internal/engine"
)

// WALEntry is the persisted record of an order before it enters the engine.
// The WAL ensures no verified order is lost across crashes.
type WALEntry struct {
	SequenceNumber uint64
	OrderID        string
	Owner          string
	Market         string
	Side           string
	OrderType      string
	Price          uint64
	Quantity       uint64
	Nonce          uint64
	Signature      string
	CreatedAt      time.Time
}

// WAL wraps the database and exposes WAL-specific operations.
type WAL struct {
	db *DB
}

// NewWAL creates a WAL backed by the given database.
func NewWAL(db *DB) *WAL {
	return &WAL{db: db}
}

// Append persists a new WAL entry for the given order.
// The sequence number must be unique; the database constraint will enforce this.
func (w *WAL) Append(order *engine.Order) error {
	const query = `
		INSERT INTO wal_entries
			(sequence_number, order_id, owner, market, side, order_type,
			 price, quantity, nonce, signature)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`

	_, err := w.db.conn.Exec(query,
		order.SequenceNumber,
		order.ID,
		order.Owner,
		order.Market,
		order.Side.String(),
		order.Type.String(),
		order.Price,
		order.Quantity,
		order.Nonce,
		order.Signature,
	)
	if err != nil {
		return fmt.Errorf("wal append failed for order %s: %w", order.ID, err)
	}
	return nil
}

// EntriesAfter returns all WAL entries with a sequence number greater than
// afterSeq, ordered ascending. This is the replay path used during recovery.
func (w *WAL) EntriesAfter(afterSeq uint64) ([]WALEntry, error) {
	const query = `
		SELECT sequence_number, order_id, owner, market, side, order_type,
		       price, quantity, nonce, signature, created_at
		FROM   wal_entries
		WHERE  sequence_number > $1
		ORDER  BY sequence_number ASC`

	rows, err := w.db.conn.Query(query, afterSeq)
	if err != nil {
		return nil, fmt.Errorf("wal query failed: %w", err)
	}
	defer rows.Close()

	var entries []WALEntry
	for rows.Next() {
		var e WALEntry
		if err := rows.Scan(
			&e.SequenceNumber,
			&e.OrderID,
			&e.Owner,
			&e.Market,
			&e.Side,
			&e.OrderType,
			&e.Price,
			&e.Quantity,
			&e.Nonce,
			&e.Signature,
			&e.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("wal row scan failed: %w", err)
		}
		entries = append(entries, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("wal rows iteration error: %w", err)
	}
	return entries, nil
}

// WALEntryToOrder converts a WALEntry back to an engine.Order for replay.
func WALEntryToOrder(e WALEntry) (*engine.Order, error) {
	side, err := parseSide(e.Side)
	if err != nil {
		return nil, err
	}
	orderType, err := parseOrderType(e.OrderType)
	if err != nil {
		return nil, err
	}

	return &engine.Order{
		ID:             e.OrderID,
		Owner:          e.Owner,
		Market:         e.Market,
		Signature:      e.Signature,
		Side:           side,
		Type:           orderType,
		Price:          e.Price,
		Quantity:       e.Quantity,
		Nonce:          e.Nonce,
		SequenceNumber: e.SequenceNumber,
		Timestamp:      e.CreatedAt,
		Status:         engine.OrderStatusOpen,
	}, nil
}

// StoreTrade persists an executed trade to the database.
func StoreTrade(db *sql.DB, trade *engine.Trade) error {
	const query = `
		INSERT INTO trades
			(id, market, taker_order_id, maker_order_id, taker_owner, maker_owner,
			 side, price, quantity, sequence_number, executed_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		ON CONFLICT (id) DO NOTHING`

	_, err := db.Exec(query,
		trade.ID,
		trade.Market,
		trade.TakerOrderID,
		trade.MakerOrderID,
		trade.TakerOwner,
		trade.MakerOwner,
		trade.Side.String(),
		trade.Price,
		trade.Quantity,
		trade.SequenceNumber,
		trade.Timestamp,
	)
	return err
}

// RecentTrades returns the most recent trades for a market, newest first.
func RecentTrades(db *sql.DB, market string, limit int) ([]*engine.Trade, error) {
	const query = `
		SELECT id, market, taker_order_id, maker_order_id, taker_owner, maker_owner,
		       side, price, quantity, sequence_number, executed_at
		FROM   trades
		WHERE  market = $1
		ORDER  BY sequence_number DESC
		LIMIT  $2`

	rows, err := db.Query(query, market, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var trades []*engine.Trade
	for rows.Next() {
		t := &engine.Trade{}
		var sideStr string
		if err := rows.Scan(
			&t.ID, &t.Market, &t.TakerOrderID, &t.MakerOrderID,
			&t.TakerOwner, &t.MakerOwner, &sideStr,
			&t.Price, &t.Quantity, &t.SequenceNumber, &t.Timestamp,
		); err != nil {
			return nil, err
		}
		side, err := parseSide(sideStr)
		if err != nil {
			return nil, err
		}
		t.Side = side
		trades = append(trades, t)
	}
	return trades, rows.Err()
}

// ---- helpers ---------------------------------------------------------------

func parseSide(s string) (engine.Side, error) {
	switch s {
	case "buy":
		return engine.SideBuy, nil
	case "sell":
		return engine.SideSell, nil
	default:
		return 0, fmt.Errorf("unknown side %q", s)
	}
}

func parseOrderType(s string) (engine.OrderType, error) {
	switch s {
	case "limit":
		return engine.OrderTypeLimit, nil
	case "market":
		return engine.OrderTypeMarket, nil
	default:
		return 0, fmt.Errorf("unknown order type %q", s)
	}
}
