package notice

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/config"
	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/store"
	"github.com/domainhaven/domainhaven/update"
)

var now = time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)

type fakeDatasets struct {
	ds  model.Dataset
	err error
}

func (f fakeDatasets) Load(context.Context) (model.Dataset, error) { return f.ds, f.err }

type memState struct {
	st               store.NoticeState
	loadErr, saveErr error
	saves            int
}

func (m *memState) LoadNoticeState(context.Context) (store.NoticeState, error) {
	if m.loadErr != nil {
		return store.NoticeState{}, m.loadErr
	}
	if m.st.Dismissed == nil {
		m.st.Dismissed = map[string]time.Time{}
	}
	// Kopie, wie beim Lesen der Datei
	out := store.NoticeState{Dismissed: map[string]time.Time{}}
	for k, v := range m.st.Dismissed {
		out.Dismissed[k] = v
	}
	return out, nil
}

func (m *memState) SaveNoticeState(_ context.Context, st store.NoticeState) error {
	if m.saveErr != nil {
		return m.saveErr
	}
	m.saves++
	m.st = st
	return nil
}

type fakeUpdates struct {
	release  update.Release
	ok       bool
	security []update.Notice
}

func (f fakeUpdates) Available() (update.Release, bool) { return f.release, f.ok }
func (f fakeUpdates) SecurityNotices() []update.Notice  { return f.security }

func at(days float64) *time.Time {
	t := now.Add(time.Duration(days * 24 * float64(time.Hour)))
	return &t
}

func boolp(b bool) *bool { return &b }

func dataset() model.Dataset {
	success := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	return model.Dataset{
		Domains: []model.Domain{
			{Name: "later.example", Account: "inwx-main", Source: model.SourceRegistrar, Expires: at(100)},
			{Name: "soon.example", Account: "inwx-main", Source: model.SourceRegistrar, Expires: at(10), AutoRenew: boolp(false)},
			{Name: "gone.example", Source: model.SourceManual, Expires: at(-3)},
			{Name: "archived.example", Source: model.SourceManual, Expires: at(2), ArchivedAt: at(-1)},
			{Name: "unknown.example", Source: model.SourceManual},
		},
		Accounts: []model.AccountStatus{
			{ID: "inwx-main", Adapter: "inwx", LastAttempt: now, Error: "login failed", LastSuccess: &success},
			{ID: "ionos-main", Adapter: "ionos", LastAttempt: now},
			{ID: "ovh-main", Adapter: "ovhcloud", LastAttempt: now, Error: "timeout"},
		},
	}
}

func updates() fakeUpdates {
	return fakeUpdates{
		release: update.Release{Version: "0.2.0", URL: "https://github.com/domainhaven/domainhaven/releases/tag/v0.2.0"}, ok: true,
		security: []update.Notice{{ID: "GHSA-aaaa-bbbb-cccc", Severity: "HIGH", Summary: "Session cookie leaks", URL: "https://github.com/advisories/GHSA-aaaa-bbbb-cccc", FixedIn: "0.2.0"}},
	}
}

func service(v Visibility) (*Service, *memState) {
	st := &memState{}
	return &Service{Domains: fakeDatasets{ds: dataset()}, State: st, Updates: updates(), Current: "0.1.0",
		Days: []int{30, 14, 7, 1}, Visibility: v, Now: func() time.Time { return now }}, st
}

func ids(ns []Notice) []string {
	out := make([]string, 0, len(ns))
	for _, n := range ns {
		out = append(out, n.ID)
	}
	return out
}

