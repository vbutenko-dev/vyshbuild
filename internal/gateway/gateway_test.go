package gateway_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vyshbuild/internal/analyze"
	"vyshbuild/internal/gateway"
	"vyshbuild/internal/store"
)

func server(t *testing.T, h http.Handler) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return s
}

func startStore(t *testing.T) *httptest.Server {
	t.Helper()
	h, err := store.NewHandler(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return server(t, h)
}

func startAnalyze(t *testing.T, storeURL string) *httptest.Server {
	t.Helper()
	h, err := analyze.NewHandler(t.TempDir(), storeURL)
	if err != nil {
		t.Fatal(err)
	}
	return server(t, h)
}

func startGateway(t *testing.T, dir, storeURL, analyzeURL string) *httptest.Server {
	t.Helper()
	h, err := gateway.NewHandler(dir, storeURL, analyzeURL)
	if err != nil {
		t.Fatal(err)
	}
	return server(t, h)
}

type row struct {
	ID       string    `json:"submission_id"`
	Artifact string    `json:"artifact_id"`
	Report   string    `json:"report_id"`
	Student  string    `json:"student"`
	Status   string    `json:"status"`
	Success  *bool     `json:"success"`
	Time     time.Time `json:"submitted_at"`
	Error    string    `json:"error"`
}

func submit(t *testing.T, address, student, assignment string, data []byte) *http.Request {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	for k, v := range map[string]string{"student": student, "assignment_id": assignment} {
		if err := form.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	file, err := form.CreateFormFile("file", "homework.zip")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), "POST", address+"/submissions", &body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	return req
}

func request(t *testing.T, method, url string) *http.Request {
	t.Helper()
	r, err := http.NewRequestWithContext(t.Context(), method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func read(t *testing.T, req *http.Request, code int, dest any) {
	t.Helper()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != code {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("%s %s: %d %s, want %d", req.Method, req.URL, resp.StatusCode, body, code)
	}
	if err := json.NewDecoder(resp.Body).Decode(dest); err != nil {
		t.Fatal(err)
	}
}

func project(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, name := range []string{"go.mod", "cmd/main.go"} {
		if _, err := z.Create(name); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestStudentAndTeacher(t *testing.T) {
	st := startStore(t)
	an := startAnalyze(t, st.URL)
	dir := t.TempDir()
	g := startGateway(t, dir, st.URL, an.URL)
	var green, red, other, single row
	read(t, submit(t, g.URL, "Владислав", "hw3", project(t)), 201, &green)
	read(t, submit(t, g.URL, "Ольга", "hw3", []byte("plain text")), 201, &red)
	read(t, submit(t, g.URL, "Иван", "hw2", nil), 201, &other)
	if green.Status != "passed" || green.Success == nil || !*green.Success || red.Status != "failed" || red.Success == nil || *red.Success {
		t.Fatalf("unexpected results: %+v %+v", green, red)
	}
	read(t, request(t, "GET", g.URL+"/reports/"+green.Report), 200, &single)
	if single.ID != green.ID || single.Student != "Владислав" {
		t.Fatalf("unexpected report: %+v", single)
	}

	g.Close()
	restarted := startGateway(t, dir, st.URL, an.URL)
	var list []row
	read(t, request(t, "GET", restarted.URL+"/assignments/hw3/reports"), 200, &list)
	got := map[string]string{}
	for _, r := range list {
		if r.Time.IsZero() {
			t.Fatal("missing submission time")
		}
		got[r.ID] = r.Report
	}
	if len(list) != 2 || got[green.ID] != green.Report || got[red.ID] != red.Report {
		t.Fatalf("summary: %+v", list)
	}
}

func TestAnalyzeOfflineAndRetry(t *testing.T) {
	st := startStore(t)
	offline := startAnalyze(t, st.URL)
	offline.Close()
	dir := t.TempDir()
	g := startGateway(t, dir, st.URL, offline.URL)
	var saved row
	read(t, submit(t, g.URL, "Владислав", "hw3", project(t)), 502, &saved)
	if saved.ID == "" || saved.Artifact == "" || !strings.Contains(saved.Error, "Analyze") {
		t.Fatalf("unexpected error: %+v", saved)
	}

	restored := startAnalyze(t, st.URL)
	g = startGateway(t, dir, st.URL, restored.URL)
	var list []row
	read(t, request(t, "GET", g.URL+"/assignments/hw3/reports"), 200, &list)
	if len(list) != 1 || list[0].ID != saved.ID || list[0].Status != "pending" || list[0].Success != nil {
		t.Fatalf("pending: %+v", list)
	}
	var first, second row
	retryURL := fmt.Sprintf("%s/submissions/%s/analyze", g.URL, saved.ID)
	read(t, request(t, "POST", retryURL), 200, &first)
	read(t, request(t, "POST", retryURL), 200, &second)
	if first.ID != saved.ID || first.Artifact != saved.Artifact || first.Report == "" || first.Report != second.Report || first.Status != "passed" {
		t.Fatalf("retry: %+v %+v", first, second)
	}
	read(t, request(t, "GET", g.URL+"/assignments/hw3/reports"), 200, &list)
	if len(list) != 1 || list[0].Report != first.Report {
		t.Fatalf("after retry: %+v", list)
	}
}

func TestStoreOffline(t *testing.T) {
	st := startStore(t)
	st.Close()
	dir := t.TempDir()
	an := server(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("unexpected request to Analyze")
		w.WriteHeader(500)
	}))
	g := startGateway(t, dir, st.URL, an.URL)
	var failure row
	read(t, submit(t, g.URL, "Владислав", "hw3", nil), 502, &failure)
	if !strings.Contains(failure.Error, "Store") || failure.ID != "" {
		t.Fatalf("unexpected response: %+v", failure)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("submission directory: %v, %v", entries, err)
	}
}

func TestMissingStudent(t *testing.T) {
	unused := server(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("invalid submission reached a downstream service")
		w.WriteHeader(500)
	}))
	g := startGateway(t, t.TempDir(), unused.URL, unused.URL)
	var failure row
	read(t, submit(t, g.URL, " ", "hw3", nil), 400, &failure)
	if failure.Error == "" {
		t.Fatal("missing explanation")
	}
}

func TestDashboard(t *testing.T) {
	st := startStore(t)
	an := startAnalyze(t, st.URL)
	dir := t.TempDir()
	g := startGateway(t, dir, st.URL, an.URL)
	var result row
	read(t, submit(t, g.URL, "Аня & Ира", "hw3", project(t)), 201, &result)
	read(t, submit(t, g.URL, "Иван", "hw3", nil), 201, &result)
	read(t, submit(t, g.URL, "Пётр", "hw2", nil), 201, &result)

	page := func(base, query string, status int) string {
		t.Helper()
		resp, err := http.DefaultClient.Do(request(t, "GET", base+"/?assignment="+query))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != status || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
			t.Fatalf("dashboard: %s %s", resp.Status, body)
		}
		return string(body)
	}
	full := page(g.URL, "hw3", 200)
	for _, want := range []string{"Аня &amp; Ира", "Иван", ">Пройдена<", ">Не пройдена<", "Не удалось прочитать ZIP-архив"} {
		if !strings.Contains(full, want) {
			t.Errorf("missing from dashboard: %q", want)
		}
	}
	if strings.Contains(full, "Пётр") {
		t.Error("another assignment in dashboard")
	}
	if !strings.Contains(page(g.URL, "hw4", 200), "пока нет сдач") {
		t.Error("missing empty state")
	}

	an.Close()
	if !strings.Contains(page(g.URL, "hw3", 502), "Не удалось получить сводку из Analyze") {
		t.Error("missing service error")
	}
	read(t, submit(t, g.URL, "Ольга", "hw4", nil), 502, &result)
	restored := startAnalyze(t, st.URL)
	g = startGateway(t, dir, st.URL, restored.URL)
	pending := page(g.URL, "hw4", 200)
	if !strings.Contains(pending, "Ольга") || !strings.Contains(pending, ">Ожидает<") {
		t.Error("missing pending submission")
	}
}

func TestAssignmentNamedDot(t *testing.T) {
	st := startStore(t)
	an := startAnalyze(t, st.URL)
	g := startGateway(t, t.TempDir(), st.URL, an.URL)
	var created row
	read(t, submit(t, g.URL, "Иван", ".", project(t)), 201, &created)
	var rows []row
	read(t, request(t, "GET", g.URL+"/assignments/%2E/reports"), 200, &rows)
	if len(rows) != 1 || rows[0].Report != created.Report {
		t.Fatalf("unexpected summary: %+v", rows)
	}
}

func TestTemporaryFileError(t *testing.T) {
	g := startGateway(t, t.TempDir(), "http://localhost:1", "http://localhost:1")
	// The upload must spill to disk, but the temporary directory is unavailable.
	missing := filepath.Join(t.TempDir(), "missing")
	for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(key, missing)
	}
	var reply row
	read(t, submit(t, g.URL, "Иван", "hw3", make([]byte, (1<<20)+1)), 500, &reply)
	if !strings.Contains(reply.Error, "временн") {
		t.Fatalf("unexpected storage error: %s", reply.Error)
	}
}
