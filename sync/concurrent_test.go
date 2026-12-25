package sync

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	stdsync "sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/domainhaven/domainhaven/audit"
	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/registrar"
	"github.com/domainhaven/domainhaven/store"
)

// slowAccounts sind Konten, deren Abruf je Konto delay dauert. Sie zählen,
// wie viele Abrufe gleichzeitig laufen.
type slowAccounts struct {
	delay map[string]time.Duration
	errs  map[string]error

	mu      stdsync.Mutex // schützt running und peak
	running int
	peak    int
}

func (f *slowAccounts) ListDomains(ctx context.Context, id string) ([]model.Domain, error) {
	f.mu.Lock()
	f.running++
	f.peak = max(f.peak, f.running)
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.running--
		f.mu.Unlock()
	}()
	select {
	case <-time.After(f.delay[id]):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if err := f.errs[id]; err != nil {
		return nil, err
	}
	return []model.Domain{domain(id + "-1.example"), domain(id + "-2.example")}, nil
}

type slowReader struct {
	f  *slowAccounts
	id string
}

func (r slowReader) ListDomains(ctx context.Context) ([]model.Domain, error) {
	return r.f.ListDomains(ctx, r.id)
}

// newSlowSyncer liefert einen Syncer für ids; das erste Konto ist das
// langsamste, damit die Konten in umgekehrter Reihenfolge fertig werden.
func newSlowSyncer(t *testing.T, dir string, ids ...string) (*Syncer, *slowAccounts, *recordingAudit) {
	t.Helper()
	f := &slowAccounts{delay: map[string]time.Duration{}, errs: map[string]error{}}
	for i, id := range ids {
		f.delay[id] = time.Duration(len(ids)-i) * time.Minute
	}
	registry := registrar.NewRegistry()
	err := registry.Register("fake", func(_ context.Context, a model.RegistrarAccount, _ registrar.Deps) (registrar.Reader, error) {
		return slowReader{f: f, id: a.ID}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	rec := &recordingAudit{}
	s := &Syncer{
		Accounts: registrar.StaticAccounts(accounts(ids...)),
		Registry: registry,
		Repo:     &Repo{Store: store.NewJSONFile(dir), Now: func() time.Time { return fixedNow }},
		Audit:    rec,
		Now:      func() time.Time { return fixedNow },
	}
	return s, f, rec
}

func TestAccountsAreFetchedConcurrentlyWithTheSequentialResult(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange
		ids := []string{"a", "b", "c", "d"}
		seqDir, conDir := t.TempDir(), t.TempDir()
		seq, _, seqAudit := newSlowSyncer(t, seqDir, ids...)
		seq.concurrentAccounts = 1
		con, fake, conAudit := newSlowSyncer(t, conDir, ids...)
		fake.errs["b"] = errors.New("api error")

		// Act
		start := time.Now()
		if _, err := seq.Run(t.Context()); err != nil {
			t.Fatal(err)
		}
		seqTook := time.Since(start)
		start = time.Now()
		res, err := con.Run(t.Context())
		conTook := time.Since(start)

		// Assert
		if err != nil {
			t.Fatal(err)
		}
		if seqTook != 10*time.Minute || conTook != 4*time.Minute {
			t.Errorf("sequential took %s, concurrent %s; want 10m0s and 4m0s", seqTook, conTook)
		}
		if fake.peak != len(ids) {
			t.Errorf("at most %d fetches ran at once, want %d", fake.peak, len(ids))
		}
		// Nur b scheitert; die anderen Konten bleiben davon unberührt
		if res.Failed() != 1 || res.Accounts[1].ID != "b" || res.Accounts[1].Error != "api error" {
			t.Errorf("accounts = %+v, want only b failed", res.Accounts)
		}
		for _, i := range []int{0, 2, 3} {
			if st := res.Accounts[i]; st.Error != "" || st.Domains != 2 {
				t.Errorf("account %s = %+v, want 2 domains", st.ID, st)
			}
		}
		if got, want := accountActions(conAudit.events), "sync.account a success,sync.account b failure,sync.account c success,sync.account d success"; got != want {
			t.Errorf("audit = %s, want %s", got, want)
		}
		if got := accountActions(seqAudit.events); got != strings.Replace(accountActions(conAudit.events), "b failure", "b success", 1) {
			t.Errorf("sequential audit = %s", got)
		}
	})
}

func TestConcurrentFetchGivesTheSameFileAsTheSequentialOne(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange
		ids := []string{"a", "b", "c", "d", "e", "f"}
		seqDir, conDir := t.TempDir(), t.TempDir()
		seq, _, _ := newSlowSyncer(t, seqDir, ids...)
		seq.concurrentAccounts = 1
		con, _, _ := newSlowSyncer(t, conDir, ids...)

		// Act
		if _, err := seq.Run(t.Context()); err != nil {
			t.Fatal(err)
		}
		if _, err := con.Run(t.Context()); err != nil {
			t.Fatal(err)
		}

		// Assert
		want := readFile(t, filepath.Join(seqDir, "domains.json"))
		if got := readFile(t, filepath.Join(conDir, "domains.json")); !bytes.Equal(got, want) {
			t.Errorf("domains.json differs:\nconcurrent %s\nsequential %s", got, want)
		}
	})
}

func TestConcurrentFetchIsBounded(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange: zehn Konten zu je einer Minute
		ids := make([]string, 10)
		for i := range ids {
			ids[i] = fmt.Sprintf("acct%02d", i)
		}
		s, fake, _ := newSlowSyncer(t, t.TempDir(), ids...)
		for _, id := range ids {
			fake.delay[id] = time.Minute
		}

		// Act
		start := time.Now()
		res, err := s.Run(t.Context())
		took := time.Since(start)

		// Assert
		if err != nil || res.Failed() != 0 || len(res.Accounts) != len(ids) {
			t.Fatalf("res = %+v, err = %v", res, err)
		}
		if fake.peak != maxConcurrentAccounts {
			t.Errorf("at most %d fetches ran at once, want %d", fake.peak, maxConcurrentAccounts)
		}
		if took != 3*time.Minute {
			t.Errorf("took %s, want 3m0s for 10 accounts, %d at a time", took, maxConcurrentAccounts)
		}
	})
}

func TestCancelledSyncStopsAllFetches(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange: mehr Konten als gleichzeitig laufen dürfen
		s, fake, _ := newSlowSyncer(t, t.TempDir(), "a", "b", "c", "d", "e", "f")
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(30*time.Second, cancel)

		// Act
		start := time.Now()
		res, _ := s.Run(ctx)
		took := time.Since(start)

		// Assert: kein Abruf läuft weiter, wenn Run zurückkehrt
		if took != 30*time.Second {
			t.Errorf("took %s, want 30s", took)
		}
		fake.mu.Lock()
		running := fake.running
		fake.mu.Unlock()
		if running != 0 {
			t.Errorf("%d fetches still running", running)
		}
		if len(res.Accounts) != 6 {
			t.Fatalf("accounts = %+v, want all 6", res.Accounts)
		}
		for _, st := range res.Accounts {
			if !strings.Contains(st.Error, context.Canceled.Error()) {
				t.Errorf("account %s error = %q, want it cancelled", st.ID, st.Error)
			}
		}
	})
}

func accountActions(events []audit.Event) string {
	var out []string
	for _, e := range events {
		if e.Action == "sync.account" {
			out = append(out, fmt.Sprintf("%s %s %s", e.Action, e.Account, e.Outcome))
		}
	}
	return strings.Join(out, ",")
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
