package notify

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/store"
)

// recorder ist ein Notifier, der Nachrichten sammelt; fail lässt jeden
// Versand scheitern.
type recorder struct {
	sent []Message
	fail bool
}

func (r *recorder) Notify(_ context.Context, m Message) error {
	if r.fail {
		return errors.New("offline")
	}
	r.sent = append(r.sent, m)
	return nil
}

func (r *recorder) titles() []string {
	out := make([]string, len(r.sent))
	for i, m := range r.sent {
		out[i] = m.Title
	}
	return out
}

// memState ist ein NotifyStore im Speicher.
type memState struct {
	state   model.NotifyState
	loadErr error
	saveErr error
	saves   int
}

func (m *memState) LoadNotifyState(context.Context) (model.NotifyState, error) {
	if m.loadErr != nil {
		return model.NotifyState{}, m.loadErr
	}
	if m.state.Expiry == nil {
		m.state = model.NewNotifyState()
	}
	return m.state, nil
}

func (m *memState) SaveNotifyState(_ context.Context, s model.NotifyState) error {
	m.saves++
	if m.saveErr != nil {
		return m.saveErr
	}
	m.state = s
	return nil
}

var start = time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC)

func at(days int) *time.Time {
	t := start.AddDate(0, 0, days).Add(time.Hour)
	return &t
}

func boolPtr(b bool) *bool { return &b }

func newService(n Notifier, st store.NotifyStore, now *time.Time) *Service {
	return &Service{Notifier: n, State: st, Days: DefaultDays, BaseURL: "https://dh.example/base/", Now: func() time.Time { return *now }}
}

func dataset(domains ...model.Domain) model.Dataset {
	ds := model.NewDataset()
	ds.Domains = domains
	return ds
}

func TestExpiryReminderComesOncePerThreshold(t *testing.T) {
	t.Parallel()
	// Arrange
	rec, st := &recorder{}, &memState{}
	now := start
	svc := newService(rec, st, &now)
	ds := dataset(model.Domain{Name: "example-com.test", Account: "inwx-main", Source: model.SourceRegistrar, Expires: at(40), AutoRenew: boolPtr(false)})

	// Act: von 40 Tagen bis zum Ablauf jeden Tag einmal
	for day := range 45 {
		now = start.AddDate(0, 0, day)
		svc.Observe(context.Background(), ds)
	}

	// Assert
	want := []string{"example-com.test expires in 30 days", "example-com.test expires in 14 days", "example-com.test expires in 7 days",
		"example-com.test expires tomorrow", "example-com.test expired yesterday"}
	if got := rec.titles(); !slices.Equal(got, want) {
		t.Fatalf("titles = %q", got)
	}
	first := rec.sent[0]
	if first.Priority != PriorityDefault || first.Click != "https://dh.example/base/?page=domain-example-com.test" ||
		!strings.Contains(first.Body, "Registrar account: inwx-main") || !strings.Contains(first.Body, "Auto-renew is off.") ||
		!strings.Contains(first.Body, "10 Feb 2027") {
		t.Errorf("first = %+v", first)
	}
	if rec.sent[2].Priority != PriorityHigh {
		t.Errorf("7 days priority = %d", rec.sent[2].Priority)
	}
	if last := rec.sent[4]; last.Tags[0] != tagExpired {
		t.Errorf("expired = %+v", last)
	}
}

func TestExpiryReminderSendsOnlyTheSmallestThresholdAfterAPause(t *testing.T) {
	t.Parallel()
	// Arrange
	rec, st := &recorder{}, &memState{}
	now := start
	svc := newService(rec, st, &now)
	ds := dataset(model.Domain{Name: "example-com.test", Source: model.SourceManual, Expires: at(5), AutoRenew: boolPtr(true)})

	// Act
	svc.Observe(context.Background(), ds)
	svc.Observe(context.Background(), ds)

	// Assert
	if got := rec.titles(); !slices.Equal(got, []string{"example-com.test expires in 6 days"}) {
		t.Fatalf("titles = %q", got)
	}
	if b := rec.sent[0].Body; !strings.Contains(b, "Entered by hand") || !strings.Contains(b, "Auto-renew is on.") {
		t.Errorf("body = %q", b)
	}
	if got := st.state.Expiry["example-com.test"].Days; !slices.Equal(got, []int{7, 14, 30}) {
		t.Errorf("days = %v", got)
	}
}

