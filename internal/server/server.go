// Package server exposes a storage.Backend as an OPDS 1.2 catalog.
package server

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dumanhaydar/opds-gcs/internal/opds"
	"github.com/dumanhaydar/opds-gcs/internal/storage"
)

var bookTypes = map[string]string{
	"epub": "application/epub+zip",
	"pdf":  "application/pdf",
	"cbz":  "application/vnd.comicbook+zip",
	"cbr":  "application/vnd.comicbook-rar",
	"cb7":  "application/x-cb7",
	"cbt":  "application/x-cbt",
	"mobi": "application/x-mobipocket-ebook",
	"azw3": "application/vnd.amazon.ebook",
	"fb2":  "application/x-fictionbook+xml",
	"djvu": "image/vnd.djvu",
	"txt":  "text/plain",
}

var imageTypes = map[string]string{
	"jpg": "image/jpeg", "jpeg": "image/jpeg", "png": "image/png", "webp": "image/webp",
}

// Options configures the server.
type Options struct {
	Title      string
	BaseURL    string
	User       string
	Password   string
	Extensions []string
	CacheTTL   time.Duration
	SearchMax  int
	Logger     *slog.Logger
}

type Server struct {
	b    storage.Backend
	opt  Options
	exts map[string]bool
	log  *slog.Logger

	mu    sync.Mutex
	cache map[string]cached
}

type cached struct {
	entries []storage.Entry
	until   time.Time
}

// New builds a server for backend b.
func New(b storage.Backend, opt Options) *Server {
	if opt.Title == "" {
		opt.Title = "Library"
	}
	if opt.SearchMax <= 0 {
		opt.SearchMax = 100
	}
	if opt.Logger == nil {
		opt.Logger = slog.Default()
	}
	s := &Server{b: b, opt: opt, exts: map[string]bool{}, log: opt.Logger, cache: map[string]cached{}}
	for _, e := range opt.Extensions {
		s.exts[strings.ToLower(strings.TrimPrefix(e, "."))] = true
	}
	return s
}

// Handler returns the HTTP handler with routing and optional Basic Auth.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "ok") })
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/opds", http.StatusFound) })
	mux.HandleFunc("GET /opds", s.feed)
	mux.HandleFunc("GET /opds/{path...}", s.feed)
	mux.HandleFunc("GET /files/{path...}", s.download)
	mux.HandleFunc("GET /search", s.search)
	mux.HandleFunc("GET /opensearch.xml", s.openSearch)

	var h http.Handler = mux
	if s.opt.User != "" {
		h = s.basicAuth(h)
	}
	return s.logRequests(h)
}

// ---- helpers ----

func ext(name string) string { return strings.ToLower(strings.TrimPrefix(path.Ext(name), ".")) }

func (s *Server) isBook(name string) bool { return s.exts[ext(name)] }

func bookType(name string) string {
	e := ext(name)
	if t, ok := bookTypes[e]; ok {
		return t
	}
	if t := mime.TypeByExtension("." + e); t != "" {
		return t
	}
	return "application/octet-stream"
}

func stem(name string) string { return strings.TrimSuffix(name, path.Ext(name)) }

func title(name string) string {
	return strings.TrimSpace(strings.ReplaceAll(stem(name), "_", " "))
}

