package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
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
	pool        *pgxpool.Pool
	storagePath string
}

func main() {
	port := env("PORT", "8081")
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		panic("DATABASE_URL is required")
	}
	storagePath := env("STORAGE_PATH", "/data/files")
	if err := os.MkdirAll(storagePath, 0o755); err != nil {
		panic(err)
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
	}
	if err := db.ApplyMigrations(ctx, pool, migrations); err != nil {
		panic(err)
	}
	srv := &server{pool: pool, storagePath: storagePath}
	r := chi.NewRouter()
	r.Post("/submissions", srv.createSubmission)
	r.Get("/submissions/{id}", srv.getSubmission)
	r.Get("/submissions/{id}/file", srv.getSubmissionFile)
	if err := http.ListenAndServe(":"+port, r); err != nil {
		panic(err)
	}
}

func (s *server) createSubmission(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(64 << 20); err != nil {
		respondError(w, http.StatusBadRequest, err)
		return
	}
	studentID := strings.TrimSpace(r.FormValue("student_id"))
	assignmentID := strings.TrimSpace(r.FormValue("assignment_id"))
	fileHeader, ok := r.MultipartForm.File["file"]
	if studentID == "" || assignmentID == "" || !ok || len(fileHeader) == 0 {
		respondError(w, http.StatusBadRequest, fmt.Errorf("missing fields"))
		return
	}
	file, err := fileHeader[0].Open()
	if err != nil {
		respondError(w, http.StatusInternalServerError, err)
		return
	}
	defer file.Close()
	id := uuid.New()
	safeName := sanitizeFileName(fileHeader[0].Filename)
	path := filepath.Join(s.storagePath, id.String()+"_"+safeName)
	dst, err := os.Create(path)
	if err != nil {
		respondError(w, http.StatusInternalServerError, err)
		return
	}
	defer dst.Close()
	hash := sha256.New()
	if _, err := io.Copy(io.MultiWriter(dst, hash), file); err != nil {
		respondError(w, http.StatusInternalServerError, err)
		return
	}
	contentHash := hex.EncodeToString(hash.Sum(nil))
	submission := models.Submission{
		ID:           id.String(),
		StudentID:    studentID,
		AssignmentID: assignmentID,
		FileName:     fileHeader[0].Filename,
		FilePath:     path,
		ContentHash:  contentHash,
		SubmittedAt:  time.Now().UTC(),
	}
	_, err = s.pool.Exec(r.Context(), `
        INSERT INTO submissions (id, student_id, assignment_id, file_name, file_path, content_hash, submitted_at)
        VALUES ($1, $2, $3, $4, $5, $6, $7)
    `, submission.ID, submission.StudentID, submission.AssignmentID, submission.FileName, submission.FilePath, submission.ContentHash, submission.SubmittedAt)
	if err != nil {
		respondError(w, http.StatusInternalServerError, err)
		return
	}
	respondJSON(w, http.StatusCreated, submission)
}

func (s *server) getSubmission(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	submission, err := s.fetchSubmission(r.Context(), id)
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, pgx.ErrNoRows) {
			status = http.StatusNotFound
		}
		respondError(w, status, err)
		return
	}
	respondJSON(w, http.StatusOK, submission)
}

func (s *server) getSubmissionFile(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	submission, err := s.fetchSubmission(r.Context(), id)
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, pgx.ErrNoRows) {
			status = http.StatusNotFound
		}
		respondError(w, status, err)
		return
	}
	f, err := os.Open(submission.FilePath)
	if err != nil {
		respondError(w, http.StatusInternalServerError, err)
		return
	}
	defer f.Close()
	ext := filepath.Ext(submission.FileName)
	ctype := mime.TypeByExtension(ext)
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s\"", submission.FileName))
	w.Header().Set("Content-Type", ctype)
	if _, err := io.Copy(w, f); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func (s *server) fetchSubmission(ctx context.Context, id string) (models.Submission, error) {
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

func sanitizeFileName(name string) string {
	base := filepath.Base(name)
	base = strings.ReplaceAll(base, "..", "")
	base = strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' {
			return -1
		}
		return r
	}, base)
	if base == "" {
		base = "file"
	}
	return base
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
