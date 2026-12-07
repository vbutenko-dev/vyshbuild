package analyze

import (
	"archive/zip"
	"io"
	"io/fs"
	"path"
	"strings"
)

// checkProject reads the ZIP directory. It never needs to extract or run a file.
func checkProject(data io.ReaderAt, size int64) (bool, string) {
	archive, err := zip.NewReader(data, size)
	if err != nil {
		return false, "Не удалось прочитать ZIP-архив"
	}
	var hasModule, hasSource bool
	for _, entry := range archive.File {
		name := path.Clean(entry.Name)
		if !entry.Mode().IsRegular() || !fs.ValidPath(name) {
			continue
		}
		hasModule = hasModule || path.Base(name) == "go.mod"
		hasSource = hasSource || path.Ext(name) == ".go"
	}
	var missing []string
	if !hasModule {
		missing = append(missing, "go.mod")
	}
	if !hasSource {
		missing = append(missing, "файл .go")
	}
	if len(missing) > 0 {
		return false, "В архиве отсутствует: " + strings.Join(missing, ", ")
	}
	return true, "В архиве есть go.mod и исходный файл .go"
}
