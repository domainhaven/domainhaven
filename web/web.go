// Package web enthält die Oberfläche (markdown-pages.js und Markdown-Seiten),
// eingebettet in das Binary.
package web

import (
	"bytes"
	"embed"
	"errors"
	"io/fs"
	"path"
	"slices"
	"time"
)

//go:embed index.html header.md footer.md menu.json pages assets lib
var files embed.FS

// FS liefert die eingebetteten Dateien mit index.html an der Wurzel.
func FS() fs.FS { return files }

// headerFile ist die Kopfzeile, die markdown-pages.js auf jeder Seite zeigt.
const headerFile = "header.md"

// WithHeaderNote liefert base mit note am Ende der Kopfzeile. note ist HTML
// und darf keine Daten von außen enthalten.
func WithHeaderNote(base fs.FS, note string) (fs.FS, error) {
	header, err := fs.ReadFile(base, headerFile)
	if err != nil {
		return nil, err
	}
	end := bytes.LastIndex(header, []byte("</div>"))
	if end < 0 {
		return nil, errors.New("web: " + headerFile + " has no closing </div>")
	}
	content := slices.Concat(header[:end], []byte(note+"\n"), header[end:])
	return overlay{base: base, name: headerFile, content: content}, nil
}

// overlay ersetzt eine Datei von base durch content.
type overlay struct {
	base    fs.FS
	name    string
	content []byte
}

func (o overlay) Open(name string) (fs.File, error) {
	if name != o.name {
		return o.base.Open(name)
	}
	return memFile{Reader: bytes.NewReader(o.content), name: path.Base(name)}, nil
}

// memFile ist eine Datei im Speicher; bytes.Reader liefert Read und Seek,
// die http.ServeContent braucht.
// Size kommt von bytes.Reader und ist die ganze Länge, unabhängig vom Lesestand.
type memFile struct {
	*bytes.Reader
	name string
}

func (f memFile) Stat() (fs.FileInfo, error) { return f, nil }
func (memFile) Close() error                 { return nil }
func (f memFile) Name() string               { return f.name }
func (memFile) Mode() fs.FileMode            { return 0o444 }
func (memFile) ModTime() time.Time           { return time.Time{} }
func (memFile) IsDir() bool                  { return false }
func (memFile) Sys() any                     { return nil }
