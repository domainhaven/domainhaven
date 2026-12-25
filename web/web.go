// Package web enthält die Oberfläche (markdown-pages.js und Markdown-Seiten),
// eingebettet in das Binary. header.md, menu.json, footer.md und pages/add-domain.md
// kommen aus render, damit alle Texte dort stehen.
package web

import (
	"bytes"
	"embed"
	"errors"
	"io/fs"
	"path"
	"slices"
	"time"

	"github.com/domainhaven/domainhaven/render"
)

//go:embed index.html 404.md pages assets lib
var files embed.FS

// FS liefert die Dateien der Oberfläche mit index.html an der Wurzel.
func FS() fs.FS {
	var ui fs.FS = files
	ui = overlay{base: ui, name: headerFile, content: render.HeaderPage}
	ui = overlay{base: ui, name: menuFile, content: render.MenuPage}
	ui = overlay{base: ui, name: footerFile, content: render.FooterPage}
	return overlay{base: ui, name: addDomainFile, content: render.AddDomainPage}
}

// Kopfzeile mit Menü und Fußleiste, die markdown-pages.js auf jeder Seite zeigt, und die
// Seite "Add domain".
const (
	headerFile    = "header.md"
	menuFile      = "menu.json"
	footerFile    = "footer.md"
	addDomainFile = "pages/" + render.PageAddDomain + ".md"
)

// WithHeaderNote liefert base mit note am Ende der Kopfzeile. note ist HTML
// und darf keine Daten von außen enthalten.
func WithHeaderNote(base fs.FS, note string) (fs.FS, error) {
	return withAppended(base, headerFile, func() string { return note })
}

// WithFooter liefert base mit dem Ergebnis von lines am Ende der Fußleiste.
// lines läuft bei jedem Abruf von footer.md neu, damit etwa ein neu
// bekanntes Update ohne Neustart erscheint. Das Ergebnis ist HTML; Daten von
// außen müssen darin maskiert sein.
func WithFooter(base fs.FS, lines func() string) (fs.FS, error) {
	return withAppended(base, footerFile, lines)
}

// withAppended setzt extra vor das letzte </div> der Datei name.
func withAppended(base fs.FS, name string, extra func() string) (fs.FS, error) {
	content, err := fs.ReadFile(base, name)
	if err != nil {
		return nil, err
	}
	end := bytes.LastIndex(content, []byte("</div>"))
	if end < 0 {
		return nil, errors.New("web: " + name + " has no closing </div>")
	}
	head, tail := content[:end], content[end:]
	return overlay{base: base, name: name, content: func() []byte {
		return slices.Concat(head, []byte(extra()+"\n"), tail)
	}}, nil
}

// overlay ersetzt eine Datei von base durch das, was content liefert.
type overlay struct {
	base    fs.FS
	name    string
	content func() []byte
}

func (o overlay) Open(name string) (fs.File, error) {
	if name != o.name {
		return o.base.Open(name)
	}
	return memFile{Reader: bytes.NewReader(o.content()), name: path.Base(name)}, nil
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