func TestListShowsEverythingWithVisibilityAll(t *testing.T) {
	t.Parallel()
	// Arrange
	s, _ := service(VisibilityAll)

	// Act
	got, err := s.List(context.Background())

	// Assert: zuerst, was Handlung braucht, Abläufe nach Datum
	want := []string{
		"expiry:gone.example:2026-12-01:expired",
		"sync:inwx-main:2026-12-01T08:00:00Z",
		"sync:ovh-main:never",
		"security:GHSA-aaaa-bbbb-cccc",
		"expiry:soon.example:2026-12-14:14",
		"update:0.2.0",
	}
	if err != nil || !slices.Equal(ids(got), want) {
		t.Fatalf("List = %v, %v\nwant %v", ids(got), err, want)
	}
	byID := map[string]Notice{}
	for _, n := range got {
		byID[n.ID] = n
	}
	soon := byID["expiry:soon.example:2026-12-14:14"]
	if soon.Level != LevelSoon || soon.Title != "soon.example expires in 10 days" || soon.Link != "?page=domain-soon.example" ||
		!strings.Contains(soon.Body, "Auto-renew is off.") || soon.Kind != KindExpiry {
		t.Errorf("expiry notice = %+v", soon)
	}
	if gone := byID["expiry:gone.example:2026-12-01:expired"]; gone.Level != LevelAlarm || gone.Title != "gone.example expired 3 days ago" {
		t.Errorf("expired notice = %+v", gone)
	}
	if sync := byID["sync:ovh-main:never"]; sync.Level != LevelAlarm || sync.Link != "?page=account-ovh-main" || strings.Contains(sync.Body, "timeout") {
		t.Errorf("sync notice = %+v", sync)
	}
	if up := byID["update:0.2.0"]; up.Level != LevelInfo || up.Title != "DomainHaven 0.2.0 is available" || !strings.Contains(up.Body, "runs 0.1.0") {
		t.Errorf("update notice = %+v", up)
	}
	if sec := byID["security:GHSA-aaaa-bbbb-cccc"]; sec.Level != LevelAlarm || sec.Kind != KindSecurity ||
		sec.Title != "Security notice for DomainHaven 0.1.0" || !strings.Contains(sec.Body, "fixed in 0.2.0") {
		t.Errorf("security notice = %+v", sec)
	}
}

func TestListWithVisibilityNeutralHasNothingAboutTheInstance(t *testing.T) {
	t.Parallel()
	// Arrange
	s, _ := service(VisibilityNeutral)

	// Act
	got, err := s.List(context.Background())
	data, _ := json.Marshal(got)

	// Assert
	want := []string{
		"expiry:gone.example:2026-12-01:expired",
		"sync:inwx-main:2026-12-01T08:00:00Z",
		"sync:ovh-main:never",
		"expiry:soon.example:2026-12-14:14",
	}
	if err != nil || !slices.Equal(ids(got), want) {
		t.Fatalf("List = %v, %v", ids(got), err)
	}
	for _, leak := range []string{"0.1.0", "0.2.0", "GHSA", "Security", "available", "update"} {
		if strings.Contains(string(data), leak) {
			t.Errorf("JSON contains %q: %s", leak, data)
		}
	}
}

func TestVisibilityForFollowsSignInAndEnv(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		cfg  config.Config
		want Visibility
	}{
		{"signed in", config.Config{Auth: config.AuthBasic, Mode: config.ModeProd}, VisibilityAll},
		{"no sign-in in prod", config.Config{Auth: config.AuthNone, Mode: config.ModeProd}, VisibilityNeutral},
		{"no sign-in in dev", config.Config{Auth: config.AuthNone, Mode: config.ModeDev}, VisibilityAll},
	}
	for _, c := range cases {
		// Act
		got := VisibilityFor(c.cfg)

		// Assert
		if got != c.want {
			t.Errorf("%s: VisibilityFor = %v, want %v", c.name, got, c.want)
		}
	}
	if !VisibilityNeutral.Allows(KindExpiry) || !VisibilityNeutral.Allows(KindSync) ||
		VisibilityNeutral.Allows(KindUpdate) || VisibilityNeutral.Allows(KindSecurity) || !VisibilityAll.Allows(KindSecurity) {
		t.Error("Allows does not match the visibility table")
	}
}

func TestDismissHidesUntilTheNextThreshold(t *testing.T) {
	t.Parallel()
	// Arrange
	s, st := service(VisibilityAll)
	ctx := context.Background()

	// Act
	left, err := s.Dismiss(ctx, []string{"expiry:soon.example:2026-12-14:14", "update:0.2.0", "not-a-notice"})
	listed, _ := s.List(ctx)
	// Drei Tage später ist die Schwelle 7 erreicht
	s.Now = func() time.Time { return now.Add(4 * 24 * time.Hour) }
	later, _ := s.List(ctx)

	// Assert
	if err != nil || slices.Contains(ids(left), "update:0.2.0") || slices.Contains(ids(left), "expiry:soon.example:2026-12-14:14") {
		t.Fatalf("Dismiss = %v, %v", ids(left), err)
	}
	if !slices.Equal(ids(left), ids(listed)) || len(st.st.Dismissed) != 2 || st.saves != 1 {
		t.Errorf("List after dismiss = %v; state = %v", ids(listed), st.st.Dismissed)
	}
	if !slices.Contains(ids(later), "expiry:soon.example:2026-12-14:7") || slices.Contains(ids(later), "update:0.2.0") {
		t.Errorf("List at the next threshold = %v", ids(later))
	}
}

