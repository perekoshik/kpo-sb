package models

import "time"

type Submission struct {
	ID           string    `json:"id"`
	StudentID    string    `json:"student_id"`
	AssignmentID string    `json:"assignment_id"`
	FileName     string    `json:"file_name"`
	FilePath     string    `json:"file_path"`
	ContentHash  string    `json:"content_hash"`
	SubmittedAt  time.Time `json:"submitted_at"`
}

type Report struct {
	ID                      string    `json:"id"`
	SubmissionID            string    `json:"submission_id"`
	AssignmentID            string    `json:"assignment_id"`
	Status                  string    `json:"status"`
	Plagiarism              bool      `json:"plagiarism"`
	PlagiarizedSubmissionID *string   `json:"plagiarized_submission_id,omitempty"`
	Details                 string    `json:"details"`
	CreatedAt               time.Time `json:"created_at"`
}

type AssignmentReport struct {
	Submission Submission `json:"submission"`
	Report     *Report    `json:"report,omitempty"`
}
