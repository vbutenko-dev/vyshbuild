package store

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
)

type storage struct {
	dir string
}

var artifactID = regexp.MustCompile("^[0-9a-f]{64}$")

// NewHandler creates the artifact directory and registers the Store endpoints.
func NewHandler(dir string) (http.Handler, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	s := storage{dir: dir}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /artifacts", s.upload)
	mux.HandleFunc("GET /artifacts/{id}", s.download)
	return mux, nil
}

func (s storage) upload(w http.ResponseWriter, r *http.Request) {
	file, err := os.CreateTemp(s.dir, ".upload-*")
	if err != nil {
		http.Error(w, "Не удалось создать файл", http.StatusInternalServerError)
		return
	}
	defer os.Remove(file.Name())

	digest := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(file, digest), r.Body)
	closeErr := file.Close()
	if copyErr != nil {
		if _, ok := errors.AsType[*os.PathError](copyErr); ok {
			http.Error(w, "Не удалось записать файл", http.StatusInternalServerError)
		} else {
			http.Error(w, "Загрузка файла прервалась", http.StatusBadRequest)
		}
		return
	}
	id := hex.EncodeToString(digest.Sum(nil))
	if closeErr != nil || os.Rename(file.Name(), filepath.Join(s.dir, id)) != nil {
		http.Error(w, "Не удалось сохранить файл", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Location", "/artifacts/"+id)
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(map[string]string{"artifact_id": id})
}

func (s storage) download(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !artifactID.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeFile(w, r, filepath.Join(s.dir, id))
}
