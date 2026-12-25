package render

import (
	"strings"
	"testing"
	"time"
)

func TestFooterRelease(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
	got := Footer(FooterInfo{Version: "dev"})

	if got != `<p class="footer-build"><span>DomainHaven dev</span></p>` {
		t.Fatalf("Footer = %s", got)
	}
}

func TestFooterEdgeLinksCommit(t *testing.T) {
	t.Parallel()
	got := Footer(FooterInfo{Version: "edge", Commit: "abcdef0", CommitURL: "https://github.com/domainhaven/domainhaven/commit/abcdef0"})

	if !strings.Contains(got, `<span>DomainHaven edge</span>`) || !strings.Contains(got, `title="Commit of this build"><code>abcdef0</code></a>`) {
		t.Fatalf("Footer = %s", got)
	}
}

func TestFooterEscapesValues(t *testing.T) {
	t.Parallel()
	got := Footer(FooterInfo{Version: `<b>`, Commit: `"x`, CommitURL: `https://x/"onmouseover="y`, ReleaseURL: `https://x/<`})

	for _, bad := range []string{"<b>", `"onmouseover`, `"x`, "x/<"} {
		if strings.Contains(got, bad) {
			t.Fatalf("Footer contains %q unescaped: %s", bad, got)
		}
	}
}
