// Package jsonfiles reads records from a service's own directory.
package jsonfiles

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// Read loads the JSON record identified by id.
func Read[T any](dir, id string) (T, error) {
	var record T
	data, err := os.ReadFile(filepath.Join(dir, id+".json"))
	if err == nil {
		err = json.Unmarshal(data, &record)
	}
	return record, err
}

// Find reads published JSON records and returns the ones matching keep.
func Find[T any](dir string, keep func(T) bool) ([]T, error) {
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	results := []T{}
	for _, file := range files {
		id, ok := strings.CutSuffix(file.Name(), ".json")
		if !ok {
			continue
		}
		record, err := Read[T](dir, id)
		if err != nil {
			return nil, err
		}
		if keep(record) {
			results = append(results, record)
		}
	}
	return results, nil
}