func TestDismissRefusesNoticesTheInstanceDoesNotShow(t *testing.T) {
	t.Parallel()
	// Arrange
	s, st := service(VisibilityNeutral)

	// Act
	_, err := s.Dismiss(context.Background(), []string{"security:GHSA-aaaa-bbbb-cccc", "update:0.2.0"})

	// Assert
	if !errors.Is(err, ErrNoNotice) || st.saves != 0 {
		t.Fatalf("err = %v, saves = %d", err, st.saves)
	}
}

func TestDismissLimitsTheNumberOfIDs(t *testing.T) {
	t.Parallel()
	// Arrange
	s, _ := service(VisibilityAll)

	// Act
	_, err := s.Dismiss(context.Background(), make([]string, MaxDismiss+1))

	// Assert
	if !errors.Is(err, ErrTooMany) {
		t.Fatalf("err = %v", err)
	}
}

func TestDismissForgetsOldIDsThatNoLongerOccur(t *testing.T) {
	t.Parallel()
	// Arrange
	s, st := service(VisibilityAll)
	st.st.Dismissed = map[string]time.Time{
		"expiry:old.example:2025-01-01:1": now.Add(-500 * 24 * time.Hour),
		"expiry:new.example:2026-11-01:1": now.Add(-30 * 24 * time.Hour),
	}

	// Act
	_, err := s.Dismiss(context.Background(), []string{"update:0.2.0"})

	// Assert
	if _, kept := st.st.Dismissed["expiry:old.example:2025-01-01:1"]; err != nil || kept || len(st.st.Dismissed) != 2 {
		t.Fatalf("state = %v, %v", st.st.Dismissed, err)
	}
}

