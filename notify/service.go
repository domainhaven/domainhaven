package notify

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/render"
	"github.com/domainhaven/domainhaven/store"
)

// DefaultDays sind die Schwellen der Erinnerungen in Tagen vor dem Ablauf.
// 30 ist die Grenze, ab der die Oberfläche eine Domain als bald fällig zeigt.
var DefaultDays = []int{render.SoonDays, 14, 7, 1}

// maxSingle ist die Zahl der Erinnerungen, die ein Lauf einzeln schickt.
// Sind mehr fällig, etwa beim ersten Lauf mit vielen Domains, kommt eine
// Sammelmeldung, damit das Topic nicht überläuft.
const maxSingle = 5

// maxSummaryLines begrenzt die Länge der Sammelmeldung.
const maxSummaryLines = 20

// Tage ab denen eine Erinnerung mit hoher Priorität kommt.
const urgentDays = 7

// expiredMark ist die Schwelle für den Ablauf selbst.
const expiredMark = -1

// Tags für ntfy; bekannte Namen zeigt ntfy als Emoji.
const (
	tagExpiry    = "hourglass_flowing_sand"
	tagExpired   = "rotating_light"
	tagFailed    = "warning"
	tagRecovered = "white_check_mark"
	tagTest      = "bell"
	tagUpdate    = "package"
	tagSecurity  = "shield"
)

// Service wertet nach jedem Sync den Bestand aus und verschickt fällige
// Erinnerungen und Meldungen über den Sync der Konten. Fehler beim
// Verschicken landen im Log und halten den Sync nicht auf; was nicht
// verschickt wurde, wird beim nächsten Sync erneut versucht.
type Service struct {
	Notifier Notifier
	State    store.NotifyStore
	// Days sind die Schwellen in Tagen; leer heißt keine Erinnerungen an
	// Abläufe
	Days []int
	// BaseURL ist die Adresse der Oberfläche für Links; optional
	BaseURL string
	Logger  *slog.Logger
	Now     func() time.Time

	mu sync.Mutex
}

// Observe verschickt nach einem Sync, was fällig ist, und merkt es sich.
func (s *Service) Observe(ctx context.Context, ds model.Dataset) {
	s.mu.Lock()
	defer s.mu.Unlock()
	log := s.logger()
	state, err := s.State.LoadNotifyState(ctx)
	if err != nil {
		log.Error("notifications skipped", "err", err, "hint", "notifications.json in the data directory could not be read; fix or remove it")
		return
	}
	now := s.now()
	changed := s.expiry(ctx, &state, ds.Domains, now)
	changed = s.accounts(ctx, &state, ds.Accounts, now) || changed
	if !changed {
		return
	}
	if err := s.State.SaveNotifyState(ctx, state); err != nil {
		log.Error("notification state not saved; reminders may repeat", "err", err)
	}
}

// due ist eine fällige Erinnerung.
type due struct {
	domain   model.Domain
	expires  time.Time
	days     int
	reminder model.ExpiryReminder
}

// expiry verschickt die fälligen Erinnerungen an Abläufe. Je Domainname und
// Ablaufdatum kommt jede Schwelle einmal; sind mehrere Schwellen auf einmal
// fällig, etwa nach einer Pause, kommt nur die kleinste.
func (s *Service) expiry(ctx context.Context, state *model.NotifyState, domains []model.Domain, now time.Time) bool {
	// Je Name zählt der früheste Ablauf der nicht archivierten Datensätze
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
	changed := false
	// Was nicht mehr im Bestand ist oder archiviert wurde, vergessen
	for name := range state.Expiry {
		if _, ok := expires[name]; !ok {
			delete(state.Expiry, name)
			changed = true
		}
	}
	if len(s.Days) == 0 {
		return changed
	}

	var list []due
	for _, name := range slices.Sorted(maps.Keys(expires)) {
		exp := expires[name]
		rem := state.Expiry[name]
		if !rem.Expires.Equal(exp) {
			rem = model.ExpiryReminder{Expires: exp}
		}
		days := daysLeft(exp, now)
		if !s.pending(days, rem.Days) {
			continue
		}
		rem.Days = s.reached(days)
		list = append(list, due{domain: current[name], expires: exp, days: days, reminder: rem})
	}
	if len(list) == 0 {
		return changed
	}

	if len(list) > maxSingle {
		if err := s.send(ctx, s.summary(list)); err != nil {
			s.logger().Warn("expiry reminders not sent", "domains", len(list), "err", err)
			return changed
		}
		for _, d := range list {
			state.Expiry[d.domain.Name] = d.reminder
		}
		s.logger().Info("expiry reminders sent", "domains", len(list), "summary", true)
		return true
	}
	for _, d := range list {
		if err := s.send(ctx, s.reminder(d)); err != nil {
			s.logger().Warn("expiry reminder not sent", "domain", d.domain.Name, "err", err)
			continue
		}
		state.Expiry[d.domain.Name] = d.reminder
		changed = true
		s.logger().Info("expiry reminder sent", "domain", d.domain.Name, "days_left", d.days)
	}
	return changed
}

