package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"wisemed-labreaders/serverlast/wsm-server/internal/config"
)

// Identity fields are immutable after Register; activity/topics use the hub lock.
type ConnectionInfo struct {
	DisplayName   string    `json:"display_name"`
	EquipmentType string    `json:"equipment_type,omitempty"`
	EquipmentName string    `json:"equipment_name,omitempty"`
	EquipmentID   string    `json:"equipment_id,omitempty"`
	RemoteIP      string    `json:"remote_ip,omitempty"`
	ID            string    `json:"id"`
	TenantID      string    `json:"tenant_id"`
	ClientType    string    `json:"client_type"`
	ClientID      string    `json:"client_id"`
	Subject       string    `json:"subject"`
	ReaderID      string    `json:"reader_id,omitempty"`
	Label         string    `json:"label,omitempty"`
	ConnectedAt   time.Time `json:"connected_at"`
	LastSeenAt    time.Time `json:"last_seen_at"`
	QueueDepth    int       `json:"queue_depth"`
	Topics        []string  `json:"topics,omitempty"`
}
type Connection struct {
	ConnectionInfo
	conn      *websocket.Conn
	send      chan Envelope
	closed    chan struct{}
	closeOnce sync.Once
	cancel    context.CancelFunc
}
type HubStats struct {
	TotalAccepted uint64 `json:"total_accepted"`
	TotalClosed   uint64 `json:"total_closed"`
	TotalDropped  uint64 `json:"total_dropped"`
}
type Hub struct {
	observers   map[*trafficObserver]bool
	mu          sync.RWMutex
	connections map[string]*Connection
	stats       map[string]HubStats
}

