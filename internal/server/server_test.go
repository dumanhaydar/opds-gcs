package server

import (
	"encoding/xml"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dumanhaydar/opds-gcs/internal/opds"
)

func setup(t *testing.T, opt Options) *httptest.Server {
	t.Helper()
	b := memBackend{
		"Manga/One Piece/Tome 01.cbz": "0123456789",
		"Manga/One Piece/Tome 01.jpg": "img",
		"Novels/Dune.epub":            "epub",
		"Novels/notes.txt":            "ignored",
		"readme.pdf":                  "pdf",
	}
	if opt.Extensions == nil {
		opt.Extensions = []string{"epub", "pdf", "cbz"}
	}
	ts := httptest.NewServer(New(b, opt).Handler())
	t.Cleanup(ts.Close)
	return ts
}

func get(t *testing.T, url string, hdr ...string) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	return res, string(body)
}

func feed(t *testing.T, body string) opds.Feed {
	t.Helper()
	var f opds.Feed
	if err := xml.Unmarshal([]byte(body), &f); err != nil {
		t.Fatalf("invalid xml: %v\n%s", err, body)
	}
	return f
}

func TestRootIsNavigation(t *testing.T) {
	ts := setup(t, Options{Title: "Test"})
	res, body := get(t, ts.URL+"/opds")
	if !strings.Contains(res.Header.Get("Content-Type"), "kind=acquisition") {
		t.Errorf("root holds a book, expected acquisition, got %s", res.Header.Get("Content-Type"))
	}
	f := feed(t, body)
	var titles []string
	for _, e := range f.Entries {
		titles = append(titles, e.Title)
	}
	if got := strings.Join(titles, ","); got != "Manga,Novels,readme" {
		t.Errorf("entries = %s", got)
	}
}

func TestFolderWithCover(t *testing.T) {
	ts := setup(t, Options{})
	_, body := get(t, ts.URL+"/opds/Manga/One%20Piece")
	f := feed(t, body)
	if len(f.Entries) != 1 || f.Entries[0].Title != "Tome 01" {
		t.Fatalf("entries = %+v", f.Entries)
	}
	var acq, img bool
	for _, l := range f.Entries[0].Links {
		acq = acq || (l.Rel == opds.RelAcquisition && l.Type == "application/vnd.comicbook+zip")
		img = img || l.Rel == opds.RelThumbnail
	}
	if !acq || !img {
		t.Errorf("links = %+v", f.Entries[0].Links)
	}
}

func TestExtensionFilter(t *testing.T) {
	ts := setup(t, Options{})
	_, body := get(t, ts.URL+"/opds/Novels")
	if strings.Contains(body, "notes") {
		t.Error("txt should not be listed")
	}
	if res, _ := get(t, ts.URL+"/files/Novels/notes.txt"); res.StatusCode != 404 {
		t.Errorf("txt download status = %d", res.StatusCode)
	}
}

func TestDownloadAndRange(t *testing.T) {
	ts := setup(t, Options{})
	res, body := get(t, ts.URL+"/files/Manga/One%20Piece/Tome%2001.cbz")
	if res.StatusCode != 200 || body != "0123456789" {
		t.Fatalf("status %d body %q", res.StatusCode, body)
	}
	res, body = get(t, ts.URL+"/files/Manga/One%20Piece/Tome%2001.cbz", "Range", "bytes=2-4")
	if res.StatusCode != 206 || body != "234" || res.Header.Get("Content-Range") != "bytes 2-4/10" {
		t.Fatalf("range: status %d body %q cr %q", res.StatusCode, body, res.Header.Get("Content-Range"))
	}
}

func TestTraversal(t *testing.T) {
	ts := setup(t, Options{})
	for _, p := range []string{"/files/../../etc/passwd", "/files/%2e%2e/x.epub"} {
		if res, _ := get(t, ts.URL+p); res.StatusCode == 200 {
			t.Errorf("%s returned 200", p)
		}
	}
}

func TestSearch(t *testing.T) {
	ts := setup(t, Options{})
	_, body := get(t, ts.URL+"/search?q=one+tome")
	f := feed(t, body)
	if len(f.Entries) != 1 || f.Entries[0].Title != "Tome 01" {
		t.Errorf("search = %+v", f.Entries)
	}
}

func TestBasicAuth(t *testing.T) {
	ts := setup(t, Options{User: "u", Password: "p"})
	if res, _ := get(t, ts.URL+"/opds"); res.StatusCode != 401 {
		t.Errorf("no auth: %d", res.StatusCode)
	}
	if res, _ := get(t, ts.URL+"/healthz"); res.StatusCode != 200 {
		t.Errorf("healthz should be public: %d", res.StatusCode)
	}
	req, _ := http.NewRequest("GET", ts.URL+"/opds", nil)
	req.SetBasicAuth("u", "p")
	res, err := http.DefaultClient.Do(req)
	if err != nil || res.StatusCode != 200 {
		t.Errorf("with auth: %v %v", err, res)
	}
}

func TestParseRange(t *testing.T) {
	cases := []struct {
		h          string
		start, end int64
		ok         bool
	}{
		{"bytes=0-", 0, 99, true},
		{"bytes=10-19", 10, 19, true},
		{"bytes=-10", 90, 99, true},
		{"bytes=50-500", 50, 99, true},
		{"bytes=100-", 0, 0, false},
		{"bytes=5-2", 0, 0, false},
		{"bytes=0-1,4-5", 0, 0, false},
		{"items=0-1", 0, 0, false},
	}
	for _, c := range cases {
		s, e, ok := parseRange(c.h, 100)
		if ok != c.ok || (ok && (s != c.start || e != c.end)) {
			t.Errorf("%s: got %d-%d %v", c.h, s, e, ok)
		}
	}
}
