// Package notice stellt die Hinweise der Oberfläche zusammen: dieselben
// Ereignisse, die auch an ntfy gehen (Ablauf naht, Sync gescheitert, neue
// Version, Sicherheitsmeldung), unabhängig davon, ob ntfy eingerichtet ist.
// Die Hinweise entstehen bei jedem Abruf neu aus dem Bestand und dem
// Update-Check; gespeichert wird nur, welche weggeklickt sind.
//
// Welche Arten eine Instanz zeigen darf, legt Visibility fest. Was nicht
// erlaubt ist, entsteht gar nicht erst, kommt also nie in eine Antwort.
package notice

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/domainhaven/domainhaven/config"
	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/notify"
	"github.com/domainhaven/domainhaven/render"
	"github.com/domainhaven/domainhaven/store"
	"github.com/domainhaven/domainhaven/update"
)

// Kind ist die Art eines Hinweises.
type Kind string

const (
	KindExpiry   Kind = "expiry"
	KindSync     Kind = "sync"
	KindUpdate   Kind = "update"
	KindSecurity Kind = "security"
	// KindBuild ist der Hinweis auf einen alten Build ohne Versionsnummer.
	KindBuild Kind = "build"
	// KindNtfy ist der Hinweis auf ein ohne Anmeldung lesbares ntfy-Topic.
	// Er verrät eine Schwäche der Instanz und ist deshalb nicht neutral.
	KindNtfy Kind = "ntfy"
)

// Neutral meldet, ob ein Hinweis nichts über die Instanz selbst verrät:
// Abläufe und Syncs betreffen den Bestand; Updates, Sicherheitsmeldungen
// und das Alter des Builds die laufende Version.
func (k Kind) Neutral() bool { return k == KindExpiry || k == KindSync }

// Level ist die Stufe eines Hinweises; die Oberfläche färbt nach der Regel
// aus docs/ui-design.md nur, was Handlung braucht.
type Level string

const (
	LevelAlarm Level = "alarm"
	LevelSoon  Level = "soon"
	LevelInfo  Level = "info"
)

// Notice ist ein Hinweis. Titel und Text sind Klartext.
type Notice struct {
	ID    string `json:"id"`
	Kind  Kind   `json:"kind"`
	Level Level  `json:"level"`
	Title string `json:"title"`
	Body  string `json:"body"`
	// Link ist eine Seite der Oberfläche (?page=…) oder eine https-Adresse;
	// optional
	Link string `json:"link,omitempty"`
}

// Visibility legt fest, welche Arten von Hinweisen eine Instanz zeigt.
type Visibility int

const (
	// VisibilityNeutral zeigt nur Abläufe und Syncs.
	VisibilityNeutral Visibility = iota
	// VisibilityAll zeigt auch Updates und Sicherheitsmeldungen.
	VisibilityAll
)

// VisibilityFor ist die Sichtbarkeit für cfg. Sie folgt derselben
// Entscheidung wie die Version in der Fußleiste:
// config.Config.ShowsInstanceDetails.
func VisibilityFor(cfg config.Config) Visibility {
	if cfg.ShowsInstanceDetails() {
		return VisibilityAll
	}
	return VisibilityNeutral
}

// Allows meldet, ob v Hinweise der Art k zeigt.
func (v Visibility) Allows(k Kind) bool { return v == VisibilityAll || k.Neutral() }

// Updates ist der Update-Check; update.Checker erfüllt es.
type Updates interface {
	Available() (update.Release, bool)
	SecurityNotices() []update.Notice
}

// Datasets lädt den Bestand; store.JSONFile erfüllt es.
type Datasets interface {
	Load(ctx context.Context) (model.Dataset, error)
}

// MaxDismiss begrenzt die Kennungen in einem Aufruf von Dismiss.
const MaxDismiss = 200

// keepDismissed ist, wie lange eine weggeklickte Kennung bleibt, die nicht
// mehr vorkommt. Sie kommt nach dieser Zeit nicht wieder: in jeder Kennung
// steckt ein Datum oder eine Version.
const keepDismissed = 400 * 24 * time.Hour