func TestExpiryReminderStartsAgainAfterARenewal(t *testing.T) {
	t.Parallel()
	// Arrange
	rec, st := &recorder{}, &memState{}
	now := start
	svc := newService(rec, st, &now)
	svc.Observe(context.Background(), dataset(model.Domain{Name: "example-com.test", Source: model.SourceManual, Expires: at(10)}))

	// Act: verlängert um ein Jahr, dann wieder kurz vor Ablauf
	renewed := start.AddDate(1, 0, 10)
	svc.Observe(context.Background(), dataset(model.Domain{Name: "example-com.test", Source: model.SourceManual, Expires: &renewed}))
	now = renewed.AddDate(0, 0, -20)
	svc.Observe(context.Background(), dataset(model.Domain{Name: "example-com.test", Source: model.SourceManual, Expires: &renewed}))

	// Assert
	if got := rec.titles(); !slices.Equal(got, []string{"example-com.test expires in 11 days", "example-com.test expires in 20 days"}) {
		t.Fatalf("titles = %q", got)
	}
}

func TestExpiryReminderSkipsArchivedAndUndatedDomainsAndForgetsThem(t *testing.T) {
	t.Parallel()
	// Arrange
	rec, st := &recorder{}, &memState{}
	st.state = model.NewNotifyState()
	st.state.Expiry["gone.example"] = model.ExpiryReminder{Expires: *at(3), Days: []int{7}}
	now := start
	svc := newService(rec, st, &now)
	archived := start.AddDate(0, 0, -1)
	ds := dataset(
		model.Domain{Name: "archived.example", Source: model.SourceManual, Expires: at(3), ArchivedAt: &archived},
		model.Domain{Name: "undated.example", Source: model.SourceManual},
	)

	// Act
	svc.Observe(context.Background(), ds)

	// Assert
	if len(rec.sent) != 0 || len(st.state.Expiry) != 0 || st.saves != 1 {
		t.Fatalf("sent = %q, state = %+v, saves = %d", rec.titles(), st.state.Expiry, st.saves)
	}
}

func TestExpiryReminderUsesTheEarliestRecordOfAName(t *testing.T) {
	t.Parallel()
	// Arrange
	rec, st := &recorder{}, &memState{}
	now := start
	svc := newService(rec, st, &now)
	rdapExpiry := start.AddDate(0, 0, 3)
	ds := dataset(
		model.Domain{Name: "xn--mnchen-3ya.test", Account: "a", Source: model.SourceRegistrar, Expires: at(200)},
		model.Domain{Name: "xn--mnchen-3ya.test", Source: model.SourceManual, RDAP: &model.RDAPInfo{Expires: &rdapExpiry}},
	)

	// Act
	svc.Observe(context.Background(), ds)

	// Assert
	if got := rec.titles(); !slices.Equal(got, []string{"münchen.test expires in 3 days"}) {
		t.Fatalf("titles = %q", got)
	}
}

func TestExpiryReminderSaysToday(t *testing.T) {
	t.Parallel()
	// Arrange
	rec, st := &recorder{}, &memState{}
	now := start
	svc := newService(rec, st, &now)
	expires := start.Add(time.Minute - 24*time.Hour)

	// Act
	svc.Observe(context.Background(), dataset(
		model.Domain{Name: "today.example", Source: model.SourceManual, Expires: &now},
		model.Domain{Name: "old.example", Source: model.SourceManual, Expires: &expires},
	))

	// Assert
	if got := rec.titles(); !slices.Equal(got, []string{"old.example expires today", "today.example expires today"}) {
		t.Fatalf("titles = %q", got)
	}
}

func TestExpiryRemindersBecomeOneSummaryWhenManyAreDue(t *testing.T) {
	t.Parallel()
	// Arrange
	rec, st := &recorder{}, &memState{}
	now := start
	svc := newService(rec, st, &now)
	var domains []model.Domain
	for i := range 25 {
		name := string(rune('a'+i)) + ".example"
		domains = append(domains, model.Domain{Name: name, Source: model.SourceManual, Expires: at(i - 3)})
	}

	// Act
	svc.Observe(context.Background(), dataset(domains...))
	svc.Observe(context.Background(), dataset(domains...))

	// Assert
	if len(rec.sent) != 1 {
		t.Fatalf("sent = %q", rec.titles())
	}
	m := rec.sent[0]
	if m.Title != "25 domains expire soon" || m.Priority != PriorityHigh || m.Click != "https://dh.example/base/?page=deadlines" {
		t.Errorf("summary = %+v", m)
	}
	for _, want := range []string{"a.example: expired 2 days ago", "b.example: expired yesterday", "c.example: expires today",
		"d.example: expires tomorrow", "e.example: expires in 2 days", "…and 5 more."} {
		if !strings.Contains(m.Body, want) {
			t.Errorf("body misses %q:\n%s", want, m.Body)
		}
	}
	if strings.Contains(m.Body, "y.example") {
		t.Errorf("body lists more than %d lines:\n%s", maxSummaryLines, m.Body)
	}
	if len(st.state.Expiry) != 25 {
		t.Errorf("state = %d entries", len(st.state.Expiry))
	}
}

