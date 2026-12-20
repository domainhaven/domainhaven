package update

import (
	"context"
	"encoding/json"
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

	"github.com/domainhaven/domainhaven/logsafe"
	"github.com/domainhaven/domainhaven/store"
)

// LatestURL fragt die öffentliche Releases-API nach dem neuesten Release.
// GitHub liefert dort weder Entwürfe noch Vorabversionen.
const LatestURL = "https://api.github.com/repos/domainhaven/domainhaven/releases/latest"

// APIHost ist der einzige Host, den der HTTP-Client erreichen darf.
const APIHost = "api.github.com"

// Abstände der Abfragen: einmal am Tag; nach einem Fehler frühestens nach
// einer Stunde wieder, damit ein Ausfall bei GitHub nichts aufstaut.
const (
	DefaultInterval = 24 * time.Hour
	RetryInterval   = time.Hour
	maxResponseBody = 1 << 20
)

// Release ist eine veröffentlichte Version.
type Release struct {
	Version string // geprüft, ohne "v"
	URL     string // Release-Notes auf GitHub
}

// state ist der Inhalt der Cache-Datei. Sie überlebt Neustarts, damit ein
// Container, der oft neu startet, GitHub trotzdem nur einmal am Tag fragt.
type state struct {
	// CheckedAt ist die letzte erfolgreiche Abfrage
	CheckedAt time.Time `json:"checked_at,omitzero"`
	// TriedAt ist der letzte Versuch, auch ein gescheiterter
	TriedAt time.Time `json:"tried_at,omitzero"`
	// ETag der letzten Antwort; eine Antwort 304 zählt bei GitHub nicht
	// gegen das Limit
	ETag string `json:"etag,omitempty"`
	// Latest ist die neueste Version; leer, solange es kein Release gibt
	Latest string `json:"latest,omitempty"`
	// Notified ist die letzte Version, zu der eine Benachrichtigung ging
	Notified string `json:"notified,omitempty"`
	// Sec ist der Stand der Sicherheitsabfrage; nil ohne
	Sec *securityState `json:"security,omitempty"`
}

// Checker fragt GitHub nach dem neuesten Release und merkt sich das
// Ergebnis. Er gehört zu einem Release-Build; für edge und dev gibt es
// keinen Checker (docs/releases.md).
type Checker struct {
	// Current ist die laufende Version; Pflicht
	Current Version
	// UserAgent identifiziert das Programm, ohne Daten der Instanz
	UserAgent string
	// Client ist der HTTP-Client mit Timeout; Pflicht
	Client *http.Client
	// URL ist die API-Adresse; leer heißt LatestURL
	URL string
	// Path ist die Cache-Datei; leer heißt nur im Speicher
	Path     string
	Interval time.Duration
	// VersionCheck meldet eine neuere Version: Available und OnNew. Ohne
	// bleibt releases/latest trotzdem die Grundlage für "behoben in" der
	// Sicherheitsabfrage, aber kein Hinweis und keine Benachrichtigung.
	VersionCheck bool
	// OnNew wird einmal je neuerer Version aufgerufen; optional. Ein Fehler
	// lässt die Version offen, der nächste Lauf versucht es noch einmal.
	OnNew func(ctx context.Context, r Release) error
	// SecurityCheck fragt bei jeder Abfrage auch die Advisories des Repositorys
	// ab, liest die Funde aus dem Image (SBOMDir) und die Funde des neuesten
	// Releases aus dessen Notizen
	SecurityCheck bool
	// SBOMDir ist das Verzeichnis mit ScanFile und SBOMFile; leer heißt keine
	// Funde im Image
	SBOMDir string
	// APIBase ersetzt in Tests die Wurzel der API für die Sicherheitsabfrage;
	// leer heißt APIBase
	APIBase string
	// OnSecurity wird mit neuen Befunden aufgerufen, je Kennung einmal;
	// optional. Ein Fehler lässt sie offen.
	OnSecurity func(ctx context.Context, n []Notice) error
	Logger     *slog.Logger
	Now        func() time.Time

	mu       sync.Mutex
	st       state
	loaded   bool
	failures int
}

