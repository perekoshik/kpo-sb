package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"kpo/internal/models"
)

type server struct {
	fileServiceURL     string
	analysisServiceURL string
	client             *http.Client
}

func main() {
	port := env("PORT", "8080")
	fileURL := os.Getenv("FILE_SERVICE_URL")
	analysisURL := os.Getenv("ANALYSIS_SERVICE_URL")
	if fileURL == "" || analysisURL == "" {
		panic("service urls are required")
	}
	srv := &server{
		fileServiceURL:     strings.TrimRight(fileURL, "/"),
		analysisServiceURL: strings.TrimRight(analysisURL, "/"),
		client:             &http.Client{Timeout: 15 * time.Second},
	}
	r := chi.NewRouter()
	r.Post("/api/submissions", srv.createSubmission)
	r.Get("/api/submissions/{id}", srv.getSubmission)
	r.Get("/api/submissions/{id}/file", srv.downloadFile)
	r.Get("/api/assignments/{assignmentID}/reports", srv.assignmentReports)
	r.Get("/api/reports/{submissionID}", srv.getReport)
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
		respondError(w, http.StatusBadRequest, err)
		return
	}
	defer file.Close()
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	part, err := writer.CreateFormFile("file", fileHeader[0].Filename)
	if err != nil {
		respondError(w, http.StatusInternalServerError, err)
		return
	}
	if _, err := io.Copy(part, file); err != nil {
		respondError(w, http.StatusInternalServerError, err)
		return
	}
	if err := writer.WriteField("student_id", studentID); err != nil {
		respondError(w, http.StatusInternalServerError, err)
		return
	}
	if err := writer.WriteField("assignment_id", assignmentID); err != nil {
		respondError(w, http.StatusInternalServerError, err)
		return
	}
	if err := writer.Close(); err != nil {
		respondError(w, http.StatusInternalServerError, err)
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, s.fileServiceURL+"/submissions", &buf)
	if err != nil {
		respondError(w, http.StatusInternalServerError, err)
		return
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	resp, err := s.client.Do(req)
	if err != nil {
		respondError(w, http.StatusBadGateway, err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(resp.Body)
		respondError(w, resp.StatusCode, fmt.Errorf(string(body)))
		return
	}
	var submission models.Submission
	if err := json.NewDecoder(resp.Body).Decode(&submission); err != nil {
		respondError(w, http.StatusInternalServerError, err)
		return
	}
	report, reportErr := s.requestAnalysis(r.Context(), submission.ID)
	status := http.StatusCreated
	response := map[string]any{"submission": submission}
	if reportErr != nil {
		status = http.StatusAccepted
		response["analysis_error"] = reportErr.Error()
	} else {
		response["report"] = report
	}
	respondJSON(w, status, response)
}

func (s *server) getSubmission(w http.ResponseWriter, r *http.Request) {
	s.forwardJSON(w, r, s.fileServiceURL+"/submissions/"+chi.URLParam(r, "id"))
}

func (s *server) downloadFile(w http.ResponseWriter, r *http.Request) {
	url := s.fileServiceURL + "/submissions/" + chi.URLParam(r, "id") + "/file"
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, url, nil)
	if err != nil {
		respondError(w, http.StatusInternalServerError, err)
		return
	}
	resp, err := s.client.Do(req)
	if err != nil {
		respondError(w, http.StatusBadGateway, err)
		return
	}
	defer resp.Body.Close()
	for key, values := range resp.Header {
		for _, v := range values {
			w.Header().Add(key, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	io.Copy(w, resp.Body)
}

func (s *server) assignmentReports(w http.ResponseWriter, r *http.Request) {
	s.forwardJSON(w, r, s.analysisServiceURL+"/assignments/"+chi.URLParam(r, "assignmentID")+"/reports")
}

func (s *server) getReport(w http.ResponseWriter, r *http.Request) {
	s.forwardJSON(w, r, s.analysisServiceURL+"/reports/"+chi.URLParam(r, "submissionID"))
}

func (s *server) requestAnalysis(ctx context.Context, submissionID string) (*models.Report, error) {
	payload := map[string]string{"submission_id": submissionID}
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(payload); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.analysisServiceURL+"/reports", &buf)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("analysis service error: %s", string(body))
	}
	var report models.Report
	if err := json.NewDecoder(resp.Body).Decode(&report); err != nil {
		return nil, err
	}
	return &report, nil
}

func (s *server) forwardJSON(w http.ResponseWriter, r *http.Request, url string) {
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, url, nil)
	if err != nil {
		respondError(w, http.StatusInternalServerError, err)
		return
	}
	resp, err := s.client.Do(req)
	if err != nil {
		respondError(w, http.StatusBadGateway, err)
		return
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		respondError(w, http.StatusInternalServerError, err)
		return
	}
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	} else {
		w.Header().Set("Content-Type", "application/json")
	}
	w.WriteHeader(resp.StatusCode)
	w.Write(body)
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
