// Package sync holt die Domains aller Registrar-Konten, führt sie mit den
// übrigen Datensätzen zusammen und schreibt domains.json. Der Scheduler
// startet Syncs in festem Abstand und auf Anfrage, nie zwei gleichzeitig.
package sync

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"slices"
	"strings"
	stdsync "sync"
	"time"
	"unicode/utf8"

	"github.com/domainhaven/domainhaven/audit"
	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/registrar"
	"github.com/domainhaven/domainhaven/secret"
	"github.com/domainhaven/domainhaven/store"
)

// DefaultAccountTimeout begrenzt die Zeit für ein Konto, damit ein hängender
// Registrar die anderen nicht blockiert. Sie deckt Anmeldung, Listen und die
// längste Pause ab, die ein Registrar verlangen kann (5 Minuten). Fragt ein
// Adapter jede Domain einzeln ab, wächst die Grenze mit ihrer Zahl
// (registrar.ExpectRequests).
const DefaultAccountTimeout = 6 * time.Minute

// maxConcurrentAccounts ist die Zahl der Konten, die ein Sync
// gleichzeitig abruft. Klein, damit eine Instanz wenige Verbindungen
// gleichzeitig offen hat; jeder Registrar sieht je Konto so viele Anfragen
// wie beim Abruf nacheinander.
const maxConcurrentAccounts = 4

// maxErrorLength hält Fehlermeldungen in domains.json und den Seiten kurz.
const maxErrorLength = 500

// Job ist eine Aufgabe, die der Scheduler ausführt.
type Job interface {
	Run(ctx context.Context) (Result, error)
}

// Publisher erzeugt nach einem Sync die Ansichten, etwa die Markdown-Seiten.
type Publisher interface {
	Publish(ctx context.Context, ds model.Dataset) error
}

// Result fasst einen Sync-Lauf zusammen.
type Result struct {
	Started  time.Time
	Finished time.Time
	Accounts []model.AccountStatus
	Domains  int
}

// Failed zählt die Konten, deren Abruf fehlgeschlagen ist.
func (r Result) Failed() int {
	n := 0
	for _, a := range r.Accounts {
		if a.Error != "" {
			n++
		}
	}
	return n
}

// Enricher ergänzt Domains ohne Registrar-API, etwa um RDAP-Daten. Enrich
// liefert die neuen RDAP-Daten einer Domain; bei einem Fehler die alten mit
// dem Grund in Error.
type Enricher interface {
	Enrich(ctx context.Context, d model.Domain) *model.RDAPInfo
}

// Syncer ist der Sync aller konfigurierten Konten. Er ist idempotent: Mit
// denselben Registrar-Daten und derselben Uhrzeit entsteht dieselbe Datei.
type Syncer struct {
	// Accounts liefert die Konten bei jedem Lauf neu, damit Änderungen aus der
	// Oberfläche ohne Neustart gelten
	Accounts registrar.AccountLister
	Registry *registrar.Registry
	Deps     registrar.Deps
	Repo     *Repo
	Manual   Enricher // optional: ohne ihn bleiben manuelle Domains unverändert
	// Fill ergänzt bei Registrar-Domains leere Felder aus RDAP; optional
	Fill RDAPLookup
	// FillTTL ist das Alter, ab dem ergänzte Felder außer dem
	// Registrierungsdatum neu abgefragt werden; null heißt DefaultFillTTL
	FillTTL time.Duration
	// FillTimeout begrenzt eine Abfrage; null heißt DefaultFillTimeout
	FillTimeout time.Duration
	// Contacts ist der Cache für Kontakte und Nameserver aus RDAP; optional,
	// und nur mit Fill
	Contacts store.ContactStore
	// ContactsTTL ist das Alter, ab dem ein Eintrag neu abgefragt wird; null
	// heißt DefaultContactsTTL
	ContactsTTL time.Duration
	Audit       audit.Emitter
	Logger      *slog.Logger
	Now         func() time.Time
	// AccountTimeout ist die Zeitgrenze eines Kontos ohne angekündigte
	// Anfragen; null heißt DefaultAccountTimeout
	AccountTimeout time.Duration
	// concurrentAccounts ersetzt maxConcurrentAccounts in Tests; null heißt
	// maxConcurrentAccounts
	concurrentAccounts int
	// Observer bekommt nach jedem gespeicherten Sync den neuen Bestand,
	// etwa für Benachrichtigungen; optional
	Observer Observer
}

