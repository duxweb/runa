package ws

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/duxweb/runa/core"
	"github.com/duxweb/runa/errs"
)

// Client is one active websocket connection.
type Client struct {
	hub          *Hub
	conn         *websocket.Conn
	id           string
	identity     Identity
	connected    time.Time
	lastSeen     time.Time
	lastPresence time.Time
	ip           string
	userAgent    string
	send         chan []byte
	done         chan struct{}
	channels     map[string]struct{}
	closed       atomic.Bool
	mu           sync.RWMutex
	once         sync.Once
}

func newClient(hub *Hub, conn *websocket.Conn, identity Identity, ip string, userAgent string) *Client {
	if identity.ID == "" {
		identity.ID = hub.nextID()
	}
	now := core.Now()
	return &Client{
		hub:          hub,
		conn:         conn,
		id:           identity.ID,
		identity:     identity,
		connected:    now,
		lastSeen:     now,
		lastPresence: now,
		ip:           ip,
		userAgent:    userAgent,
		send:         make(chan []byte, hub.getConfig().SendBuffer),
		done:         make(chan struct{}),
		channels:     make(map[string]struct{}),
	}
}

// ID returns client id.
func (client *Client) ID() string { return client.id }

// Identity returns client identity snapshot.
func (client *Client) Identity() Identity { return client.identity }

// Subscribe subscribes this client to a channel.
func (client *Client) Subscribe(channel string) error {
	return client.hub.subscribe(nil, client, channel)
}

// Unsubscribe unsubscribes this client from a channel.
func (client *Client) Unsubscribe(channel string) error {
	return client.hub.unsubscribe(client, channel)
}

// Send sends an event to this client.
func (client *Client) Send(event string, data any) error {
	return client.write(Packet{Event: event, Data: data})
}

// Close closes this client.
func (client *Client) Close(reason CloseReason) error {
	return client.close(websocket.StatusNormalClosure, string(reason))
}

func (client *Client) write(value any) error {
	payload, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return client.writeRaw(payload)
}

func (client *Client) writeRaw(payload []byte) error {
	select {
	case <-client.done:
		return errs.New("websocket client is closed")
	default:
	}
	select {
	case client.send <- payload:
		client.hub.statsOutBytes(len(payload))
		return nil
	case <-client.done:
		return errs.New("websocket client is closed")
	default:
		go func() {
			_ = client.close(websocket.StatusPolicyViolation, "send buffer full")
		}()
		return errs.New("websocket send buffer full")
	}
}

func (client *Client) writeLoop() {
	defer client.close(websocket.StatusGoingAway, "writer stopped")
	var ticker *time.Ticker
	var ticks <-chan time.Time
	cfg := client.hub.getConfig()
	if cfg.PingInterval > 0 {
		ticker = time.NewTicker(cfg.PingInterval)
		ticks = ticker.C
		defer ticker.Stop()
	}
	for {
		select {
		case payload := <-client.send:
			ctx, cancel := context.WithTimeout(context.Background(), client.hub.getConfig().WriteTimeout)
			err := client.conn.Write(ctx, websocket.MessageText, payload)
			cancel()
			if err != nil {
				return
			}
		case <-ticks:
			ctx, cancel := context.WithTimeout(context.Background(), client.hub.getConfig().PongTimeout)
			err := client.conn.Ping(ctx)
			cancel()
			if err != nil {
				return
			}
			client.touch()
		case <-client.done:
			return
		}
	}
}

func (client *Client) close(status websocket.StatusCode, reason string) error {
	client.once.Do(func() {
		client.closed.Store(true)
		close(client.done)
		client.hub.unregister(client)
		if client.conn != nil {
			if status == 0 {
				status = websocket.StatusNormalClosure
			}
			if err := client.conn.Close(status, reason); err != nil {
				_ = client.conn.CloseNow()
			}
		}
	})
	return nil
}

func (client *Client) touch() {
	now := core.Now()
	cfg := client.hub.getConfig()
	interval := cfg.PingInterval / 3
	if interval <= 0 {
		interval = 5 * time.Second
	}
	client.mu.Lock()
	if client.closed.Load() {
		client.mu.Unlock()
		return
	}
	client.lastSeen = now
	needSync := now.Sub(client.lastPresence) >= interval
	var info ClientInfo
	if needSync {
		client.lastPresence = now
		info = client.infoLocked(cfg.Node)
	}
	client.mu.Unlock()
	if needSync && !client.closed.Load() {
		_ = cfg.Presence.Set(context.Background(), info)
	}
}

func (client *Client) info() ClientInfo {
	node := client.hub.getConfig().Node
	client.mu.RLock()
	info := client.infoLocked(node)
	client.mu.RUnlock()
	return info
}

func (client *Client) infoLocked(node string) ClientInfo {
	channels := sortedChannels(client.channels)
	return ClientInfo{
		ID:        client.id,
		Name:      client.identity.Name,
		Node:      node,
		Channels:  channels,
		Connected: client.connected,
		LastSeen:  client.lastSeen,
		IP:        client.ip,
		UserAgent: client.userAgent,
		Meta:      core.CloneMap(client.identity.Meta),
	}
}