// Available liefert das neueste Release, wenn es neuer als die laufende
// Version ist. Bei gleicher oder älterer Version, ohne Release, vor der
// ersten Abfrage oder ohne VersionCheck ist ok false.
func (c *Checker) Available() (r Release, ok bool) {
	if c == nil || !c.VersionCheck {
		return Release{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.newer(c.st.Latest)
}

func (c *Checker) newer(latest string) (Release, bool) {
	v, ok := ParseVersion(latest)
	if !ok || v.Compare(c.Current) <= 0 {
		return Release{}, false
	}
	return Release{Version: v.String(), URL: ReleaseURL(v.String())}, true
}

// Run fragt GitHub, sobald die letzte Abfrage älter als Interval ist, und
// wartet dann bis zur nächsten. Es endet mit ctx.
func (c *Checker) Run(ctx context.Context) {
	for {
		wait := c.nextIn()
		if wait > 0 {
			t := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				t.Stop()
				return
			case <-t.C:
			}
		}
		if ctx.Err() != nil {
			return
		}
		c.Check(ctx)
	}
}

// nextIn ist die Zeit bis zur nächsten fälligen Abfrage.
func (c *Checker) nextIn() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.load()
	now := c.now()
	due := c.st.CheckedAt.Add(c.interval())
	if retry := c.st.TriedAt.Add(RetryInterval); retry.After(due) {
		due = retry
	}
	return due.Sub(now)
}

// Check fragt GitHub einmal. Fehler stehen nur im Log: die Oberfläche zeigt
// dann einfach keinen Hinweis.
func (c *Checker) Check(ctx context.Context) {
	c.mu.Lock()
	c.load()
	etag := c.st.ETag
	// Die Funde des neuesten Releases stehen nur in der vollen Antwort: fehlen sie
	// im Cache, wird ohne ETag gefragt
	if c.SecurityCheck && c.st.Latest != "" && (c.st.Sec == nil || c.st.Sec.For != c.Current.String() || c.st.Sec.LatestFor != c.st.Latest) {
		etag = ""
	}
	c.st.TriedAt = c.now()
	c.save()
	c.mu.Unlock()

	latest, newETag, err := c.fetch(ctx, etag)

	c.mu.Lock()
	if err != nil {
		c.failures++
		level := slog.LevelDebug
		if c.failures == 1 {
			level = slog.LevelWarn
		}
		c.logger().Log(ctx, level, "update check failed; trying again later", "err", logsafe.Err(err),
			"retry_in", RetryInterval.String())
		c.mu.Unlock()
		return
	}
	c.failures = 0
	if latest != nil {
		c.st.Latest = latest.version
		c.st.ETag = newETag
		if c.SecurityCheck {
			s := c.sec()
			s.LatestKeys, s.LatestFound, s.LatestFor = latest.keys, latest.hasKeys, latest.version
		}
	}
	c.st.CheckedAt = c.now()
	c.save()
	known := c.st.Latest
	r, isNewer := c.newer(known)
	isNewer = isNewer && c.VersionCheck
	notify := isNewer && c.OnNew != nil && c.st.Notified != r.Version
	c.mu.Unlock()

	if isNewer {
		c.logger().Info("update available", "latest", r.Version, "url", r.URL)
	} else {
		c.logger().Debug("update check done; no newer release", "current", c.Current.String(), "latest", known)
	}
	if c.SecurityCheck {
		c.checkSecurity(ctx)
		c.notifySecurity(ctx)
	}
	if !notify {
		return
	}
	if err := c.OnNew(ctx, r); err != nil {
		c.logger().Warn("update notification not sent; trying again at the next check", "version", logsafe.String(r.Version), "err", logsafe.Err(err))
		return
	}
	c.mu.Lock()
	c.st.Notified = r.Version
	c.save()
	c.mu.Unlock()
}

// latestRelease ist die Antwort auf releases/latest.
type latestRelease struct {
	version string // leer ohne (passendes) Release
	// keys sind die Funde des Releases aus seinen Notizen (FindingsMarker);
	// hasKeys ist false, wenn die Notizen keine Liste haben
	keys    []string
	hasKeys bool
}

