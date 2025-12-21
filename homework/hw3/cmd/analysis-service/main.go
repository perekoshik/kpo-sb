package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"kpo/internal/db"
	"kpo/internal/models"
)

type server struct {
	pool *pgxpool.Pool
}

func main() {
	port := env("PORT", "8082")
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		panic("DATABASE_URL is required")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, dbURL)
	if err != nil {
		panic(err)
	}
	defer pool.Close()
	migrations := []string{
		`CREATE TABLE IF NOT EXISTS submissions (
            id UUID PRIMARY KEY,
            student_id TEXT NOT NULL,
            assignment_id TEXT NOT NULL,
            file_name TEXT NOT NULL,
            file_path TEXT NOT NULL,
            content_hash TEXT NOT NULL,
            submitted_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
        )`,
		`CREATE TABLE IF NOT EXISTS reports (
            id UUID PRIMARY KEY,
            submission_id UUID UNIQUE REFERENCES submissions(id) ON DELETE CASCADE,
            assignment_id TEXT NOT NULL,
            status TEXT NOT NULL,
            plagiarism BOOLEAN NOT NULL,
            plagiarized_submission_id UUID REFERENCES submissions(id),
            details TEXT NOT NULL,
            created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
        )`,
	}
	if err := db.ApplyMigrations(ctx, pool, migrations); err != nil {
		panic(err)
	}
	srv := &server{pool: pool}
	r := chi.NewRouter()
	r.Post("/reports", srv.createReport)
	r.Get("/reports/{submissionID}", srv.getReport)
	r.Get("/assignments/{assignmentID}/reports", srv.assignmentReports)
	if err := http.ListenAndServe(":"+port, r); err != nil {
		panic(err)
	}
}

