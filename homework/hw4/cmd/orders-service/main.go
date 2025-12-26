package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"

	"hw4/internal/db"
	"hw4/internal/models"
	"hw4/internal/mq"
	"hw4/internal/services"
)

type server struct {
	ordersService *services.OrdersService
}

func main() {
	ctx := context.Background()

	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		dbURL = "postgres://postgres:postgres@localhost:5432/postgres?sslmode=disable"
	}

	rabbitmqURL := os.Getenv("RABBITMQ_URL")
	if rabbitmqURL == "" {
		rabbitmqURL = "amqp://guest:guest@localhost:5672/"
	}

	port := os.Getenv("PORT")
	if port == "" {
		port = "8081"
	}

	pool, err := db.Connect(ctx, dbURL)
	if err != nil {
		log.Fatalf("Failed to connect to database: %v", err)
	}
	defer pool.Close()

	if err := db.ApplyMigrations(ctx, pool); err != nil {
		log.Fatalf("Failed to apply migrations: %v", err)
	}

	rabbitmq, err := mq.NewRabbitMQ(rabbitmqURL)
	if err != nil {
		log.Fatalf("Failed to connect to RabbitMQ: %v", err)
	}
	defer rabbitmq.Close()

	ordersService := services.NewOrdersService(pool, rabbitmq)

	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()

		for {
			select {
			case <-ticker.C:
				if err := ordersService.ProcessOutboxMessages(ctx); err != nil {
					log.Printf("Failed to process outbox messages: %v", err)
				}
			case <-ctx.Done():
				return
			}
		}
	}()

	if err := rabbitmq.Consume("payment.result", func(body []byte) error {
		var result models.PaymentResultEvent
		if err := json.Unmarshal(body, &result); err != nil {
			return fmt.Errorf("failed to unmarshal payment result: %w", err)
		}

		return ordersService.ProcessPaymentResult(ctx, result)
	}); err != nil {
		log.Fatalf("Failed to consume payment results: %v", err)
	}

	srv := &server{
		ordersService: ordersService,
	}

	r := chi.NewRouter()
	r.Route("/api/orders", func(r chi.Router) {
		r.Post("/", srv.createOrder)
		r.Get("/", srv.getOrders)
		r.Get("/{orderID}", srv.getOrder)
	})

	go func() {
		log.Printf("Orders service listening on port %s", port)
		if err := http.ListenAndServe(":"+port, r); err != nil && err != http.ErrServerClosed {
			log.Fatalf("Failed to start server: %v", err)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	log.Println("Shutting down orders service...")
}

func (s *server) createOrder(w http.ResponseWriter, r *http.Request) {
	var req models.CreateOrderRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		respondError(w, http.StatusBadRequest, err)
		return
	}

	order, err := s.ordersService.CreateOrder(r.Context(), req)
	if err != nil {
		respondError(w, http.StatusInternalServerError, err)
		return
	}

	response := models.OrderResponse{
		ID:          order.ID,
		UserID:      order.UserID,
		Amount:      order.Amount,
		Description: order.Description,
		Status:      order.Status,
		CreatedAt:   order.CreatedAt,
		UpdatedAt:   order.UpdatedAt,
	}

	respondJSON(w, http.StatusCreated, response)
}

func (s *server) getOrders(w http.ResponseWriter, r *http.Request) {
	userID := r.URL.Query().Get("user_id")
	if userID == "" {
		respondError(w, http.StatusBadRequest, fmt.Errorf("user_id parameter is required"))
		return
	}

	orders, err := s.ordersService.GetOrders(r.Context(), userID)
	if err != nil {
		respondError(w, http.StatusInternalServerError, err)
		return
	}

	var responses []models.OrderResponse
	for _, order := range orders {
		responses = append(responses, models.OrderResponse{
			ID:          order.ID,
			UserID:      order.UserID,
			Amount:      order.Amount,
			Description: order.Description,
			Status:      order.Status,
			CreatedAt:   order.CreatedAt,
			UpdatedAt:   order.UpdatedAt,
		})
	}

	respondJSON(w, http.StatusOK, responses)
}

func (s *server) getOrder(w http.ResponseWriter, r *http.Request) {
	orderID := chi.URLParam(r, "orderID")
	userID := r.URL.Query().Get("user_id")
	if userID == "" {
		respondError(w, http.StatusBadRequest, fmt.Errorf("user_id parameter is required"))
		return
	}

	order, err := s.ordersService.GetOrder(r.Context(), orderID, userID)
	if err != nil {
		respondError(w, http.StatusNotFound, err)
		return
	}

	response := models.OrderResponse{
		ID:          order.ID,
		UserID:      order.UserID,
		Amount:      order.Amount,
		Description: order.Description,
		Status:      order.Status,
		CreatedAt:   order.CreatedAt,
		UpdatedAt:   order.UpdatedAt,
	}

	respondJSON(w, http.StatusOK, response)
}

func respondJSON(w http.ResponseWriter, status int, payload interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(payload)
}

func respondError(w http.ResponseWriter, status int, err error) {
	respondJSON(w, status, map[string]string{"error": err.Error()})
}
