package update

import (
	"slices"
	"strings"
	"testing"
)

// Ausschnitte der echten Ausgaben, auf das Nötige gekürzt.
const trivyJSON = `{
  "SchemaVersion": 2,
  "ArtifactName": "ghcr.io/domainhaven/domainhaven:0.1.0",
  "Results": [
    {"Target": "ghcr.io/domainhaven/domainhaven:0.1.0 (debian 13.2)", "Class": "os-pkgs", "Type": "debian",
     "Vulnerabilities": [
       {"VulnerabilityID": "CVE-2026-1111", "PkgName": "tzdata", "InstalledVersion": "2026a-1", "FixedVersion": "",
        "Severity": "LOW", "PrimaryURL": "https://avd.aquasec.com/nvd/cve-2026-1111"}
     ]},
    {"Target": "usr/local/bin/domainhaven", "Class": "lang-pkgs", "Type": "gobinary",
     "Vulnerabilities": [
       {"VulnerabilityID": "CVE-2026-2222", "PkgName": "stdlib", "InstalledVersion": "v1.27.1", "FixedVersion": "1.27.3",
        "Severity": "HIGH", "PrimaryURL": "https://avd.aquasec.com/nvd/cve-2026-2222"},
       {"VulnerabilityID": "CVE-2026-3333", "PkgName": "stdlib", "InstalledVersion": "v1.27.1", "FixedVersion": "1.27.2",
        "Severity": "medium"}
     ]},
    {"Target": "Dockerfile", "Class": "config"}
  ]
}`

const govulncheckJSON = `{"config":{"protocol_version":"v1.0.0","scanner_name":"govulncheck"}}
{"progress":{"message":"Scanning your binary for known vulnerabilities..."}}
{"osv":{"id":"GO-2026-0001","aliases":["CVE-2026-2222"]}}
{"osv":{"id":"GO-2026-0002","aliases":["CVE-2026-4444","GHSA-aaaa-bbbb-cccc"]}}
{"osv":{"id":"GO-2026-0003","aliases":[]}}
{"finding":{"osv":"GO-2026-0001","fixed_version":"v1.27.3","trace":[{"module":"stdlib","version":"v1.27.1","package":"net/http","function":"Get"}]}}
{"finding":{"osv":"GO-2026-0001","fixed_version":"v1.27.3","trace":[{"module":"stdlib","version":"v1.27.1","package":"net/http","function":"Post"}]}}
{"finding":{"osv":"GO-2026-0002","fixed_version":"v1.27.4","trace":[{"module":"stdlib","version":"v1.27.1","package":"crypto/tls","function":"Dial"}]}}
{"finding":{"osv":"GO-2026-0003","fixed_version":"v1.27.4","trace":[{"module":"stdlib","version":"v1.27.1","package":"archive/zip"}]}}
`

func TestParseTrivy(t *testing.T) {
	// Act
	got, err := ParseTrivy([]byte(trivyJSON))

	// Assert
	if err != nil || len(got) != 3 {
		t.Fatalf("ParseTrivy = %+v, %v", got, err)
	}
	if f := got[1]; f.ID != "CVE-2026-2222" || f.Severity != SeverityHigh || f.Package != "stdlib" ||
		f.InstalledVersion != "v1.27.1" || f.FixedVersion != "1.27.3" || !slices.Equal(f.Sources, []string{SourceTrivy}) {
		t.Fatalf("finding = %+v", f)
	}
	if got[2].Severity != SeverityMedium {
		t.Fatalf("severity not normalised: %+v", got[2])
	}
}

func TestParseGovulncheckKeepsCalledCodeOnce(t *testing.T) {
	// Act
	got, err := ParseGovulncheck([]byte(govulncheckJSON))

	// Assert: GO-2026-0003 ruft das Binary nicht auf, GO-2026-0001 nur einmal
	if err != nil || len(got) != 2 {
		t.Fatalf("ParseGovulncheck = %+v, %v", got, err)
	}
	if f := got[0]; f.ID != "GO-2026-0001" || f.Severity != SeverityUnknown || f.Package != "stdlib" ||
		f.FixedVersion != "v1.27.3" || !slices.Equal(f.Aliases, []string{"CVE-2026-2222"}) || f.URL != "https://pkg.go.dev/vuln/GO-2026-0001" {
		t.Fatalf("finding = %+v", f)
	}
}

func TestParseRejectsBrokenInput(t *testing.T) {
	if _, err := ParseTrivy([]byte("{")); err == nil {
		t.Fatal("ParseTrivy accepted broken JSON")
	}
	if _, err := ParseGovulncheck([]byte(`{"config":{}} {`)); err == nil {
		t.Fatal("ParseGovulncheck accepted broken JSON")
	}
}

func TestMergeFindingsJoinsSameVulnerability(t *testing.T) {
	// Arrange
	trivy, _ := ParseTrivy([]byte(trivyJSON))
	govuln, _ := ParseGovulncheck([]byte(govulncheckJSON))

	// Act
	got := MergeFindings(trivy, govuln)

	// Assert: schwerste zuerst; GO-2026-0001 ist CVE-2026-2222
	var ids []string
	for _, f := range got {
		ids = append(ids, f.ID+"/"+f.Severity+"/"+strings.Join(f.Sources, "+"))
	}
	want := []string{
		"CVE-2026-2222/HIGH/govulncheck+trivy",
		"CVE-2026-3333/MEDIUM/trivy",
		"GO-2026-0002/UNKNOWN/govulncheck",
		"CVE-2026-1111/LOW/trivy",
	}
	if !slices.Equal(ids, want) {
		t.Fatalf("merged = %v\nwant %v", ids, want)
	}
	if !slices.Equal(got[0].Aliases, []string{"GO-2026-0001"}) {
		t.Fatalf("aliases = %v", got[0].Aliases)
	}
}

func TestMergeFindingsWithoutFindingsIsEmptyList(t *testing.T) {
	if got := MergeFindings(nil, nil); got == nil || len(got) != 0 {
		t.Fatalf("MergeFindings = %#v", got)
	}
}

func TestSameFindings(t *testing.T) {
	a := []Finding{{ID: "CVE-1", Package: "p", Severity: SeverityHigh, Sources: []string{SourceTrivy}}}
	b := []Finding{{ID: "CVE-1", Package: "p", Severity: SeverityHigh, Sources: []string{SourceTrivy}}}
	if !SameFindings(a, b) {
		t.Fatal("equal lists differ")
	}
	b[0].FixedVersion = "1.0.1"
	if SameFindings(a, b) || SameFindings(a, nil) {
		t.Fatal("different lists are equal")
	}
}

func TestParseReportChecksSchemaAndVersion(t *testing.T) {
	cases := map[string]string{
		"schema":  `{"schema_version": 2, "version": "0.1.0", "findings": []}`,
		"version": `{"schema_version": 1, "version": "0.1.1", "findings": []}`,
		"json":    `{`,
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseReport([]byte(data), "0.1.0"); err == nil {
				t.Fatal("accepted")
			}
		})
	}
	r, err := ParseReport([]byte(`{"schema_version": 1, "version": "0.1.0", "findings": [{"id": "X", "severity": "weird"}]}`), "0.1.0")
	if err != nil || r.Findings[0].Severity != SeverityUnknown {
		t.Fatalf("ParseReport = %+v, %v", r, err)
	}
}

func TestShownSkipsLow(t *testing.T) {
	if (Finding{Severity: SeverityLow}).Shown() || !(Finding{Severity: SeverityUnknown}).Shown() {
		t.Fatal("Shown is wrong")
	}
}
