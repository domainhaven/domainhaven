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

// Publish implementiert sync.Publisher: Es schreibt alle Seiten atomar und
// entfernt Seiten von Konten, die es nicht mehr gibt.
func (r Renderer) Publish(ctx context.Context, ds model.Dataset) error {
	start := time.Now()
	if err := os.MkdirAll(r.Dir, 0o750); err != nil {
		return fmt.Errorf("pages directory: %w", err)
	}
	pages := PagesWithContacts(ds, r.contacts(ctx), r.now())
	var errs []error
	for name, content := range pages {
		if err := store.WriteFileAtomic(filepath.Join(r.Dir, name+".md"), content); err != nil {
			errs = append(errs, fmt.Errorf("write %s.md: %w", name, err))
		}
	}
	errs = append(errs, r.removeStale(pages))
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
		r.Logger.Debug("pages rendered", "pages", names, "detail_pages", details, "count", len(pages), "domains", len(ds.Domains),
			"duration_ms", float64(time.Since(start).Microseconds())/1000)
	}
	return errors.Join(errs...)
}

func (r Renderer) removeStale(pages map[string][]byte) error {
	entries, err := os.ReadDir(r.Dir)
	if err != nil {
		return fmt.Errorf("list pages: %w", err)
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
		}
	}
	return errors.Join(errs...)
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
