package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"hw4/internal/models"
	"hw4/internal/services"
)

type server struct {
	ordersServiceURL   string
	paymentsServiceURL string
	client             *http.Client
	wsService          *services.WebSocketService
}

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	ordersURL := os.Getenv("ORDERS_SERVICE_URL")
	if ordersURL == "" {
		ordersURL = "http://orders-service:8081"
	}

	paymentsURL := os.Getenv("PAYMENTS_SERVICE_URL")
	if paymentsURL == "" {
		paymentsURL = "http://payments-service:8082"
	}

	srv := &server{
		ordersServiceURL:   strings.TrimRight(ordersURL, "/"),
		paymentsServiceURL: strings.TrimRight(paymentsURL, "/"),
		client:             &http.Client{Timeout: 15 * time.Second},
		wsService:          services.NewWebSocketService(),
	}

	srv.wsService.Start()

	r := chi.NewRouter()

	r.Route("/api", func(r chi.Router) {
		r.Route("/orders", func(r chi.Router) {
			r.Post("/", srv.createOrder)
			r.Get("/", srv.getOrders)
			r.Get("/{orderID}", srv.getOrder)
		})

		r.Route("/payments", func(r chi.Router) {
			r.Post("/accounts", srv.createAccount)
			r.Post("/accounts/topup", srv.topUpAccount)
			r.Get("/accounts/{userID}", srv.getAccount)
		})
	})

	r.HandleFunc("/ws", srv.handleWebSocket)

	log.Printf("API Gateway listening on port %s", port)
	if err := http.ListenAndServe(":"+port, r); err != nil {
		log.Fatalf("Failed to start server: %v", err)
	}
}

func (s *server) createOrder(w http.ResponseWriter, r *http.Request) {
	s.forwardRequest(w, r, s.ordersServiceURL+"/api/orders")
}

func (s *server) getOrders(w http.ResponseWriter, r *http.Request) {
	s.forwardRequest(w, r, s.ordersServiceURL+"/api/orders")
}

func (s *server) getOrder(w http.ResponseWriter, r *http.Request) {
	orderID := chi.URLParam(r, "orderID")
	url := fmt.Sprintf("%s/api/orders/%s", s.ordersServiceURL, orderID)
	s.forwardRequest(w, r, url)
}

func (s *server) createAccount(w http.ResponseWriter, r *http.Request) {
	s.forwardRequest(w, r, s.paymentsServiceURL+"/api/payments/accounts")
}

func (s *server) topUpAccount(w http.ResponseWriter, r *http.Request) {
	s.forwardRequest(w, r, s.paymentsServiceURL+"/api/payments/accounts/topup")
}

func (s *server) getAccount(w http.ResponseWriter, r *http.Request) {
	userID := chi.URLParam(r, "userID")
	url := fmt.Sprintf("%s/api/payments/accounts/%s", s.paymentsServiceURL, userID)
	s.forwardRequest(w, r, url)
}

func (s *server) handleWebSocket(w http.ResponseWriter, r *http.Request) {
	s.wsService.HandleWebSocket(w, r)
}

func (s *server) forwardRequest(w http.ResponseWriter, r *http.Request, url string) {
	var body io.Reader
	if r.Body != nil {
		bodyBytes, _ := io.ReadAll(r.Body)
		body = bytes.NewReader(bodyBytes)
	}

	req, err := http.NewRequestWithContext(r.Context(), r.Method, url, body)
	if err != nil {
		respondError(w, http.StatusInternalServerError, err)
		return
	}

	for key, values := range r.Header {
		if key == "Host" {
			continue
		}
		for _, value := range values {
			req.Header.Add(key, value)
		}
	}

	resp, err := s.client.Do(req)
	if err != nil {
		respondError(w, http.StatusBadGateway, err)
		return
	}
	defer resp.Body.Close()

	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		respondError(w, http.StatusInternalServerError, err)
		return
	}

	// If this is an order creation response, start monitoring for payment results
	if r.Method == "POST" && strings.Contains(url, "/api/orders") && resp.StatusCode == http.StatusCreated {
		go s.monitorOrderStatus(responseBody)
	}

	for key, values := range resp.Header {
		for _, value := range values {
			w.Header().Add(key, value)
		}
	}

	w.WriteHeader(resp.StatusCode)
	w.Write(responseBody)
}

func (s *server) monitorOrderStatus(responseBody []byte) {
	var order models.OrderResponse
	if err := json.Unmarshal(responseBody, &order); err != nil {
		log.Printf("Failed to unmarshal order response: %v", err)
		return
	}

	// Poll for order status changes
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	for i := 0; i < 30; i++ { // Monitor for up to 60 seconds
		select {
		case <-ticker.C:
			url := fmt.Sprintf("%s/api/orders/%s?user_id=%s", s.ordersServiceURL, order.ID, order.UserID)
			resp, err := s.client.Get(url)
			if err != nil {
				log.Printf("Failed to get order status: %v", err)
				continue
			}

			var updatedOrder models.OrderResponse
			if err := json.NewDecoder(resp.Body).Decode(&updatedOrder); err != nil {
				resp.Body.Close()
				log.Printf("Failed to decode order status: %v", err)
				continue
			}
			resp.Body.Close()

			// If status changed from NEW, broadcast the result
			if updatedOrder.Status != models.OrderStatusNew {
				result := models.PaymentResultEvent{
					OrderID:   updatedOrder.ID,
					UserID:    updatedOrder.UserID,
					Amount:    updatedOrder.Amount,
					Success:   updatedOrder.Status == models.OrderStatusFinished,
					Timestamp: time.Now().Unix(),
				}

				if !result.Success {
					result.Error = "Payment failed"
				}

				s.wsService.BroadcastPaymentResult(result)
				return
			}
		}
	}
}

func respondError(w http.ResponseWriter, status int, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}
