package update

import (
	"testing"
	"time"
)

const testCommit = "0123456789abcdef0123456789abcdef01234567"

func TestBuild(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		build      Build
		kind       Kind
		label      string
		short      string
		releaseURL string
		commitURL  string
	}{
		{
			name:  "release",
			build: Build{Version: "0.1.0", Commit: testCommit, Date: "2026-12-04T10:00:00Z"},
			kind:  KindRelease, label: "0.1.0", short: "0123456",
			releaseURL: "https://github.com/domainhaven/domainhaven/releases/tag/v0.1.0",
			commitURL:  "https://github.com/domainhaven/domainhaven/commit/" + testCommit,
		},
		{
			name:  "release with v and pre-release",
			build: Build{Version: "v0.2.0-rc.1", Commit: testCommit},
			kind:  KindRelease, label: "0.2.0-rc.1", short: "0123456",
			releaseURL: "https://github.com/domainhaven/domainhaven/releases/tag/v0.2.0-rc.1",
			commitURL:  "https://github.com/domainhaven/domainhaven/commit/" + testCommit,
		},
		{
			name:  "edge",
			build: Build{Version: "edge", Commit: testCommit},
			kind:  KindEdge, label: "edge", short: "0123456",
			commitURL: "https://github.com/domainhaven/domainhaven/commit/" + testCommit,
		},
		{
			name:  "local build",
			build: Build{Version: "dev", Commit: "unknown", Date: "unknown"},
			kind:  KindDev, label: "dev",
		},
		{
			name:  "unexpected version and commit",
			build: Build{Version: "<b>", Commit: "<script>"},
			kind:  KindDev, label: "dev",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := tt.build
			if b.Kind() != tt.kind || b.Label() != tt.label || b.ShortCommit() != tt.short ||
				b.ReleaseURL() != tt.releaseURL || b.CommitURL() != tt.commitURL {
				t.Fatalf("got kind %d, label %q, short %q, release %q, commit %q",
					b.Kind(), b.Label(), b.ShortCommit(), b.ReleaseURL(), b.CommitURL())
			}
		})
	}
}

func TestBuiltOn(t *testing.T) {
	t.Parallel()
	if got := (Build{Date: "2026-12-04T10:00:00+01:00"}).BuiltOn(); !got.Equal(time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)) {
		t.Fatalf("BuiltOn = %v", got)
	}
	if got := (Build{Date: "unknown"}).BuiltOn(); !got.IsZero() {
		t.Fatalf("BuiltOn = %v, want zero", got)
	}
}

func TestBuildsWithoutAVersionNumberGetOldAfter30Days(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	cases := map[string]struct {
		build     Build
		wantOK    bool
		wantWait  time.Duration
		wantStale bool
		wantDays  int
	}{
		"edge, 45 days":      {Build{Version: "edge", Date: now.Add(-45 * day).Format(time.RFC3339)}, true, -15 * day, true, 45},
		"edge, 30 days":      {Build{Version: "edge", Date: now.Add(-30 * day).Format(time.RFC3339)}, true, 0, true, 30},
		"edge, 29 days":      {Build{Version: "edge", Date: now.Add(-29 * day).Format(time.RFC3339)}, true, day, false, 0},
		"dev with a date":    {Build{Version: "dev", Date: now.Add(-31 * day).Format(time.RFC3339)}, true, -day, true, 31},
		"dev without a date": {Build{Version: "dev", Date: "unknown"}, false, 0, false, 0},
		"release, 400 days":  {Build{Version: "0.1.0", Date: now.Add(-400 * day).Format(time.RFC3339)}, false, 0, false, 0},
	}
	if StaleAfter != 30*day {
		t.Fatalf("StaleAfter = %s, want 30 days", StaleAfter)
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Act
			wait, ok := tc.build.StaleIn(now)
			days, stale := tc.build.Stale(now)

			// Assert
			if ok != tc.wantOK || wait != tc.wantWait {
				t.Errorf("StaleIn = %s, %v; want %s, %v", wait, ok, tc.wantWait, tc.wantOK)
			}
			if stale != tc.wantStale || days != tc.wantDays {
				t.Errorf("Stale = %d, %v; want %d, %v", days, stale, tc.wantDays, tc.wantStale)
			}
		})
	}
}
