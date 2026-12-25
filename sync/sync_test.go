package sync

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/audit"
	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/registrar"
	"github.com/domainhaven/domainhaven/secret"
	"github.com/domainhaven/domainhaven/store"
)

var fixedNow = time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)

// fakeReaders liefert je Konto eine feste Liste oder einen Fehler.
type fakeReaders struct {
	domains map[string][]model.Domain
	errs    map[string]error
}

type fakeReader struct {
	domains []model.Domain
	err     error
}

func (f fakeReader) ListDomains(context.Context) ([]model.Domain, error) { return f.domains, f.err }

func (f fakeReaders) registry(t *testing.T) *registrar.Registry {
	t.Helper()
	r := registrar.NewRegistry()
	err := r.Register("fake", func(_ context.Context, a model.RegistrarAccount, _ registrar.Deps) (registrar.Reader, error) {
		return fakeReader{domains: f.domains[a.ID], err: f.errs[a.ID]}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

type recordingAudit struct{ events []audit.Event }

func (r *recordingAudit) Emit(_ context.Context, e audit.Event) { r.events = append(r.events, e) }

type recordingPublisher struct{ published []model.Dataset }

func (p *recordingPublisher) Publish(_ context.Context, ds model.Dataset) error {
	p.published = append(p.published, ds)
	return nil
}

func accounts(ids ...string) []model.RegistrarAccount {
	out := make([]model.RegistrarAccount, 0, len(ids))
	for _, id := range ids {
		out = append(out, model.RegistrarAccount{ID: id, Adapter: "fake"})
	}
	return out
}

func domain(name string) model.Domain {
	exp := fixedNow.AddDate(1, 0, 0)
	return model.Domain{Name: name, Expires: &exp}
}

func newSyncer(t *testing.T, readers fakeReaders, accts []model.RegistrarAccount, st store.Store) (*Syncer, *recordingAudit, *recordingPublisher) {
	t.Helper()
	a, p := &recordingAudit{}, &recordingPublisher{}
	return &Syncer{
		Accounts: registrar.StaticAccounts(accts),
		Registry: readers.registry(t),
		Repo:     &Repo{Store: st, Publisher: p},
		Audit:    a,
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now:      func() time.Time { return fixedNow },
	}, a, p
}

func TestRunWritesDomainsOfAllAccountsSorted(t *testing.T) {
	t.Parallel()
	// Arrange
	st := store.NewJSONFile(t.TempDir())
	readers := fakeReaders{domains: map[string][]model.Domain{
		"a": {domain("zeta.example"), domain("alpha.example")},
		"b": {domain("mid.example")},
	}}
	s, _, pub := newSyncer(t, readers, accounts("a", "b"), st)

	// Act
	res, err := s.Run(context.Background())

	// Assert
	if err != nil || res.Failed() != 0 || res.Domains != 3 {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	ds, _ := st.Load(context.Background())
	got := []string{}
	for _, d := range ds.Domains {
		got = append(got, d.Account+"/"+d.Name)
		if d.Source != model.SourceRegistrar {
			t.Errorf("%s: source = %q", d.Name, d.Source)
		}
	}
	if strings.Join(got, ",") != "a/alpha.example,b/mid.example,a/zeta.example" {
		t.Errorf("domains = %v", got)
	}
	if len(ds.Accounts) != 2 || ds.Accounts[0].LastSuccess == nil || ds.Accounts[1].Domains != 1 {
		t.Errorf("accounts = %+v", ds.Accounts)
	}
	if len(pub.published) != 1 {
		t.Errorf("published %d times", len(pub.published))
	}
}

func TestFailingAccountKeepsOthersAndItsPreviousDomains(t *testing.T) {
	t.Parallel()
	// Arrange
	st := store.NewJSONFile(t.TempDir())
	readers := fakeReaders{domains: map[string][]model.Domain{
		"a": {domain("a1.example")},
		"b": {domain("b1.example"), domain("b2.example")},
	}}
	s, rec, _ := newSyncer(t, readers, accounts("a", "b"), st)
	if _, err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	firstSuccess := fixedNow
	readers.errs = map[string]error{"b": errors.New("inwx account.login: code 2400: temporary failure")}
	readers.domains["a"] = append(readers.domains["a"], domain("a2.example"))
	s.Registry = readers.registry(t)
	s.Now = func() time.Time { return fixedNow.Add(6 * time.Hour) }

	// Act
	res, err := s.Run(context.Background())

	// Assert
	if err != nil || res.Failed() != 1 {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	ds, _ := st.Load(context.Background())
	if len(ds.Domains) != 4 {
		t.Fatalf("domains = %+v", ds.Domains)
	}
	b := ds.Accounts[1]
	if b.Error == "" || !strings.Contains(b.Error, "2400") || b.LastSuccess == nil || !b.LastSuccess.Equal(firstSuccess) || b.Domains != 2 {
		t.Errorf("status b = %+v", b)
	}
	if ds.Accounts[0].Error != "" || ds.Accounts[0].Domains != 2 {
		t.Errorf("status a = %+v", ds.Accounts[0])
	}
	failures := 0
	for _, e := range rec.events {
		if e.Action == "sync.account" && e.Outcome == audit.OutcomeFailure && e.Account == "b" {
			failures++
		}
		// Sync-Ereignisse sind laufender Betrieb und folgen der Logstufe
		if !e.Routine {
			t.Errorf("%s is not marked as routine", e.Action)
		}
	}
	if failures != 1 {
		t.Errorf("audit events = %+v", rec.events)
	}
}

func TestRunKeepsManualDomainsAndDomainsOfRemovedAccounts(t *testing.T) {
	t.Parallel()
	// Arrange
	st := store.NewJSONFile(t.TempDir())
	prev := model.NewDataset()
	prev.Domains = []model.Domain{
		{Name: "manual.example", Source: model.SourceManual},
		{Name: "old.example", Account: "gone", Source: model.SourceRegistrar},
	}
	if err := st.Save(context.Background(), prev); err != nil {
		t.Fatal(err)
	}
	readers := fakeReaders{domains: map[string][]model.Domain{"a": {domain("a1.example")}}}
	s, _, _ := newSyncer(t, readers, accounts("a"), st)

	// Act
	if _, err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}

	// Assert
	ds, _ := st.Load(context.Background())
	names := []string{}
	for _, d := range ds.Domains {
		names = append(names, d.Name)
	}
	if strings.Join(names, ",") != "a1.example,manual.example,old.example" {
		t.Errorf("domains = %v", names)
	}
	if len(ds.Accounts) != 2 || ds.Accounts[1].ID != "gone" || !ds.Accounts[1].NotConfigured || ds.Accounts[1].Domains != 1 {
		t.Errorf("accounts = %+v", ds.Accounts)
	}
}

func TestRunIsIdempotent(t *testing.T) {
	t.Parallel()
	// Arrange
	dir := t.TempDir()
	st := store.NewJSONFile(dir)
	readers := fakeReaders{
		domains: map[string][]model.Domain{"a": {domain("b.example"), domain("a.example")}},
		errs:    map[string]error{"c": errors.New("offline")},
	}
	s, _, _ := newSyncer(t, readers, accounts("a", "c"), st)
	if _, err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	first, _ := os.ReadFile(filepath.Join(dir, store.DomainsFile))

	// Act
	if _, err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}

	// Assert
	second, _ := os.ReadFile(filepath.Join(dir, store.DomainsFile))
	if !bytes.Equal(first, second) {
		t.Fatalf("second run changed the file:\n%s\n---\n%s", first, second)
	}
}

func TestAdapterCannotWriteIntoOtherAccounts(t *testing.T) {
	t.Parallel()
	// Arrange
	st := store.NewJSONFile(t.TempDir())
	forged := domain("x.example")
	forged.Account, forged.Source = "other", model.SourceManual
	readers := fakeReaders{domains: map[string][]model.Domain{"a": {forged, {Name: ""}}}}
	s, _, _ := newSyncer(t, readers, accounts("a"), st)

	// Act
	if _, err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}

	// Assert
	ds, _ := st.Load(context.Background())
	if len(ds.Domains) != 1 || ds.Domains[0].Account != "a" || ds.Domains[0].Source != model.SourceRegistrar {
		t.Fatalf("domains = %+v", ds.Domains)
	}
}

type failingStore struct{ store.Store }

func (failingStore) Load(context.Context) (model.Dataset, error) { return model.NewDataset(), nil }
func (failingStore) Save(context.Context, model.Dataset) error   { return errors.New("disk full") }

func TestRunReportsStoreFailure(t *testing.T) {
	t.Parallel()
	// Arrange
	s, _, pub := newSyncer(t, fakeReaders{}, accounts(), failingStore{})

	// Act
	_, err := s.Run(context.Background())

	// Assert
	if err == nil || !strings.Contains(err.Error(), "disk full") || len(pub.published) != 0 {
		t.Fatalf("err = %v, published = %d", err, len(pub.published))
	}
}

func TestShortenKeepsValidUTF8(t *testing.T) {
	t.Parallel()
	// Arrange
	long := strings.Repeat("ä", maxErrorLength)

	// Act
	got := shorten(long)

	// Assert
	if len(got) > maxErrorLength+len("…") || !strings.HasSuffix(got, "…") || strings.ContainsRune(got, '�') {
		t.Fatalf("len = %d", len(got))
	}
}

func TestRunLogsEachAccountWithDurationAndAHintOnFailure(t *testing.T) {
	t.Parallel()
	// Arrange
	readers := fakeReaders{
		domains: map[string][]model.Domain{"ok": {domain("fine.example")}},
		errs:    map[string]error{"down": fmt.Errorf("secret %q: %w", "password", secret.ErrNotFound)},
	}
	s, _, _ := newSyncer(t, readers, accounts("ok", "down"), store.NewJSONFile(t.TempDir()))
	logs := &strings.Builder{}
	s.Logger = slog.New(slog.NewTextHandler(logs, nil))

	// Act
	_, _ = s.Run(context.Background())

	// Assert
	out := logs.String()
	for _, want := range []string{
		`msg="account synced" account=ok adapter=fake domains=1 duration_ms=`,
		`level=WARN msg="account sync failed" account=down adapter=fake duration_ms=`,
		`hint="set the environment variable named in the error`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("log lacks %q:\n%s", want, out)
		}
	}
}

func TestFailureHint(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		err  error
		want string
	}{
		"wait too long":  {fmt.Errorf("ionos: %w", registrar.ErrWaitTooLong), "longer sync_interval"},
		"time limit":     {fmt.Errorf("%w: %w", registrar.ErrTimeLimit, context.Canceled), "answered too slowly"},
		"timeout":        {fmt.Errorf("inwx: %w", context.DeadlineExceeded), "did not answer in time"},
		"missing secret": {fmt.Errorf("secret %q: %w", "api_key", secret.ErrNotFound), "_FILE variant"},
		"network":        {&net.DNSError{Err: "no such host", Name: "api.example"}, "DNS and outbound HTTPS"},
		"other":          {errors.New("code 2200"), "DOMAINHAVEN_LOG_LEVEL=debug"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Act
			got := FailureHint(tc.err)

			// Assert
			if !strings.Contains(got, tc.want) {
				t.Fatalf("FailureHint = %q, want it to contain %q", got, tc.want)
			}
		})
	}
}

