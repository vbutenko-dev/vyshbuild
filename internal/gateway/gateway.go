package gateway

import (
	"bytes"
	"context"
	"crypto/rand"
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

type gateway struct {
	dir, store, analyze string
	client              http.Client
}

var submissionID = regexp.MustCompile("^[A-Za-z0-9]+$")

// NewHandler connects the public HTTP routes to Store, Analyze and the submission directory.
func NewHandler(dir, storeURL, analyzeURL string) (http.Handler, error) {
	for _, raw := range []string{storeURL, analyzeURL} {
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
			return nil, fmt.Errorf("invalid service URL %q", raw)
		}
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	g := &gateway{dir: dir, store: strings.TrimRight(storeURL, "/"), analyze: strings.TrimRight(analyzeURL, "/"), client: http.Client{Timeout: 45 * time.Second}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", g.dashboard)
	mux.HandleFunc("POST /submissions", g.submit)
	mux.HandleFunc("POST /submissions/{id}/analyze", g.retry)
	mux.HandleFunc("GET /reports/{id}", g.report)
	mux.HandleFunc("GET /assignments/{id}/reports", g.summary)
	return mux, nil
}

func (g *gateway) submit(w http.ResponseWriter, r *http.Request) {
	// Larger file parts spill to disk. The threshold is not a file size limit.
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		if _, ok := errors.AsType[*os.PathError](err); ok {
			fail(w, http.StatusInternalServerError, "Не удалось записать временный файл загрузки")
		} else {
			fail(w, http.StatusBadRequest, "Ожидается multipart-форма с полями student, assignment_id и file")
		}
		return
	}
	defer r.MultipartForm.RemoveAll()
	s := submission{
		Student: strings.TrimSpace(r.PostForm.Get("student")), AssignmentID: strings.TrimSpace(r.PostForm.Get("assignment_id")),
		SubmissionID: rand.Text(), SubmittedAt: time.Now().UTC(),
	}
	if s.Student == "" || s.AssignmentID == "" || len(r.MultipartForm.File["file"]) != 1 {
		fail(w, http.StatusBadRequest, "Укажите студента, задание и один файл в поле file")
		return
	}
	file, err := r.MultipartForm.File["file"][0].Open()
	if err != nil {
		fail(w, http.StatusInternalServerError, "Не удалось открыть загруженный файл")
		return
	}
	defer file.Close()
	var artifact struct {
		ID string `json:"artifact_id"`
	}
	if _, err := g.call(r.Context(), http.MethodPost, g.store+"/artifacts", "application/octet-stream", file, &artifact); err != nil || artifact.ID == "" {
		fail(w, http.StatusBadGateway, "Store не подтвердил сохранение файла. Сдача не зарегистрирована")
		return
	}
	s.ArtifactID = artifact.ID
	if err := g.save(s); err != nil {
		fail(w, http.StatusInternalServerError, "Файл сохранён, но зарегистрировать сдачу не удалось")
		return
	}
	g.runAnalysis(w, r, s, http.StatusCreated)
}

func (g *gateway) retry(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !submissionID.MatchString(id) {
		fail(w, http.StatusNotFound, "Сдача не найдена")
		return
	}
	s, err := jsonfiles.Read[submission](g.dir, id)
	if errors.Is(err, os.ErrNotExist) {
		fail(w, http.StatusNotFound, "Сдача не найдена")
		return
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "Не удалось прочитать сдачу")
		return
	}
	g.runAnalysis(w, r, s, http.StatusOK)
}

func (g *gateway) runAnalysis(w http.ResponseWriter, r *http.Request, s submission, status int) {
	body, err := json.Marshal(s)
	if err != nil {
		fail(w, http.StatusInternalServerError, "Не удалось подготовить данные сдачи")
		return
	}
	var report json.RawMessage
	if _, err := g.call(r.Context(), http.MethodPost, g.analyze+"/reports", "application/json", bytes.NewReader(body), &report); err != nil {
		writeJSON(w, http.StatusBadGateway, struct {
			submission
			Error string `json:"error"`
		}{s, "Сдача сохранена. Не удалось получить результат из Analyze. Повторите проверку по submission_id"})
		return
	}
	writeJSON(w, status, report)
}

func (g *gateway) report(w http.ResponseWriter, r *http.Request) {
	var report json.RawMessage
	status, err := g.call(r.Context(), http.MethodGet, g.analyze+"/reports/"+url.PathEscape(r.PathValue("id")), "", nil, &report)
	if status == http.StatusNotFound {
		fail(w, status, "Отчёт не найден")
		return
	}
	if err != nil {
		fail(w, http.StatusBadGateway, "Не удалось получить отчёт из Analyze")
		return
	}
	writeJSON(w, http.StatusOK, report)
}

type reportFields struct {
	ReportID  string     `json:"report_id,omitempty"`
	Status    string     `json:"status"`
	Success   *bool      `json:"success"`
	Details   string     `json:"details,omitempty"`
	CheckedAt *time.Time `json:"checked_at,omitempty"`
}

type summaryRow struct {
	submission
	reportFields
}

func (g *gateway) summary(w http.ResponseWriter, r *http.Request) {
	rows, status, err := g.summaryRows(r.Context(), r.PathValue("id"))
	if err != nil {
		fail(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, rows)
}

func (g *gateway) summaryRows(ctx context.Context, id string) ([]summaryRow, int, error) {
	subs, err := jsonfiles.Find(g.dir, func(s submission) bool { return s.AssignmentID == id })
	if err != nil {
		return nil, http.StatusInternalServerError, errors.New("Не удалось прочитать список сдач")
	}
	var reports []struct {
		SubmissionID string `json:"submission_id"`
		reportFields
	}
	segment := url.PathEscape(id)
	// ServeMux cleans literal dot segments during routing.
	if id == "." || id == ".." {
		segment = strings.ReplaceAll(id, ".", "%2E")
	}
	if _, err := g.call(ctx, http.MethodGet, g.analyze+"/assignments/"+segment+"/reports", "", nil, &reports); err != nil {
		return nil, http.StatusBadGateway, errors.New("Не удалось получить сводку из Analyze")
	}
	bySubmission := make(map[string]reportFields, len(reports))
	for _, rep := range reports {
		bySubmission[rep.SubmissionID] = rep.reportFields
	}
	rows := make([]summaryRow, 0, len(subs))
	for _, s := range subs {
		result, found := bySubmission[s.SubmissionID]
		if !found {
			result.Status = "pending"
		}
		rows = append(rows, summaryRow{s, result})
	}
	return rows, http.StatusOK, nil
}

func (g *gateway) call(ctx context.Context, method, address, contentType string, body io.Reader, result any) (int, error) {
	req, err := http.NewRequestWithContext(ctx, method, address, body)
	if err != nil {
		return 0, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return resp.StatusCode, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return resp.StatusCode, json.NewDecoder(resp.Body).Decode(result)
}

func fail(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(value)
}
