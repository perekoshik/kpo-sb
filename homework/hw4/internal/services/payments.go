package services

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"hw4/internal/models"
	"hw4/internal/mq"
)

type PaymentsService struct {
	db interface {
		Begin(ctx context.Context) (pgx.Tx, error)
		Query(ctx context.Context, query string, args ...interface{}) (pgx.Rows, error)
		QueryRow(ctx context.Context, query string, args ...interface{}) pgx.Row
		Exec(ctx context.Context, query string, args ...interface{}) (pgconn.CommandTag, error)
	}
	mq *mq.RabbitMQ
}

func NewPaymentsService(db interface {
	Begin(ctx context.Context) (pgx.Tx, error)
	Query(ctx context.Context, query string, args ...interface{}) (pgx.Rows, error)
	QueryRow(ctx context.Context, query string, args ...interface{}) pgx.Row
	Exec(ctx context.Context, query string, args ...interface{}) (pgconn.CommandTag, error)
}, mq *mq.RabbitMQ) *PaymentsService {
	return &PaymentsService{
		db: db,
		mq: mq,
	}
}

func (s *PaymentsService) CreateAccount(ctx context.Context, userID string) (*models.Account, error) {
	accountID := uuid.New().String()

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	query := `
		INSERT INTO accounts (id, user_id, balance, created_at, updated_at)
		VALUES ($1, $2, $3, NOW(), NOW())
		ON CONFLICT (user_id) DO NOTHING
		RETURNING id, user_id, balance, created_at, updated_at
	`

	var account models.Account
	err = tx.QueryRow(ctx, query, accountID, userID, 0).Scan(
		&account.ID, &account.UserID, &account.Balance, &account.CreatedAt, &account.UpdatedAt,
	)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("account already exists for user %s", userID)
		}
		return nil, fmt.Errorf("failed to create account: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("failed to commit transaction: %w", err)
	}

	return &account, nil
}

func (s *PaymentsService) GetAccount(ctx context.Context, userID string) (*models.Account, error) {
	query := `
		SELECT id, user_id, balance, created_at, updated_at
		FROM accounts
		WHERE user_id = $1
	`

	var account models.Account
	err := s.db.QueryRow(ctx, query, userID).Scan(
		&account.ID, &account.UserID, &account.Balance, &account.CreatedAt, &account.UpdatedAt,
	)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("account not found for user %s", userID)
		}
		return nil, fmt.Errorf("failed to get account: %w", err)
	}

	return &account, nil
}

func (s *PaymentsService) TopUpAccount(ctx context.Context, userID string, amount int64) (*models.Account, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	query := `
		UPDATE accounts
		SET balance = balance + $1, updated_at = NOW()
		WHERE user_id = $2
		RETURNING id, user_id, balance, created_at, updated_at
	`

	var account models.Account
	err = tx.QueryRow(ctx, query, amount, userID).Scan(
		&account.ID, &account.UserID, &account.Balance, &account.CreatedAt, &account.UpdatedAt,
	)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("account not found for user %s", userID)
		}
		return nil, fmt.Errorf("failed to top up account: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("failed to commit transaction: %w", err)
	}

	return &account, nil
}

