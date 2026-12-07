package analyze_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"vyshbuild/internal/analyze"
	"vyshbuild/internal/store"
)

func zipBytes(t *testing.T, names ...string) []byte {
	t.Helper()
	var data bytes.Buffer
	z := zip.NewWriter(&data)
	for _, name := range names {
		if _, err := z.Create(name); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func call(h http.Handler, method, path string, body io.Reader) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(method, path, body))
	return w
}

func decode(t *testing.T, res *httptest.ResponseRecorder, status int, dest any) {
	t.Helper()
	if res.Code != status {
		t.Fatalf("got %d %s, want %d", res.Code, res.Body, status)
	}
	if err := json.Unmarshal(res.Body.Bytes(), dest); err != nil {
		t.Fatal(err)
	}
}

func handler(t *testing.T, dir, url string) http.Handler {
	t.Helper()
	h, err := analyze.NewHandler(dir, url)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

type result struct {
	ID      string `json:"report_id"`
	Status  string `json:"status"`
	Success bool   `json:"success"`
	Details string `json:"details"`
	Student string `json:"student"`
}

func TestAnalyzeAndReadReports(t *testing.T) {
	st, err := store.NewHandler(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(st)
	t.Cleanup(server.Close)
	dir := t.TempDir()
	h := handler(t, dir, server.URL)
	for _, tc := range []struct {
		name, assignment string
		data             []byte
		status, detail   string
	}{
		{"project", "hw3", zipBytes(t, "repo/go.mod", "repo/cmd/main.go"), "passed", "go.mod"},
		{"readme", "hw3", zipBytes(t, "README.md"), "failed", "go.mod, файл .go"},
		{"module-only", "hw2", zipBytes(t, "go.mod", "folder.go/"), "failed", "файл .go"},
		{"source-only", "hw2", zipBytes(t, "main.go"), "failed", "go.mod"},
		{"invalid-zip", "hw2", []byte("plain text"), "failed", "ZIP"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var artifact struct {
				ID string `json:"artifact_id"`
			}
			decode(t, call(st, "POST", "/artifacts", bytes.NewReader(tc.data)), 201, &artifact)
			input := map[string]string{"submission_id": tc.name, "artifact_id": artifact.ID, "assignment_id": tc.assignment, "student": "Владислав"}
			body, err := json.Marshal(input)
			if err != nil {
				t.Fatal(err)
			}
			var want result
			decode(t, call(h, "POST", "/reports", bytes.NewReader(body)), 201, &want)
			if want.ID == "" || want.Status != tc.status || want.Success != (tc.status == "passed") ||
				!strings.Contains(want.Details, tc.detail) || want.Student != input["student"] {
				t.Fatalf("unexpected report: %+v", want)
			}
			var saved result
			restarted := handler(t, dir, server.URL)
			decode(t, call(restarted, "GET", "/reports/"+want.ID, nil), 200, &saved)
			if saved != want {
				t.Fatalf("after restart: got %+v, want %+v", saved, want)
			}
			decode(t, call(restarted, "POST", "/reports", bytes.NewReader(body)), 200, &saved)
			if saved != want {
				t.Fatalf("repeat: got %+v, want %+v", saved, want)
			}
		})
	}
	var list []result
	decode(t, call(h, "GET", "/assignments/hw3/reports", nil), 200, &list)
	if len(list) != 2 || list[0].Success == list[1].Success {
		t.Fatalf("hw3: want one passed and one failed report, got %+v", list)
	}
}

func TestStoreFailureCreatesNoReport(t *testing.T) {
	for _, tc := range []struct {
		name              string
		storeStatus, want int
		offline           bool
	}{
		{"missing artifact", 404, 404, false},
		{"store error", 500, 502, false},
		{"store offline", 0, 502, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.storeStatus)
			}))
			t.Cleanup(server.Close)
			if tc.offline {
				server.Close()
			}
			h := handler(t, t.TempDir(), server.URL)
			body := `{"submission_id":"s","assignment_id":"hw3","student":"V","artifact_id":"` + strings.Repeat("a", 64) + `"}`
			res := call(h, "POST", "/reports", strings.NewReader(body))
			if res.Code != tc.want || !strings.Contains(res.Body.String(), "Store") {
				t.Fatalf("got %d %s, want %d and Store error", res.Code, res.Body, tc.want)
			}
			var list []result
			decode(t, call(h, "GET", "/assignments/hw3/reports", nil), 200, &list)
			if list == nil || len(list) != 0 {
				t.Fatalf("unexpected report list: %+v", list)
			}
		})
	}
}
