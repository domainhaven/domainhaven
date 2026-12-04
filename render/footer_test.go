package render

import (
	"strings"
	"testing"
	"time"
)

func TestFooterRelease(t *testing.T) {
	// Act
	got := Footer(FooterInfo{
		Version:    "0.1.0",
		ReleaseURL: "https://github.com/domainhaven/domainhaven/releases/tag/v0.1.0",
		Commit:     "0123456",
		CommitURL:  "https://github.com/domainhaven/domainhaven/commit/0123456789",
		CommitDate: time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC),
	})

	// Assert
	want := `<p class="footer-build"><a href="https://github.com/domainhaven/domainhaven/releases/tag/v0.1.0" title="Release notes of this version">DomainHaven 0.1.0</a>` +
		` <span aria-hidden="true">·</span> <a href="https://github.com/domainhaven/domainhaven/commit/0123456789" title="Commit of this build, 4 Dec 2026"><code>0123456</code></a></p>`
	if got != want {
		t.Fatalf("Footer =\n%s\nwant\n%s", got, want)
	}
}

func TestFooterLocalBuildWithoutCommit(t *testing.T) {
	got := Footer(FooterInfo{Version: "dev"})

	if got != `<p class="footer-build"><span>DomainHaven dev</span></p>` {
		t.Fatalf("Footer = %s", got)
	}
}

func TestFooterNightlyLinksCommit(t *testing.T) {
	got := Footer(FooterInfo{Version: "nightly", Commit: "abcdef0", CommitURL: "https://github.com/domainhaven/domainhaven/commit/abcdef0"})

	if !strings.Contains(got, `<span>DomainHaven nightly</span>`) || !strings.Contains(got, `title="Commit of this build"><code>abcdef0</code></a>`) {
		t.Fatalf("Footer = %s", got)
	}
}

func TestFooterUpdateGetsItsOwnLine(t *testing.T) {
	// Act
	got := Footer(FooterInfo{Version: "0.1.0", Update: &FooterLink{Text: "0.2.0", URL: "https://github.com/domainhaven/domainhaven/releases/tag/v0.2.0"}})

	// Assert
	want := "\n" + `<p class="footer-update">Update available: <a href="https://github.com/domainhaven/domainhaven/releases/tag/v0.2.0" title="Release notes of the new version">0.2.0</a></p>`
	if !strings.HasSuffix(got, want) {
		t.Fatalf("Footer = %s", got)
	}
}

func TestFooterWithoutUpdateHasNoHint(t *testing.T) {
	if got := Footer(FooterInfo{Version: "0.2.0"}); strings.Contains(got, "footer-update") {
		t.Fatalf("Footer = %s", got)
	}
}

func TestFooterEscapesValues(t *testing.T) {
	got := Footer(FooterInfo{Version: `<b>`, Commit: `"x`, CommitURL: `https://x/"onmouseover="y`,
		Update: &FooterLink{Text: `<i>`, URL: `https://x/<`}})

	for _, bad := range []string{"<b>", "<i>", `"onmouseover`, `"x`, "x/<"} {
		if strings.Contains(got, bad) {
			t.Fatalf("Footer contains %q unescaped: %s", bad, got)
		}
	}
}