func NewHub() *Hub { return &Hub{connections: map[string]*Connection{}, stats: map[string]HubStats{}} }
func (h *Hub) NewConnection(ws *websocket.Conn, tenant string, queue int) *Connection {
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		panic(err)
	}
	now := time.Now().UTC()
	return &Connection{ConnectionInfo: ConnectionInfo{ID: hex.EncodeToString(id), TenantID: tenant, ConnectedAt: now, LastSeenAt: now}, conn: ws, send: make(chan Envelope, queue), closed: make(chan struct{})}
}
func (h *Hub) Register(c *Connection, hello HelloPayload) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.connections[c.ID]; ok {
		return false
	}
	// Browser tabs share credentials and have independent connection IDs.
	// ClientType is validated against the authenticated role before registration.
	// Only non-browser connections reserve client/equipment identities.
	for _, other := range h.connections {
		if hello.ClientType == "browser" || other.ClientType == "browser" {
			continue
		}
		if c.TenantID == other.TenantID && (other.ClientID == hello.ClientID && !(hello.ClientType == "siui-bridge" && other.ClientType == "siui-bridge" && config.SharedSIUIClient(hello.ReaderID, c.EquipmentID, other.ReaderID, other.EquipmentID)) || c.EquipmentID != "" && other.EquipmentID == c.EquipmentID && !(hello.ClientType == "siui-bridge" && other.ClientType == "siui-bridge" && config.SharedSIUIEquipment(hello.ReaderID, hello.ClientID, other.ReaderID, other.ClientID))) {
			return false
		}
	}
	c.ClientType = hello.ClientType
	c.ClientID = hello.ClientID
	c.DisplayName = connectionDisplayName(hello.DisplayName, hello.ClientID, hello.ReaderID)
	c.ReaderID = hello.ReaderID
	c.Label = hello.Label
	c.EquipmentType = hello.EquipmentType
	c.EquipmentName = hello.EquipmentName
	h.connections[c.ID] = c
	st := h.stats[c.TenantID]
	st.TotalAccepted++
	h.stats[c.TenantID] = st
	return true
}
func (h *Hub) Remove(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if c, ok := h.connections[id]; ok {
		delete(h.connections, id)
		st := h.stats[c.TenantID]
		st.TotalClosed++
		h.stats[c.TenantID] = st
		c.Close()
	}
}
func (h *Hub) Touch(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if c := h.connections[id]; c != nil {
		c.LastSeenAt = time.Now().UTC()
	}
}
func (h *Hub) Snapshot(tenant string) []ConnectionInfo {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := []ConnectionInfo{}
	for _, c := range h.connections {
		if c.TenantID == tenant {
			v := c.ConnectionInfo
			v.Topics = append([]string(nil), c.Topics...)
			v.QueueDepth = len(c.send)
			out = append(out, v)
		}
	}
	slices.SortFunc(out, func(a, b ConnectionInfo) int { return a.ConnectedAt.Compare(b.ConnectedAt) })
	return out
}
func (h *Hub) Stats(tenant string) HubStats {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.stats[tenant]
}
func (h *Hub) Broadcast(tenant string, msg Envelope) int {
	h.publish(tenant, msg)
	return h.route(tenant, msg, func(*Connection) bool { return true })
}
func (h *Hub) Route(msg Envelope, sender *Connection) int {
	if sender == nil || msg.Target == nil {
		return 0
	}
	h.publish(sender.TenantID, msg)
	t := msg.Target
	return h.route(sender.TenantID, msg, func(c *Connection) bool {
		switch t.Mode {
		case "all":
			return true
		case "connection":
			return c.ID == t.ConnectionID
		case "connections":
			return slices.Contains(t.ConnectionIDs, c.ID)
		case "equipment":
			return c.EquipmentID != "" && c.EquipmentID == t.EquipmentID
		case "equipments":
			return c.EquipmentID != "" && slices.Contains(t.EquipmentIDs, c.EquipmentID)
		case "reader":
			return c.ReaderID != "" && c.ReaderID == t.ReaderID
		case "readers":
			return c.ReaderID != "" && slices.Contains(t.ReaderIDs, c.ReaderID)
		case "client_type":
			return c.ClientType == t.ClientType
		case "topic":
			return slices.Contains(c.Topics, t.Topic)
		case "self":
			return c.ID == sender.ID
		}
		return false
	})
}
func (h *Hub) route(tenant string, msg Envelope, match func(*Connection) bool) int {
	h.mu.RLock()
	targets := []*Connection{}
	for _, c := range h.connections {
		if c.TenantID == tenant && match(c) {
			targets = append(targets, c)
		}
	}
	h.mu.RUnlock()
	if msg.Target != nil && msg.Target.Mode == "equipment" {
		count := 0
		for _, c := range targets {
			if c.ClientType != "browser" {
				count++
			}
		}
		if count > 1 {
			return 0
		}
	}
	sent := 0
	for _, c := range targets {
		if h.send(c, msg) {
			sent++
		}
	}
	return sent
}
func (h *Hub) Subscribe(id, topic string, max int) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	c := h.connections[id]
	if c == nil || topic == "" {
		return false
	}
	if slices.Contains(c.Topics, topic) {
		return true
	}
	if len(c.Topics) >= max {
		return false
	}
	c.Topics = append(c.Topics, topic)
	return true
}
func (h *Hub) Unsubscribe(id, topic string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	c := h.connections[id]
	if c == nil {
		return false
	}
	c.Topics = slices.DeleteFunc(c.Topics, func(v string) bool { return v == topic })
	return true
}
func (h *Hub) send(c *Connection, msg Envelope) bool {
	select {
	case <-c.closed:
		return false
	default:
	}
	if msg.Timestamp.IsZero() {
		msg.Timestamp = time.Now().UTC()
	}
	select {
	case c.send <- msg:
		return true
	default:
		h.mu.Lock()
		st := h.stats[c.TenantID]
		st.TotalDropped++
		h.stats[c.TenantID] = st
		h.mu.Unlock()
		// Queue pressure is reported to the sender; keep the session and subscriptions alive.
		return false
	}
}
func (c *Connection) Close() {
	c.closeOnce.Do(func() {
		close(c.closed)
		if c.cancel != nil {
			c.cancel()
		}
		if c.conn != nil {
			_ = c.conn.Close()
		}
	})
}

// Display metadata never participates in authentication or routing.
func connectionDisplayName(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}

// Filters are intersected inside the authenticated tenant snapshot.
func filterConnections(connections []ConnectionInfo, clientType, clientID, readerID string) []ConnectionInfo {
	result := make([]ConnectionInfo, 0)
	for _, c := range connections {
		if (clientType == "" || c.ClientType == clientType) && (clientID == "" || c.ClientID == clientID) && (readerID == "" || c.ReaderID == readerID) {
			result = append(result, c)
		}
	}
	return result
}