func TestErrorsArePassedOn(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	cases := map[string]func(s *Service, st *memState){
		"load dataset": func(s *Service, _ *memState) { s.Domains = fakeDatasets{err: boom} },
		"load state":   func(_ *Service, st *memState) { st.loadErr = boom },
	}
	for name, adjust := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			s, st := service(VisibilityAll)
			adjust(s, st)

			// Act
			_, listErr := s.List(context.Background())
			_, dismissErr := s.Dismiss(context.Background(), []string{"update:0.2.0"})

			// Assert
			if !errors.Is(listErr, boom) || !errors.Is(dismissErr, boom) {
				t.Fatalf("List = %v, Dismiss = %v", listErr, dismissErr)
			}
		})
	}
	t.Run("save state", func(t *testing.T) {
		// Arrange
		s, st := service(VisibilityAll)
		st.saveErr = boom

		// Act
		_, err := s.Dismiss(context.Background(), []string{"update:0.2.0"})

		// Assert
		if !errors.Is(err, boom) {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestWithoutUpdatesOrDaysThereAreFewerNotices(t *testing.T) {
	t.Parallel()
	// Arrange
	s, _ := service(VisibilityAll)
	s.Updates = nil
	s.Days = nil
	s.Now = nil

	// Act
	got, err := s.List(context.Background())

	// Assert: ohne Schwellen keine Abläufe, ohne Update-Check keine Versionen
	for _, n := range got {
		if n.Kind != KindSync {
			t.Errorf("unexpected notice %+v", n)
		}
	}
	if err != nil || len(got) != 2 {
		t.Fatalf("List = %v, %v", ids(got), err)
	}
}

func TestNoUpdateNoticeWithoutANewerRelease(t *testing.T) {
	t.Parallel()
	// Arrange
	s, _ := service(VisibilityAll)
	s.Updates = fakeUpdates{}

	// Act
	got, _ := s.List(context.Background())

	// Assert
	for _, n := range got {
		if n.Kind == KindUpdate || n.Kind == KindSecurity {
			t.Errorf("unexpected notice %+v", n)
		}
	}
}

// edgeBuild ist ein Build ohne Versionsnummer, age vor now gebaut.
func edgeBuild(age time.Duration) update.Build {
	return update.Build{Version: update.VersionEdge, Commit: "0123456789abcdef0123456789abcdef01234567", Date: now.Add(-age).Format(time.RFC3339)}
}

// buildNotices sind die Hinweise der Art build aus List.
func buildNotices(t *testing.T, s *Service) []Notice {
	t.Helper()
	all, err := s.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return slices.DeleteFunc(all, func(n Notice) bool { return n.Kind != KindBuild })
}

func TestOldBuildWithoutAVersionNumberGetsANotice(t *testing.T) {
	t.Parallel()
	day := 24 * time.Hour
	cases := map[string]struct {
		build      update.Build
		visibility Visibility
		wantID     string
	}{
		"edge, 45 days":               {edgeBuild(45 * day), VisibilityAll, "build:2026-10-20:1"},
		"edge, 61 days":               {edgeBuild(61 * day), VisibilityAll, "build:2026-10-04:2"},
		"edge, 29 days":               {edgeBuild(29 * day), VisibilityAll, ""},
		"edge, 45 days, no sign-in":   {edgeBuild(45 * day), VisibilityNeutral, ""},
		"release, 400 days":           {update.Build{Version: "0.1.0", Date: now.Add(-400 * day).Format(time.RFC3339)}, VisibilityAll, ""},
		"dev without a date":          {update.Build{Version: "dev", Date: "unknown"}, VisibilityAll, ""},
		"no build information at all": {update.Build{}, VisibilityAll, ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			s, _ := service(tc.visibility)
			s.Build = tc.build

			// Act
			got := buildNotices(t, s)

			// Assert
			if tc.wantID == "" {
				if len(got) != 0 {
					t.Fatalf("notices = %+v, want none", got)
				}
				return
			}
			if len(got) != 1 || got[0].ID != tc.wantID || got[0].Level != LevelSoon {
				t.Fatalf("notices = %+v, want %s at level soon", got, tc.wantID)
			}
			if !strings.Contains(got[0].Title, "edge") || !strings.Contains(got[0].Title, "days old") ||
				!strings.Contains(got[0].Body, "does not check for updates or security notices") ||
				got[0].Link != "https://github.com/domainhaven/domainhaven/releases" {
				t.Errorf("notice = %+v", got[0])
			}
		})
	}
}

func TestDismissedOldBuildNoticeComesBackAfterAnother30Days(t *testing.T) {
	t.Parallel()
	// Arrange
	s, _ := service(VisibilityAll)
	s.Build = edgeBuild(45 * 24 * time.Hour)
	clock := now
	s.Now = func() time.Time { return clock }
	first := buildNotices(t, s)

	// Act
	if _, err := s.Dismiss(context.Background(), []string{first[0].ID}); err != nil {
		t.Fatal(err)
	}
	dismissed := buildNotices(t, s)
	clock = now.Add(14 * 24 * time.Hour)
	stillDismissed := buildNotices(t, s)
	clock = now.Add(16 * 24 * time.Hour)
	back := buildNotices(t, s)

	// Assert
	if len(dismissed) != 0 || len(stillDismissed) != 0 {
		t.Errorf("after dismissing: %+v, 14 days later: %+v; want none", dismissed, stillDismissed)
	}
	if len(back) != 1 || back[0].ID == first[0].ID || !strings.Contains(back[0].Title, "61 days old") {
		t.Errorf("16 days later: %+v, want a new notice for 61 days", back)
	}
}

// imageScan sind Funde, wie das Image sie mitbringt: LOW und MEDIUM werden
// nicht gemeldet, CVE-2026-1111 auch nicht doppelt.
func imageScan() update.ImageScan {
	return update.ImageScan{
		Built: time.Date(2026, 12, 2, 5, 0, 0, 0, time.UTC),
		Findings: []update.Finding{
			{ID: "CVE-2026-1111", Severity: update.SeverityCritical, Package: "stdlib", FixedVersion: "1.27.3"},
			{ID: "CVE-2026-1111", Severity: update.SeverityCritical, Package: "golang.org/x/net", FixedVersion: "0.40.0"},
			{ID: "CVE-2026-2222", Severity: update.SeverityHigh, Package: "base-files"},
			{ID: "CVE-2026-3333", Severity: update.SeverityMedium, Package: "tzdata"},
			{ID: "CVE-2026-4444", Severity: update.SeverityLow, Package: "netbase"},
		},
	}
}

func securityNotices(t *testing.T, s *Service) map[string]Notice {
	t.Helper()
	all, err := s.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]Notice{}
	for _, n := range all {
		if n.Kind == KindSecurity {
			out[n.ID] = n
		}
	}
	return out
}

func TestImageFindingsShowWithoutUpdateCheck(t *testing.T) {
	t.Parallel()
	// Arrange: Update-Check aus, das Image bringt seine Funde mit
	s, _ := service(VisibilityAll)
	s.Updates = nil
	s.Image = imageScan()
	s.ImageURL = "https://github.com/domainhaven/domainhaven/releases/tag/v0.1.0"

	// Act
	got := securityNotices(t, s)

	// Assert: nur HIGH und CRITICAL, je Kennung einmal, mit Datum des Builds
	if len(got) != 2 {
		t.Fatalf("security notices = %v", got)
	}
	crit := got["security:CVE-2026-1111"]
	want := "CVE-2026-1111 (CRITICAL): stdlib – fixed upstream in 1.27.3; a newer DomainHaven image picks it up. " +
		"Known vulnerabilities as of 2 Dec 2026, when this image was built."
	if crit.Body != want || crit.Level != LevelAlarm || crit.Title != "Security notice for DomainHaven 0.1.0" || crit.Link != s.ImageURL {
		t.Errorf("critical notice = %+v\nwant body %q", crit, want)
	}
	if high := got["security:CVE-2026-2222"]; !strings.Contains(high.Body, "base-files – no upstream fix yet.") {
		t.Errorf("high notice = %+v", high)
	}
}

func TestImageFindingsWithoutBuildDate(t *testing.T) {
	t.Parallel()
	// Arrange: SBOM ohne Zeitpunkt
	s, _ := service(VisibilityAll)
	s.Updates = nil
	s.Image = imageScan()
	s.Image.Built = time.Time{}

	// Act
	got := securityNotices(t, s)

	// Assert
	if body := got["security:CVE-2026-2222"].Body; strings.Contains(body, "Known vulnerabilities") {
		t.Errorf("body names a date it does not know: %q", body)
	}
}

func TestUpdateCheckNoticeWinsOverImageFinding(t *testing.T) {
	t.Parallel()
	// Arrange: der Update-Check meldet denselben Fund mit "behoben in"
	s, _ := service(VisibilityAll)
	s.Image = imageScan()
	s.Updates = fakeUpdates{security: []update.Notice{{ID: "CVE-2026-1111", Severity: "CRITICAL", Summary: "stdlib",
		URL: "https://github.com/domainhaven/domainhaven/releases/tag/v0.1.0", FixedIn: "0.2.0", KnownUpTo: s.Image.Built}}}

	// Act
	got := securityNotices(t, s)

	// Assert
	want := "CVE-2026-1111 (CRITICAL): stdlib – fixed in 0.2.0. Known vulnerabilities as of 2 Dec 2026, when this image was built."
	if len(got) != 2 || got["security:CVE-2026-1111"].Body != want {
		t.Fatalf("security notices = %v\nwant body %q", got, want)
	}
}

func TestImageFindingsStayHiddenWithNeutralVisibility(t *testing.T) {
	t.Parallel()
	// Arrange
	s, _ := service(VisibilityNeutral)
	s.Updates = nil
	s.Image = imageScan()

	// Act
	got := securityNotices(t, s)

	// Assert
	if len(got) != 0 {
		t.Errorf("security notices = %v", got)
	}
}

func TestImageFindingCanBeDismissed(t *testing.T) {
	t.Parallel()
	// Arrange
	s, _ := service(VisibilityAll)
	s.Updates = nil
	s.Image = imageScan()

	// Act
	rest, err := s.Dismiss(context.Background(), []string{"security:CVE-2026-2222"})

	// Assert
	if err != nil || slices.Contains(ids(rest), "security:CVE-2026-2222") || !slices.Contains(ids(rest), "security:CVE-2026-1111") {
		t.Fatalf("Dismiss = %v, %v", ids(rest), err)
	}
}

func TestOpenNtfyTopicGetsANoticeThatStaysDismissed(t *testing.T) {
	// Arrange
	s, _ := service(VisibilityAll)
	s.OpenTopic = func() bool { return true }

	// Act
	before, errBefore := s.List(context.Background())
	after, errAfter := s.Dismiss(context.Background(), []string{"ntfy:open"})
	s.Visibility = VisibilityNeutral
	neutral, errNeutral := s.List(context.Background())

	// Assert
	if errBefore != nil || errAfter != nil || errNeutral != nil {
		t.Fatal(errBefore, errAfter, errNeutral)
	}
	isTopic := func(n Notice) bool { return n.Kind == KindNtfy }
	i := slices.IndexFunc(before, isTopic)
	if i < 0 || before[i].ID != "ntfy:open" || before[i].Level != LevelSoon || before[i].Title == "" || before[i].Body == "" {
		t.Fatalf("notices = %+v", before)
	}
	if slices.ContainsFunc(after, isTopic) || slices.ContainsFunc(neutral, isTopic) {
		t.Fatalf("after dismiss = %+v, neutral = %+v", after, neutral)
	}
}
