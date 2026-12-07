package analyze

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"vyshbuild/internal/jsonfiles"
)

type service struct {
	dir      string
	storeURL string
	client   http.Client
}

var hexID = regexp.MustCompile("^[0-9a-f]{64}$")

// NewHandler creates the report directory and registers the Analyze HTTP endpoints.
func NewHandler(dir, storeURL string) (http.Handler, error) {
	base, err := url.Parse(storeURL)
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" || base.RawQuery != "" || base.Fragment != "" {
		return nil, fmt.Errorf("invalid Store URL %q", storeURL)
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	s := &service{dir: dir, storeURL: strings.TrimRight(storeURL, "/"), client: http.Client{Timeout: 30 * time.Second}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /reports", s.create)
	mux.HandleFunc("GET /reports/{id}", s.get)
	mux.HandleFunc("GET /assignments/{id}/reports", s.list)
	return mux, nil
}

func (s *service) create(w http.ResponseWriter, r *http.Request) {
	var input submission
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(&input); err != nil || !errors.Is(decoder.Decode(new(json.RawMessage)), io.EOF) {
		http.Error(w, "Ожидается один JSON-объект со сведениями о сдаче", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(input.SubmissionID) == "" || strings.TrimSpace(input.Student) == "" ||
		strings.TrimSpace(input.AssignmentID) == "" || !hexID.MatchString(input.ArtifactID) {
		http.Error(w, "Проверьте submission_id, student, assignment_id и artifact_id", http.StatusBadRequest)
		return
	}
	id := reportID(input.SubmissionID)
	if s.replyIfExists(w, id, input) {
		return
	}
	request, err := http.NewRequestWithContext(r.Context(), http.MethodGet, s.storeURL+"/artifacts/"+input.ArtifactID, nil)
	if err != nil {
		http.Error(w, "Не удалось создать запрос к Store", http.StatusInternalServerError)
		return
	}
	resp, err := s.client.Do(request)
	if err != nil {
		http.Error(w, "Не удалось получить файл из Store", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		http.Error(w, "Store не нашёл указанный файл", http.StatusNotFound)
		return
	}
	if resp.StatusCode != http.StatusOK {
		http.Error(w, "Store вернул ошибку при выдаче файла", http.StatusBadGateway)
		return
	}

	// ZIP needs random access to the downloaded bytes.
	file, err := os.CreateTemp(s.dir, ".artifact-*")
	if err != nil {
		http.Error(w, "Не удалось создать временный файл", http.StatusInternalServerError)
		return
	}
	defer os.Remove(file.Name())
	defer file.Close()
	size, err := io.Copy(file, resp.Body)
	if err != nil {
		if _, ok := errors.AsType[*os.PathError](err); ok {
			http.Error(w, "Не удалось записать временный файл", http.StatusInternalServerError)
		} else {
			http.Error(w, "Не удалось дочитать файл из Store", http.StatusBadGateway)
		}
		return
	}
	ok, details := checkProject(file, size)
	status := "failed"
	if ok {
		status = "passed"
	}
	result := report{
		submission: input, ReportID: id, CheckedAt: time.Now().UTC(),
		Status: status, Success: ok, Details: details,
	}
	if err := s.saveReport(result); err != nil {
		if errors.Is(err, os.ErrExist) && s.replyIfExists(w, id, input) {
			return
		}
		http.Error(w, "Не удалось сохранить отчёт", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Location", "/reports/"+id)
	writeJSON(w, http.StatusCreated, result)
}

func (s *service) replyIfExists(w http.ResponseWriter, id string, input submission) bool {
	result, err := jsonfiles.Read[report](s.dir, id)
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	switch {
	case err != nil:
		http.Error(w, "Не удалось прочитать отчёт", http.StatusInternalServerError)
	case result.submission != input:
		http.Error(w, "У этой сдачи уже есть отчёт с другими данными", http.StatusConflict)
	default:
		writeJSON(w, http.StatusOK, result)
	}
	return true
}

func (s *service) get(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !hexID.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	result, err := jsonfiles.Read[report](s.dir, id)
	if errors.Is(err, os.ErrNotExist) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "Не удалось прочитать отчёт", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *service) list(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	results, err := jsonfiles.Find(s.dir, func(rep report) bool { return rep.AssignmentID == id })
	if err != nil {
		http.Error(w, "Не удалось прочитать отчёты задания", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, results)
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(value)
}
