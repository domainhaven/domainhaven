package httpapi

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"regexp"
	"strings"
	"sync"
)

// segmentPattern ist dieselbe Regel wie isSafePath in markdown-pages.js:
// kein führender Punkt, also weder "..", ".git" noch versteckte Dateien.
var segmentPattern = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9_.-]*$`)

const maxPathLength = 200

// pagesDir ist das Verzeichnis, in dem markdown-pages.js "?page=x" sucht.
const pagesDir = "pages"

// safePath wandelt den URL-Pfad in einen Pfad für fs.FS um. ok ist false bei
// allem, was nicht eindeutig eine Datei unterhalb des Wurzelverzeichnisses ist.
func safePath(urlPath string) (name string, ok bool) {
	if urlPath == "/" {
		return "index.html", true
	}
	name = strings.TrimPrefix(urlPath, "/")
	if name == "" || len(name) > maxPathLength {
		return "", false
	}
	for _, segment := range strings.Split(name, "/") {
		if !segmentPattern.MatchString(segment) {
			return "", false
		}
	}
	return name, true
}

// staticFiles liefert die UI aus ui. Markdown-Seiten unter pages/ werden
// zuerst in pages gesucht (generierte Seiten im Datenverzeichnis) und
// überschreiben oder ergänzen so die eingebetteten. pages darf nil sein.
func staticFiles(ui, pages fs.FS) http.Handler {
	cache := uiCache{files: map[string]content{}}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name, ok := safePath(r.URL.Path)
		if !ok {
			http.NotFound(w, r)
			return
		}
		f, generated, err := openFirst(name, ui, pages)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		body, err := io.ReadAll(f)
		if err != nil {
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
			return
		}
		if generated {
			newContent(contentType(name), body).serve(w, r, cacheControl(name))
			return
		}
		cache.get(name, body).serve(w, r, cacheControl(name))
	})
}

// uiCache hält je Datei der Oberfläche Prüfsumme und gzip-Fassung, damit
// beides nur einmal entsteht. Die Zahl der Einträge ist durch die Dateien der
// Oberfläche begrenzt.
type uiCache struct {
	mu    sync.Mutex
	files map[string]content
}

// get liefert den Eintrag zu name. Liefert die Oberfläche einen anderen
// Inhalt als beim letzten Mal (web.WithFooter), entsteht er neu.
func (u *uiCache) get(name string, body []byte) content {
	u.mu.Lock()
	defer u.mu.Unlock()
	c, ok := u.files[name]
	if !ok || !bytes.Equal(c.body, body) {
		c = newContent(contentType(name), body).precompressed()
		u.files[name] = c
	}
	return c
}

// openFirst öffnet name; generated ist true für eine Seite aus pages.
func openFirst(name string, ui, pages fs.FS) (f fs.File, generated bool, err error) {
	if pages != nil && isGeneratedPage(name) {
		f, err = pages.Open(strings.TrimPrefix(name, pagesDir+"/"))
		if err == nil {
			return f, true, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, false, err
		}
	}
	f, err = ui.Open(name)
	return f, false, err
}

// cacheControl: siehe cacheNever und cacheRevalidate.
func cacheControl(name string) string {
	if isGeneratedPage(name) {
		return cacheNever
	}
	return cacheRevalidate
}

// isGeneratedPage begrenzt das Datenverzeichnis auf Markdown direkt unter
// pages/. Skripte, Stile und index.html kommen immer aus dem Binary.
func isGeneratedPage(name string) bool {
	dir, file := path.Split(name)
	return dir == pagesDir+"/" && strings.HasSuffix(file, ".md")
}

// contentType hängt nicht von /etc/mime.types ab, das im Distroless-Image fehlt.
func contentType(name string) string {
	switch path.Ext(name) {
	case ".md":
		return "text/markdown; charset=utf-8"
	case ".html":
		return "text/html; charset=utf-8"
	case ".js":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".json":
		return "application/json"
	case ".png":
		return "image/png"
	case ".woff2":
		return "font/woff2"
	case ".txt":
		return "text/plain; charset=utf-8"
	}
	if t := mime.TypeByExtension(path.Ext(name)); t != "" {
		return t
	}
	return "application/octet-stream"
}
