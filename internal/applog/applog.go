package applog

import (
	"io"
	"log"
	"os"
	"path/filepath"
)

// Setup sends the standard logger to stderr and, when path is set, to an
// append-only file. Call the returned function to close the file.
func Setup(path string) (func() error, error) {
	if path == "" {
		return func() error { return nil }, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	log.SetOutput(io.MultiWriter(os.Stderr, file))
	return file.Close, nil
}
