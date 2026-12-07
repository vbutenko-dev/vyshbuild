package analyze

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

type submission struct {
	SubmissionID string `json:"submission_id"`
	ArtifactID   string `json:"artifact_id"`
	AssignmentID string `json:"assignment_id"`
	Student      string `json:"student"`
}

type report struct {
	submission
	ReportID  string    `json:"report_id"`
	CheckedAt time.Time `json:"checked_at"`
	Status    string    `json:"status"`
	Success   bool      `json:"success"`
	Details   string    `json:"details"`
}

func reportID(submissionID string) string {
	sum := sha256.Sum256([]byte(submissionID))
	return hex.EncodeToString(sum[:])
}

// Publish a complete report once, including when two requests finish together.
func (s *service) saveReport(result report) error {
	file, err := os.CreateTemp(s.dir, ".report-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	writeErr := json.NewEncoder(file).Encode(result)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	return os.Link(file.Name(), filepath.Join(s.dir, result.ReportID+".json"))
}