// Observer wertet den Bestand nach einem Sync aus. Er meldet keinen Fehler:
// was er tut, darf den Sync nicht scheitern lassen.
type Observer interface {
	Observe(ctx context.Context, ds model.Dataset)
}

// accountResult ist das Ergebnis eines Kontos vor dem Zusammenführen.
type accountResult struct {
	status  model.AccountStatus
	domains []model.Domain
	failed  bool
}

// Run führt einen Sync aus. Ein fehlgeschlagenes Konto bricht den Lauf nicht
// ab: Sein Fehler steht im Status, seine Domains aus dem letzten Erfolg
// bleiben erhalten. Auch die Domains eines Kontos, das nicht mehr
// konfiguriert ist, bleiben stehen; ins Archiv kommt eine Domain nur, wenn
// ihr Konto abgerufen wurde und sie nicht mehr meldet (mergeAccounts). Ein
// Fehler kommt nur zurück, wenn domains.json oder die Seiten nicht
// geschrieben werden konnten.
//
// Die Registrare und RDAP werden ohne Sperre abgefragt; erst das
// Zusammenführen geschieht in Repo.Update mit dem dann aktuellen Bestand,
// damit eine währenddessen hinzugefügte Domain erhalten bleibt.
func (s *Syncer) Run(ctx context.Context) (Result, error) {
	now := s.now()
	res := Result{Started: now}

	prev, err := s.Repo.Load(ctx)
	if err != nil {
		s.emit(ctx, audit.Event{Time: now, Action: "sync.run", Outcome: audit.OutcomeFailure, Detail: map[string]any{"error": err.Error()}})
		return res, fmt.Errorf("load previous data: %w", err)
	}
	prevStatus := make(map[string]model.AccountStatus, len(prev.Accounts))
	for _, st := range prev.Accounts {
		prevStatus[st.ID] = st
	}

	var accounts []model.RegistrarAccount
	if s.Accounts != nil {
		for _, a := range s.Accounts.List() {
			// Konten ohne API haben nichts abzurufen; ihre Domains sind manuell
			if registrar.HasAPI(a) {
				accounts = append(accounts, a)
			}
		}
	}
	// Protokolliert wird erst danach und in der Reihenfolge der Konten, damit
	// Audit-Log und Ergebnis nicht davon abhängen, welches Konto zuerst fertig ist
	fetches := s.fetchAll(ctx, accounts)
	results := make([]accountResult, 0, len(accounts))
	for i, account := range accounts {
		fetched, err := fetches[i].domains, fetches[i].err
		duration := durationMillis(fetches[i].duration)
		st := model.AccountStatus{ID: account.ID, Adapter: account.Adapter, Label: account.Label, Origin: account.Origin, LastAttempt: now}
		if err != nil {
			st.Error = shorten(err.Error())
			st.LastSuccess = prevStatus[account.ID].LastSuccess
			s.emit(ctx, audit.Event{Time: now, Action: "sync.account", Outcome: audit.OutcomeFailure, Account: account.ID, Detail: map[string]any{"error": st.Error}})
			s.logger().Warn("account sync failed", "account", account.ID, "adapter", account.Adapter,
				"duration_ms", duration, "err", st.Error, "hint", FailureHint(err))
		} else {
			success := now
			st.LastSuccess = &success
			s.emit(ctx, audit.Event{Time: now, Action: "sync.account", Outcome: audit.OutcomeSuccess, Account: account.ID, Detail: map[string]any{"domains": len(fetched)}})
			s.logger().Info("account synced", "account", account.ID, "adapter", account.Adapter,
				"domains", len(fetched), "duration_ms", duration)
		}
		results = append(results, accountResult{status: st, domains: fetched, failed: err != nil})
	}
	// Vor dem Ergänzen, damit archivierte Domains nicht über RDAP abgefragt werden
	carryArchived(results, prev.Domains)
	s.fillFromRDAP(ctx, results, prev.Domains, now)
	// Erst nach dem Ergänzen vergleichen, sonst gälte jedes ergänzte Feld als geändert
	for _, r := range results {
		if !r.failed {
			s.logDomainChanges(ctx, r.status.ID, previousDomains(prev.Domains, r.status.ID), r.domains)
		}
	}
	rdap := s.enrichManual(ctx, prev.Domains, now)
	active, archived := portfolioNames(results, prev.Domains, now)
	contactDiffs := s.refreshContacts(ctx, active, archived, now)

	ds, err := s.Repo.Update(ctx, func(cur *model.Dataset) error {
		// Der aktuelle Bestand entscheidet: wer während des Syncs archiviert
		// oder wiederhergestellt hat, behält seine Wahl
		carryArchived(results, cur.Domains)
		// Datensätze, die nicht von einem Registrar-Adapter stammen (z. B. manuelle), bleiben stehen
		var domains []model.Domain
		for _, d := range cur.Domains {
			if d.Source == model.SourceRegistrar {
				continue
			}
			if info, ok := rdap[d.Name]; ok && d.Source == model.SourceManual {
				d.RDAP = info
			}
			domains = append(domains, d)
		}
		registrarDomains, statuses := mergeAccounts(results, cur.Domains, cur.Accounts, now)
		domains = append(domains, registrarDomains...)
		cur.Domains = domains
		cur.Accounts = statuses
		for _, name := range slices.Sorted(maps.Keys(contactDiffs)) {
			cur.AppendChanges(name, contactDiffs[name]...)
		}
		return nil
	})
	res.Accounts = ds.Accounts
	res.Domains = len(ds.Domains)
	res.Finished = s.now()
	if s.Observer != nil && err == nil && ctx.Err() == nil {
		s.Observer.Observe(ctx, ds)
	}

	outcome := audit.OutcomeSuccess
	detail := map[string]any{"accounts": len(res.Accounts), "failed": res.Failed(), "domains": res.Domains, "duration_ms": res.Finished.Sub(res.Started).Milliseconds()}
	if err != nil {
		outcome = audit.OutcomeFailure
		detail["error"] = err.Error()
	}
	s.emit(ctx, audit.Event{Time: res.Finished, Action: "sync.run", Outcome: outcome, Detail: detail})
	return res, err
}

