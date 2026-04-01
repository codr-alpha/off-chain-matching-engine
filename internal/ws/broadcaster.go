package ws

import (
	"encoding/json"
	"net/http"
	"sync"

	"github.com/gorilla/websocket"
	"go.uber.org/zap"
)

var upgrader = websocket.Upgrader{
	// Allow all origins for development. In production, validate the Origin header.
	CheckOrigin:     func(r *http.Request) bool { return true },
	ReadBufferSize:  1024,
	WriteBufferSize: 4096,
}

// Message is the JSON structure sent to WebSocket clients.
type Message struct {
	Type    string          `json:"type"`
	Market  string          `json:"market,omitempty"`
	Payload json.RawMessage `json:"payload"`
}

// client represents a single connected WebSocket subscriber.
type client struct {
	conn   *websocket.Conn
	send   chan []byte
	market string // empty string means subscribe to all markets
}

// Broadcaster manages WebSocket connections and fans out messages to subscribers.
// It is safe for concurrent use.
type Broadcaster struct {
	mu      sync.RWMutex
	clients map[*client]struct{}
	logger  *zap.Logger
}

// NewBroadcaster creates an idle broadcaster.
func NewBroadcaster(logger *zap.Logger) *Broadcaster {
	return &Broadcaster{
		clients: make(map[*client]struct{}),
		logger:  logger,
	}
}

// HandleWS upgrades an HTTP connection to WebSocket and registers the client.
// The optional "market" query parameter filters messages to a specific market.
func (b *Broadcaster) HandleWS(w http.ResponseWriter, r *http.Request) {
	market := r.URL.Query().Get("market")

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		b.logger.Warn("websocket upgrade failed", zap.Error(err))
		return
	}

	c := &client{
		conn:   conn,
		send:   make(chan []byte, 256),
		market: market,
	}

	b.mu.Lock()
	b.clients[c] = struct{}{}
	b.mu.Unlock()

	b.logger.Info("websocket client connected",
		zap.String("remoteAddr", conn.RemoteAddr().String()),
		zap.String("market", market),
	)

	// writePump drains the send channel and writes to the WebSocket.
	go func() {
		defer func() {
			conn.Close()
			b.mu.Lock()
			delete(b.clients, c)
			b.mu.Unlock()
			b.logger.Info("websocket client disconnected")
		}()

		for msg := range c.send {
			if err := conn.WriteMessage(websocket.TextMessage, msg); err != nil {
				return
			}
		}
	}()

	// readPump keeps the connection alive and handles pings / disconnects.
	go func() {
		defer close(c.send)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()
}

// Publish encodes the message as JSON and delivers it to all matching clients.
// Delivery is non-blocking; slow clients will have their messages dropped.
func (b *Broadcaster) Publish(msgType, market string, payload interface{}) {
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		b.logger.Error("failed to marshal broadcast payload", zap.Error(err))
		return
	}

	msg := Message{
		Type:    msgType,
		Market:  market,
		Payload: payloadBytes,
	}
	msgBytes, err := json.Marshal(msg)
	if err != nil {
		b.logger.Error("failed to marshal broadcast message", zap.Error(err))
		return
	}

	b.mu.RLock()
	defer b.mu.RUnlock()

	for c := range b.clients {
		if c.market != "" && c.market != market {
			continue
		}
		select {
		case c.send <- msgBytes:
		default:
			b.logger.Warn("slow websocket client; dropping message",
				zap.String("market", market),
			)
		}
	}
}
