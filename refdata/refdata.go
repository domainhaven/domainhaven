// Package refdata lädt selten geänderte Referenzdateien wie den
// RDAP-Bootstrap der IANA und die Public Suffix List. Jede Datei hat eine
// feste HTTPS-URL, wird höchstens einmal je MaxAge neu geladen und im
// Datenverzeichnis zwischengespeichert. Ist die Quelle nicht erreichbar,
// gilt die zuletzt geladene Fassung weiter.
package refdata

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/domainhaven/domainhaven/store"
)

// RetryInterval ist der Mindestabstand zwischen zwei Ladeversuchen nach
// einem Fehler, damit eine ausgefallene Quelle nicht bei jeder Anfrage
// erneut gefragt wird.
const RetryInterval = 5 * time.Minute

// ErrUnavailable meldet, dass weder eine aktuelle noch eine frühere Fassung
// vorliegt.
var ErrUnavailable = errors.New("reference data not available")

// Source beschreibt eine Referenzdatei.
type Source struct {
	Name    string        // für Logs und Fehler, etwa "RDAP bootstrap"
	URL     string        // feste HTTPS-URL, nie aus Benutzereingaben
	Path    string        // Cache-Datei; leer heißt kein Cache auf der Platte
	MaxAge  time.Duration // danach wird neu geladen
	MaxSize int64         // größere Antworten sind ein Fehler
}

// Cache hält den geparsten Inhalt einer Source.
type Cache[T any] struct {
	src    Source
	parse  func([]byte) (T, error)
	client *http.Client
	log    *slog.Logger
	now    func() time.Time

	mu       sync.Mutex
	value    T
	loaded   time.Time // Stand des Inhalts; null, solange keiner vorliegt
	diskRead bool
	lastTry  time.Time
	lastErr  error
}

// New liefert einen Cache. client sollte nur den Host der URL zulassen.
func New[T any](src Source, parse func([]byte) (T, error), client *http.Client, log *slog.Logger, now func() time.Time) *Cache[T] {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if now == nil {
		now = time.Now
	}
	return &Cache[T]{src: src, parse: parse, client: client, log: log, now: now}
}

// Get liefert den Inhalt. Er wird geladen, wenn keiner vorliegt oder er
// älter als MaxAge ist. Schlägt das Laden fehl, kommt die frühere Fassung
// zurück; nur ohne jede Fassung ist das Ergebnis ein Fehler.
func (c *Cache[T]) Get(ctx context.Context) (T, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()

	if !c.diskRead {
		c.diskRead = true
		c.readDisk()
	}
	have := !c.loaded.IsZero()
	if have && now.Sub(c.loaded) < c.src.MaxAge {
		c.log.Debug("reference data from cache", "source", c.src.Name, "age", now.Sub(c.loaded).Round(time.Second).String())
		return c.value, nil
	}
	if !c.lastTry.IsZero() && now.Sub(c.lastTry) < RetryInterval {
		if have {
			return c.value, nil
		}
		var zero T
		return zero, fmt.Errorf("%w: %s: %w", ErrUnavailable, c.src.Name, c.lastErr)
	}

	c.lastTry = now
	value, data, err := c.fetch(ctx)
	if err != nil {
		c.lastErr = err
		if have {
			c.log.Warn("reference data refresh failed, using the previous copy", "source", c.src.Name, "err", err)
			return c.value, nil
		}
		var zero T
		return zero, fmt.Errorf("%w: %s: %w", ErrUnavailable, c.src.Name, err)
	}
	c.log.Debug("reference data downloaded", "source", c.src.Name, "url", c.src.URL, "bytes", len(data))
	c.value, c.loaded, c.lastErr = value, now, nil
	c.writeDisk(data)
	return value, nil
}

func (c *Cache[T]) readDisk() {
	if c.src.Path == "" {
		return
	}
	info, err := os.Stat(c.src.Path)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			c.log.Warn("reference data cache unreadable", "source", c.src.Name, "err", err)
		}
		return
	}
	if info.Size() > c.src.MaxSize {
		c.log.Warn("reference data cache too large, ignored", "source", c.src.Name)
		return
	}
	data, err := os.ReadFile(c.src.Path)
	if err != nil {
		c.log.Warn("reference data cache unreadable", "source", c.src.Name, "err", err)
		return
	}
	value, err := c.parse(data)
	if err != nil {
		c.log.Warn("reference data cache invalid, ignored", "source", c.src.Name, "err", err)
		return
	}
	// Das Alter zählt ab dem letzten Laden, also ab der Änderungszeit der Datei
	c.value, c.loaded = value, info.ModTime()
}

func (c *Cache[T]) writeDisk(data []byte) {
	if c.src.Path == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(c.src.Path), 0o750); err != nil {
		c.log.Warn("reference data cache not written", "source", c.src.Name, "err", err)
		return
	}
	if err := store.WriteFileAtomic(c.src.Path, data); err != nil {
		c.log.Warn("reference data cache not written", "source", c.src.Name, "err", err)
	}
}

func (c *Cache[T]) fetch(ctx context.Context) (T, []byte, error) {
	var zero T
	// Bricht der Aufrufer ab (etwa der Browser), soll das Laden trotzdem zu Ende
	// laufen, sonst sperrt RetryInterval die Quelle unnötig; der Client hat ein eigenes Timeout
	ctx = context.WithoutCancel(ctx)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.src.URL, nil)
	if err != nil {
		return zero, nil, err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return zero, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return zero, nil, fmt.Errorf("unexpected status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, c.src.MaxSize+1))
	if err != nil {
		return zero, nil, err
	}
	if int64(len(data)) > c.src.MaxSize {
		return zero, nil, fmt.Errorf("response larger than %d bytes", c.src.MaxSize)
	}
	value, err := c.parse(data)
	if err != nil {
		return zero, nil, err
	}
	return value, data, nil
}
