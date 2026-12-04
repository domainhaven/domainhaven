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

func TestFooterAdvisoryWithReleasedFix(t *testing.T) {
	// Act
	got := Footer(FooterInfo{Version: "0.1.0", Advisories: []FooterAdvisory{{
		ID: "GHSA-abcd-efgh-ijkl", Summary: "Session cookie leaks", FixedIn: "0.1.2",
		URL: "https://github.com/domainhaven/domainhaven/security/advisories/GHSA-abcd-efgh-ijkl",
	}}})

	// Assert
	want := "\n" + `<p class="footer-alert"><a href="https://github.com/domainhaven/domainhaven/security/advisories/GHSA-abcd-efgh-ijkl"` +
		` title="GHSA-abcd-efgh-ijkl: Session cookie leaks">Security update available: fixed in 0.1.2</a></p>`
	if !strings.HasSuffix(got, want) {
		t.Fatalf("Footer =\n%s\nwant suffix\n%s", got, want)
	}
}

func TestFooterAdvisoryWithoutFix(t *testing.T) {
	got := Footer(FooterInfo{Version: "0.1.0", Advisories: []FooterAdvisory{{ID: "GHSA-abcd-efgh-ijkl", URL: "https://x.test/a"}}})

	if !strings.Contains(got, `title="GHSA-abcd-efgh-ijkl">Security advisory for this version: no fix released yet</a>`) {
		t.Fatalf("Footer = %s", got)
	}
}

func TestFooterVulnerabilities(t *testing.T) {
	const own = `<a href="https://x.test/v0.1.0" title="Vulnerability scan of this version (vulnerabilities.json in the release)">`
	const fix = `<a href="https://x.test/v0.1.1" title="Release notes of the version with the fix">0.1.1</a>`
	cases := []struct {
		name string
		v    FooterVulns
		want string
	}{
		{"all fixed", FooterVulns{Count: 2, High: 1, Fixed: 2, FixedIn: "0.1.1", FixURL: "https://x.test/v0.1.1"},
			own + `2 known vulnerabilities (1 high)</a> – fixed in ` + fix},
		{"some fixed", FooterVulns{Count: 3, Critical: 1, High: 2, Fixed: 1, FixedIn: "0.1.1", FixURL: "https://x.test/v0.1.1"},
			own + `3 known vulnerabilities (1 critical, 2 high)</a> – 1 of them fixed in ` + fix},
		{"no fix", FooterVulns{Count: 1}, own + `1 known vulnerability</a> – no fix released yet`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			tc.v.ReportURL = "https://x.test/v0.1.0"

			// Act
			got := Footer(FooterInfo{Version: "0.1.0", Vulns: &tc.v})

			// Assert
			want := "\n" + `<p class="footer-alert">` + tc.want + `</p>`
			if !strings.HasSuffix(got, want) {
				t.Fatalf("Footer =\n%s\nwant suffix\n%s", got, want)
			}
		})
	}
}

func TestFooterWithoutFindingsStaysPlain(t *testing.T) {
	if got := Footer(FooterInfo{Version: "0.1.0", Vulns: &FooterVulns{}}); strings.Contains(got, "footer-alert") {
		t.Fatalf("Footer = %s", got)
	}
}

func TestFooterEscapesSecurityValues(t *testing.T) {
	got := Footer(FooterInfo{Version: "0.1.0",
		Advisories: []FooterAdvisory{{ID: "GHSA-x", Summary: `"><script>`, URL: `https://x/"y`, FixedIn: "<b>"}},
		Vulns:      &FooterVulns{Count: 1, Fixed: 1, FixedIn: "<i>", FixURL: `https://x/"z`}})

	for _, bad := range []string{"<script>", "<b>", "<i>", `/"y`, `/"z`} {
		if strings.Contains(got, bad) {
			t.Fatalf("Footer contains %q unescaped: %s", bad, got)
		}
	}
}
