package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gorilla/mux"
	"go.uber.org/zap"
	apicrypto "sequencer/internal/crypto"
	"sequencer/internal/engine"
	"sequencer/internal/state"
	"sequencer/internal/storage"
)

// Handler holds all dependencies for the HTTP API.
type Handler struct {
	engineInstance *engine.MatchingEngine
	stateMgr       *state.Manager
	wal            *storage.WAL
	db             *storage.DB
	logger         *zap.Logger

	// walSequence is the API-side counter used to assign WAL sequence numbers
	// before submitting to the engine. This counter must be thread-safe because
	// the API layer is concurrent.
	walSequence *atomicSequence
}

// NewHandler creates a new API handler.
func NewHandler(
	eng *engine.MatchingEngine,
	stateMgr *state.Manager,
	wal *storage.WAL,
	db *storage.DB,
	initialSeq uint64,
	logger *zap.Logger,
) *Handler {
	return &Handler{
		engineInstance: eng,
		stateMgr:       stateMgr,
		wal:            wal,
		db:             db,
		walSequence:    newAtomicSequence(initialSeq),
		logger:         logger,
	}
}

// RegisterRoutes attaches all routes to the provided router.
func (h *Handler) RegisterRoutes(router *mux.Router) {
	router.HandleFunc("/health", h.handleHealth).Methods(http.MethodGet)
	router.HandleFunc("/v1/orders", h.handleSubmitOrder).Methods(http.MethodPost)
	router.HandleFunc("/v1/orders/{orderID}/cancel", h.handleCancelOrder).Methods(http.MethodPost)
	router.HandleFunc("/v1/balances/{address}", h.handleGetBalance).Methods(http.MethodGet)
	router.HandleFunc("/v1/markets/{market}/depth", h.handleGetDepth).Methods(http.MethodGet)
	router.HandleFunc("/v1/markets/{market}/trades", h.handleGetTrades).Methods(http.MethodGet)
}

// ---- request / response types ----------------------------------------------

// SubmitOrderRequest is the JSON body for POST /v1/orders.
type SubmitOrderRequest struct {
	ID        string `json:"id"`
	Owner     string `json:"owner"`
	Market    string `json:"market"`
	Side      string `json:"side"`
	Type      string `json:"type"`
	Price     uint64 `json:"price"`
	Quantity  uint64 `json:"quantity"`
	Nonce     uint64 `json:"nonce"`
	Signature string `json:"signature"`
}

// CancelOrderRequest is the JSON body for POST /v1/orders/{id}/cancel.
type CancelOrderRequest struct {
	Owner string `json:"owner"`
}

type errorResponse struct {
	Error string `json:"error"`
}

type successResponse struct {
	Message string `json:"message"`
}

// ---- handlers --------------------------------------------------------------

func (h *Handler) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "time": time.Now().UTC().Format(time.RFC3339)})
}

// handleSubmitOrder validates and submits a new order to the matching engine.
//
// Validation steps (in order):
//  1. Parse and structurally validate the request body.
//  2. Verify the ECDSA signature.
//  3. Validate the nonce (replay protection).
//  4. Check sufficient balance for the order.
//  5. Append to the WAL.
//  6. Submit to the engine.
func (h *Handler) handleSubmitOrder(w http.ResponseWriter, r *http.Request) {
	var req SubmitOrderRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
		return
	}

	order, err := requestToOrder(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	if err := order.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, "order validation failed: "+err.Error())
		return
	}

	// Verify cryptographic signature before touching any state.
	sigPayload := apicrypto.OrderSignaturePayload{
		ID:       req.ID,
		Owner:    req.Owner,
		Market:   req.Market,
		Side:     req.Side,
		Type:     req.Type,
		Price:    req.Price,
		Quantity: req.Quantity,
		Nonce:    req.Nonce,
	}
	if err := apicrypto.VerifyOrderSignature(sigPayload, req.Signature); err != nil {
		writeError(w, http.StatusUnauthorized, "signature verification failed: "+err.Error())
		return
	}

	// Nonce validation: we read from stateMgr here but do NOT advance the nonce.
	// The engine loop advances the nonce after processing. This means there is a
	// window where a concurrent submission with the same nonce could pass this
	// check. For an MVP the engine is the nonce authority; a production system
	// would use a pessimistic lock or compare-and-swap here.
	if err := h.stateMgr.ValidateNonce(req.Owner, req.Nonce); err != nil {
		writeError(w, http.StatusBadRequest, "nonce validation failed: "+err.Error())
		return
	}

	// Check that the submitter has enough balance to back the order.
	if err := h.checkOrderBalance(order); err != nil {
		writeError(w, http.StatusBadRequest, "insufficient balance: "+err.Error())
		return
	}

	// Assign a WAL sequence number and persist before submitting to the engine.
	seq := h.walSequence.Next()
	order.SequenceNumber = seq

	if err := h.wal.Append(order); err != nil {
		h.logger.Error("wal append failed", zap.String("orderID", order.ID), zap.Error(err))
		writeError(w, http.StatusInternalServerError, "failed to persist order")
		return
	}

	// Advance nonce now that the order is durably persisted.
	h.stateMgr.AdvanceNonce(req.Owner, req.Nonce)

	// Reserve balance so concurrent checks don't double-spend.
	h.reserveOrderBalance(order)

	// Submit to the engine (non-blocking up to buffer capacity).
	h.engineInstance.Submit(order)

	writeJSON(w, http.StatusAccepted, successResponse{Message: "order accepted"})
}

