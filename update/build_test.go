package update

import (
	"testing"
	"time"
)

const testCommit = "0123456789abcdef0123456789abcdef01234567"

func TestBuild(t *testing.T) {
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
			name:  "nightly",
			build: Build{Version: "nightly", Commit: testCommit},
			kind:  KindNightly, label: "nightly", short: "0123456",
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
	if got := (Build{Date: "2026-12-04T10:00:00+01:00"}).BuiltOn(); !got.Equal(time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)) {
		t.Fatalf("BuiltOn = %v", got)
	}
	if got := (Build{Date: "unknown"}).BuiltOn(); !got.IsZero() {
		t.Fatalf("BuiltOn = %v, want zero", got)
	}
}
