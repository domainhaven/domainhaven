package update

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// trivySARIF ist ein verkürzter Bericht von "trivy sbom --format sarif".
const trivySARIF = `{
  "version": "2.1.0",
  "runs": [{
    "tool": {"driver": {"name": "Trivy"}},
    "results": [
      {"ruleId": "CVE-2026-0002", "level": "warning", "message": {"text": "Package: busybox\nInstalled Version: 1.36.1-r15\nVulnerability CVE-2026-0002\nSeverity: MEDIUM\nFixed Version: 1.36.1-r17\nLink: [CVE-2026-0002](https://avd.aquasec.com/nvd/cve-2026-0002)"}},
      {"ruleId": "CVE-2026-0001", "level": "error", "message": {"text": "Package: stdlib\nInstalled Version: v1.27.0\nVulnerability CVE-2026-0001\nSeverity: HIGH\nFixed Version: 1.27.1\nLink: [CVE-2026-0001](https://avd.aquasec.com/nvd/cve-2026-0001)"}},
      {"ruleId": "CVE-2026-0001", "level": "error", "message": {"text": "Package: stdlib\nInstalled Version: v1.27.0\nVulnerability CVE-2026-0001\nSeverity: HIGH\nFixed Version: 1.27.1"}},
      {"ruleId": "CVE-2026-0003", "message": {"text": "Package: zlib1g\nSeverity: unheard-of"}},
      {"ruleId": "", "message": {"text": "Package: ignored"}}
    ]
  }]
}`

func TestParseSARIF(t *testing.T) {
	t.Parallel()
	// Act
	got, err := ParseSARIF([]byte(trivySARIF))

	// Assert: schwerste zuerst, doppelte Funde einmal, ohne Kennung ignoriert
	if err != nil {
		t.Fatal(err)
	}
	want := []Finding{
		{ID: "CVE-2026-0001", Severity: SeverityHigh, Package: "stdlib", InstalledVersion: "v1.27.0", FixedVersion: "1.27.1"},
		{ID: "CVE-2026-0002", Severity: SeverityMedium, Package: "busybox", InstalledVersion: "1.36.1-r15", FixedVersion: "1.36.1-r17"},
		{ID: "CVE-2026-0003", Severity: SeverityUnknown, Package: "zlib1g"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("ParseSARIF = %+v, want %+v", got, want)
	}
}

func TestParseSARIFWithoutResults(t *testing.T) {
	t.Parallel()
	got, err := ParseSARIF([]byte(`{"version": "2.1.0", "runs": [{"results": []}]}`))
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("ParseSARIF = %v, %v; want an empty list", got, err)
	}
	if _, err := ParseSARIF([]byte("not json")); err == nil {
		t.Fatal("ParseSARIF accepted garbage")
	}
}

func TestReadImageScan(t *testing.T) {
	t.Parallel()
	// Arrange
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ScanFile), []byte(trivySARIF), 0o600); err != nil {
		t.Fatal(err)
	}
	sbom := `{"spdxVersion": "SPDX-2.3", "creationInfo": {"created": "2026-12-05T10:00:00Z"}}`
	if err := os.WriteFile(filepath.Join(dir, SBOMFile), []byte(sbom), 0o600); err != nil {
		t.Fatal(err)
	}

	// Act
	scan, err := ReadImageScan(dir)

	// Assert
	if err != nil || len(scan.Findings) != 3 || !scan.Built.Equal(time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("ReadImageScan = %+v, %v", scan, err)
	}
}

func TestReadImageScanWithoutFiles(t *testing.T) {
	t.Parallel()
	for name, dir := range map[string]string{"no directory": "", "empty directory": t.TempDir(), "missing directory": filepath.Join(t.TempDir(), "none")} {
		scan, err := ReadImageScan(dir)
		if err != nil || len(scan.Findings) != 0 || !scan.Built.IsZero() {
			t.Errorf("%s: ReadImageScan = %+v, %v; want nothing and no error", name, scan, err)
		}
	}
}

func TestReadImageScanWithoutDate(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ScanFile), []byte(trivySARIF), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, sbom := range []string{"", "not json", `{"creationInfo": {}}`} {
		if err := os.WriteFile(filepath.Join(dir, SBOMFile), []byte(sbom), 0o600); err != nil {
			t.Fatal(err)
		}
		scan, err := ReadImageScan(dir)
		if err != nil || len(scan.Findings) != 3 || !scan.Built.IsZero() {
			t.Errorf("sbom %q: ReadImageScan = %+v, %v", sbom, scan, err)
		}
	}
}

func TestReadImageScanErrors(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, ScanFile)
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadImageScan(dir); err == nil {
		t.Error("broken file accepted")
	}
	if err := os.WriteFile(path, []byte(strings.Repeat(" ", maxScanFile+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadImageScan(dir); err == nil || !strings.Contains(err.Error(), "larger") {
		t.Errorf("oversized file: err = %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o750); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadImageScan(dir); err == nil {
		t.Error("directory instead of file accepted")
	}
}

func TestParseFindingsBlock(t *testing.T) {
	t.Parallel()
	body := "## Highlights\n\nText\n\n" + FindingsMarker + "\nCVE-2026-0001   stdlib\n\n  CVE-2026-0002 busybox \n-->\nmore"
	keys, ok := ParseFindingsBlock(body)
	if !ok || !slices.Equal(keys, []string{"CVE-2026-0001 stdlib", "CVE-2026-0002 busybox"}) {
		t.Fatalf("ParseFindingsBlock = %v, %v", keys, ok)
	}
	if keys, ok := ParseFindingsBlock(FindingsMarker + "\n-->"); !ok || len(keys) != 0 {
		t.Fatalf("empty block = %v, %v", keys, ok)
	}
	for _, bad := range []string{"", "no block", FindingsMarker + "\nCVE-1 x"} {
		if _, ok := ParseFindingsBlock(bad); ok {
			t.Errorf("ParseFindingsBlock(%q) found a block", bad)
		}
	}
}