// fetchResult ist der Abruf eines Kontos, bevor er protokolliert wird.
type fetchResult struct {
	domains  []model.Domain
	err      error
	duration time.Duration
}

// fetchAll ruft die Konten gleichzeitig ab, höchstens maxConcurrentAccounts auf
// einmal. Abstand der Anfragen und Zeitgrenze gelten weiter je Konto. Das
// Ergebnis eines Kontos steht an seiner Stelle in accounts. fetchAll kehrt
// erst zurück, wenn jeder Abruf beendet ist; endet ctx, brechen alle ab.
func (s *Syncer) fetchAll(ctx context.Context, accounts []model.RegistrarAccount) []fetchResult {
	limit := s.concurrentAccounts
	if limit <= 0 {
		limit = maxConcurrentAccounts
	}
	out := make([]fetchResult, len(accounts))
	// Jede Goroutine schreibt nur ihr eigenes Element von out; wg.Wait
	// macht die Ergebnisse danach sichtbar
	slots := make(chan struct{}, limit)
	var wg stdsync.WaitGroup
	for i, account := range accounts {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			// Die Dauer misst die echte Uhr, nicht s.Now: sie steht nur im Log
			started := time.Now()
			domains, err := s.fetch(ctx, account)
			out[i] = fetchResult{domains: domains, err: err, duration: time.Since(started)}
		})
	}
	wg.Wait()
	return out
}

