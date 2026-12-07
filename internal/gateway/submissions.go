package gateway

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

type submission struct {
	SubmissionID string    `json:"submission_id"`
	ArtifactID   string    `json:"artifact_id"`
	Student      string    `json:"student"`
	AssignmentID string    `json:"assignment_id"`
	SubmittedAt  time.Time `json:"submitted_at"`
}

func (g *gateway) save(s submission) error {
	file, err := os.CreateTemp(g.dir, ".upload-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	writeErr := json.NewEncoder(file).Encode(s)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), filepath.Join(g.dir, s.SubmissionID+".json"))
}
