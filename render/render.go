// Package render erzeugt aus dem Datenbestand die Markdown-Seiten unter
// <data>/pages/. Alle Werte von außen (Registrar, RDAP, Konfiguration)
// werden vorher maskiert, sodass sie nur als Text erscheinen.
package render

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/store"
)

// Namen der erzeugten Seiten (ohne .md), wie markdown-pages.js sie mit
// ?page=<name> lädt.
const (
	PageOverview      = "overview"
	PageDomains       = "domains"
	PageRegistrars    = "registrars"
	PageDeadlines     = "deadlines"
	PageManual        = "manual"
	PageStats         = "stats"
	PageAddDomain     = "add-domain" // hängt nicht vom Bestand ab, siehe static.go
	accountPagePrefix = "account-"
	// updatedPage enthält nur den Text "updated …"; updated.js setzt ihn in
	// die Befehlszeile jeder Seite. Stünde die Zeit in den Seiten selbst,
	// würde sich jede Seite bei jedem Publish ändern.
	updatedPage = "updated"
)

// SoonDays ist die Grenze, ab der eine Frist als bald gilt.
const SoonDays = 30

// accountID entspricht der Prüfung in config; nur solche IDs werden zu
// Dateinamen und Links.
var accountID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// Renderer schreibt die Seiten nach Dir. Now bestimmt die Resttage.
type Renderer struct {
	Dir    string
	Now    func() time.Time
	Logger *slog.Logger // optional: ohne ihn keine DEBUG-Zeilen
	// Contacts liefert Kontakte und Nameserver für die Detailseiten; optional
	Contacts store.ContactStore
}

// Publish implementiert sync.Publisher: Es schreibt die Seiten, deren Inhalt
// sich geändert hat, jede atomar, und entfernt Seiten von Konten und Domains,
// die es nicht mehr gibt. Ändert sich nichts, schreibt es keine Datei.
func (r Renderer) Publish(ctx context.Context, ds model.Dataset) error {
	start := time.Now()
	if err := os.MkdirAll(r.Dir, 0o750); err != nil {
		return fmt.Errorf("pages directory: %w", err)
	}
	now := r.now()
	pages := PagesWithContacts(ds, r.contacts(ctx), now)
	var errs []error
	written := 0
	for name, content := range pages {
		changed, err := store.WriteFileIfChanged(r.path(name), content)
		if err != nil {
			errs = append(errs, fmt.Errorf("write %s.md: %w", name, err))
			continue
		}
		if changed {
			written++
		}
	}
	removed, err := r.removeStale(pages)
	errs = append(errs, err)
	if written+removed > 0 || !r.hasUpdated() {
		if err := store.WriteFileAtomic(r.path(updatedPage), updatedText(now)); err != nil {
			errs = append(errs, fmt.Errorf("write %s.md: %w", updatedPage, err))
		}
	}
	if r.Logger != nil && r.Logger.Enabled(ctx, slog.LevelDebug) {
		// Detailseiten nur zählen, sonst wächst die Zeile mit dem Bestand
		var names []string
		details := 0
		for _, name := range slices.Sorted(maps.Keys(pages)) {
			if strings.HasPrefix(name, domainPagePrefix) {
				details++
				continue
			}
			names = append(names, name)
		}
		r.Logger.Debug("pages rendered", "pages", names, "detail_pages", details, "count", len(pages), "written", written, "removed", removed, "domains", len(ds.Domains),
			"duration_ms", float64(time.Since(start).Microseconds())/1000)
	}
	return errors.Join(errs...)
}

func (r Renderer) path(page string) string { return filepath.Join(r.Dir, page+".md") }

// hasUpdated: Fehlt die Zeitangabe, etwa nach einem Abbruch, wird sie auch
// ohne geänderte Seite geschrieben.
func (r Renderer) hasUpdated() bool {
	_, err := os.Lstat(r.path(updatedPage))
	return err == nil
}

// updatedText ist reiner Text ohne Markdown.
func updatedText(now time.Time) []byte {
	return []byte(fmt.Sprintf(msg.Updated, dateTime(&now)) + "\n")
}

func (r Renderer) removeStale(pages map[string][]byte) (removed int, err error) {
	entries, err := os.ReadDir(r.Dir)
	if err != nil {
		return 0, fmt.Errorf("list pages: %w", err)
	}
	var errs []error
	for _, e := range entries {
		name, isMD := strings.CutSuffix(e.Name(), ".md")
		generated := strings.HasPrefix(name, accountPagePrefix) || strings.HasPrefix(name, domainPagePrefix)
		if !isMD || !generated || !e.Type().IsRegular() {
			continue
		}
		if _, current := pages[name]; current {
			continue
		}
		if err := os.Remove(filepath.Join(r.Dir, e.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, fmt.Errorf("remove %s: %w", e.Name(), err))
			continue
		}
		removed++
	}
	return removed, errors.Join(errs...)
}

// contacts lädt den Kontakt-Cache. Ohne ihn zeigen die Detailseiten
// "not checked yet"; die übrigen Seiten hängen nicht davon ab.
func (r Renderer) contacts(ctx context.Context) map[string]model.ContactRecord {
	if r.Contacts == nil {
		return nil
	}
	c, err := r.Contacts.LoadContacts(ctx)
	if err != nil {
		if r.Logger != nil {
			r.Logger.Warn("contacts cache unreadable, detail pages without contacts", "err", err)
		}
		return nil
	}
	return c.Domains
}

func (r Renderer) now() time.Time {
	if r.Now != nil {
		return r.Now().UTC()
	}
	return time.Now().UTC()
}

// Text maskiert s für Markdown und HTML. Buchstaben, Ziffern und
// Leerzeichen bleiben stehen; jedes andere ASCII-Zeichen wird zur
// numerischen HTML-Entität. So kann ein Wert weder Markdown-Syntax (Links,
// Tabellen, Hervorhebung, Emoji-Kürzel) noch HTML erzeugen. Steuer- und
// Formatzeichen (etwa Bidi-Overrides) und Zeilenumbrüche entfallen.
func Text(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			b.WriteByte(' ')
		case unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r) || r == unicode.ReplacementChar:
		case r == ' ' || (r < 0x80 && (unicode.IsLetter(r) || unicode.IsDigit(r))):
			b.WriteRune(r)
		case r < 0x80:
			fmt.Fprintf(&b, "&#%d;", r)
		case unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r):
			b.WriteRune(r)
		default:
			fmt.Fprintf(&b, "&#%d;", r)
		}
	}
	if b.Len() == 0 {
		return "–"
	}
	return b.String()
}
