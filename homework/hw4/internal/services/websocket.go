package services

import (
	"fmt"
	"log"
	"math/rand"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"hw4/internal/models"
)

type WebSocketService struct {
	clients    map[string]*websocket.Conn
	mutex      sync.RWMutex
	upgrader   websocket.Upgrader
	broadcast  chan models.PaymentResultEvent
	register   chan *Client
	unregister chan *Client
}

type Client struct {
	ID     string
	UserID string
	Conn   *websocket.Conn
	Send   chan models.PaymentResultEvent
}

type NotificationMessage struct {
	Type      string                 `json:"type"`
	Timestamp int64                  `json:"timestamp"`
	Data      map[string]interface{} `json:"data"`
}

func NewWebSocketService() *WebSocketService {
	return &WebSocketService{
		clients:    make(map[string]*websocket.Conn),
		broadcast:  make(chan models.PaymentResultEvent, 256),
		register:   make(chan *Client),
		unregister: make(chan *Client),
		upgrader: websocket.Upgrader{
			CheckOrigin: func(r *http.Request) bool {
				return true // Allow all origins for development
			},
		},
	}
}

func (ws *WebSocketService) Start() {
	go ws.run()
}

func (ws *WebSocketService) run() {
	for {
		select {
		case client := <-ws.register:
			ws.mutex.Lock()
			ws.clients[client.ID] = client.Conn
			ws.mutex.Unlock()
			log.Printf("Client %s connected for user %s", client.ID, client.UserID)

		case client := <-ws.unregister:
			ws.mutex.Lock()
			if _, ok := ws.clients[client.ID]; ok {
				delete(ws.clients, client.ID)
				close(client.Send)
				log.Printf("Client %s disconnected", client.ID)
			}
			ws.mutex.Unlock()

		case event := <-ws.broadcast:
			ws.mutex.RLock()
			for clientID, conn := range ws.clients {
				// Send to all clients or filter by user_id if needed
				go func(clientID string, conn *websocket.Conn) {
					message := NotificationMessage{
						Type:      "payment_result",
						Timestamp: time.Now().Unix(),
						Data: map[string]interface{}{
							"order_id": event.OrderID,
							"user_id":  event.UserID,
							"amount":   event.Amount,
							"success":  event.Success,
							"error":    event.Error,
						},
					}

					if err := conn.WriteJSON(message); err != nil {
						log.Printf("Error sending to client %s: %v", clientID, err)
						conn.Close()
						ws.mutex.Lock()
						delete(ws.clients, clientID)
						ws.mutex.Unlock()
					}
				}(clientID, conn)
			}
			ws.mutex.RUnlock()
		}
	}
}

func (ws *WebSocketService) HandleWebSocket(w http.ResponseWriter, r *http.Request) {
	userID := r.URL.Query().Get("user_id")
	if userID == "" {
		http.Error(w, "user_id parameter is required", http.StatusBadRequest)
		return
	}

	conn, err := ws.upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("WebSocket upgrade error: %v", err)
		return
	}

	clientID := generateClientID()
	client := &Client{
		ID:     clientID,
		UserID: userID,
		Conn:   conn,
		Send:   make(chan models.PaymentResultEvent, 256),
	}

	ws.register <- client

	go ws.writePump(client)
	ws.readPump(client)
}

func (ws *WebSocketService) writePump(client *Client) {
	defer func() {
		ws.unregister <- client
		client.Conn.Close()
	}()

	for {
		select {
		case event, ok := <-client.Send:
			if !ok {
				client.Conn.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}

			message := NotificationMessage{
				Type:      "payment_result",
				Timestamp: time.Now().Unix(),
				Data: map[string]interface{}{
					"order_id": event.OrderID,
					"user_id":  event.UserID,
					"amount":   event.Amount,
					"success":  event.Success,
					"error":    event.Error,
				},
			}

			if err := client.Conn.WriteJSON(message); err != nil {
				log.Printf("Error writing to WebSocket: %v", err)
				return
			}
		}
	}
}

func (ws *WebSocketService) readPump(client *Client) {
	defer func() {
		ws.unregister <- client
		client.Conn.Close()
	}()

	client.Conn.SetReadLimit(512)
	client.Conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	client.Conn.SetPongHandler(func(string) error {
		client.Conn.SetReadDeadline(time.Now().Add(60 * time.Second))
		return nil
	})

	for {
		_, _, err := client.Conn.ReadMessage()
		if err != nil {
			if websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway, websocket.CloseAbnormalClosure) {
				log.Printf("WebSocket error: %v", err)
			}
			break
		}
	}
}

func (ws *WebSocketService) BroadcastPaymentResult(event models.PaymentResultEvent) {
	select {
	case ws.broadcast <- event:
	default:
		log.Printf("Broadcast channel is full, dropping message")
	}
}

func (ws *WebSocketService) GetConnectedClientsCount() int {
	ws.mutex.RLock()
	defer ws.mutex.RUnlock()
	return len(ws.clients)
}

func generateClientID() string {
	return fmt.Sprintf("client_%d_%d", time.Now().UnixNano(), rand.Intn(10000))
}