func (s *Syncer) fetch(ctx context.Context, account model.RegistrarAccount) ([]model.Domain, error) {
	timeout := s.AccountTimeout
	if timeout <= 0 {
		timeout = DefaultAccountTimeout
	}
	ctx, cancel := registrar.WithTimeLimit(ctx, timeout)
	defer cancel()

	reader, err := s.Registry.New(ctx, account, s.Deps)
	if err != nil {
		return nil, err
	}
	list, err := reader.ListDomains(ctx)
	if err != nil {
		if cause := context.Cause(ctx); errors.Is(cause, registrar.ErrTimeLimit) && !errors.Is(err, cause) {
			return nil, fmt.Errorf("%w: %w", cause, err)
		}
		return nil, err
	}
	// Ein Adapter darf nur Datensätze seines eigenen Kontos liefern
	out := make([]model.Domain, 0, len(list))
	for _, d := range list {
		if d.Name == "" {
			continue
		}
		d.Account = account.ID
		d.Source = model.SourceRegistrar
		out = append(out, d)
	}
	return out, nil
}

// enrichManual fragt RDAP für alle manuellen Domains ab, nacheinander, damit
// ein RDAP-Server nicht viele Anfragen auf einmal bekommt.
func (s *Syncer) enrichManual(ctx context.Context, domains []model.Domain, now time.Time) map[string]*model.RDAPInfo {
	if s.Manual == nil {
		return nil
	}
	out := map[string]*model.RDAPInfo{}
	failed := 0
	for _, d := range domains {
		// Archivierte Domains behalten ihre letzten RDAP-Daten
		if d.Source != model.SourceManual || d.Archived() || ctx.Err() != nil {
			continue
		}
		info := s.Manual.Enrich(ctx, d)
		if info == nil {
			continue
		}
		if info.Error != "" {
			failed++
		}
		out[d.Name] = info
	}
	if len(out) > 0 {
		s.emit(ctx, audit.Event{Time: now, Action: "sync.manual", Outcome: audit.OutcomeSuccess, Detail: map[string]any{"domains": len(out), "rdap_errors": failed}})
	}
	return out
}