func TestExpirySummaryKeepsDefaultPriorityWhenNothingIsUrgent(t *testing.T) {
	t.Parallel()
	// Arrange
	rec, st := &recorder{}, &memState{}
	now := start
	svc := newService(rec, st, &now)
	svc.BaseURL = ""
	var domains []model.Domain
	for i := range 6 {
		domains = append(domains, model.Domain{Name: string(rune('a'+i)) + ".example", Source: model.SourceManual, Expires: at(20 + i)})
	}

	// Act
	svc.Observe(context.Background(), dataset(domains...))

	// Assert
	if len(rec.sent) != 1 || rec.sent[0].Priority != PriorityDefault || rec.sent[0].Click != "" {
		t.Fatalf("sent = %+v", rec.sent)
	}
}

func TestExpiryRemindersAreRetriedWhenSendingFails(t *testing.T) {
	t.Parallel()
	// Arrange
	rec, st := &recorder{fail: true}, &memState{}
	now := start
	svc := newService(rec, st, &now)
	one := dataset(model.Domain{Name: "example-com.test", Source: model.SourceManual, Expires: at(3)})
	var many []model.Domain
	for i := range 6 {
		many = append(many, model.Domain{Name: string(rune('a'+i)) + ".example", Source: model.SourceManual, Expires: at(3)})
	}

	// Act
	svc.Observe(context.Background(), one)
	svc.Observe(context.Background(), dataset(many...))
	rec.fail = false
	svc.Observe(context.Background(), one)

	// Assert
	if got := rec.titles(); !slices.Equal(got, []string{"example-com.test expires in 4 days"}) {
		t.Fatalf("titles = %q", got)
	}
}

func TestNoExpiryRemindersWithoutDays(t *testing.T) {
	t.Parallel()
	// Arrange
	rec, st := &recorder{}, &memState{}
	now := start
	svc := newService(rec, st, &now)
	svc.Days = []int{}

	// Act
	svc.Observe(context.Background(), dataset(model.Domain{Name: "example-com.test", Source: model.SourceManual, Expires: at(1)}))

	// Assert
	if len(rec.sent) != 0 || st.saves != 0 {
		t.Fatalf("sent = %q, saves = %d", rec.titles(), st.saves)
	}
}

func TestSyncFailureIsReportedOncePerStreakAndOnRecovery(t *testing.T) {
	t.Parallel()
	// Arrange
	rec, st := &recorder{}, &memState{}
	now := start
	svc := newService(rec, st, &now)
	failed := model.AccountStatus{ID: "inwx-main", Adapter: "inwx", Label: "Main", LastAttempt: start, Error: "login failed: secret-detail"}
	ok := model.AccountStatus{ID: "inwx-main", Adapter: "inwx", Label: "Main", LastAttempt: start.Add(time.Hour)}
	run := func(st ...model.AccountStatus) {
		ds := model.NewDataset()
		ds.Accounts = st
		svc.Observe(context.Background(), ds)
	}

	// Act
	run(failed)
	run(failed)
	run(ok)
	run(ok)

	// Assert
	if got := rec.titles(); !slices.Equal(got, []string{"Sync failed: Main", "Sync working again: Main"}) {
		t.Fatalf("titles = %q", got)
	}
	f := rec.sent[0]
	if f.Priority != PriorityHigh || f.Click != "https://dh.example/base/?page=account-inwx-main" ||
		!strings.Contains(f.Body, "Main (inwx) at 1 Jan 2027, 09:00 UTC") || strings.Contains(f.Body, "secret-detail") {
		t.Errorf("failure = %+v", f)
	}
	if r := rec.sent[1]; r.Priority != PriorityLow || !strings.Contains(r.Body, "10:00 UTC") {
		t.Errorf("recovery = %+v", r)
	}
	if len(st.state.Accounts) != 0 {
		t.Errorf("state = %+v", st.state.Accounts)
	}
}

func TestSyncNotificationsAreRetriedAndRemovedAccountsForgotten(t *testing.T) {
	t.Parallel()
	// Arrange
	rec, st := &recorder{fail: true}, &memState{}
	st.state = model.NewNotifyState()
	st.state.Accounts["recovered"] = model.SyncAlert{Since: start}
	st.state.Accounts["removed"] = model.SyncAlert{Since: start}
	now := start
	svc := newService(rec, st, &now)
	ds := model.NewDataset()
	ds.Accounts = []model.AccountStatus{{ID: "recovered", Adapter: "ionos"}, {ID: "broken", Adapter: "ovhcloud", Error: "x"}}

	// Act
	svc.Observe(context.Background(), ds)

	// Assert
	if _, ok := st.state.Accounts["removed"]; ok {
		t.Error("removed account kept")
	}
	if _, ok := st.state.Accounts["recovered"]; !ok {
		t.Error("recovery not retried later")
	}
	if _, ok := st.state.Accounts["broken"]; ok {
		t.Error("unsent failure marked as sent")
	}
}