func (s *PaymentsService) ProcessPaymentRequest(ctx context.Context, req models.OrderPaymentRequest) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	inboxID := uuid.New().String()
	payload, err := json.Marshal(req)
	if err != nil {
		return fmt.Errorf("failed to marshal payment request: %w", err)
	}

	query := `
		INSERT INTO inbox_messages (id, event_type, payload, status, created_at, metadata)
		VALUES ($1, $2, $3, $4, NOW(), $5)
		ON CONFLICT (event_type, (payload->>'order_id')) DO NOTHING
	`

	metadata := map[string]string{
		"order_id": req.OrderID,
		"user_id":  req.UserID,
	}

	metadataJSON, _ := json.Marshal(metadata)

	_, err = tx.Exec(ctx, query, inboxID, "payment.request", payload, "PENDING", metadataJSON)
	if err != nil {
		return fmt.Errorf("failed to insert inbox message: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}

	return nil
}

func (s *PaymentsService) ProcessInboxMessages(ctx context.Context) error {
	query := `
		SELECT id, event_type, payload, metadata
		FROM inbox_messages
		WHERE status = 'PENDING'
		ORDER BY created_at ASC
		LIMIT 10
	`

	rows, err := s.db.Query(ctx, query)
	if err != nil {
		return fmt.Errorf("failed to query inbox messages: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var msg models.InboxMessage
		var metadataJSON []byte

		err := rows.Scan(&msg.ID, &msg.EventType, &msg.Payload, &metadataJSON)
		if err != nil {
			log.Printf("Failed to scan inbox message: %v", err)
			continue
		}

		if len(metadataJSON) > 0 {
			if err := json.Unmarshal(metadataJSON, &msg.Metadata); err != nil {
				log.Printf("Failed to unmarshal metadata: %v", err)
			}
		}

		if err := s.processPaymentMessage(ctx, &msg); err != nil {
			log.Printf("Failed to process payment message %s: %v", msg.ID, err)
			continue
		}
	}

	return nil
}

func (s *PaymentsService) processPaymentMessage(ctx context.Context, msg *models.InboxMessage) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	var req models.OrderPaymentRequest
	if err := json.Unmarshal([]byte(msg.Payload), &req); err != nil {
		return fmt.Errorf("failed to unmarshal payment request: %w", err)
	}

	account, err := s.GetAccount(ctx, req.UserID)
	if err != nil {
		result := models.PaymentResultEvent{
			OrderID:   req.OrderID,
			UserID:    req.UserID,
			Amount:    req.Amount,
			Success:   false,
			Error:     "Account not found",
			Timestamp: time.Now().Unix(),
		}

		if err := s.createOutboxMessage(tx, "payment.result", result); err != nil {
			return fmt.Errorf("failed to create outbox message: %w", err)
		}
	} else if account.Balance < req.Amount {
		result := models.PaymentResultEvent{
			OrderID:   req.OrderID,
			UserID:    req.UserID,
			Amount:    req.Amount,
			Success:   false,
			Error:     "Insufficient balance",
			Timestamp: time.Now().Unix(),
		}

		if err := s.createOutboxMessage(tx, "payment.result", result); err != nil {
			return fmt.Errorf("failed to create outbox message: %w", err)
		}
	} else {
		updateQuery := `
			UPDATE accounts
			SET balance = balance - $1, updated_at = NOW()
			WHERE user_id = $2 AND balance >= $1
		`

		result, err := tx.Exec(ctx, updateQuery, req.Amount, req.UserID)
		if err != nil {
			return fmt.Errorf("failed to update account balance: %w", err)
		}

		if result.RowsAffected() == 0 {
			paymentResult := models.PaymentResultEvent{
				OrderID:   req.OrderID,
				UserID:    req.UserID,
				Amount:    req.Amount,
				Success:   false,
				Error:     "Insufficient balance (concurrent modification)",
				Timestamp: time.Now().Unix(),
			}

			if err := s.createOutboxMessage(tx, "payment.result", paymentResult); err != nil {
				return fmt.Errorf("failed to create outbox message: %w", err)
			}
		} else {
			paymentResult := models.PaymentResultEvent{
				OrderID:   req.OrderID,
				UserID:    req.UserID,
				Amount:    req.Amount,
				Success:   true,
				Timestamp: time.Now().Unix(),
			}

			if err := s.createOutboxMessage(tx, "payment.result", paymentResult); err != nil {
				return fmt.Errorf("failed to create outbox message: %w", err)
			}
		}
	}

	now := time.Now()
	updateInboxQuery := `
		UPDATE inbox_messages
		SET status = 'PROCESSED', processed_at = $1
		WHERE id = $2
	`

	_, err = tx.Exec(ctx, updateInboxQuery, now, msg.ID)
	if err != nil {
		return fmt.Errorf("failed to update inbox message: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}

	return nil
}

func (s *PaymentsService) createOutboxMessage(tx pgx.Tx, eventType string, payload interface{}) error {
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

func (s *PaymentsService) ProcessOutboxMessages(ctx context.Context) error {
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

		queue := "payment.result"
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

func (s *PaymentsService) markOutboxMessagesProcessed(ctx context.Context, ids []string) error {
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
