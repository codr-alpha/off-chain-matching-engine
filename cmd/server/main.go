package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gorilla/mux"
	"go.uber.org/zap"
	"sequencer/internal/api"
	"sequencer/internal/engine"
	"sequencer/internal/merkle"
	"sequencer/internal/state"
	"sequencer/internal/storage"
	"sequencer/internal/ws"
)

func main() {
	logger, err := zap.NewProduction()
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to build logger: %v\n", err)
		os.Exit(1)
	}
	defer logger.Sync() //nolint:errcheck

	if err := run(logger); err != nil {
		logger.Fatal("server exited with error", zap.Error(err))
	}
}

func run(logger *zap.Logger) error {
	cfg := loadConfig()

	// ---- database ----------------------------------------------------------
	db, err := storage.NewDB(cfg.DatabaseDSN)
	if err != nil {
		return fmt.Errorf("connect to database: %w", err)
	}
	defer db.Close()

	if err := db.Migrate(); err != nil {
		return fmt.Errorf("run migrations: %w", err)
	}

	logger.Info("database connected and migrated")

	// ---- state recovery ----------------------------------------------------
	stateMgr := state.NewManager()
	wal := storage.NewWAL(db)

	lastProcessedSeq, err := recoverState(db, stateMgr, wal, logger)
	if err != nil {
		return fmt.Errorf("state recovery failed: %w", err)
	}

	logger.Info("state recovered", zap.Uint64("lastProcessedSeq", lastProcessedSeq))

	// ---- engine ------------------------------------------------------------
	matchingEngine := engine.NewMatchingEngine(stateMgr, 4096, logger)
	matchingEngine.SetSequence(lastProcessedSeq)

	// Replay unprocessed WAL entries so the order book is fully reconstructed.
	if err := replayWAL(matchingEngine, wal, lastProcessedSeq, logger); err != nil {
		return fmt.Errorf("wal replay failed: %w", err)
	}

	// Start the engine in its dedicated goroutine.
	go matchingEngine.Run()

	// ---- WebSocket broadcaster ---------------------------------------------
	broadcaster := ws.NewBroadcaster(logger)

	// ---- event consumer ----------------------------------------------------
	// The event consumer goroutine reads from the engine's output channel,
	// persists trades to PostgreSQL, and fans out market data to WebSocket clients.
	go consumeEvents(matchingEngine.EventChan(), broadcaster, db, logger)

	// ---- HTTP server -------------------------------------------------------
	router := mux.NewRouter()

	apiHandler := api.NewHandler(matchingEngine, stateMgr, wal, db, lastProcessedSeq, logger)
	apiHandler.RegisterRoutes(router)
	router.HandleFunc("/ws", broadcaster.HandleWS)

	server := &http.Server{
		Addr:         cfg.ListenAddr,
		Handler:      router,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	// ---- background jobs ---------------------------------------------------
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	smTree := merkle.NewSparseMerkleTree()
	go runSnapshotJob(ctx, db, stateMgr, smTree, cfg.SnapshotInterval, logger)

	// ---- graceful shutdown -------------------------------------------------
	shutdownChan := make(chan os.Signal, 1)
	signal.Notify(shutdownChan, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		logger.Info("HTTP server listening", zap.String("addr", cfg.ListenAddr))
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Error("HTTP server error", zap.Error(err))
		}
	}()

	<-shutdownChan
	logger.Info("shutdown signal received")

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()

	if err := server.Shutdown(shutdownCtx); err != nil {
		logger.Error("graceful shutdown failed", zap.Error(err))
	}

	cancel() // stop background jobs
	logger.Info("server stopped cleanly")
	return nil
}

// recoverState loads the latest snapshot and returns the last processed sequence number.
func recoverState(
	db *storage.DB,
	stateMgr *state.Manager,
	wal *storage.WAL,
	logger *zap.Logger,
) (uint64, error) {
	snap, err := storage.LoadLatestSnapshot(db.Conn())
	if err != nil {
		return 0, fmt.Errorf("load snapshot: %w", err)
	}
	if snap == nil {
		logger.Info("no snapshot found; starting from empty state")
		return 0, nil
	}

	stateMgr.LoadBalanceSnapshot(snap.Balances)
	stateMgr.LoadNonceSnapshot(snap.Nonces)

	logger.Info("snapshot loaded",
		zap.Int64("snapshotID", snap.SnapshotID),
		zap.Uint64("lastProcessedSeq", snap.LastProcessedSeq),
	)

	return snap.LastProcessedSeq, nil
}