func (h *Handler) handleCancelOrder(w http.ResponseWriter, r *http.Request) {
	orderID := mux.Vars(r)["orderID"]

	var req CancelOrderRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Owner == "" {
		writeError(w, http.StatusBadRequest, "owner is required")
		return
	}

	h.engineInstance.Cancel(&engine.CancelRequest{
		OrderID: orderID,
		Owner:   strings.ToLower(req.Owner),
	})

	writeJSON(w, http.StatusAccepted, successResponse{Message: "cancel request accepted"})
}

func (h *Handler) handleGetBalance(w http.ResponseWriter, r *http.Request) {
	address := strings.ToLower(mux.Vars(r)["address"])
	asset := r.URL.Query().Get("asset")

	if asset == "" {
		writeError(w, http.StatusBadRequest, "asset query parameter is required")
		return
	}

	balance := h.stateMgr.GetBalance(address, strings.ToUpper(asset))
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"address": address,
		"asset":   strings.ToUpper(asset),
		"balance": balance,
	})
}

func (h *Handler) handleGetDepth(w http.ResponseWriter, r *http.Request) {
	// Depth is best served from the engine's state, but since the engine is
	// single-threaded and we don't want to block it, we serve depth from the
	// last emitted BookUpdateEvent cached by the event consumer.
	// For the MVP we return a placeholder — wire in a cache in the server layer.
	writeJSON(w, http.StatusOK, map[string]string{"note": "subscribe to /ws for live depth"})
}

func (h *Handler) handleGetTrades(w http.ResponseWriter, r *http.Request) {
	market := mux.Vars(r)["market"]
	trades, err := storage.RecentTrades(h.db.Conn(), market, 50)
	if err != nil {
		h.logger.Error("failed to load trades", zap.Error(err))
		writeError(w, http.StatusInternalServerError, "failed to load trades")
		return
	}
	writeJSON(w, http.StatusOK, trades)
}

// ---- balance helpers -------------------------------------------------------

// checkOrderBalance returns an error when the submitter lacks the balance to back the order.
// For a buy limit order the required balance is price * quantity in quote currency.
// For a sell order the required balance is quantity in base currency.
func (h *Handler) checkOrderBalance(order *engine.Order) error {
	parts := strings.SplitN(order.Market, "-", 2)
	if len(parts) != 2 {
		return fmt.Errorf("invalid market %q", order.Market)
	}
	base, quote := parts[0], parts[1]

	if order.Side == engine.SideBuy {
		required := order.Price * order.Quantity
		if !h.stateMgr.HasSufficientBalance(order.Owner, quote, required) {
			return fmt.Errorf("need %d %s, have %d", required, quote, h.stateMgr.GetBalance(order.Owner, quote))
		}
	} else {
		if !h.stateMgr.HasSufficientBalance(order.Owner, base, order.Quantity) {
			return fmt.Errorf("need %d %s, have %d", order.Quantity, base, h.stateMgr.GetBalance(order.Owner, base))
		}
	}
	return nil
}

// reserveOrderBalance debits the balance before the order enters the engine,
// so that concurrent submissions cannot over-commit.
func (h *Handler) reserveOrderBalance(order *engine.Order) {
	parts := strings.SplitN(order.Market, "-", 2)
	if len(parts) != 2 {
		return
	}
	base, quote := parts[0], parts[1]

	if order.Side == engine.SideBuy {
		h.stateMgr.Debit(order.Owner, quote, order.Price*order.Quantity)
	} else {
		h.stateMgr.Debit(order.Owner, base, order.Quantity)
	}
}

// ---- conversion helpers ----------------------------------------------------

func requestToOrder(req SubmitOrderRequest) (*engine.Order, error) {
	side, err := parseSide(req.Side)
	if err != nil {
		return nil, err
	}
	orderType, err := parseOrderType(req.Type)
	if err != nil {
		return nil, err
	}

	return &engine.Order{
		ID:        req.ID,
		Owner:     strings.ToLower(req.Owner),
		Market:    req.Market,
		Signature: req.Signature,
		Side:      side,
		Type:      orderType,
		Price:     req.Price,
		Quantity:  req.Quantity,
		Nonce:     req.Nonce,
		Status:    engine.OrderStatusOpen,
	}, nil
}

func parseSide(s string) (engine.Side, error) {
	switch strings.ToLower(s) {
	case "buy":
		return engine.SideBuy, nil
	case "sell":
		return engine.SideSell, nil
	default:
		return 0, fmt.Errorf("invalid side %q: must be buy or sell", s)
	}
}

func parseOrderType(s string) (engine.OrderType, error) {
	switch strings.ToLower(s) {
	case "limit":
		return engine.OrderTypeLimit, nil
	case "market":
		return engine.OrderTypeMarket, nil
	default:
		return 0, fmt.Errorf("invalid order type %q: must be limit or market", s)
	}
}

// ---- HTTP helpers ----------------------------------------------------------

func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		// At this point headers are already sent; nothing more we can do.
		_ = err
	}
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, errorResponse{Error: msg})
}