func escape(p string) string {
	parts := strings.Split(p, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return strings.Join(parts, "/")
}

func humanSize(n int64) string {
	const k = 1024
	if n < k {
		return fmt.Sprintf("%d B", n)
	}
	d, e := int64(k), 0
	for m := n / k; m >= k; m /= k {
		d *= k
		e++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(d), "KMGTP"[e])
}

func (s *Server) base(r *http.Request) string {
	if s.opt.BaseURL != "" {
		return strings.TrimRight(s.opt.BaseURL, "/")
	}
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func (s *Server) list(ctx context.Context, dir string) ([]storage.Entry, error) {
	if s.opt.CacheTTL > 0 {
		s.mu.Lock()
		c, ok := s.cache[dir]
		s.mu.Unlock()
		if ok && time.Now().Before(c.until) {
			return c.entries, nil
		}
	}
	entries, err := s.b.List(ctx, dir)
	if err != nil {
		return nil, err
	}
	if s.opt.CacheTTL > 0 {
		s.mu.Lock()
		s.cache[dir] = cached{entries, time.Now().Add(s.opt.CacheTTL)}
		s.mu.Unlock()
	}
	return entries, nil
}

func (s *Server) writeFeed(w http.ResponseWriter, f *opds.Feed, kind string) {
	w.Header().Set("Content-Type", kind+";charset=utf-8")
	if err := f.Write(w); err != nil {
		s.log.Error("encode feed", "err", err)
	}
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	if errors.Is(err, storage.ErrNotFound) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	s.log.Error("backend", "err", err)
	http.Error(w, "storage error", http.StatusBadGateway)
}

// ---- handlers ----

func (s *Server) feed(w http.ResponseWriter, r *http.Request) {
	dir, ok := storage.Clean(r.PathValue("path"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	entries, err := s.list(r.Context(), dir)
	if err != nil {
		s.fail(w, err)
		return
	}

	var dirs, books []storage.Entry
	covers := map[string]storage.Entry{}
	for _, e := range entries {
		switch {
		case e.Dir:
			dirs = append(dirs, e)
		case s.isBook(e.Name()):
			books = append(books, e)
		case imageTypes[ext(e.Name())] != "":
			covers[stem(e.Name())] = e
		}
	}
	byName := func(l []storage.Entry) {
		sort.Slice(l, func(i, j int) bool { return strings.ToLower(l[i].Path) < strings.ToLower(l[j].Path) })
	}
	byName(dirs)
	byName(books)

	base := s.base(r)
	name := s.opt.Title
	self := base + "/opds"
	if dir != "" {
		name = path.Base(dir)
		self += "/" + escape(dir)
	}
	kind := opds.TypeNavigation
	if len(books) > 0 {
		kind = opds.TypeAcquisition
	}

	f := opds.NewFeed("urn:opds-gcs:dir:"+dir, name)
	f.Links = s.commonLinks(base, self, kind)
	if dir != "" {
		up := base + "/opds"
		if p := path.Dir(dir); p != "." {
			up += "/" + escape(p)
		}
		f.Links = append(f.Links, opds.Link{Rel: "up", Href: up, Type: opds.TypeNavigation})
	}
	for _, d := range dirs {
		f.Entries = append(f.Entries, opds.Entry{
			Title:   d.Name(),
			ID:      "urn:opds-gcs:dir:" + d.Path,
			Updated: opds.Time(d.Modified),
			Links:   []opds.Link{{Rel: opds.RelSubsection, Href: base + "/opds/" + escape(d.Path), Type: opds.TypeNavigation}},
		})
	}
	for _, b := range books {
		var cover *storage.Entry
		if c, ok := covers[stem(b.Name())]; ok {
			cover = &c
		}
		f.Entries = append(f.Entries, s.bookEntry(base, b, cover))
	}
	s.writeFeed(w, f, kind)
}

func (s *Server) commonLinks(base, self, kind string) []opds.Link {
	return []opds.Link{
		{Rel: "self", Href: self, Type: kind},
		{Rel: "start", Href: base + "/opds", Type: opds.TypeNavigation, Title: s.opt.Title},
		{Rel: "search", Href: base + "/opensearch.xml", Type: opds.TypeOpenSearch},
	}
}

func (s *Server) bookEntry(base string, b storage.Entry, cover *storage.Entry) opds.Entry {
	e := ext(b.Name())
	en := opds.Entry{
		Title:   title(b.Name()),
		ID:      "urn:opds-gcs:file:" + b.Path,
		Updated: opds.Time(b.Modified),
		Format:  e,
		Content: &opds.Content{Type: "text", Value: strings.ToUpper(e) + " · " + humanSize(b.Size)},
		Links: []opds.Link{{
			Rel:    opds.RelAcquisition,
			Href:   base + "/files/" + escape(b.Path),
			Type:   bookType(b.Name()),
			Length: strconv.FormatInt(b.Size, 10),
		}},
	}
	if cover != nil {
		href := base + "/files/" + escape(cover.Path)
		t := imageTypes[ext(cover.Name())]
		en.Links = append(en.Links,
			opds.Link{Rel: opds.RelImage, Href: href, Type: t},
			opds.Link{Rel: opds.RelThumbnail, Href: href, Type: t},
		)
	}
	return en
}

func (s *Server) download(w http.ResponseWriter, r *http.Request) {
	p, ok := storage.Clean(r.PathValue("path"))
	if !ok || p == "" || !(s.isBook(p) || imageTypes[ext(p)] != "") {
		http.NotFound(w, r)
		return
	}
	st, err := s.b.Stat(r.Context(), p)
	if err != nil {
		s.fail(w, err)
		return
	}

	ct := imageTypes[ext(p)]
	if ct == "" {
		ct = bookType(p)
		w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(path.Base(p)))
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Last-Modified", st.Modified.UTC().Format(http.TimeFormat))

	offset, length, status := int64(0), st.Size, http.StatusOK
	if rg := r.Header.Get("Range"); rg != "" {
		start, end, ok := parseRange(rg, st.Size)
		if !ok {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", st.Size))
			http.Error(w, "invalid range", http.StatusRequestedRangeNotSatisfiable)
			return
		}
		offset, length, status = start, end-start+1, http.StatusPartialContent
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, st.Size))
	}
	w.Header().Set("Content-Length", strconv.FormatInt(length, 10))

	if r.Method == http.MethodHead {
		w.WriteHeader(status)
		return
	}
	rd, err := s.b.Open(r.Context(), p, offset, length)
	if err != nil {
		s.fail(w, err)
		return
	}
	defer rd.Close()
	w.WriteHeader(status)
	io.Copy(w, rd)
}

// parseRange handles a single "bytes=a-b" range.
func parseRange(h string, size int64) (int64, int64, bool) {
	spec, ok := strings.CutPrefix(h, "bytes=")
	if !ok || strings.Contains(spec, ",") || size == 0 {
		return 0, 0, false
	}
	a, b, ok := strings.Cut(spec, "-")
	if !ok {
		return 0, 0, false
	}
	if a == "" {
		n, err := strconv.ParseInt(b, 10, 64)
		if err != nil || n <= 0 {
			return 0, 0, false
		}
		return max(size-n, 0), size - 1, true
	}
	start, err := strconv.ParseInt(a, 10, 64)
	if err != nil || start < 0 || start >= size {
		return 0, 0, false
	}
	end := size - 1
	if b != "" {
		e, err := strconv.ParseInt(b, 10, 64)
		if err != nil || e < start {
			return 0, 0, false
		}
		end = min(e, size-1)
	}
	return start, end, true
}

func (s *Server) search(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	base := s.base(r)
	f := opds.NewFeed("urn:opds-gcs:search:"+q, "Search: "+q)
	f.Links = s.commonLinks(base, base+"/search?q="+url.QueryEscape(q), opds.TypeAcquisition)

	terms := strings.Fields(strings.ToLower(q))
	if len(terms) > 0 {
		ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
		defer cancel()
		err := s.b.Walk(ctx, func(e storage.Entry) bool {
			if !s.isBook(e.Name()) {
				return true
			}
			lp := strings.ToLower(e.Path)
			for _, t := range terms {
				if !strings.Contains(lp, t) {
					return true
				}
			}
			f.Entries = append(f.Entries, s.bookEntry(base, e, nil))
			return len(f.Entries) < s.opt.SearchMax
		})
		if err != nil {
			s.fail(w, err)
			return
		}
	}
	s.writeFeed(w, f, opds.TypeAcquisition)
}

func (s *Server) openSearch(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", opds.TypeOpenSearch+";charset=utf-8")
	t := html.EscapeString(s.opt.Title)
	fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?>
<OpenSearchDescription xmlns="http://a9.com/-/spec/opensearch/1.1/">
  <ShortName>%s</ShortName>
  <Description>Search %s</Description>
  <InputEncoding>UTF-8</InputEncoding>
  <Url type="%s" template="%s/search?q={searchTerms}"/>
</OpenSearchDescription>
`, t, t, html.EscapeString(opds.TypeAcquisition), html.EscapeString(s.base(r)))
}

// ---- middleware ----

func (s *Server) basicAuth(next http.Handler) http.Handler {
	user, pass := []byte(s.opt.User), []byte(s.opt.Password)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			next.ServeHTTP(w, r)
			return
		}
		u, p, ok := r.BasicAuth()
		if !ok || subtle.ConstantTimeCompare([]byte(u), user) != 1 || subtle.ConstantTimeCompare([]byte(p), pass) != 1 {
			w.Header().Set("WWW-Authenticate", `Basic realm="`+s.opt.Title+`", charset="UTF-8"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	code int
}

func (w *statusWriter) WriteHeader(c int) { w.code = c; w.ResponseWriter.WriteHeader(c) }

func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, code: http.StatusOK}
		next.ServeHTTP(sw, r)
		s.log.Info("request", "method", r.Method, "path", r.URL.Path, "status", sw.code, "dur", time.Since(start))
	})
}
