// Package dbtest opens databases for tests without running every migration
// each time. The SQLite engine is pure Go, so migrating an empty file costs
// about 0.2s under the race detector.
package dbtest

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/kunchenguid/no-mistakes/internal/db"
)

var migrated = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "nm-dbtest-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "template.db")
	database, err := db.Open(path)
	if err != nil {
		return nil, err
	}
	// Closing the only connection folds the WAL back into the main file, so
	// the main file alone is the whole database.
	if err := database.Close(); err != nil {
		return nil, err
	}
	return os.ReadFile(path)
})

// Open is db.Open for tests. A path that has no file yet starts as a private
// copy of a database migrated once per process; an existing file is kept.
func Open(path string) (*db.DB, error) {
	template, err := migrated()
	if err != nil {
		return nil, fmt.Errorf("build template database: %w", err)
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	switch {
	case err == nil:
		_, writeErr := file.Write(template)
		if err := errors.Join(writeErr, file.Close()); err != nil {
			return nil, err
		}
	case !errors.Is(err, fs.ErrExist):
		return nil, err
	}
	return db.Open(path)
}
