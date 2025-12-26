package services

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"hw4/internal/models"
	"hw4/internal/mq"
)

type OrdersService struct {
	db interface {
		Begin(ctx context.Context) (pgx.Tx, error)
		Query(ctx context.Context, query string, args ...interface{}) (pgx.Rows, error)
		QueryRow(ctx context.Context, query string, args ...interface{}) pgx.Row
		Exec(ctx context.Context, query string, args ...interface{}) (pgconn.CommandTag, error)
	}
	mq *mq.RabbitMQ
}

func NewOrdersService(db interface {
	Begin(ctx context.Context) (pgx.Tx, error)
	Query(ctx context.Context, query string, args ...interface{}) (pgx.Rows, error)
	QueryRow(ctx context.Context, query string, args ...interface{}) pgx.Row
	Exec(ctx context.Context, query string, args ...interface{}) (pgconn.CommandTag, error)
}, mq *mq.RabbitMQ) *OrdersService {
	return &OrdersService{
		db: db,
		mq: mq,
	}
}

func (s *OrdersService) CreateOrder(ctx context.Context, req models.CreateOrderRequest) (*models.Order, error) {
	orderID := uuid.New().String()

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	orderQuery := `
		INSERT INTO orders (id, user_id, amount, description, status, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, NOW(), NOW())
		RETURNING id, user_id, amount, description, status, created_at, updated_at
	`

	var order models.Order
	err = tx.QueryRow(ctx, orderQuery, orderID, req.UserID, req.Amount, req.Description, models.OrderStatusNew).Scan(
		&order.ID, &order.UserID, &order.Amount, &order.Description, &order.Status, &order.CreatedAt, &order.UpdatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to create order: %w", err)
	}

	paymentRequest := models.OrderPaymentRequest{
		OrderID: order.ID,
		UserID:  order.UserID,
		Amount:  order.Amount,
	}

	if err := s.createOutboxMessage(tx, "order.payment.request", paymentRequest); err != nil {
		return nil, fmt.Errorf("failed to create outbox message: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("failed to commit transaction: %w", err)
	}

	return &order, nil
}

func (s *OrdersService) GetOrders(ctx context.Context, userID string) ([]models.Order, error) {
	query := `
		SELECT id, user_id, amount, description, status, created_at, updated_at
		FROM orders
		WHERE user_id = $1
		ORDER BY created_at DESC
	`

	rows, err := s.db.Query(ctx, query, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to query orders: %w", err)
	}
	defer rows.Close()

	var orders []models.Order
	for rows.Next() {
		var order models.Order
		err := rows.Scan(
			&order.ID, &order.UserID, &order.Amount, &order.Description, &order.Status, &order.CreatedAt, &order.UpdatedAt,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan order: %w", err)
		}
		orders = append(orders, order)
	}

	return orders, nil
}

func (s *OrdersService) GetOrder(ctx context.Context, orderID, userID string) (*models.Order, error) {
	query := `
		SELECT id, user_id, amount, description, status, created_at, updated_at
		FROM orders
		WHERE id = $1 AND user_id = $2
	`

	var order models.Order
	err := s.db.QueryRow(ctx, query, orderID, userID).Scan(
		&order.ID, &order.UserID, &order.Amount, &order.Description, &order.Status, &order.CreatedAt, &order.UpdatedAt,
	)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("order not found")
		}
		return nil, fmt.Errorf("failed to get order: %w", err)
	}

	return &order, nil
}

func (s *OrdersService) ProcessOutboxMessages(ctx context.Context) error {
	query := `
		SELECT id, event_type, payload
		FROM outbox_messages
		WHERE status = 'PENDING'
		ORDER BY created_at ASC
		LIMIT 10
	`

	rows, err := s.db.Query(ctx, query)
	if err != nil {
		return fmt.Errorf("failed to query outbox messages: %w", err)
	}
	defer rows.Close()

	var messageIDs []string

	for rows.Next() {
		var msg models.OutboxMessage
		err := rows.Scan(&msg.ID, &msg.EventType, &msg.Payload)
		if err != nil {
			log.Printf("Failed to scan outbox message: %v", err)
			continue
		}

		var payload interface{}
		if err := json.Unmarshal([]byte(msg.Payload), &payload); err != nil {
			log.Printf("Failed to unmarshal outbox payload: %v", err)
			continue
		}

		var queue string
		switch msg.EventType {
		case "order.payment.request":
			queue = "order.payment.request"
		default:
			log.Printf("Unknown event type: %s", msg.EventType)
			continue
		}

		if err := s.mq.Publish(ctx, queue, payload); err != nil {
			log.Printf("Failed to publish message %s: %v", msg.ID, err)
			continue
		}

		messageIDs = append(messageIDs, msg.ID)
	}

	if len(messageIDs) > 0 {
		if err := s.markOutboxMessagesProcessed(ctx, messageIDs); err != nil {
			return fmt.Errorf("failed to mark outbox messages as processed: %w", err)
		}
	}

	return nil
}

func (s *OrdersService) ProcessPaymentResult(ctx context.Context, result models.PaymentResultEvent) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	var newStatus models.OrderStatus
	if result.Success {
		newStatus = models.OrderStatusFinished
	} else {
		newStatus = models.OrderStatusCancelled
	}

	query := `
		UPDATE orders
		SET status = $1, updated_at = NOW()
		WHERE id = $2 AND user_id = $3
	`

	_, err = tx.Exec(ctx, query, newStatus, result.OrderID, result.UserID)
	if err != nil {
		return fmt.Errorf("failed to update order status: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}

	return nil
}

func (s *OrdersService) createOutboxMessage(tx pgx.Tx, eventType string, payload interface{}) error {
	outboxID := uuid.New().String()
	payloadJSON, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("failed to marshal payload: %w", err)
	}

	query := `
		INSERT INTO outbox_messages (id, event_type, payload, status, created_at)
		VALUES ($1, $2, $3, $4, NOW())
	`

	_, err = tx.Exec(context.Background(), query, outboxID, eventType, payloadJSON, "PENDING")
	if err != nil {
		return fmt.Errorf("failed to insert outbox message: %w", err)
	}

	return nil
}

func (s *OrdersService) markOutboxMessagesProcessed(ctx context.Context, ids []string) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	query := `
		UPDATE outbox_messages
		SET status = 'SENT', processed_at = NOW()
		WHERE id = ANY($1)
	`

	_, err = tx.Exec(ctx, query, ids)
	if err != nil {
		return fmt.Errorf("failed to update outbox messages: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}

	return nil
}
