package server

import (
	"bytes"
	"context"
	"io"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/dumanhaydar/opds-gcs/internal/storage"
)

// memBackend mimics a bucket: flat object names, folders derived from "/".
type memBackend map[string]string

func (m memBackend) List(_ context.Context, dir string) ([]storage.Entry, error) {
	pfx := ""
	if dir != "" {
		pfx = dir + "/"
	}
	seen := map[string]bool{}
	var out []storage.Entry
	for name, c := range m {
		rest, ok := strings.CutPrefix(name, pfx)
		if !ok {
			continue
		}
		if i := strings.Index(rest, "/"); i >= 0 {
			d := pfx + rest[:i]
			if !seen[d] {
				seen[d] = true
				out = append(out, storage.Entry{Path: d, Dir: true})
			}
			continue
		}
		out = append(out, storage.Entry{Path: name, Size: int64(len(c)), Modified: time.Unix(0, 0)})
	}
	if len(out) == 0 && dir != "" {
		return nil, storage.ErrNotFound
	}
	return out, nil
}

func (m memBackend) Walk(_ context.Context, fn func(storage.Entry) bool) error {
	names := make([]string, 0, len(m))
	for n := range m {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		if !fn(storage.Entry{Path: n, Size: int64(len(m[n]))}) {
			break
		}
	}
	return nil
}

func (m memBackend) Stat(_ context.Context, p string) (storage.Entry, error) {
	c, ok := m[p]
	if !ok {
		return storage.Entry{}, storage.ErrNotFound
	}
	return storage.Entry{Path: p, Size: int64(len(c))}, nil
}

func (m memBackend) Open(_ context.Context, p string, off, n int64) (io.ReadCloser, error) {
	c, ok := m[path.Clean(p)]
	if !ok {
		return nil, storage.ErrNotFound
	}
	b := []byte(c)[off:]
	if n >= 0 && n < int64(len(b)) {
		b = b[:n]
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}
