package store_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/iotest"

	"vyshbuild/internal/store"
)

func TestUploadAndDownload(t *testing.T) {
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"binary", []byte{0x50, 0x4b, 0x00, 0xff}},
		{"empty", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			s := handler(t, dir)
			post := request(s, http.MethodPost, "/artifacts", bytes.NewReader(tc.data))
			if post.Code != http.StatusCreated {
				t.Fatalf("POST: %d %s", post.Code, post.Body)
			}
			var result struct {
				ID string `json:"artifact_id"`
			}
			if err := json.Unmarshal(post.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			path := "/artifacts/" + result.ID
			if result.ID == "" || post.Header().Get("Location") != path {
				t.Fatalf("invalid artifact reference: %q, %q", result.ID, post.Header().Get("Location"))
			}

			// A fresh handler must find the artifact on disk.
			get := request(handler(t, dir), http.MethodGet, path, nil)
			if get.Code != http.StatusOK || !bytes.Equal(get.Body.Bytes(), tc.data) {
				t.Fatalf("GET: %d %q, want 200 %q", get.Code, get.Body.Bytes(), tc.data)
			}
		})
	}
}

func TestUnknownArtifact(t *testing.T) {
	t.Parallel()
	s := handler(t, t.TempDir())
	for _, id := range []string{"unknown", strings.Repeat("a", 64)} {
		if got := request(s, http.MethodGet, "/artifacts/"+id, nil); got.Code != http.StatusNotFound {
			t.Errorf("GET %q: %d, want 404", id, got.Code)
		}
	}
}

func TestInterruptedUpload(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	body := io.MultiReader(strings.NewReader("partial"), iotest.ErrReader(errors.New("read interrupted")))
	got := request(handler(t, dir), http.MethodPost, "/artifacts", body)
	if got.Code != http.StatusBadRequest {
		t.Fatalf("POST: %d, want 400", got.Code)
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 0 {
		t.Fatalf("interrupted upload left files: %v", files)
	}
}

func handler(t *testing.T, dir string) http.Handler {
	t.Helper()
	h, err := store.NewHandler(dir)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func request(h http.Handler, method, path string, body io.Reader) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(method, path, body))
	return w
}