// fetch holt das neueste Release. latest ist nil bei 304 (unverändert).
func (c *Checker) fetch(ctx context.Context, etag string) (latest *latestRelease, newETag string, err error) {
	url := c.URL
	if url == "" {
		url = LatestURL
	}
	status, body, newETag, err := c.get(ctx, url, "application/vnd.github+json", etag, maxResponseBody)
	if err != nil {
		return nil, "", err
	}
	switch status {
	case http.StatusNotModified:
		return nil, etag, nil
	case http.StatusNotFound:
		// Noch kein Release veröffentlicht: kein Hinweis, kein Fehler
		return &latestRelease{}, newETag, nil
	case http.StatusOK:
	default:
		// Den Text der Antwort nicht übernehmen: er kommt von außen
		return nil, "", fmt.Errorf("GitHub answered %d", status)
	}
	var rel struct {
		TagName    string `json:"tag_name"`
		Body       string `json:"body"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
	}
	if err := json.Unmarshal(body, &rel); err != nil {
		return nil, "", fmt.Errorf("parse release: %w", err)
	}
	v, ok := ParseVersion(rel.TagName)
	if !ok || rel.Draft || rel.Prerelease || len(v.Pre) > 0 {
		// Unerwartete Tags sind kein Update-Hinweis wert, aber auch kein Fehler
		return &latestRelease{}, newETag, nil
	}
	keys, hasKeys := ParseFindingsBlock(rel.Body)
	return &latestRelease{version: v.String(), keys: keys, hasKeys: hasKeys}, newETag, nil
}

// get fragt url ab, ohne Daten der Instanz. Der Text einer Fehlerantwort
// wird nicht übernommen: er kommt von außen.
func (c *Checker) get(ctx context.Context, url, accept, etag string, limit int64) (status int, body []byte, newETag string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, nil, "", err
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", c.UserAgent)
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	resp, err := c.Client.Do(req)
	if err != nil {
		return 0, nil, "", err
	}
	defer resp.Body.Close()
	body, err = io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return 0, nil, "", err
	}
	if int64(len(body)) > limit {
		return 0, nil, "", fmt.Errorf("answer from %s is larger than %d bytes", req.URL.Host, limit)
	}
	return resp.StatusCode, body, resp.Header.Get("ETag"), nil
}

// load liest die Cache-Datei einmal. Fehlt sie oder ist sie kaputt, beginnt
// der Checker von vorn. Aufruf mit c.mu.
func (c *Checker) load() {
	if c.loaded {
		return
	}
	c.loaded = true
	if c.Path == "" {
		return
	}
	data, err := os.ReadFile(c.Path)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			c.logger().Warn("read update check cache", "err", err)
		}
		return
	}
	var st state
	if err := json.Unmarshal(data, &st); err != nil {
		c.logger().Warn("update check cache is not valid JSON; starting afresh", "err", err)
		return
	}
	if st.Latest != "" {
		if _, ok := ParseVersion(st.Latest); !ok {
			st.Latest = ""
		}
	}
	c.st = st
}

// save schreibt die Cache-Datei. Aufruf mit c.mu.
func (c *Checker) save() {
	if c.Path == "" {
		return
	}
	data, err := json.MarshalIndent(c.st, "", "  ")
	if err == nil {
		err = os.MkdirAll(filepath.Dir(c.Path), 0o750)
	}
	if err == nil {
		err = store.WriteFileAtomic(c.Path, append(data, '\n'))
	}
	if err != nil {
		c.logger().Warn("write update check cache", "err", err)
	}
}

func (c *Checker) interval() time.Duration {
	if c.Interval > 0 {
		return c.Interval
	}
	return DefaultInterval
}

func (c *Checker) now() time.Time {
	if c.Now != nil {
		return c.Now().UTC()
	}
	return time.Now().UTC()
}

func (c *Checker) logger() *slog.Logger {
	if c.Logger != nil {
		return c.Logger
	}
	return slog.New(slog.DiscardHandler)
}

// URLs sind die Adressen, die eine Abfrage erreicht, für das Log beim
// Start.
func (c *Checker) URLs() []string {
	url := c.URL
	if url == "" {
		url = LatestURL
	}
	out := []string{url}
	if c.SecurityCheck {
		out = append(out, c.apiBase()+advisoriesPath)
	}
	return out
}
