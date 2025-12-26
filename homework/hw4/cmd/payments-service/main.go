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
	paymentsService *services.PaymentsService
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
		port = "8082"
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

	paymentsService := services.NewPaymentsService(pool, rabbitmq)

	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()

		for {
			select {
			case <-ticker.C:
				if err := paymentsService.ProcessInboxMessages(ctx); err != nil {
					log.Printf("Failed to process inbox messages: %v", err)
				}
				if err := paymentsService.ProcessOutboxMessages(ctx); err != nil {
					log.Printf("Failed to process outbox messages: %v", err)
				}
			case <-ctx.Done():
				return
			}
		}
	}()

	if err := rabbitmq.Consume("order.payment.request", func(body []byte) error {
		var req models.OrderPaymentRequest
		if err := json.Unmarshal(body, &req); err != nil {
			return fmt.Errorf("failed to unmarshal payment request: %w", err)
		}

		return paymentsService.ProcessPaymentRequest(ctx, req)
	}); err != nil {
		log.Fatalf("Failed to consume payment requests: %v", err)
	}

	srv := &server{
		paymentsService: paymentsService,
	}

	r := chi.NewRouter()
	r.Route("/api/payments", func(r chi.Router) {
		r.Post("/accounts", srv.createAccount)
		r.Post("/accounts/topup", srv.topUpAccount)
		r.Get("/accounts/{userID}", srv.getAccount)
	})

	go func() {
		log.Printf("Payments service listening on port %s", port)
		if err := http.ListenAndServe(":"+port, r); err != nil && err != http.ErrServerClosed {
			log.Fatalf("Failed to start server: %v", err)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	log.Println("Shutting down payments service...")
}

func (s *server) createAccount(w http.ResponseWriter, r *http.Request) {
	var req models.CreateAccountRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		respondError(w, http.StatusBadRequest, err)
		return
	}

	account, err := s.paymentsService.CreateAccount(r.Context(), req.UserID)
	if err != nil {
		respondError(w, http.StatusInternalServerError, err)
		return
	}

	response := models.AccountResponse{
		ID:        account.ID,
		UserID:    account.UserID,
		Balance:   account.Balance,
		CreatedAt: account.CreatedAt,
		UpdatedAt: account.UpdatedAt,
	}

	respondJSON(w, http.StatusCreated, response)
}

func (s *server) topUpAccount(w http.ResponseWriter, r *http.Request) {
	var req models.TopUpAccountRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		respondError(w, http.StatusBadRequest, err)
		return
	}

	account, err := s.paymentsService.TopUpAccount(r.Context(), req.UserID, req.Amount)
	if err != nil {
		respondError(w, http.StatusInternalServerError, err)
		return
	}

	response := models.AccountResponse{
		ID:        account.ID,
		UserID:    account.UserID,
		Balance:   account.Balance,
		CreatedAt: account.CreatedAt,
		UpdatedAt: account.UpdatedAt,
	}

	respondJSON(w, http.StatusOK, response)
}

func (s *server) getAccount(w http.ResponseWriter, r *http.Request) {
	userID := chi.URLParam(r, "userID")

	account, err := s.paymentsService.GetAccount(r.Context(), userID)
	if err != nil {
		respondError(w, http.StatusNotFound, err)
		return
	}

	response := models.AccountResponse{
		ID:        account.ID,
		UserID:    account.UserID,
		Balance:   account.Balance,
		CreatedAt: account.CreatedAt,
		UpdatedAt: account.UpdatedAt,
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