// ErrNoNotice meldet, dass keine der Kennungen zu einem gezeigten Hinweis gehört.
var ErrNoNotice = errors.New("no such notice")

// ErrTooMany meldet mehr als MaxDismiss Kennungen.
var ErrTooMany = fmt.Errorf("at most %d notices at once", MaxDismiss)

// Service stellt die Hinweise zusammen und merkt sich weggeklickte.
type Service struct {
	Domains Datasets
	State   store.NoticeStore
	// Updates ist optional: ohne Update-Check gibt es keine Hinweise auf
	// Updates und Advisories
	Updates Updates
	// Image sind die Funde, die das Image mitbringt (update.ReadImageScan).
	// Sie brauchen kein Netz und gelten auch ohne Update-Check; liefert
	// Updates dieselbe Kennung, gilt dessen Hinweis (mit "behoben in")
	Image update.ImageScan
	// ImageURL ist die Seite mit allen Funden des Images (das Release);
	// leer bei edge und dev
	ImageURL string
	// Current ist die laufende Version für den Text des Update-Hinweises
	Current string
	// Build sind die Build-Infos für den Hinweis auf einen alten Build ohne
	// Versionsnummer; der Nullwert gibt keinen Hinweis
	Build update.Build
	// OpenTopic meldet, ob der ntfy-Server das Topic ohne Anmeldung lesen
	// lässt; optional
	OpenTopic func() bool
	// Days sind die Schwellen der Erinnerungen an Abläufe wie bei ntfy;
	// leer heißt keine
	Days       []int
	Visibility Visibility
	Now        func() time.Time

	mu sync.Mutex
}

// List liefert die Hinweise, die nicht weggeklickt sind: zuerst, was
// Handlung braucht.
func (s *Service) List(ctx context.Context) ([]Notice, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.current(ctx)
	if err != nil {
		return nil, err
	}
	st, err := s.State.LoadNoticeState(ctx)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(all, func(n Notice) bool {
		_, dismissed := st.Dismissed[n.ID]
		return dismissed
	}), nil
}

