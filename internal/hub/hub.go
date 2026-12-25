package hub

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/reynboo/nodos/internal/protocol"
	"github.com/reynboo/nodos/internal/store"
)

// Hub manages live WebSocket connections from host agents and browser UI subscribers.
type Hub struct {
	store *store.Store
	log   *slog.Logger

	mu      sync.RWMutex
	agents  map[string]*agentConn
	pending map[string]chan protocol.CommandResponse
	live    map[*liveSub]struct{}

	// OnHostSecurity receives security snapshots from agents. Set it before serving requests.
	OnHostSecurity func(ctx context.Context, nodeID string, snapshot protocol.HostSecurity)
}

type agentConn struct {
	nodeID string
	conn   *websocket.Conn
	sendCh chan []byte
	closed chan struct{}
}

type liveSub struct {
	sendCh chan []byte
}

func New(st *store.Store, log *slog.Logger) *Hub {
	return &Hub{
		store:   st,
		log:     log,
		agents:  make(map[string]*agentConn),
		pending: make(map[string]chan protocol.CommandResponse),
		live:    make(map[*liveSub]struct{}),
	}
}

func (h *Hub) IsNodeConnected(nodeID string) bool {
	h.mu.RLock()
	_, ok := h.agents[nodeID]
	h.mu.RUnlock()
	return ok
}

// HandleAgentWS authenticates an agent via headers (X-Nodos-Node-ID, X-Nodos-Agent-Secret) and runs its WebSocket loop.
func (h *Hub) HandleAgentWS(w http.ResponseWriter, r *http.Request) {
	nodeID := r.Header.Get("X-Nodos-Node-ID")
	secret := r.Header.Get("X-Nodos-Agent-Secret")
	if nodeID == "" || secret == "" {
		http.Error(w, "missing agent credentials", http.StatusUnauthorized)
		return
	}
	node, err := h.store.AuthenticateAgent(r.Context(), nodeID, secret)
	if err != nil {
		http.Error(w, "unauthorized agent", http.StatusUnauthorized)
		return
	}

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
	})
	if err != nil {
		return
	}
	conn.SetReadLimit(4 * 1024 * 1024)

	ac := &agentConn{
		nodeID: node.ID,
		conn:   conn,
		sendCh: make(chan []byte, 64),
		closed: make(chan struct{}),
	}

	h.mu.Lock()
	if prev, ok := h.agents[node.ID]; ok {
		close(prev.closed)
		_ = prev.conn.Close(websocket.StatusNormalClosure, "replaced by new session")
	}
	h.agents[node.ID] = ac
	h.mu.Unlock()

	h.log.Info("agent connected", "node_id", node.ID, "name", node.Name)
	h.BroadcastLive("node_status", map[string]any{"node_id": node.ID, "status": "online"})

	defer func() {
		h.mu.Lock()
		if cur, ok := h.agents[node.ID]; ok && cur == ac {
			delete(h.agents, node.ID)
		}
		h.mu.Unlock()
		_ = conn.Close(websocket.StatusNormalClosure, "session ended")
		h.log.Info("agent disconnected", "node_id", node.ID)
	}()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	// Writer + keepalive ping loop
	go func() {
		pingTicker := time.NewTicker(25 * time.Second)
		defer pingTicker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ac.closed:
				return
			case <-pingTicker.C:
				pctx, pcancel := context.WithTimeout(ctx, 5*time.Second)
				err := conn.Ping(pctx)
				pcancel()
				if err != nil {
					cancel()
					return
				}
			case msg := <-ac.sendCh:
				wctx, wcancel := context.WithTimeout(ctx, 10*time.Second)
				err := conn.Write(wctx, websocket.MessageText, msg)
				wcancel()
				if err != nil {
					cancel()
					return
				}
			}
		}
	}()

	// Reader loop
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		var env protocol.Envelope
		if err := json.Unmarshal(data, &env); err != nil {
			continue
		}
		h.handleAgentMessage(ctx, node.ID, env)
	}
}

func (h *Hub) handleAgentMessage(ctx context.Context, nodeID string, env protocol.Envelope) {
	switch env.Type {
	case protocol.MsgHeartbeat:
		var hb protocol.HeartbeatPayload
		if json.Unmarshal(env.Payload, &hb) == nil {
			if err := h.store.UpdateHeartbeat(ctx, nodeID, hb); err != nil {
				h.log.Error("update heartbeat", "err", err, "node_id", nodeID)
			}
			h.BroadcastLive("node_heartbeat", map[string]any{"node_id": nodeID, "hostname": hb.Hostname, "status": "online"})
		}
	case protocol.MsgMetricsBatch:
		var batch protocol.MetricsBatchPayload
		if json.Unmarshal(env.Payload, &batch) == nil {
			if err := h.store.SaveMetricsBatch(ctx, nodeID, batch); err != nil {
				h.log.Error("save metrics batch", "err", err, "node_id", nodeID)
			}
			if batch.Security != nil && h.OnHostSecurity != nil {
				h.OnHostSecurity(ctx, nodeID, *batch.Security)
			}
			_ = h.store.EvaluateCompliance(ctx)
			h.BroadcastLive("node_metrics", map[string]any{
				"node_id":    nodeID,
				"host":       batch.Host,
				"containers": len(batch.Containers),
			})
		}
	case protocol.MsgCommandResp:
		var resp protocol.CommandResponse
		if json.Unmarshal(env.Payload, &resp) == nil {
			h.mu.Lock()
			ch, ok := h.pending[resp.CommandID]
			if ok {
				delete(h.pending, resp.CommandID)
			}
			h.mu.Unlock()
			if ok {
				select {
				case ch <- resp:
				default:
				}
			}
		}
	}
}