// portfolioNames sind die Namen aller Domains nach diesem Sync: die
// Registrar-Domains, wie mergeAccounts sie zusammenführt, und alle übrigen
// Datensätze. archived sind die Namen, deren Datensätze alle archiviert
// sind; active alle anderen.
func portfolioNames(results []accountResult, prev []model.Domain, now time.Time) (active, archived []string) {
	isActive := map[string]bool{}
	add := func(d model.Domain) {
		isActive[d.Name] = isActive[d.Name] || !d.Archived()
	}
	merged, _ := mergeAccounts(results, prev, nil, now)
	for _, d := range merged {
		add(d)
	}
	for _, d := range prev {
		if d.Source != model.SourceRegistrar {
			add(d)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(isActive)) {
		if isActive[name] {
			active = append(active, name)
		} else {
			archived = append(archived, name)
		}
	}
	return active, archived
}

// mergeAccounts führt die Registrar-Datensätze aus domains (dem Bestand)
// mit den Ergebnissen dieses Laufs zusammen und liefert sie mit dem Status
// je Konto. Kein Datensatz geht verloren, nur weil ein Konto fehlt:
//
//   - Ein abgerufenes Konto liefert seine Domains neu. Meldet es eine
//     Domain nicht mehr, kommt ihr Datensatz ins Archiv (LostAt), außer
//     ein anderes abgerufenes Konto meldet sie jetzt: dann ist sie
//     umgezogen, und der alte Datensatz entfällt.
//   - Ein fehlgeschlagenes Konto behält seine Datensätze unverändert.
//   - Datensätze eines Kontos, das nicht mehr konfiguriert ist, bleiben
//     unverändert; das Konto steht mit NotConfigured im Status, bis der
//     Benutzer die Domains entfernt (Archiver.RemoveAccountDomains) oder
//     das Konto wieder hinzufügt. Meldet ein abgerufenes Konto eine dieser
//     Domains, ist sie umgezogen wie oben.
//
// statuses ist der bisherige Status der Konten; daraus stammen Name und
// letzter Erfolg eines nicht mehr konfigurierten Kontos.
func mergeAccounts(results []accountResult, domains []model.Domain, statuses []model.AccountStatus, now time.Time) ([]model.Domain, []model.AccountStatus) {
	configured := make(map[string]bool, len(results))
	// Namen, die ein abgerufenes Konto meldet, mit seiner ID
	listedBy := map[string]map[string]bool{}
	for _, r := range results {
		configured[r.status.ID] = true
		if r.failed {
			continue
		}
		for _, d := range r.domains {
			if listedBy[d.Name] == nil {
				listedBy[d.Name] = map[string]bool{}
			}
			listedBy[d.Name][r.status.ID] = true
		}
	}
	movedAway := func(d model.Domain) bool {
		for id := range listedBy[d.Name] {
			if id != d.Account {
				return true
			}
		}
		return false
	}

	var out []model.Domain
	accounts := make([]model.AccountStatus, 0, len(results))
	for _, r := range results {
		own := previousDomains(domains, r.status.ID)
		fetched := own
		if !r.failed {
			fetched = slices.Clone(r.domains)
			for _, d := range own {
				if listedBy[d.Name][d.Account] || movedAway(d) {
					continue
				}
				if !d.Archived() {
					at := now
					d.ArchivedAt, d.LostAt = &at, &at
				}
				fetched = append(fetched, d)
			}
		}
		r.status.Domains = len(fetched)
		out = append(out, fetched...)
		accounts = append(accounts, r.status)
	}

	orphans := map[string]int{}
	for _, d := range domains {
		if d.Source != model.SourceRegistrar || configured[d.Account] || movedAway(d) {
			continue
		}
		orphans[d.Account]++
		out = append(out, d)
	}
	known := make(map[string]model.AccountStatus, len(statuses))
	for _, st := range statuses {
		known[st.ID] = st
	}
	for _, id := range slices.Sorted(maps.Keys(orphans)) {
		st, ok := known[id]
		if !ok {
			st = model.AccountStatus{ID: id}
		}
		st.Error = ""
		st.NotConfigured = true
		st.Domains = orphans[id]
		accounts = append(accounts, st)
	}
	return out, accounts
}

// carryArchived übernimmt den Archivstatus der Registrar-Domains aus
// domains in die abgerufenen. Liefert ein Registrar eine Domain weiter, die
// der Benutzer archiviert hat, bleibt sie archiviert; ihre übrigen Daten
// werden still aktualisiert. Hat der Sync sie archiviert, weil sie fehlte
// (LostAt), holt er sie aus dem Archiv.
func carryArchived(results []accountResult, domains []model.Domain) {
	archivedAt := map[string]*time.Time{}
	for _, d := range domains {
		if d.Source == model.SourceRegistrar && d.LostAt == nil {
			archivedAt[d.Account+"\x00"+d.Name] = d.ArchivedAt
		}
	}
	for i := range results {
		if results[i].failed {
			continue
		}
		for j := range results[i].domains {
			d := &results[i].domains[j]
			d.ArchivedAt, d.LostAt = archivedAt[d.Account+"\x00"+d.Name], nil
		}
	}
}

func previousDomains(domains []model.Domain, accountID string) []model.Domain {
	var out []model.Domain
	for _, d := range domains {
		if d.Source == model.SourceRegistrar && d.Account == accountID {
			out = append(out, d)
		}
	}
	return out
}

func shorten(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= maxErrorLength {
		return s
	}
	// An einer Rune-Grenze kürzen, damit kein ungültiges UTF-8 entsteht
	cut := maxErrorLength
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

func (s *Syncer) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// logDomainChanges schreibt auf DEBUG je Domain eines Kontos, was sich
// gegenüber dem letzten Bestand geändert hat: added, removed, changed (mit
// den Feldern) oder unchanged.
func (s *Syncer) logDomainChanges(ctx context.Context, accountID string, before, after []model.Domain) {
	log := s.logger()
	if !log.Enabled(ctx, slog.LevelDebug) {
		return
	}
	old := make(map[string]model.Domain, len(before))
	for _, d := range before {
		old[d.Name] = d
	}
	for _, d := range after {
		prev, existed := old[d.Name]
		delete(old, d.Name)
		switch fields := ChangedFields(prev, d); {
		case !existed:
			log.Debug("domain synced", "account", accountID, "domain", d.Name, "change", "added")
		case len(fields) > 0:
			log.Debug("domain synced", "account", accountID, "domain", d.Name, "change", "changed", "fields", fields)
		default:
			log.Debug("domain synced", "account", accountID, "domain", d.Name, "change", "unchanged")
		}
	}
	for _, name := range slices.Sorted(maps.Keys(old)) {
		log.Debug("domain synced", "account", accountID, "domain", name, "change", "removed")
	}
}

// ChangedFields nennt die Felder aus Registrar-Daten, in denen sich a und b
// unterscheiden, mit ihren JSON-Namen. Zeitstempel des Abrufs zählen nicht.
func ChangedFields(a, b model.Domain) []string {
	var out []string
	add := func(name string, differs bool) {
		if differs {
			out = append(out, name)
		}
	}
	add("status", a.Status != b.Status)
	add("locked", !equalPtr(a.Locked, b.Locked))
	add("expires", !equalTime(a.Expires, b.Expires))
	add("created", !equalTime(a.Created, b.Created))
	add("auto_renew", !equalPtr(a.AutoRenew, b.AutoRenew))
	add("cost", !equalPtr(a.Cost, b.Cost))
	add("prices", !slices.Equal(a.Prices, b.Prices))
	return out
}

func equalPtr[T comparable](a, b *T) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func equalTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

func (s *Syncer) logger() *slog.Logger {
	if s.Logger != nil {
		return s.Logger
	}
	return slog.New(slog.DiscardHandler)
}

// durationMillis rundet auf Mikrosekunden, damit kurze Läufe nicht als 0 erscheinen.
func durationMillis(d time.Duration) float64 {
	return float64(d.Microseconds()) / 1000
}

// FailureHint sagt, wo bei einem fehlgeschlagenen Konto zu suchen ist. Die
// Adapter hängen eigene Hinweise an ihre API-Fehler an; dies deckt die
// Fehler ab, die bei allen Adaptern gleich sind.
func FailureHint(err error) string {
	var netErr net.Error
	switch {
	case errors.Is(err, registrar.ErrWaitTooLong):
		return "the registrar limits the number of requests; the next sync tries again. If it keeps happening, set a longer sync_interval (DOMAINHAVEN_SYNC_INTERVAL)"
	case errors.Is(err, registrar.ErrTimeLimit):
		return "the registrar answered too slowly or asked for long pauses; the next sync tries again. DOMAINHAVEN_LOG_LEVEL=debug logs the duration of every request"
	case errors.Is(err, context.DeadlineExceeded):
		return "the registrar did not answer in time; check that the container can reach the registrar API over HTTPS"
	case errors.Is(err, secret.ErrNotFound):
		return "set the environment variable named in the error, or its _FILE variant, and restart the container"
	case errors.Is(err, context.Canceled):
		return "the sync was stopped, for example because the container shut down"
	case errors.As(err, &netErr):
		return "the registrar API could not be reached; check DNS and outbound HTTPS from the container"
	}
	return "check the error and the account at the registrar; DOMAINHAVEN_LOG_LEVEL=debug logs every API request, without secrets"
}

// emit schreibt ein Ereignis des Syncs ins Audit-Log. Sync-Läufe sind
// laufender Betrieb und folgen der Logstufe (audit.Event.Routine).
func (s *Syncer) emit(ctx context.Context, e audit.Event) {
	if s.Audit != nil {
		e.Routine = true
		s.Audit.Emit(ctx, e)
	}
}

// ErrBusy meldet, dass schon ein Sync läuft oder wartet.
var ErrBusy = errors.New("sync already running")
