package update

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Dateien, die das Image unter SBOMDir mitbringt (Dockerfile, docs/releases.md).
// Eine Instanz liest sie ohne Netz: die Funde zum Zeitpunkt des Builds.
const (
	// SBOMDir ist das Verzeichnis im Image.
	SBOMDir = "/usr/share/sbom"
	// ScanFile enthält die Funde (SARIF, Trivy) für die SBOM des Images.
	ScanFile = "scan.sarif"
	// SBOMFile ist die SBOM (SPDX); aus ihr kommt der Zeitpunkt des Builds.
	SBOMFile = "domainhaven.spdx.json"
	// FindingsMarker beginnt in den Release-Notizen die Liste der Funde des
	// Releases, eine Zeile "Kennung Paket" je Fund, bis zum "-->".
	FindingsMarker = "<!-- domainhaven-findings"
)

// maxScanFile begrenzt die Dateien im Image beim Lesen.
const maxScanFile = 16 << 20

// Schweregrade, wie Trivy sie vergibt.
const (
	SeverityCritical = "CRITICAL"
	SeverityHigh     = "HIGH"
	SeverityMedium   = "MEDIUM"
	SeverityLow      = "LOW"
	SeverityUnknown  = "UNKNOWN"
)

// Finding ist eine Schwachstelle in einem Paket des Images.
type Finding struct {
	ID       string `json:"id"` // CVE-…, GHSA-… oder GO-…
	Severity string `json:"severity"`
	Package  string `json:"package"` // Paket oder Go-Modul ("stdlib" für Go selbst)
	// InstalledVersion ist die Version im Image
	InstalledVersion string `json:"installed_version,omitempty"`
	// FixedVersion ist die Version des Pakets mit der Korrektur; leer, wenn
	// es noch keine gibt
	FixedVersion string `json:"fixed_version,omitempty"`
}

// key fasst dieselbe Schwachstelle im selben Paket zusammen.
func (f Finding) key() string { return f.ID + " " + f.Package }

// Shown sagt, ob ein Fund in der Zusammenfassung zählt. LOW steht nur in der
// Datei: Basis-Images tragen oft solche Funde ohne Korrektur, und ein
// Dauerhinweis würde echte Hinweise übertönen.
func (f Finding) Shown() bool { return f.Severity != SeverityLow }

// ImageScan sind die Funde des Images und der Zeitpunkt, zu dem seine SBOM
// entstand: neuere Schwachstellen kennt die Datei nicht.
type ImageScan struct {
	Findings []Finding
	// Built ist null, wenn die SBOM fehlt oder keinen Zeitpunkt nennt
	Built time.Time
}

// ReadImageScan liest ScanFile und SBOMFile aus dir. Fehlt ScanFile, ist das
// kein Fehler: ein Image ohne die Dateien (lokaler Build) hat keine Funde.
func ReadImageScan(dir string) (ImageScan, error) {
	if dir == "" {
		return ImageScan{}, nil
	}
	data, err := readLimited(filepath.Join(dir, ScanFile))
	if errors.Is(err, os.ErrNotExist) {
		return ImageScan{}, nil
	}
	if err != nil {
		return ImageScan{}, err
	}
	findings, err := ParseSARIF(data)
	if err != nil {
		return ImageScan{}, err
	}
	scan := ImageScan{Findings: findings}
	if sbom, err := readLimited(filepath.Join(dir, SBOMFile)); err == nil {
		scan.Built = sbomCreated(sbom)
	}
	return scan, nil
}

func readLimited(path string) ([]byte, error) {
	f, err := os.Open(path) //nolint:gosec // Pfad aus der Konfiguration des Programms, nicht aus Eingaben
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxScanFile+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxScanFile {
		return nil, fmt.Errorf("%s is larger than %d bytes", filepath.Base(path), maxScanFile)
	}
	return data, nil
}

// sbomCreated liest creationInfo.created einer SPDX-Datei; null, wenn es fehlt.
func sbomCreated(data []byte) time.Time {
	var doc struct {
		CreationInfo struct {
			Created time.Time `json:"created"`
		} `json:"creationInfo"`
	}
	if json.Unmarshal(data, &doc) != nil {
		return time.Time{}
	}
	return doc.CreationInfo.Created
}

// SARIF-Meldungen von Trivy: "Package: x\nInstalled Version: 1\nVulnerability
// CVE-…\nSeverity: HIGH\nFixed Version: 2\nLink: …"
var sarifField = regexp.MustCompile(`(?m)^(Package|Installed Version|Severity|Fixed Version): (.*)$`)

// ParseSARIF liest die Funde aus einem SARIF-Bericht von Trivy.
func ParseSARIF(data []byte) ([]Finding, error) {
	var doc struct {
		Runs []struct {
			Results []struct {
				RuleID  string `json:"ruleId"`
				Message struct {
					Text string `json:"text"`
				} `json:"message"`
			} `json:"results"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parse %s: %w", ScanFile, err)
	}
	findings := []Finding{}
	seen := map[string]bool{}
	for _, run := range doc.Runs {
		for _, r := range run.Results {
			if r.RuleID == "" {
				continue
			}
			f := Finding{ID: r.RuleID, Severity: SeverityUnknown}
			for _, m := range sarifField.FindAllStringSubmatch(r.Message.Text, -1) {
				switch v := strings.TrimSpace(m[2]); m[1] {
				case "Package":
					f.Package = v
				case "Installed Version":
					f.InstalledVersion = v
				case "Severity":
					f.Severity = normalSeverity(v)
				case "Fixed Version":
					f.FixedVersion = v
				}
			}
			if seen[f.key()] {
				continue
			}
			seen[f.key()] = true
			findings = append(findings, f)
		}
	}
	slices.SortFunc(findings, func(a, b Finding) int {
		if d := severityRank(b.Severity) - severityRank(a.Severity); d != 0 {
			return d
		}
		return strings.Compare(a.key(), b.key())
	})
	return findings, nil
}

// ParseFindingsBlock liest die Liste der Funde eines Releases aus seinen
// Notizen: Zeilen "Kennung Paket" (die Schlüssel eines Fundes). ok ist false,
// wenn die Notizen keinen Block haben; ein leerer Block heißt: keine Funde.
func ParseFindingsBlock(body string) (keys []string, ok bool) {
	_, rest, found := strings.Cut(body, FindingsMarker)
	if !found {
		return nil, false
	}
	block, _, found := strings.Cut(rest, "-->")
	if !found {
		return nil, false
	}
	keys = []string{}
	for _, line := range strings.Split(block, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			keys = append(keys, strings.Join(strings.Fields(line), " "))
		}
	}
	return keys, true
}

func normalSeverity(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	switch s {
	case SeverityCritical, SeverityHigh, SeverityMedium, SeverityLow:
		return s
	}
	return SeverityUnknown
}

func severityRank(s string) int {
	switch s {
	case SeverityCritical:
		return 4
	case SeverityHigh:
		return 3
	case SeverityMedium:
		return 2
	case SeverityLow:
		return 0
	}
	return 1
}