func TestRunLogsEachDomainChangeAtDebug(t *testing.T) {
	t.Parallel()
	// Arrange
	st := store.NewJSONFile(t.TempDir())
	first, _, _ := newSyncer(t, fakeReaders{domains: map[string][]model.Domain{"a": {domain("kept.example"), domain("moved.example")}}}, accounts("a"), st)
	if _, err := first.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	locked := true
	changed := domain("moved.example")
	changed.Locked = &locked
	s, _, _ := newSyncer(t, fakeReaders{domains: map[string][]model.Domain{"a": {domain("kept.example"), changed, domain("new.example")}}}, accounts("a"), st)
	logs := &strings.Builder{}
	s.Logger = slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))

	// Act
	if _, err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}

	// Assert
	out := logs.String()
	for _, want := range []string{
		`msg="domain synced" account=a domain=kept.example change=unchanged`,
		`msg="domain synced" account=a domain=moved.example change=changed fields=[locked]`,
		`msg="domain synced" account=a domain=new.example change=added`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("log lacks %q:\n%s", want, out)
		}
	}
}

func TestRunLogsRemovedDomainsAndNothingAtInfo(t *testing.T) {
	t.Parallel()
	// Arrange
	st := store.NewJSONFile(t.TempDir())
	first, _, _ := newSyncer(t, fakeReaders{domains: map[string][]model.Domain{"a": {domain("gone.example")}}}, accounts("a"), st)
	if _, err := first.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	debugLogs, infoLogs := &strings.Builder{}, &strings.Builder{}
	debug, _, _ := newSyncer(t, fakeReaders{domains: map[string][]model.Domain{"a": {}}}, accounts("a"), st)
	debug.Logger = slog.New(slog.NewTextHandler(debugLogs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	info, _, _ := newSyncer(t, fakeReaders{domains: map[string][]model.Domain{"a": {}}}, accounts("a"), store.NewJSONFile(t.TempDir()))
	info.Logger = slog.New(slog.NewTextHandler(infoLogs, nil))

	// Act
	_, _ = debug.Run(context.Background())
	_, _ = info.Run(context.Background())

	// Assert
	if !strings.Contains(debugLogs.String(), "domain=gone.example change=removed") {
		t.Errorf("no removed line:\n%s", debugLogs.String())
	}
	if strings.Contains(infoLogs.String(), "domain synced") {
		t.Errorf("domain lines at info:\n%s", infoLogs.String())
	}
}

func TestChangedFieldsIgnoresFetchTime(t *testing.T) {
	t.Parallel()
	// Arrange
	a, b := domain("x.example"), domain("x.example")
	fetched := fixedNow
	b.FetchedAt = &fetched
	b.Status = "ok"
	b.Cost = &model.Cost{Renewal: "12.00", Currency: "EUR"}

	// Act
	got := ChangedFields(a, b)

	// Assert
	if strings.Join(got, ",") != "status,cost" {
		t.Fatalf("ChangedFields = %v", got)
	}
}

func TestRunSkipsAccountsWithoutAPIAndReadsTheCurrentAccounts(t *testing.T) {
	t.Parallel()
	// Arrange
	st := store.NewJSONFile(t.TempDir())
	readers := fakeReaders{domains: map[string][]model.Domain{"a": {domain("a.example")}, "b": {domain("b.example")}}}
	set := registrar.NewAccountSet(append(accounts("a"), model.RegistrarAccount{ID: "hetzner", Adapter: registrar.AdapterManual}))
	s, _, _ := newSyncer(t, readers, nil, st)
	s.Accounts = set

	// Act
	first, err1 := s.Run(context.Background())
	set.Set(accounts("b"))
	second, err2 := s.Run(context.Background())

	// Assert
	if err1 != nil || err2 != nil || len(first.Accounts) != 1 || first.Accounts[0].ID != "a" || first.Failed() != 0 {
		t.Fatalf("first = %+v, errs = %v %v", first, err1, err2)
	}
	ds, _ := st.Load(context.Background())
	// a ist nicht mehr konfiguriert: seine Domain bleibt, das Konto ist markiert
	if len(second.Accounts) != 2 || second.Accounts[0].ID != "b" || second.Accounts[1].ID != "a" || !second.Accounts[1].NotConfigured ||
		len(ds.Domains) != 2 || ds.Domains[0].Name != "a.example" || ds.Domains[1].Name != "b.example" {
		t.Errorf("second = %+v, domains = %+v", second, ds.Domains)
	}
}

type recordingObserver struct{ seen []model.Dataset }

func (o *recordingObserver) Observe(_ context.Context, ds model.Dataset) { o.seen = append(o.seen, ds) }

func TestRunHandsTheSavedDatasetToTheObserver(t *testing.T) {
	t.Parallel()
	// Arrange
	st := store.NewJSONFile(t.TempDir())
	readers := fakeReaders{domains: map[string][]model.Domain{"a": {domain("alpha.example")}}, errs: map[string]error{"b": errors.New("down")}}
	s, _, _ := newSyncer(t, readers, accounts("a", "b"), st)
	obs := &recordingObserver{}
	s.Observer = obs

	// Act
	_, err := s.Run(context.Background())

	// Assert
	if err != nil || len(obs.seen) != 1 {
		t.Fatalf("err = %v, observed = %d", err, len(obs.seen))
	}
	if ds := obs.seen[0]; len(ds.Domains) != 1 || len(ds.Accounts) != 2 || ds.Accounts[1].Error == "" {
		t.Errorf("observed = %+v", ds)
	}
}

func TestRunDoesNotObserveAFailedSave(t *testing.T) {
	t.Parallel()
	// Arrange
	s, _, _ := newSyncer(t, fakeReaders{}, accounts(), failingStore{})
	obs := &recordingObserver{}
	s.Observer = obs

	// Act
	_, err := s.Run(context.Background())

	// Assert
	if err == nil || len(obs.seen) != 0 {
		t.Fatalf("err = %v, observed = %d", err, len(obs.seen))
	}
}