// Dismiss klickt die Hinweise mit den Kennungen ids weg und liefert die
// übrigen. Kennungen, die zu keinem gezeigten Hinweis gehören, zählen
// nicht; gehört keine dazu, ist das ErrNoNotice. So lässt sich auch nichts
// wegklicken, was diese Instanz nicht zeigen darf.
func (s *Service) Dismiss(ctx context.Context, ids []string) ([]Notice, error) {
	if len(ids) > MaxDismiss {
		return nil, ErrTooMany
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.current(ctx)
	if err != nil {
		return nil, err
	}
	st, err := s.State.LoadNoticeState(ctx)
	if err != nil {
		return nil, err
	}
	known := map[string]bool{}
	for _, n := range all {
		known[n.ID] = true
	}
	now := s.now()
	matched := false
	for _, id := range ids {
		if known[id] {
			st.Dismissed[id] = now
			matched = true
		}
	}
	if !matched {
		return nil, ErrNoNotice
	}
	// Alte Kennungen vergessen, damit die Datei nicht wächst
	for id, at := range st.Dismissed {
		if !known[id] && now.Sub(at) > keepDismissed {
			delete(st.Dismissed, id)
		}
	}
	if err := s.State.SaveNoticeState(ctx, st); err != nil {
		return nil, err
	}
	return slices.DeleteFunc(all, func(n Notice) bool {
		_, dismissed := st.Dismissed[n.ID]
		return dismissed
	}), nil
}

// current sind alle Hinweise, die diese Instanz zeigen darf, auch
// weggeklickte. Arten, die Visibility nicht erlaubt, entstehen nicht.
func (s *Service) current(ctx context.Context) ([]Notice, error) {
	ds, err := s.Domains.Load(ctx)
	if err != nil {
		return nil, err
	}
	var out []Notice
	if s.Visibility.Allows(KindExpiry) {
		out = append(out, s.expiry(ds.Domains)...)
	}
	if s.Visibility.Allows(KindSync) {
		out = append(out, syncFailures(ds.Accounts)...)
	}
	if s.Updates != nil && s.Visibility.Allows(KindUpdate) {
		if r, ok := s.Updates.Available(); ok {
			title, body := notify.Update(r.Version, s.Current)
			out = append(out, Notice{ID: "update:" + r.Version, Kind: KindUpdate, Level: LevelInfo, Title: title, Body: body, Link: r.URL})
		}
	}
	if s.Visibility.Allows(KindSecurity) {
		out = append(out, s.security()...)
	}
	if s.OpenTopic != nil && s.Visibility.Allows(KindNtfy) && s.OpenTopic() {
		t := render.Notifications()
		// Die Kennung nennt weder Server noch Topic; weggeklickt bleibt der
		// Hinweis weg
		out = append(out, Notice{ID: "ntfy:open", Kind: KindNtfy, Level: LevelSoon, Title: t.OpenTopicTitle, Body: t.OpenTopicBody})
	}
	if s.Visibility.Allows(KindBuild) {
		if n, ok := s.oldBuild(); ok {
			out = append(out, n)
		}
	}
	slices.SortStableFunc(out, func(a, b Notice) int { return cmp.Compare(levelRank(a.Level), levelRank(b.Level)) })
	return out, nil
}

// security sind die Sicherheitshinweise: die des Update-Checks, dann die
// Funde mit HIGH oder CRITICAL aus dem Image, die der Update-Check nicht
// schon meldet. Ohne Update-Check weiß die Instanz nicht, ob ein neueres
// Release einen Fund behebt; sie nennt dann die Version des Pakets mit der
// Korrektur.
func (s *Service) security() []Notice {
	t := render.Notifications()
	var out []Notice
	seen := map[string]bool{}
	if s.Updates != nil {
		for _, n := range s.Updates.SecurityNotices() {
			seen[n.ID] = true
			body := notify.SecurityLine(notify.SecurityFinding{ID: n.ID, Severity: n.Severity, Summary: n.Summary, FixedIn: n.FixedIn})
			out = append(out, Notice{ID: "security:" + n.ID, Kind: KindSecurity, Level: LevelAlarm,
				Title: fmt.Sprintf(t.SecurityTitle, s.Current), Body: withKnownUpTo(t, body, n.KnownUpTo), Link: n.URL})
		}
	}
	for _, f := range s.Image.Findings {
		if (f.Severity != update.SeverityCritical && f.Severity != update.SeverityHigh) || seen[f.ID] {
			continue
		}
		seen[f.ID] = true
		fix := t.SecurityUpstreamNoFix
		if f.FixedVersion != "" {
			fix = fmt.Sprintf(t.SecurityUpstreamFix, f.FixedVersion)
		}
		body := fmt.Sprintf(t.SecurityLine, f.ID, f.Severity, f.Package, fix)
		out = append(out, Notice{ID: "security:" + f.ID, Kind: KindSecurity, Level: LevelAlarm,
			Title: fmt.Sprintf(t.SecurityTitle, s.Current), Body: withKnownUpTo(t, body, s.Image.Built), Link: s.ImageURL})
	}
	return out
}

// withKnownUpTo hängt an body, bis wann die Liste der Funde reicht; neuere
// Schwachstellen kennt sie nicht.
func withKnownUpTo(t render.NotifyText, body string, built time.Time) string {
	if built.IsZero() {
		return body
	}
	return body + " " + fmt.Sprintf(t.SecurityKnownUpTo, built.UTC().Format(t.DateLayout))
}

func levelRank(l Level) int {
	switch l {
	case LevelAlarm:
		return 0
	case LevelSoon:
		return 1
	}
	return 2
}

// oldBuild ist der Hinweis auf einen Build ohne Versionsnummer, der älter
// als update.StaleAfter ist. Er braucht kein Netz: das Datum steckt im
// Binary. Die Kennung nennt das Datum des Commits und das Alter in Schritten
// von StaleAfter; ein weggeklickter Hinweis kommt deshalb nach weiteren 30
// Tagen wieder.
func (s *Service) oldBuild() (Notice, bool) {
	now := s.now()
	days, stale := s.Build.Stale(now)
	if !stale {
		return Notice{}, false
	}
	built := s.Build.BuiltOn().UTC()
	t := render.Notifications()
	return Notice{
		ID:    fmt.Sprintf("build:%s:%d", built.Format(time.DateOnly), int(now.Sub(built)/update.StaleAfter)),
		Kind:  KindBuild,
		Level: LevelSoon,
		Title: fmt.Sprintf(t.OldBuildTitle, s.Build.Label(), days),
		Body:  fmt.Sprintf(t.OldBuildBody, built.Format(t.DateLayout)),
		Link:  update.Repository + "/releases",
	}, true
}

// expiry sind die Hinweise auf nahe Abläufe: je Domainname der früheste
// Ablauf der nicht archivierten Datensätze, sobald die erste Schwelle
// erreicht ist. Die Kennung nennt die kleinste erreichte Schwelle; ein
// weggeklickter Hinweis kommt deshalb bei der nächsten wieder, wie die
// Erinnerungen über ntfy.
func (s *Service) expiry(domains []model.Domain) []Notice {
	if len(s.Days) == 0 {
		return nil
	}
	current := map[string]model.Domain{}
	expires := map[string]time.Time{}
	for _, d := range domains {
		if d.Archived() {
			continue
		}
		exp, _ := d.ExpiryDate()
		if exp == nil {
			continue
		}
		if prev, ok := expires[d.Name]; !ok || exp.Before(prev) {
			expires[d.Name] = exp.UTC()
			current[d.Name] = d
		}
	}
	t := render.Notifications()
	now := s.now()
	var out []Notice
	for _, name := range slices.Sorted(maps.Keys(expires)) {
		exp := expires[name]
		days := int(math.Ceil(exp.Sub(now).Hours() / 24))
		mark, ok := threshold(s.Days, days)
		if !ok {
			continue
		}
		n := Notice{
			ID:    "expiry:" + name + ":" + exp.Format(time.DateOnly) + ":" + mark,
			Kind:  KindExpiry,
			Level: LevelSoon,
			Title: t.ExpiryTitle(render.DisplayName(name), days),
			Body:  notify.ExpiryBody(current[name], exp),
		}
		if days < 0 {
			n.Level = LevelAlarm
		}
		if page, ok := render.DomainPage(name); ok {
			n.Link = "?page=" + page
		}
		out = append(out, n)
	}
	// Was am ehesten abläuft, zuerst
	slices.SortStableFunc(out, func(a, b Notice) int {
		return strings.Compare(expiryKey(a.ID), expiryKey(b.ID))
	})
	return out
}

// expiryKey ist das Datum aus der Kennung eines Ablauf-Hinweises.
func expiryKey(id string) string {
	parts := strings.Split(id, ":")
	return parts[len(parts)-2]
}

// threshold ist die kleinste erreichte Schwelle bei days Resttagen, nach
// dem Ablauf "expired".
func threshold(thresholds []int, days int) (string, bool) {
	if days < 0 {
		return "expired", true
	}
	reached := slices.DeleteFunc(slices.Clone(thresholds), func(t int) bool { return days > t })
	if len(reached) == 0 {
		return "", false
	}
	return strconv.Itoa(slices.Min(reached)), true
}

// syncFailures sind die Hinweise auf Konten, deren letzter Sync scheiterte.
// Die Kennung nennt den letzten erfolgreichen Sync: scheitert ein Konto nach
// einer Erholung wieder, ist das ein neuer Hinweis.
func syncFailures(accounts []model.AccountStatus) []Notice {
	var out []Notice
	for _, st := range accounts {
		if st.Error == "" {
			continue
		}
		since := "never"
		if st.LastSuccess != nil {
			since = st.LastSuccess.UTC().Format(time.RFC3339)
		}
		title, body := notify.SyncFailed(st)
		out = append(out, Notice{ID: "sync:" + st.ID + ":" + since, Kind: KindSync, Level: LevelAlarm,
			Title: title, Body: body, Link: "?page=" + render.AccountPage(st.ID)})
	}
	return out
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}
