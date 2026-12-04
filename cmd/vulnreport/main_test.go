package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/update"
)

const trivyOut = `{"Results": [{"Type": "gobinary", "Vulnerabilities": [
  {"VulnerabilityID": "CVE-2026-2222", "PkgName": "stdlib", "InstalledVersion": "v1.27.1", "FixedVersion": "1.27.3", "Severity": "HIGH"}]}]}`

const govulnOut = `{"osv":{"id":"GO-2026-0001","aliases":["CVE-2026-2222"]}}
{"finding":{"osv":"GO-2026-0001","fixed_version":"v1.27.3","trace":[{"module":"stdlib","version":"v1.27.1","package":"net/http","function":"Get"}]}}
`

func writeInputs(t *testing.T) (dir string, args []string) {
	t.Helper()
	dir = t.TempDir()
	for name, data := range map[string]string{"trivy.json": trivyOut, "govulncheck.json": govulnOut} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir, []string{
		"-trivy", filepath.Join(dir, "trivy.json"), "-govulncheck", filepath.Join(dir, "govulncheck.json"),
		"-version", "v0.1.0", "-image", "ghcr.io/domainhaven/domainhaven", "-digest", "sha256:abc",
		"-tool", "trivy=0.77.0", "-tool", "govulncheck=v1.10.0", "-o", filepath.Join(dir, "vulnerabilities.json"),
	}
}

func at(day int) func() time.Time {
	return func() time.Time { return time.Date(2026, 12, day, 5, 17, 0, 123, time.UTC) }
}

func TestRunWritesReport(t *testing.T) {
	// Arrange
	dir, args := writeInputs(t)
	var stderr bytes.Buffer

	// Act
	err := run(args, at(4), &stderr)

	// Assert
	if err != nil {
		t.Fatalf("run: %v\n%s", err, stderr.String())
	}
	data, _ := os.ReadFile(filepath.Join(dir, "vulnerabilities.json"))
	r, err := update.ParseReport(data, "0.1.0")
	if err != nil {
		t.Fatal(err)
	}
	if r.Digest != "sha256:abc" || r.Image != "ghcr.io/domainhaven/domainhaven" || r.Tools["trivy"] != "0.77.0" ||
		!r.GeneratedAt.Equal(time.Date(2026, 12, 4, 5, 17, 0, 0, time.UTC)) || len(r.Findings) != 1 ||
		strings.Join(r.Findings[0].Sources, ",") != "govulncheck,trivy" {
		t.Fatalf("report = %+v", r)
	}
	if !strings.Contains(string(data), `"schema_version": 1`) {
		t.Fatalf("file = %s", data)
	}
}

func TestRunKeepsDateWhenFindingsAreUnchanged(t *testing.T) {
	// Arrange
	dir, args := writeInputs(t)
	if err := run(args, at(4), &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	first, _ := os.ReadFile(filepath.Join(dir, "vulnerabilities.json"))
	prev := filepath.Join(dir, "previous.json")
	if err := os.WriteFile(prev, first, 0o600); err != nil {
		t.Fatal(err)
	}

	// Act: eine Woche später, gleiche Funde
	err := run(append(args, "-previous", prev), at(11), &bytes.Buffer{})

	// Assert: byte-gleich, der Workflow lädt nichts hoch
	second, _ := os.ReadFile(filepath.Join(dir, "vulnerabilities.json"))
	if err != nil || !bytes.Equal(first, second) {
		t.Fatalf("err = %v\nfirst  %s\nsecond %s", err, first, second)
	}

	// Act: neue Funde bekommen ein neues Datum
	if err := os.WriteFile(filepath.Join(dir, "govulncheck.json"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "trivy.json"), []byte(`{"Results": []}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run(append(args, "-previous", prev), at(11), &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	var r update.Report
	third, _ := os.ReadFile(filepath.Join(dir, "vulnerabilities.json"))
	if err := json.Unmarshal(third, &r); err != nil || r.GeneratedAt.Day() != 11 || r.Findings == nil || len(r.Findings) != 0 {
		t.Fatalf("report = %s", third)
	}
}

func TestRunIgnoresUnusablePrevious(t *testing.T) {
	dir, args := writeInputs(t)
	prev := filepath.Join(dir, "previous.json")
	if err := os.WriteFile(prev, []byte(`{"schema_version": 1, "version": "0.0.9"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer

	err := run(append(args, "-previous", prev), at(4), &stderr)

	if err != nil || !strings.Contains(stderr.String(), "previous report ignored") {
		t.Fatalf("err = %v, stderr = %s", err, stderr.String())
	}
	if err := run(append(args, "-previous", filepath.Join(dir, "missing.json")), at(4), &bytes.Buffer{}); err != nil {
		t.Fatalf("missing previous: %v", err)
	}
}

func TestRunRejectsBadArguments(t *testing.T) {
	dir, args := writeInputs(t)
	cases := map[string][]string{
		"no output":  {"-trivy", "x", "-govulncheck", "y"},
		"version":    append(append([]string{}, args...), "-version", "nightly"),
		"digest":     append(append([]string{}, args...), "-digest", "latest"),
		"tool":       append(append([]string{}, args...), "-tool", "trivy"),
		"trivy file": append(append([]string{}, args...), "-trivy", filepath.Join(dir, "missing")),
		"govuln":     append(append([]string{}, args...), "-govulncheck", filepath.Join(dir, "missing")),
		"bad trivy":  append(append([]string{}, args...), "-trivy", filepath.Join(dir, "govulncheck.json")),
		"bad govuln": append(append([]string{}, args...), "-govulncheck", filepath.Join(dir, "trivy.json")+"x"),
	}
	for name, a := range cases {
		t.Run(name, func(t *testing.T) {
			if err := run(a, at(4), &bytes.Buffer{}); err == nil {
				t.Fatal("run accepted bad arguments")
			}
		})
	}
}
