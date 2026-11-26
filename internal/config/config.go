// Package config reads settings from flags, falling back to environment variables.
package config

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"
)

type Config struct {
	Addr       string
	Bucket     string
	Prefix     string
	Title      string
	BaseURL    string
	User       string
	Password   string
	Extensions []string
	CacheTTL   time.Duration
	SearchMax  int
}

// Load parses args (without the program name).
func Load(args []string) (*Config, error) {
	fs := flag.NewFlagSet("opds-gcs", flag.ContinueOnError)
	c := &Config{}
	var exts string

	fs.StringVar(&c.Addr, "addr", env("OPDS_ADDR", ":"+env("PORT", "8080")), "listen address (env OPDS_ADDR, or PORT)")
	fs.StringVar(&c.Bucket, "bucket", env("GCS_BUCKET", ""), "GCS bucket name (env GCS_BUCKET)")
	fs.StringVar(&c.Prefix, "prefix", env("GCS_PREFIX", ""), "folder inside the bucket used as library root (env GCS_PREFIX)")
	fs.StringVar(&c.Title, "title", env("OPDS_TITLE", "Library"), "catalog title (env OPDS_TITLE)")
	fs.StringVar(&c.BaseURL, "base-url", env("OPDS_BASE_URL", ""), "public URL, detected from the request if empty (env OPDS_BASE_URL)")
	fs.StringVar(&c.User, "user", env("OPDS_USER", ""), "Basic Auth user, auth disabled if empty (env OPDS_USER)")
	fs.StringVar(&c.Password, "password", env("OPDS_PASSWORD", ""), "Basic Auth password (env OPDS_PASSWORD)")
	fs.StringVar(&exts, "extensions", env("OPDS_EXTENSIONS", "epub,pdf,cbz,cbr,cb7"), "comma separated list of served extensions (env OPDS_EXTENSIONS)")
	fs.DurationVar(&c.CacheTTL, "cache-ttl", envDur("OPDS_CACHE_TTL", 5*time.Minute), "directory listing cache, 0 to disable (env OPDS_CACHE_TTL)")
	fs.IntVar(&c.SearchMax, "search-max", envInt("OPDS_SEARCH_MAX", 100), "maximum search results (env OPDS_SEARCH_MAX)")

	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	for _, e := range strings.Split(exts, ",") {
		e = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(e), "."))
		if e != "" {
			c.Extensions = append(c.Extensions, e)
		}
	}
	return c, c.validate()
}

func (c *Config) validate() error {
	if c.Bucket == "" {
		return errors.New("bucket is required (-bucket or GCS_BUCKET)")
	}
	if (c.User == "") != (c.Password == "") {
		return errors.New("set both user and password, or neither")
	}
	if len(c.Extensions) == 0 {
		return errors.New("no extension configured")
	}
	return nil
}

func env(k, d string) string {
	if v, ok := os.LookupEnv(k); ok {
		return v
	}
	return d
}

func envDur(k string, d time.Duration) time.Duration {
	if v, err := time.ParseDuration(os.Getenv(k)); err == nil {
		return v
	}
	return d
}

func envInt(k string, d int) int {
	var n int
	if _, err := fmt.Sscan(os.Getenv(k), &n); err == nil {
		return n
	}
	return d
}
