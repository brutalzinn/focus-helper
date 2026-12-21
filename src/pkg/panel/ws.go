package panel

import (
	"context"
	"encoding/json"
	"fmt"
	"focus-helper/src/pkg/opentogg"
	"focus-helper/src/pkg/state"
	"log"
	"sync"
	"time"

	"golang.org/x/net/websocket"
)

// panelHub pushes status, entry, and sensory updates to connected web panel
// tabs over a single WebSocket, keeping HTTP polling out of the live UI.
type panelHub struct {
	appState *state.AppState
	client   *opentogg.Client

	mu            sync.Mutex
	clients       map[*wsClient]struct{}
	entries       []opentogg.TimeEntry
	entriesLoaded bool
	entriesAt     time.Time
	entriesErr    string
	version       uint64
	lastStatusKey string

	refreshCh chan struct{}
	startOnce sync.Once
}

type wsClient struct {
	conn *websocket.Conn
	send chan []byte
	done chan struct{}
}

func newPanelHub(appState *state.AppState, client *opentogg.Client) *panelHub {
	return &panelHub{
		appState:  appState,
		client:    client,
		clients:   make(map[*wsClient]struct{}),
		refreshCh: make(chan struct{}, 1),
	}
}

func (h *panelHub) Handler() websocket.Handler {
	return websocket.Handler(h.serveWS)
}

func (h *panelHub) start() {
	h.startOnce.Do(func() { go h.run() })
}

func (h *panelHub) run() {
	statusTick := time.NewTicker(time.Second)
	entriesTick := time.NewTicker(15 * time.Second)
	defer statusTick.Stop()
	defer entriesTick.Stop()
	for {
		select {
		case <-statusTick.C:
			if h.clientCount() > 0 {
				status := buildStatus(h.appState)
				key := fmt.Sprintf("%s|%d|%t|%s|%t",
					status.CurrentLevel, status.CurrentLevelIndex,
					status.HyperfocusActive, status.HyperfocusLevel, status.Listening)
				if key != h.lastStatusKey {
					h.lastStatusKey = key
					h.requestEntriesRefresh()
				}
				h.broadcast(map[string]any{"type": "status", "status": status})
			}
		case <-entriesTick.C:
			if h.clientCount() > 0 {
				h.refreshEntries()
			}
		case <-h.refreshCh:
			if h.clientCount() > 0 {
				h.refreshEntries()
			}
		}
	}
}

func (h *panelHub) clientCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.clients)
}

func (h *panelHub) add(c *wsClient) {
	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.mu.Unlock()
	h.start()
}

func (h *panelHub) remove(c *wsClient) {
	h.mu.Lock()
	if _, ok := h.clients[c]; ok {
		delete(h.clients, c)
		close(c.done)
	}
	h.mu.Unlock()
}

func (h *panelHub) requestEntriesRefresh() {
	select {
	case h.refreshCh <- struct{}{}:
	default:
	}
}

func (h *panelHub) serveWS(ws *websocket.Conn) {
	c := &wsClient{
		conn: ws,
		send: make(chan []byte, 32),
		done: make(chan struct{}),
	}
	h.add(c)
	go c.writeLoop()

	h.sendStatus(c)
	h.mu.Lock()
	hasEntries := h.entriesLoaded
	entriesStale := time.Since(h.entriesAt) > 10*time.Second
	h.mu.Unlock()
	if hasEntries {
		h.sendCachedEntries(c)
		if entriesStale {
			h.requestEntriesRefresh()
		}
	} else {
		h.requestEntriesRefresh()
	}

	for {
		var msg struct {
			Type string `json:"type"`
		}
		if err := websocket.JSON.Receive(ws, &msg); err != nil {
			break
		}
		if msg.Type == "refresh" {
			h.sendStatus(c)
			h.requestEntriesRefresh()
		}
	}
	h.remove(c)
}

func (c *wsClient) writeLoop() {
	for {
		select {
		case msg := <-c.send:
			// Send as a text frame so browser WebSocket onmessage gets a string
			// ready for JSON.parse instead of a binary Blob.
			if err := websocket.Message.Send(c.conn, string(msg)); err != nil {
				_ = c.conn.Close()
				return
			}
		case <-c.done:
			return
		}
	}
}

