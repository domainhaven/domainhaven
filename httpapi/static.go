package httpapi

import (
	"errors"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"regexp"
	"strings"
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
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name, ok := safePath(r.URL.Path)
		if !ok {
			http.NotFound(w, r)
			return
		}
		f, err := openFirst(name, ui, pages)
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
		content, ok := f.(io.ReadSeeker)
		if !ok {
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", contentType(name))
		w.Header().Set("Cache-Control", cacheControl(name))
		http.ServeContent(w, r, name, info.ModTime(), content)
	})
}

func openFirst(name string, ui, pages fs.FS) (fs.File, error) {
	if pages != nil && isGeneratedPage(name) {
		f, err := pages.Open(strings.TrimPrefix(name, pagesDir+"/"))
		if err == nil {
			return f, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	return ui.Open(name)
}

// cacheControl: Seiten unter pages/ enthalten den Bestand, Notizen und
// Kontaktdaten aus RDAP und sollen nicht im Cache des Browsers auf der
// Platte liegen. Skripte, Stile und Schriften fragt der Browser nur nach.
func cacheControl(name string) string {
	if isGeneratedPage(name) {
		return "no-store"
	}
	return "no-cache"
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