// SendCommand dispatches a synchronous command to a connected agent and waits for its result.
func (h *Hub) SendCommand(ctx context.Context, nodeID string, req protocol.CommandRequest) (*protocol.CommandResponse, error) {
	if req.CommandID == "" {
		req.CommandID = uuid.NewString()
	}
	if req.TimeoutSec <= 0 {
		req.TimeoutSec = 20
	}

	h.mu.Lock()
	ac, ok := h.agents[nodeID]
	if !ok {
		h.mu.Unlock()
		return nil, errors.New("vps agent is offline or not connected")
	}
	ch := make(chan protocol.CommandResponse, 1)
	h.pending[req.CommandID] = ch
	h.mu.Unlock()

	defer func() {
		h.mu.Lock()
		delete(h.pending, req.CommandID)
		h.mu.Unlock()
	}()

	payloadRaw, _ := json.Marshal(req)
	env := protocol.Envelope{
		Type:      protocol.MsgCommandReq,
		ID:        req.CommandID,
		NodeID:    nodeID,
		Timestamp: time.Now().UTC(),
		Payload:   payloadRaw,
	}
	wire, err := json.Marshal(env)
	if err != nil {
		return nil, err
	}

	select {
	case ac.sendCh <- wire:
	default:
		return nil, errors.New("agent outbound queue is full")
	}

	waitCtx, cancel := context.WithTimeout(ctx, time.Duration(req.TimeoutSec)*time.Second)
	defer cancel()

	select {
	case resp := <-ch:
		return &resp, nil
	case <-waitCtx.Done():
		return nil, errors.New("agent command timed out")
	}
}

// HandleLiveWS streams live metrics and incident updates to authenticated browser clients with CSWSH origin validation.
func (h *Hub) HandleLiveWS(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		OriginPatterns: allowedWSOriginPatterns(r),
	})
	if err != nil {
		return
	}
	sub := &liveSub{sendCh: make(chan []byte, 32)}
	h.mu.Lock()
	h.live[sub] = struct{}{}
	h.mu.Unlock()

	defer func() {
		h.mu.Lock()
		delete(h.live, sub)
		h.mu.Unlock()
		_ = conn.Close(websocket.StatusNormalClosure, "closed")
	}()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	go func() {
		for {
			if _, _, err := conn.Read(ctx); err != nil {
				cancel()
				return
			}
		}
	}()

	// Initial hello packet
	hello, _ := json.Marshal(map[string]any{"type": "connected", "timestamp": time.Now().UTC()})
	_ = conn.Write(ctx, websocket.MessageText, hello)

	for {
		select {
		case <-ctx.Done():
			return
		case msg := <-sub.sendCh:
			wctx, wcancel := context.WithTimeout(ctx, 5*time.Second)
			err := conn.Write(wctx, websocket.MessageText, msg)
			wcancel()
			if err != nil {
				return
			}
		}
	}
}

func (h *Hub) BroadcastLive(eventType string, data any) {
	wire, err := json.Marshal(map[string]any{
		"type":      eventType,
		"timestamp": time.Now().UTC(),
		"data":      data,
	})
	if err != nil {
		return
	}
	h.mu.RLock()
	for sub := range h.live {
		select {
		case sub.sendCh <- wire:
		default:
		}
	}
	h.mu.RUnlock()
}

func allowedWSOriginPatterns(r *http.Request) []string {
	patterns := []string{}
	if isLoopbackRequest(r.Host) {
		patterns = append(patterns, "localhost:*", "127.0.0.1:*")
	}
	if r.Host != "" {
		patterns = append(patterns, r.Host)
	}
	if extra := strings.TrimSpace(os.Getenv("NODOS_ALLOWED_ORIGINS")); extra != "" {
		for _, item := range strings.Split(extra, ",") {
			item = strings.TrimSpace(item)
			if item == "" {
				continue
			}
			if u, err := url.Parse(item); err == nil && u.Host != "" {
				patterns = append(patterns, u.Host)
			} else {
				patterns = append(patterns, item)
			}
		}
	}
	return patterns
}

func isLoopbackRequest(hostport string) bool {
	u, err := url.Parse("http://" + hostport)
	if err != nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == "localhost" || h == "127.0.0.1" || h == "::1"
}