// pending meldet, ob die kleinste erreichte Schwelle noch nicht verschickt ist.
func (s *Service) pending(days int, sent []int) bool {
	reached := s.reached(days)
	return len(reached) > 0 && !slices.Contains(sent, reached[0])
}

// reached sind die Schwellen, die bei days Resttagen erreicht sind. Nach
// dem Ablauf ist zusätzlich expiredMark erreicht, damit der Ablauf selbst
// noch einmal gemeldet wird.
func (s *Service) reached(days int) []int {
	var out []int
	for _, t := range s.Days {
		if days <= t {
			out = append(out, t)
		}
	}
	if days < 0 {
		out = append(out, expiredMark)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// daysLeft zählt wie die Oberfläche: angebrochene Tage zählen als ganzer Tag.
func daysLeft(expires, now time.Time) int {
	return int(math.Ceil(expires.Sub(now).Hours() / 24))
}

func (s *Service) reminder(d due) Message {
	t := render.Notifications()
	title := t.ExpiryTitle(render.DisplayName(d.domain.Name), d.days)
	m := Message{Title: title, Body: ExpiryBody(d.domain, d.expires), Priority: PriorityDefault, Tags: []string{tagExpiry}}
	if d.days <= urgentDays {
		m.Priority = PriorityHigh
	}
	if d.days < 0 {
		m.Tags = []string{tagExpired}
	}
	if page, ok := render.DomainPage(d.domain.Name); ok {
		m.Click = s.link(page)
	}
	return m
}

// ExpiryBody ist der Text einer Erinnerung an den Ablauf von d am Datum
// expires, für ntfy und die Hinweise in der Oberfläche.
func ExpiryBody(d model.Domain, expires time.Time) string {
	t := render.Notifications()
	origin := t.FromManual
	if d.Source != model.SourceManual && d.Account != "" {
		origin = fmt.Sprintf(t.FromAccount, d.Account)
	}
	lines := []string{fmt.Sprintf(t.ExpiryBody, expires.Format(t.DateLayout), origin)}
	if d.AutoRenew != nil {
		if *d.AutoRenew {
			lines = append(lines, t.AutoRenewOn)
		} else {
			lines = append(lines, t.AutoRenewOff)
		}
	}
	lines = append(lines, t.ExpiryHint)
	return strings.Join(lines, " ")
}

// SyncFailed sind Titel und Text der Meldung über den gescheiterten Sync
// eines Kontos, für ntfy und die Hinweise in der Oberfläche. Der
// Fehlertext selbst gehört nicht hinein: er steht auf der Kontoseite.
func SyncFailed(st model.AccountStatus) (title, body string) {
	t := render.Notifications()
	name := model.RegistrarAccount{ID: st.ID, Label: st.Label}.Name()
	at := st.LastAttempt.UTC().Format(t.DateTimeLayout)
	return fmt.Sprintf(t.SyncFailedTitle, name), fmt.Sprintf(t.SyncFailedBody, name, st.Adapter, at)
}

// Update sind Titel und Text der Meldung über eine neue Version.
func Update(latest, current string) (title, body string) {
	t := render.Notifications()
	return fmt.Sprintf(t.UpdateTitle, latest), fmt.Sprintf(t.UpdateBody, latest, current)
}

// SecurityLine ist die Zeile eines Befunds in der Sicherheitsmeldung.
func SecurityLine(f SecurityFinding) string {
	t := render.Notifications()
	fix := t.SecurityNoFix
	if f.FixedIn != "" {
		fix = fmt.Sprintf(t.SecurityFixedIn, f.FixedIn)
	}
	severity := f.Severity
	if severity == "" {
		severity = "UNKNOWN"
	}
	return fmt.Sprintf(t.SecurityLine, f.ID, severity, f.Summary, fix)
}

func (s *Service) summary(list []due) Message {
	t := render.Notifications()
	slices.SortStableFunc(list, func(a, b due) int { return a.expires.Compare(b.expires) })
	lines := make([]string, 0, min(len(list), maxSummaryLines)+2)
	priority := PriorityDefault
	for i, d := range list {
		if d.days <= urgentDays {
			priority = PriorityHigh
		}
		if i >= maxSummaryLines {
			continue
		}
		lines = append(lines, fmt.Sprintf(t.ExpirySummaryLine, render.DisplayName(d.domain.Name), relative(t, d.days), d.expires.Format(t.DateLayout)))
	}
	if len(list) > maxSummaryLines {
		lines = append(lines, fmt.Sprintf(t.ExpirySummaryMore, len(list)-maxSummaryLines))
	}
	lines = append(lines, "", t.ExpirySummaryHint)
	return Message{Title: fmt.Sprintf(t.ExpirySummaryTitle, len(list)), Body: strings.Join(lines, "\n"),
		Priority: priority, Tags: []string{tagExpiry}, Click: s.link(render.PageDeadlines)}
}

func relative(t render.NotifyText, days int) string {
	switch {
	case days == 0:
		return t.Today
	case days == 1:
		return t.Tomorrow
	case days > 1:
		return fmt.Sprintf(t.InDays, days)
	case days == -1:
		return t.Yesterday
	}
	return fmt.Sprintf(t.DaysAgo, -days)
}

// accounts meldet je Fehlerserie eines Kontos einmal den Fehler und einmal,
// wenn der Sync wieder gelingt. Der Fehlertext selbst kommt nicht in die
// Nachricht: er steht auf der Kontoseite.
func (s *Service) accounts(ctx context.Context, state *model.NotifyState, accounts []model.AccountStatus, now time.Time) bool {
	t := render.Notifications()
	changed := false
	present := map[string]bool{}
	for _, st := range accounts {
		present[st.ID] = true
		name := model.RegistrarAccount{ID: st.ID, Label: st.Label}.Name()
		_, alerted := state.Accounts[st.ID]
		at := st.LastAttempt.UTC().Format(t.DateTimeLayout)
		switch {
		case st.Error != "" && !alerted:
			title, body := SyncFailed(st)
			m := Message{Title: title, Body: body, Priority: PriorityHigh, Tags: []string{tagFailed}, Click: s.link(render.AccountPage(st.ID))}
			if err := s.send(ctx, m); err != nil {
				s.logger().Warn("sync failure notification not sent", "account", st.ID, "err", err)
				continue
			}
			state.Accounts[st.ID] = model.SyncAlert{Since: now}
			changed = true
			s.logger().Info("sync failure notification sent", "account", st.ID)
		case st.Error == "" && alerted:
			m := Message{Title: fmt.Sprintf(t.SyncRecoveredTitle, name), Body: fmt.Sprintf(t.SyncRecoveredBody, name, st.Adapter, at),
				Priority: PriorityLow, Tags: []string{tagRecovered}, Click: s.link(render.AccountPage(st.ID))}
			if err := s.send(ctx, m); err != nil {
				s.logger().Warn("sync recovery notification not sent", "account", st.ID, "err", err)
				continue
			}
			delete(state.Accounts, st.ID)
			changed = true
			s.logger().Info("sync recovery notification sent", "account", st.ID)
		}
	}
	// Entfernte Konten still vergessen
	for id := range state.Accounts {
		if !present[id] {
			delete(state.Accounts, id)
			changed = true
		}
	}
	return changed
}

// Test verschickt eine Testnachricht, damit sich die Einrichtung prüfen lässt.
func Test(ctx context.Context, n Notifier, version, baseURL string) error {
	t := render.Notifications()
	m := Message{Title: t.TestTitle, Body: fmt.Sprintf(t.TestBody, version), Priority: PriorityDefault, Tags: []string{tagTest}}
	if baseURL != "" {
		m.Click = link(baseURL, "")
	}
	return n.Notify(ctx, m)
}

func (s *Service) send(ctx context.Context, m Message) error {
	return s.Notifier.Notify(ctx, m)
}

// link ist der Link auf eine Seite der Oberfläche; ohne BaseURL keiner.
func (s *Service) link(page string) string {
	if s.BaseURL == "" {
		return ""
	}
	return link(s.BaseURL, page)
}

func link(base, page string) string {
	u := strings.TrimRight(base, "/") + "/"
	if page == "" {
		return u
	}
	return u + "?page=" + url.QueryEscape(page)
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Service) logger() *slog.Logger {
	if s.Logger != nil {
		return s.Logger
	}
	return slog.New(slog.DiscardHandler)
}

// UpdateAvailable meldet eine neue Version von DomainHaven. Der Link führt
// zu den Release-Notes.
func UpdateAvailable(ctx context.Context, n Notifier, latest, current, releaseURL string) error {
	title, body := Update(latest, current)
	return n.Notify(ctx, Message{Title: title, Body: body, Priority: PriorityLow, Tags: []string{tagUpdate}, Click: releaseURL})
}

// SecurityFinding ist ein Befund zur laufenden Version für SecurityNotice.
type SecurityFinding struct {
	ID, Severity, Summary, FixedIn string
}

// SecurityNotice meldet neue Sicherheitsmeldungen oder schwere Funde zur
// laufenden Version, alle in einer Nachricht. click führt zu den Details.
func SecurityNotice(ctx context.Context, n Notifier, current string, findings []SecurityFinding, click string) error {
	t := render.Notifications()
	lines := make([]string, 0, len(findings)+1)
	for _, f := range findings {
		lines = append(lines, SecurityLine(f))
	}
	lines = append(lines, t.SecurityHint)
	return n.Notify(ctx, Message{Title: fmt.Sprintf(t.SecurityTitle, current), Body: strings.Join(lines, "\n"),
		Priority: PriorityHigh, Tags: []string{tagSecurity}, Click: click})
}
