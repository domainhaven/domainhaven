package httpapi

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/web"
)

// longText ist länger als minCompressBytes und lässt sich gut komprimieren.
var longText = strings.Repeat("a line that repeats\n", 100)

// contentHandler liefert eine Instanz ohne Anmeldung mit je einer Datei
// jeder Art.
func contentHandler(t *testing.T) http.Handler {
	t.Helper()
	domains := make([]model.Domain, 20)
	for i := range domains {
		domains[i] = model.Domain{Name: "example-com.test", Source: model.SourceManual}
	}
	h, err := NewHandler(Options{AllowedHosts: testHosts,
		Store: stubStore{ds: model.Dataset{Domains: domains}}, Auth: NoAuth{},
		UI: fstest.MapFS{
			"index.html":           {Data: []byte("<!doctype html>" + longText)},
			"assets/js/app.js":     {Data: []byte(longText)},
			"assets/js/small.js":   {Data: []byte("// small")},
			"assets/fonts/a.woff2": {Data: []byte("wOF2" + longText)},
		},
		Pages:    fstest.MapFS{"domains.md": {Data: []byte("# Domains\n" + longText)}},
		Calendar: longCalendar{&fakeCalendar{token: calendarTestToken}},
		Logger:   slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// longCalendar liefert einen Feed, der lang genug zum Komprimieren ist.
type longCalendar struct{ *fakeCalendar }

func (longCalendar) Feed(context.Context) ([]byte, error) { return []byte(longText), nil }

func getWith(h http.Handler, path string, header map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "http://domainhaven.test"+path, nil)
	for name, value := range header {
		req.Header.Set(name, value)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func gunzip(t *testing.T, body io.Reader) string {
	t.Helper()
	zr, err := gzip.NewReader(body)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	return string(plain)
}

var textPaths = []string{"/", "/assets/js/app.js", "/pages/domains.md", "/api/domains", "/calendar.ics"}

func TestTextIsCompressedWhenTheClientAcceptsIt(t *testing.T) {
	t.Parallel()
	for _, path := range textPaths {
		t.Run(path, func(t *testing.T) {
			// Arrange
			h := contentHandler(t)

			// Act
			plain := getWith(h, path, nil)
			packed := getWith(h, path, map[string]string{"Accept-Encoding": "gzip, br"})

			// Assert
			if plain.Code != http.StatusOK || plain.Header().Get("Content-Encoding") != "" {
				t.Fatalf("plain: status = %d, header = %v", plain.Code, plain.Header())
			}
			if packed.Code != http.StatusOK || packed.Header().Get("Content-Encoding") != "gzip" {
				t.Fatalf("gzip: status = %d, header = %v", packed.Code, packed.Header())
			}
			if packed.Body.Len() >= plain.Body.Len() {
				t.Errorf("gzip = %d bytes, plain = %d", packed.Body.Len(), plain.Body.Len())
			}
			if got := gunzip(t, packed.Body); got != plain.Body.String() {
				t.Errorf("unpacked body differs: %q", got)
			}
			for _, rec := range []*httptest.ResponseRecorder{plain, packed} {
				if rec.Header().Get("Vary") != "Accept-Encoding" {
					t.Errorf("Vary = %q", rec.Header().Get("Vary"))
				}
			}
			if a, b := plain.Header().Get("ETag"), packed.Header().Get("ETag"); a == "" || a == b {
				t.Errorf("ETag plain = %q, gzip = %q; want two different ones", a, b)
			}
		})
	}
}

func TestFontsAndSmallFilesAreNotCompressed(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"/assets/fonts/a.woff2", "/assets/js/small.js"} {
		t.Run(path, func(t *testing.T) {
			// Act
			rec := getWith(contentHandler(t), path, map[string]string{"Accept-Encoding": "gzip"})

			// Assert
			if rec.Code != http.StatusOK || rec.Header().Get("Content-Encoding") != "" || rec.Header().Get("ETag") == "" {
				t.Errorf("status = %d, header = %v", rec.Code, rec.Header())
			}
		})
	}
}

func TestKnownETagIsAnsweredWith304(t *testing.T) {
	t.Parallel()
	for _, path := range append([]string{"/assets/fonts/a.woff2"}, textPaths...) {
		for _, encoding := range []string{"", "gzip"} {
			t.Run(path+" "+encoding, func(t *testing.T) {
				// Arrange
				h := contentHandler(t)
				first := getWith(h, path, map[string]string{"Accept-Encoding": encoding})
				tag := first.Header().Get("ETag")

				// Act
				again := getWith(h, path, map[string]string{"Accept-Encoding": encoding, "If-None-Match": `"other", W/` + tag})
				changed := getWith(h, path, map[string]string{"Accept-Encoding": encoding, "If-None-Match": `"other"`})

				// Assert
				if again.Code != http.StatusNotModified || again.Body.Len() != 0 {
					t.Fatalf("status = %d, %d bytes; want 304 without a body", again.Code, again.Body.Len())
				}
				for _, name := range []string{"ETag", "Cache-Control", "Vary", "Content-Security-Policy", "X-Content-Type-Options"} {
					if got, want := again.Header().Get(name), first.Header().Get(name); got != want {
						t.Errorf("%s on 304 = %q, want %q", name, got, want)
					}
				}
				if again.Header().Get("Content-Encoding") != "" {
					t.Error("304 carries Content-Encoding")
				}
				if changed.Code != http.StatusOK {
					t.Errorf("other ETag: status = %d, want 200", changed.Code)
				}
			})
		}
	}
}

func TestA304NeedsTheSameSignInAsTheContent(t *testing.T) {
	t.Parallel()
	// Arrange
	f := newFixture(t, stubStore{}, nil)
	for _, path := range []string{"/", "/api/domains"} {
		tag := f.get(path, true).Header().Get("ETag")

		// Act
		rec := getWith(f.handler, path, map[string]string{"If-None-Match": tag})

		// Assert
		if tag == "" || rec.Code != http.StatusUnauthorized || rec.Header().Get("ETag") != "" {
			t.Errorf("%s: tag = %q, status = %d, header = %v", path, tag, rec.Code, rec.Header())
		}
	}
}

func TestSecretsAreSentUncompressedWithoutETag(t *testing.T) {
	t.Parallel()
	// Act
	rec := getWith(contentHandler(t), "/api/calendar", map[string]string{"Accept-Encoding": "gzip"})

	// Assert
	h := rec.Header()
	if rec.Code != http.StatusOK || h.Get("Content-Encoding") != "" || h.Get("ETag") != "" || h.Get("Cache-Control") != "no-store" {
		t.Errorf("status = %d, header = %v", rec.Code, h)
	}
}

func TestETagFollowsTheContentOfAUIFile(t *testing.T) {
	t.Parallel()
	// Arrange
	files := fstest.MapFS{"footer.md": {Data: []byte("one")}}
	h := staticFiles(files, nil)
	first := getWith(h, "/footer.md", nil)

	// Act
	files["footer.md"] = &fstest.MapFile{Data: []byte("two")}
	second := getWith(h, "/footer.md", map[string]string{"If-None-Match": first.Header().Get("ETag")})

	// Assert
	if second.Code != http.StatusOK || second.Body.String() != "two" {
		t.Errorf("status = %d, body = %q", second.Code, second.Body.String())
	}
}

func TestRangeOfACompressedFileIsPartOfTheCompressedBytes(t *testing.T) {
	t.Parallel()
	// Arrange
	h := contentHandler(t)
	whole := getWith(h, "/assets/js/app.js", map[string]string{"Accept-Encoding": "gzip"}).Body.Bytes()

	// Act
	rec := getWith(h, "/assets/js/app.js", map[string]string{"Accept-Encoding": "gzip", "Range": "bytes=2-9"})

	// Assert
	if rec.Code != http.StatusPartialContent || !bytes.Equal(rec.Body.Bytes(), whole[2:10]) || rec.Header().Get("Content-Length") != "8" {
		t.Errorf("status = %d, body = %x, header = %v", rec.Code, rec.Body.Bytes(), rec.Header())
	}
}

func TestAcceptsGzip(t *testing.T) {
	t.Parallel()
	cases := map[string]bool{
		"":                    false,
		"gzip":                true,
		"br, GZIP ; q=0.5":    true,
		"gzip;q=0":            false,
		"gzip;q=0.0, *":       false,
		"*;q=0, gzip":         true,
		"*":                   true,
		"*;q=0":               false,
		"br":                  false,
		"gzip;q=not-a-number": false,
		"gzip;level=1":        true,
	}
	for header, want := range cases {
		// Arrange
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.Header.Set("Accept-Encoding", header)

		// Act
		got := acceptsGzip(r)

		// Assert
		if got != want {
			t.Errorf("acceptsGzip(%q) = %v, want %v", header, got, want)
		}
	}
}

func TestServeJSONHidesEncodingErrors(t *testing.T) {
	t.Parallel()
	// Arrange
	logs := &strings.Builder{}
	rec := httptest.NewRecorder()

	// Act
	serveJSON(rec, httptest.NewRequest(http.MethodGet, "/api/x", nil), slog.New(slog.NewTextHandler(logs, nil)), failingJSON{})

	// Assert
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "boom") || !strings.Contains(logs.String(), "boom") {
		t.Errorf("status = %d, body = %q, log = %q", rec.Code, rec.Body.String(), logs)
	}
}

type failingJSON struct{}

func (failingJSON) MarshalJSON() ([]byte, error) { return nil, errors.New("boom") }

// Das Budget aus docs/architecture.md, "Transfer size": was die Oberfläche
// selbst beim ersten Aufruf überträgt, ohne Schriften und ohne den Bestand.
const uiBudgetBytes = 110 << 10

// uiScript findet, was index.html lädt.
var uiScript = regexp.MustCompile(`(?:src|href)="([^"]+)"`)

func TestFirstPageViewStaysWithinTheByteBudget(t *testing.T) {
	t.Parallel()
	// Arrange
	h := staticFiles(web.FS(), nil)
	index := getWith(h, "/", nil).Body.String()
	paths := []string{"/", "/header.md", "/footer.md", "/menu.json", "/assets/img/mark-on-dark.svg",
		"/lib/markdown-pages/assets/vendor/showdown/showdown.min.js",
		"/lib/markdown-pages/assets/vendor/dompurify/purify.min.js",
		"/lib/markdown-pages/assets/vendor/showdown-forms/showdown-forms.js",
	}
	for _, m := range uiScript.FindAllStringSubmatch(index, -1) {
		paths = append(paths, "/"+m[1])
	}

	// Act
	total := 0
	for _, path := range paths {
		rec := getWith(h, path, map[string]string{"Accept-Encoding": "gzip"})
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d", path, rec.Code)
		}
		total += rec.Body.Len()
	}

	// Assert
	t.Logf("%d files, %d bytes", len(paths), total)
	if total > uiBudgetBytes {
		t.Errorf("first page view = %d bytes compressed, budget %d; see docs/architecture.md, Transfer size", total, uiBudgetBytes)
	}
}