func (s *server) createReport(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SubmissionID string `json:"submission_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		respondError(w, http.StatusBadRequest, err)
		return
	}
	req.SubmissionID = strings.TrimSpace(req.SubmissionID)
	if req.SubmissionID == "" {
		respondError(w, http.StatusBadRequest, fmt.Errorf("submission_id is required"))
		return
	}
	submission, err := s.loadSubmission(r.Context(), req.SubmissionID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			respondError(w, http.StatusNotFound, err)
			return
		}
		respondError(w, http.StatusInternalServerError, err)
		return
	}
	report, err := s.evaluateSubmission(r.Context(), submission)
	if err != nil {
		respondError(w, http.StatusInternalServerError, err)
		return
	}
	respondJSON(w, http.StatusCreated, report)
}

func (s *server) getReport(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "submissionID")
	report, err := s.fetchReport(r.Context(), id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			respondError(w, http.StatusNotFound, err)
			return
		}
		respondError(w, http.StatusInternalServerError, err)
		return
	}
	respondJSON(w, http.StatusOK, report)
}

func (s *server) assignmentReports(w http.ResponseWriter, r *http.Request) {
	assignmentID := chi.URLParam(r, "assignmentID")
	rows, err := s.pool.Query(r.Context(), `
        SELECT s.id, s.student_id, s.assignment_id, s.file_name, s.file_path, s.content_hash, s.submitted_at,
               r.id, r.submission_id, r.assignment_id, r.status, r.plagiarism, r.plagiarized_submission_id, r.details, r.created_at
        FROM submissions s
        LEFT JOIN reports r ON r.submission_id = s.id
        WHERE s.assignment_id = $1
        ORDER BY s.submitted_at
    `, assignmentID)
	if err != nil {
		respondError(w, http.StatusInternalServerError, err)
		return
	}
	defer rows.Close()
	var resp []models.AssignmentReport
	for rows.Next() {
		var sSub models.Submission
		var reportID sql.NullString
		var reportSubmissionID sql.NullString
		var reportAssignmentID sql.NullString
		var status sql.NullString
		var plagiarism sql.NullBool
		var plagiarizedID sql.NullString
		var details sql.NullString
		var createdAt sql.NullTime
		if err := rows.Scan(&sSub.ID, &sSub.StudentID, &sSub.AssignmentID, &sSub.FileName, &sSub.FilePath, &sSub.ContentHash, &sSub.SubmittedAt,
			&reportID, &reportSubmissionID, &reportAssignmentID, &status, &plagiarism, &plagiarizedID, &details, &createdAt); err != nil {
			respondError(w, http.StatusInternalServerError, err)
			return
		}
		var report *models.Report
		if reportID.Valid {
			var plagID *string
			if plagiarizedID.Valid {
				v := plagiarizedID.String
				plagID = &v
			}
			report = &models.Report{
				ID:                      reportID.String,
				SubmissionID:            reportSubmissionID.String,
				AssignmentID:            reportAssignmentID.String,
				Status:                  status.String,
				Plagiarism:              plagiarism.Bool,
				PlagiarizedSubmissionID: plagID,
				Details:                 details.String,
				CreatedAt:               createdAt.Time,
			}
		}
		resp = append(resp, models.AssignmentReport{Submission: sSub, Report: report})
	}
	if err := rows.Err(); err != nil {
		respondError(w, http.StatusInternalServerError, err)
		return
	}
	respondJSON(w, http.StatusOK, resp)
}

func (s *server) loadSubmission(ctx context.Context, id string) (models.Submission, error) {
	row := s.pool.QueryRow(ctx, `
        SELECT id, student_id, assignment_id, file_name, file_path, content_hash, submitted_at
        FROM submissions
        WHERE id = $1
    `, id)
	var submission models.Submission
	if err := row.Scan(&submission.ID, &submission.StudentID, &submission.AssignmentID, &submission.FileName, &submission.FilePath, &submission.ContentHash, &submission.SubmittedAt); err != nil {
		return models.Submission{}, err
	}
	return submission, nil
}

func (s *server) evaluateSubmission(ctx context.Context, submission models.Submission) (models.Report, error) {
	var matchedID *string
	row := s.pool.QueryRow(ctx, `
        SELECT id
        FROM submissions
        WHERE assignment_id = $1 AND content_hash = $2 AND submitted_at < $3 AND student_id <> $4
        ORDER BY submitted_at ASC
        LIMIT 1
    `, submission.AssignmentID, submission.ContentHash, submission.SubmittedAt, submission.StudentID)
	var existing string
	err := row.Scan(&existing)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return models.Report{}, err
	}
	plagiarism := false
	details := "Unique submission"
	if err == nil {
		plagiarism = true
		details = fmt.Sprintf("Matches submission %s", existing)
		matchedID = &existing
	}
	now := time.Now().UTC()
	newID := uuid.New()
	row = s.pool.QueryRow(ctx, `
        INSERT INTO reports (id, submission_id, assignment_id, status, plagiarism, plagiarized_submission_id, details, created_at)
        VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
        ON CONFLICT (submission_id) DO UPDATE
        SET assignment_id = EXCLUDED.assignment_id,
            status = EXCLUDED.status,
            plagiarism = EXCLUDED.plagiarism,
            plagiarized_submission_id = EXCLUDED.plagiarized_submission_id,
            details = EXCLUDED.details,
            created_at = EXCLUDED.created_at
        RETURNING id, submission_id, assignment_id, status, plagiarism, plagiarized_submission_id, details, created_at
    `, newID, submission.ID, submission.AssignmentID, "completed", plagiarism, matchedID, details, now)
	var report models.Report
	var plagiarized sql.NullString
	if err := row.Scan(&report.ID, &report.SubmissionID, &report.AssignmentID, &report.Status, &report.Plagiarism, &plagiarized, &report.Details, &report.CreatedAt); err != nil {
		return models.Report{}, err
	}
	if plagiarized.Valid {
		v := plagiarized.String
		report.PlagiarizedSubmissionID = &v
	}
	return report, nil
}

func (s *server) fetchReport(ctx context.Context, submissionID string) (models.Report, error) {
	row := s.pool.QueryRow(ctx, `
        SELECT id, submission_id, assignment_id, status, plagiarism, plagiarized_submission_id, details, created_at
        FROM reports
        WHERE submission_id = $1
    `, submissionID)
	var report models.Report
	var plag sql.NullString
	if err := row.Scan(&report.ID, &report.SubmissionID, &report.AssignmentID, &report.Status, &report.Plagiarism, &plag, &report.Details, &report.CreatedAt); err != nil {
		return models.Report{}, err
	}
	if plag.Valid {
		v := plag.String
		report.PlagiarizedSubmissionID = &v
	}
	return report, nil
}

func respondJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func respondError(w http.ResponseWriter, status int, err error) {
	respondJSON(w, status, map[string]string{"error": err.Error()})
}

func env(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
