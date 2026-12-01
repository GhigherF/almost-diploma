package websocket

import (
	"encoding/json"
	"sync"

	gorilla "github.com/gorilla/websocket"
)

type Client struct {
	conn   *gorilla.Conn
	send   chan []byte
	postID int64
}

type Hub struct {
	mu    sync.RWMutex
	rooms map[int64]map[*Client]bool
}

func NewHub() *Hub {
	return &Hub{
		rooms: make(map[int64]map[*Client]bool),
	}
}

func (h *Hub) Register(client *Client) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if h.rooms[client.postID] == nil {
		h.rooms[client.postID] = make(map[*Client]bool)
	}

	h.rooms[client.postID][client] = true
}

func (h *Hub) Unregister(client *Client) {
	h.mu.Lock()
	defer h.mu.Unlock()

	room, exists := h.rooms[client.postID]
	if !exists {
		return
	}

	if room[client] {
		delete(room, client)
		close(client.send)
	}

	if len(room) == 0 {
		delete(h.rooms, client.postID)
	}
}

func (h *Hub) Broadcast(postID int64, data any) {
	message, err := json.Marshal(data)
	if err != nil {
		return
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	room, exists := h.rooms[postID]
	if !exists {
		return
	}

	for client := range room {
		select {
		case client.send <- message:
		default:
			delete(room, client)
			close(client.send)
		}
	}

	if len(room) == 0 {
		delete(h.rooms, postID)
	}
}