func TestObserveLogsStateErrors(t *testing.T) {
	t.Parallel()
	// Arrange
	rec := &recorder{}
	now := start
	broken := &memState{loadErr: errors.New("parse")}
	unwritable := &memState{saveErr: errors.New("disk full")}

	// Act
	newService(rec, broken, &now).Observe(context.Background(), dataset(model.Domain{Name: "a.example", Source: model.SourceManual, Expires: at(1)}))
	newService(rec, unwritable, &now).Observe(context.Background(), dataset(model.Domain{Name: "a.example", Source: model.SourceManual, Expires: at(1)}))

	// Assert: ohne Zustand nichts verschicken, mit kaputtem Speichern weiter verschicken
	if len(rec.sent) != 1 || unwritable.saves != 1 {
		t.Fatalf("sent = %q, saves = %d", rec.titles(), unwritable.saves)
	}
}

func TestServiceWithNtfyAndTheFileStore(t *testing.T) {
	t.Parallel()
	// Arrange
	stub := newNtfyStub(t)
	dir := t.TempDir()
	svc := &Service{Notifier: stub.ntfy(), State: store.NewNotifyJSON(dir), Days: DefaultDays, Now: func() time.Time { return start }}
	ds := dataset(model.Domain{Name: "example-com.test", Source: model.SourceManual, Expires: at(12)})

	// Act
	svc.Observe(context.Background(), ds)
	svc.Observe(context.Background(), ds)

	// Assert
	reqs := stub.got()
	if len(reqs) != 1 || reqs[0].Body.Title != "example-com.test expires in 13 days" || reqs[0].Body.Click != "" {
		t.Fatalf("requests = %+v", reqs)
	}
}

func TestTestMessage(t *testing.T) {
	t.Parallel()
	// Arrange
	rec := &recorder{}

	// Act
	errWithout := Test(context.Background(), rec, "1.2.3", "")
	errWith := Test(context.Background(), rec, "1.2.3", "https://dh.example")

	// Assert
	if errWithout != nil || errWith != nil || len(rec.sent) != 2 {
		t.Fatalf("errs = %v, %v", errWithout, errWith)
	}
	if m := rec.sent[0]; m.Title != "DomainHaven test notification" || !strings.Contains(m.Body, "DomainHaven 1.2.3") || m.Click != "" {
		t.Errorf("without = %+v", m)
	}
	if m := rec.sent[1]; m.Click != "https://dh.example/" {
		t.Errorf("with = %+v", m)
	}
}

func TestUpdateAvailableMessage(t *testing.T) {
	t.Parallel()
	// Arrange
	rec := &recorder{}

	// Act
	err := UpdateAvailable(context.Background(), rec, "0.2.0", "0.1.0", "https://github.com/domainhaven/domainhaven/releases/tag/v0.2.0")

	// Assert
	if err != nil || len(rec.sent) != 1 {
		t.Fatalf("err = %v, sent = %+v", err, rec.sent)
	}
	m := rec.sent[0]
	if m.Title != "DomainHaven 0.2.0 is available" || !strings.Contains(m.Body, "This instance runs 0.1.0") ||
		m.Click != "https://github.com/domainhaven/domainhaven/releases/tag/v0.2.0" || m.Priority != PriorityLow {
		t.Fatalf("message = %+v", m)
	}
}

func TestSecurityNoticeMessage(t *testing.T) {
	t.Parallel()
	// Arrange
	rec := &recorder{}

	// Act
	err := SecurityNotice(context.Background(), rec, "0.1.0", []SecurityFinding{
		{ID: "GHSA-abcd-efgh-ijkl", Severity: "HIGH", Summary: "Session cookie leaks", FixedIn: "0.1.2"},
		{ID: "CVE-2026-0001", Summary: "stdlib"},
	}, "https://github.com/domainhaven/domainhaven/releases/tag/v0.1.0")

	// Assert
	if err != nil || len(rec.sent) != 1 {
		t.Fatalf("err = %v, sent = %+v", err, rec.sent)
	}
	m := rec.sent[0]
	want := "GHSA-abcd-efgh-ijkl (HIGH): Session cookie leaks – fixed in 0.1.2.\n" +
		"CVE-2026-0001 (UNKNOWN): stdlib – no fix released yet.\n" +
		"Open the notification for the details."
	if m.Title != "Security notice for DomainHaven 0.1.0" || m.Body != want || m.Priority != PriorityHigh ||
		m.Click != "https://github.com/domainhaven/domainhaven/releases/tag/v0.1.0" {
		t.Fatalf("message = %+v", m)
	}
}
