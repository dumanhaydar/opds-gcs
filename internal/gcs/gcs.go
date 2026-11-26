package gcs

import (
	"context"
	"errors"
	"io"
	"strings"

	gstorage "cloud.google.com/go/storage"
	"github.com/dumanhaydar/opds-gcs/internal/storage"
	"google.golang.org/api/iterator"
)

// Bucket serves objects of a Google Cloud Storage bucket, optionally under a prefix.
// Credentials come from Application Default Credentials.
type Bucket struct {
	client *gstorage.Client
	bkt    *gstorage.BucketHandle
	prefix string // "" or "some/dir/"
}

// New opens bucket, using prefix as the library root.
func New(ctx context.Context, bucket, prefix string) (*Bucket, error) {
	c, err := gstorage.NewClient(ctx)
	if err != nil {
		return nil, err
	}
	prefix = strings.Trim(prefix, "/")
	if prefix != "" {
		prefix += "/"
	}
	return &Bucket{client: c, bkt: c.Bucket(bucket), prefix: prefix}, nil
}

// Close releases the client.
func (g *Bucket) Close() error { return g.client.Close() }

func (g *Bucket) List(ctx context.Context, dir string) ([]storage.Entry, error) {
	p := g.prefix
	if dir != "" {
		p += dir + "/"
	}
	it := g.bkt.Objects(ctx, &gstorage.Query{Prefix: p, Delimiter: "/"})
	var out []storage.Entry
	for {
		a, err := it.Next()
		if errors.Is(err, iterator.Done) {
			break
		}
		if err != nil {
			return nil, err
		}
		if a.Prefix != "" {
			out = append(out, storage.Entry{Path: strings.TrimSuffix(strings.TrimPrefix(a.Prefix, g.prefix), "/"), Dir: true})
			continue
		}
		if a.Name == p || strings.HasSuffix(a.Name, "/") { // folder placeholder objects
			continue
		}
		out = append(out, g.entry(a))
	}
	return out, nil
}

func (g *Bucket) Walk(ctx context.Context, fn func(storage.Entry) bool) error {
	it := g.bkt.Objects(ctx, &gstorage.Query{Prefix: g.prefix})
	for {
		a, err := it.Next()
		if errors.Is(err, iterator.Done) {
			return nil
		}
		if err != nil {
			return err
		}
		if strings.HasSuffix(a.Name, "/") {
			continue
		}
		if !fn(g.entry(a)) {
			return nil
		}
	}
}

func (g *Bucket) Stat(ctx context.Context, p string) (storage.Entry, error) {
	a, err := g.bkt.Object(g.prefix + p).Attrs(ctx)
	if errors.Is(err, gstorage.ErrObjectNotExist) {
		return storage.Entry{}, storage.ErrNotFound
	}
	if err != nil {
		return storage.Entry{}, err
	}
	return g.entry(a), nil
}

func (g *Bucket) Open(ctx context.Context, p string, offset, length int64) (io.ReadCloser, error) {
	r, err := g.bkt.Object(g.prefix+p).NewRangeReader(ctx, offset, length)
	if errors.Is(err, gstorage.ErrObjectNotExist) {
		return nil, storage.ErrNotFound
	}
	return r, err
}

func (g *Bucket) entry(a *gstorage.ObjectAttrs) storage.Entry {
	return storage.Entry{Path: strings.TrimPrefix(a.Name, g.prefix), Size: a.Size, Modified: a.Updated}
}
