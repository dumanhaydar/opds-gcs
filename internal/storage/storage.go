// Package storage defines the read-only view of the library (implemented by GCS).
package storage

import (
	"context"
	"errors"
	"io"
	"path"
	"strings"
	"time"
)

// ErrNotFound is returned when an object does not exist.
var ErrNotFound = errors.New("not found")

// Entry is a file or a directory, with a path relative to the library root.
type Entry struct {
	Path     string // e.g. "Manga/One Piece/Tome 01.cbz"
	Dir      bool
	Size     int64
	Modified time.Time
}

// Name returns the last element of the path.
func (e Entry) Name() string { return path.Base(e.Path) }

// Backend is a read-only view of a library.
type Backend interface {
	// List returns the direct children of dir ("" is the root).
	List(ctx context.Context, dir string) ([]Entry, error)
	// Walk calls fn for every file below the root, stopping when fn returns false.
	Walk(ctx context.Context, fn func(Entry) bool) error
	// Stat returns a single file.
	Stat(ctx context.Context, p string) (Entry, error)
	// Open reads length bytes from offset (length < 0 means to the end).
	Open(ctx context.Context, p string, offset, length int64) (io.ReadCloser, error)
}

// Clean normalizes a user supplied relative path and rejects traversal.
func Clean(p string) (string, bool) {
	p = strings.Trim(p, "/")
	if p == "" {
		return "", true
	}
	c := path.Clean(p)
	if c == "." {
		return "", true
	}
	if c == ".." || strings.HasPrefix(c, "../") {
		return "", false
	}
	return c, true
}