// replayWAL replays all WAL entries after afterSeq into the engine.
// This reconstructs the in-memory order book after a crash or restart.
func replayWAL(
	matchingEngine *engine.MatchingEngine,
	wal *storage.WAL,
	afterSeq uint64,
	logger *zap.Logger,
) error {
	entries, err := wal.EntriesAfter(afterSeq)
	if err != nil {
		return err
	}

	logger.Info("replaying WAL", zap.Int("entries", len(entries)))

	for _, entry := range entries {
		order, err := storage.WALEntryToOrder(entry)
		if err != nil {
			return fmt.Errorf("failed to convert WAL entry %d: %w", entry.SequenceNumber, err)
		}
		matchingEngine.Submit(order)
	}

	return nil
}

// consumeEvents reads EngineEvents and fans them out to persistence and WebSocket.
func consumeEvents(
	events <-chan *engine.EngineEvent,
	broadcaster *ws.Broadcaster,
	db *storage.DB,
	logger *zap.Logger,
) {
	for event := range events {
		// Persist executed trades.
		for _, trade := range event.Trades {
			if err := storage.StoreTrade(db.Conn(), trade); err != nil {
				logger.Error("failed to persist trade",
					zap.String("tradeID", trade.ID),
					zap.Error(err),
				)
			}

			// Broadcast trade to WebSocket subscribers.
			broadcaster.Publish("trade", trade.Market, trade)
		}

		// Broadcast order book depth update.
		if event.BookUpdate != nil {
			broadcaster.Publish("depth", event.BookUpdate.Market, event.BookUpdate)
		}

		// Broadcast order status update.
		if event.OrderUpdate != nil {
			order := event.OrderUpdate.Order
			payload := map[string]interface{}{
				"orderID": order.ID,
				"status":  order.Status.String(),
				"filled":  order.Filled,
			}
			payloadBytes, _ := json.Marshal(payload)
			broadcaster.Publish("order_update", order.Market, json.RawMessage(payloadBytes))
		}
	}
}

// runSnapshotJob periodically saves a state snapshot to PostgreSQL.
func runSnapshotJob(
	ctx context.Context,
	db *storage.DB,
	stateMgr *state.Manager,
	smTree *merkle.SparseMerkleTree,
	interval time.Duration,
	logger *zap.Logger,
) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := takeSnapshot(db, stateMgr, smTree, logger); err != nil {
				logger.Error("snapshot failed", zap.Error(err))
			}
		}
	}
}

// takeSnapshot captures current state and persists it.
func takeSnapshot(
	db *storage.DB,
	stateMgr *state.Manager,
	smTree *merkle.SparseMerkleTree,
	logger *zap.Logger,
) error {
	balances := stateMgr.BalanceSnapshot()
	nonces := stateMgr.NonceSnapshot()

	// Update the Merkle tree with the latest balance hashes.
	// We encode each (address, asset, amount) triplet as JSON and use that as
	// the leaf pre-image so the tree reflects the exact balance state.
	for _, b := range balances {
		leafValue, _ := json.Marshal(b)
		if err := smTree.Update(b.Address, leafValue); err != nil {
			logger.Warn("merkle update failed for address",
				zap.String("address", b.Address),
				zap.Error(err),
			)
		}
	}

	root := smTree.Root()

	snap := storage.StateSnapshot{
		// LastProcessedSeq is an approximation here; a production implementation
		// would track the exact sequence of the last trade included in this snapshot.
		LastProcessedSeq: 0,
		MerkleRoot:       root,
		Balances:         balances,
		Nonces:           nonces,
	}

	if err := storage.SaveSnapshot(db.Conn(), snap); err != nil {
		return fmt.Errorf("save snapshot: %w", err)
	}

	logger.Info("snapshot saved", zap.String("merkleRoot", root))
	return nil
}

// ---- configuration ---------------------------------------------------------

type config struct {
	ListenAddr       string
	DatabaseDSN      string
	SnapshotInterval time.Duration
}

func loadConfig() config {
	cfg := config{
		ListenAddr:       envOrDefault("LISTEN_ADDR", ":8080"),
		DatabaseDSN:      envOrDefault("DATABASE_DSN", "postgres://postgres:postgres@localhost:5432/matching_engine?sslmode=disable"),
		SnapshotInterval: 30 * time.Second,
	}
	if raw := os.Getenv("SNAPSHOT_INTERVAL_SECONDS"); raw != "" {
		var secs int
		if _, err := fmt.Sscanf(raw, "%d", &secs); err == nil && secs > 0 {
			cfg.SnapshotInterval = time.Duration(secs) * time.Second
		}
	}
	return cfg
}

func envOrDefault(key, defaultValue string) string {
	if val := os.Getenv(key); val != "" {
		return val
	}
	return defaultValue
}