func (h *panelHub) enqueue(c *wsClient, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	select {
	case c.send <- data:
	case <-c.done:
	default:
		// Slow client: drop the frame instead of blocking the hub.
	}
}

func (h *panelHub) broadcast(v any) {
	data, err := json.Marshal(v)
	if err != nil {
		log.Printf("Panel websocket marshal error: %v", err)
		return
	}
	h.mu.Lock()
	clients := make([]*wsClient, 0, len(h.clients))
	for c := range h.clients {
		clients = append(clients, c)
	}
	h.mu.Unlock()
	for _, c := range clients {
		select {
		case c.send <- data:
		case <-c.done:
		default:
		}
	}
}

// bumpVersion invalidates any entry refresh started before a local state
// change (for example a sensory toggle) so stale lists are not broadcast.
func (h *panelHub) bumpVersion() {
	h.mu.Lock()
	h.version++
	h.mu.Unlock()
}

func (h *panelHub) sendStatus(c *wsClient) {
	if c == nil {
		return
	}
	h.enqueue(c, map[string]any{
		"type":   "status",
		"status": buildStatus(h.appState),
	})
}

func (h *panelHub) broadcastStatus() {
	msg := map[string]any{
		"type":   "status",
		"status": buildStatus(h.appState),
	}
	h.broadcast(msg)
}

func (h *panelHub) sendCachedEntries(c *wsClient) {
	h.mu.Lock()
	entries := append([]opentogg.TimeEntry(nil), h.entries...)
	loaded := h.entriesLoaded
	entriesErr := h.entriesErr
	at := h.entriesAt
	h.mu.Unlock()
	if !loaded {
		return
	}
	msg := map[string]any{
		"type":       "entries",
		"entries":    entries,
		"count":      len(entries),
		"fetched_at": at,
	}
	if entriesErr != "" {
		msg["error"] = entriesErr
	}
	h.enqueue(c, msg)
}

func (h *panelHub) refreshEntries() {
	if h.client == nil || !h.client.Enabled() {
		h.mu.Lock()
		h.entries = []opentogg.TimeEntry{}
		h.entriesLoaded = true
		h.entriesAt = time.Now()
		h.entriesErr = "OpenTogg is not configured"
		h.mu.Unlock()
		h.sendCachedEntriesToAll()
		return
	}
	h.mu.Lock()
	versionAtStart := h.version
	h.mu.Unlock()
	// Keep the focus-time pause in sync with the running OpenTogg timer.
	syncCtx, syncCancel := context.WithTimeout(context.Background(), 5*time.Second)
	entry, err := h.client.CurrentTimer(syncCtx)
	syncCancel()
	if err == nil {
		syncSensoryPause(entry, h.appState)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	entries, err := h.client.ListTimeEntries(ctx)
	cancel()
	h.mu.Lock()
	if h.version != versionAtStart {
		h.mu.Unlock()
		h.requestEntriesRefresh()
		return
	}
	if err != nil {
		h.entriesErr = err.Error()
		h.mu.Unlock()
		h.broadcast(map[string]any{"type": "entries", "error": err.Error()})
		return
	}
	h.entries = entries
	h.entriesLoaded = true
	h.entriesAt = time.Now()
	h.entriesErr = ""
	h.mu.Unlock()
	h.broadcast(map[string]any{
		"type":       "entries",
		"entries":    entries,
		"count":      len(entries),
		"fetched_at": time.Now(),
	})
}

func (h *panelHub) sendCachedEntriesToAll() {
	h.mu.Lock()
	clients := make([]*wsClient, 0, len(h.clients))
	for c := range h.clients {
		clients = append(clients, c)
	}
	h.mu.Unlock()
	for _, c := range clients {
		h.sendCachedEntries(c)
	}
}

// syncSensoryPause mirrors the running OpenTogg timer into focus-time pause
// state so sensory checks exclude time from usage and suppress alerts.
func syncSensoryPause(entry *opentogg.TimeEntry, appState *state.AppState) string {
	if appState == nil {
		return ""
	}
	if entry == nil {
		appState.StopSensoryPause(time.Now())
		return ""
	}
	item := sensoryItem(entry.Description)
	if item == "" {
		appState.StopSensoryPause(time.Now())
		return ""
	}
	appState.StartSensoryPause(sensoryPauseStart(entry.StartedAt))
	return item
}
