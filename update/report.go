package update

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
)

// ReportAsset ist der Name der Fund-Datei, die es je Release im
// ReportBranch gibt. Ihr Aufbau ist in docs/releases.md beschrieben.
const ReportAsset = "vulnerabilities.json"

// ReportSchema ist die Version des Aufbaus von ReportAsset. Eine Instanz
// liest nur diese Version; eine neue Version des Aufbaus bekommt eine neue
// Nummer, ältere Instanzen zeigen dann einfach keinen Hinweis.
const ReportSchema = 1

// Schweregrade, wie Trivy sie vergibt. govulncheck kennt keine; seine
// Funde ohne Gegenstück bei Trivy bekommen SeverityUnknown.
const (
	SeverityCritical = "CRITICAL"
	SeverityHigh     = "HIGH"
	SeverityMedium   = "MEDIUM"
	SeverityLow      = "LOW"
	SeverityUnknown  = "UNKNOWN"
)

// Quellen eines Fundes.
const (
	SourceTrivy       = "trivy"
	SourceGovulncheck = "govulncheck"
)

// Report ist der Inhalt von ReportAsset: die bekannten Schwachstellen im
// Image einer Version (Basis-Image und Go-Binary).
type Report struct {
	SchemaVersion int `json:"schema_version"`
	// Version ist die geprüfte Version ohne "v"
	Version string `json:"version"`
	// Image ist das geprüfte Image ohne Tag
	Image string `json:"image"`
	// Digest ist der Digest des geprüften Images (Index über alle Plattformen)
	Digest string `json:"digest"`
	// GeneratedAt ist der Zeitpunkt, zu dem sich die Liste zuletzt geändert
	// hat; ein Scan mit gleichem Ergebnis behält ihn
	GeneratedAt time.Time `json:"generated_at"`
	// Tools sind die Werkzeuge mit ihrer Version
	Tools    map[string]string `json:"tools"`
	Findings []Finding         `json:"findings"`
}

// Finding ist eine Schwachstelle in einem Paket.
type Finding struct {
	ID       string   `json:"id"`                // CVE-…, GHSA-… oder GO-…
	Aliases  []string `json:"aliases,omitempty"` // weitere Kennungen derselben Schwachstelle
	Severity string   `json:"severity"`          // CRITICAL, HIGH, MEDIUM, LOW, UNKNOWN
	Package  string   `json:"package"`           // Paket oder Go-Modul ("stdlib" für Go selbst)
	// InstalledVersion ist die Version im Image
	InstalledVersion string `json:"installed_version"`
	// FixedVersion ist die Version des Pakets mit der Korrektur; leer, wenn
	// es noch keine gibt
	FixedVersion string   `json:"fixed_version"`
	Sources      []string `json:"sources"`
	URL          string   `json:"url,omitempty"`
}

// key fasst dieselbe Schwachstelle im selben Paket zusammen.
func (f Finding) key() string { return f.ID + " " + f.Package }

// Shown sagt, ob ein Fund in der Zusammenfassung zählt. LOW steht nur in der
// Datei: Basis-Images tragen oft solche Funde ohne Korrektur, und ein
// Dauerhinweis würde echte Hinweise übertönen.
func (f Finding) Shown() bool { return f.Severity != SeverityLow }

// ParseTrivy liest die JSON-Ausgabe von "trivy image --format json".
func ParseTrivy(data []byte) ([]Finding, error) {
	var out struct {
		Results []struct {
			Vulnerabilities []struct {
				VulnerabilityID  string `json:"VulnerabilityID"`
				PkgName          string `json:"PkgName"`
				InstalledVersion string `json:"InstalledVersion"`
				FixedVersion     string `json:"FixedVersion"`
				Severity         string `json:"Severity"`
				PrimaryURL       string `json:"PrimaryURL"`
			} `json:"Vulnerabilities"`
		} `json:"Results"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("parse trivy report: %w", err)
	}
	var findings []Finding
	for _, r := range out.Results {
		for _, v := range r.Vulnerabilities {
			if v.VulnerabilityID == "" {
				continue
			}
			findings = append(findings, Finding{
				ID: v.VulnerabilityID, Severity: normalSeverity(v.Severity), Package: v.PkgName,
				InstalledVersion: v.InstalledVersion, FixedVersion: v.FixedVersion,
				Sources: []string{SourceTrivy}, URL: v.PrimaryURL,
			})
		}
	}
	return findings, nil
}

// ParseGovulncheck liest die JSON-Ausgabe von "govulncheck -format json"
// (eine Folge von JSON-Objekten). Es zählen nur Funde, deren Code das Binary
// wirklich aufruft; so meldet govulncheck sie auch in der Textausgabe.
func ParseGovulncheck(data []byte) ([]Finding, error) {
	type frame struct {
		Module   string `json:"module"`
		Version  string `json:"version"`
		Package  string `json:"package"`
		Function string `json:"function"`
	}
	type message struct {
		OSV *struct {
			ID      string   `json:"id"`
			Aliases []string `json:"aliases"`
		} `json:"osv"`
		Finding *struct {
			OSV          string  `json:"osv"`
			FixedVersion string  `json:"fixed_version"`
			Trace        []frame `json:"trace"`
		} `json:"finding"`
	}
	aliases := map[string][]string{}
	var findings []Finding
	seen := map[string]bool{}
	dec := json.NewDecoder(bytes.NewReader(data))
	for {
		var m message
		err := dec.Decode(&m)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("parse govulncheck report: %w", err)
		}
		if m.OSV != nil {
			aliases[m.OSV.ID] = m.OSV.Aliases
		}
		f := m.Finding
		if f == nil || len(f.Trace) == 0 || f.Trace[0].Function == "" {
			continue
		}
		top := f.Trace[0]
		k := f.OSV + " " + top.Module
		if seen[k] {
			continue
		}
		seen[k] = true
		findings = append(findings, Finding{
			ID: f.OSV, Severity: SeverityUnknown, Package: top.Module, InstalledVersion: top.Version,
			FixedVersion: f.FixedVersion, Sources: []string{SourceGovulncheck},
			URL: "https://pkg.go.dev/vuln/" + f.OSV,
		})
	}
	for i := range findings {
		findings[i].Aliases = aliases[findings[i].ID]
	}
	return findings, nil
}

// MergeFindings legt die Funde beider Werkzeuge zusammen. Meldet
// govulncheck eine Schwachstelle, die Trivy unter einer ihrer Kennungen im
// selben Modul schon hat, bleibt es ein Fund mit beiden Quellen. Das
// Ergebnis ist sortiert: schwerste zuerst, dann nach Kennung.
func MergeFindings(trivy, govulncheck []Finding) []Finding {
	out := slices.Clone(trivy)
	index := map[string]int{}
	for i, f := range out {
		index[f.key()] = i
	}
	for _, g := range govulncheck {
		merged := false
		for _, id := range append([]string{g.ID}, g.Aliases...) {
			i, ok := index[id+" "+g.Package]
			if !ok {
				continue
			}
			if !slices.Contains(out[i].Sources, SourceGovulncheck) {
				out[i].Sources = append(out[i].Sources, SourceGovulncheck)
			}
			for _, a := range append([]string{g.ID}, g.Aliases...) {
				if a != out[i].ID && !slices.Contains(out[i].Aliases, a) {
					out[i].Aliases = append(out[i].Aliases, a)
				}
			}
			merged = true
			break
		}
		if !merged {
			index[g.key()] = len(out)
			out = append(out, g)
		}
	}
	for i := range out {
		slices.Sort(out[i].Aliases)
		slices.Sort(out[i].Sources)
	}
	slices.SortFunc(out, func(a, b Finding) int {
		if d := severityRank(b.Severity) - severityRank(a.Severity); d != 0 {
			return d
		}
		if c := strings.Compare(a.ID, b.ID); c != 0 {
			return c
		}
		return strings.Compare(a.Package, b.Package)
	})
	if out == nil {
		out = []Finding{}
	}
	return out
}

// SameFindings sagt, ob zwei Listen dieselben Funde enthalten.
func SameFindings(a, b []Finding) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := a[i], b[i]
		if x.key() != y.key() || x.Severity != y.Severity || x.InstalledVersion != y.InstalledVersion ||
			x.FixedVersion != y.FixedVersion || x.URL != y.URL ||
			!slices.Equal(x.Aliases, y.Aliases) || !slices.Equal(x.Sources, y.Sources) {
			return false
		}
	}
	return true
}

// ParseReport liest ReportAsset und prüft Schema und Version.
func ParseReport(data []byte, version string) (Report, error) {
	var r Report
	if err := json.Unmarshal(data, &r); err != nil {
		return Report{}, fmt.Errorf("parse %s: %w", ReportAsset, err)
	}
	if r.SchemaVersion != ReportSchema {
		return Report{}, fmt.Errorf("%s has schema version %d, this build reads %d", ReportAsset, r.SchemaVersion, ReportSchema)
	}
	if r.Version != version {
		return Report{}, fmt.Errorf("%s is for version %q, not %q", ReportAsset, r.Version, version)
	}
	for i := range r.Findings {
		r.Findings[i].Severity = normalSeverity(r.Findings[i].Severity)
	}
	return r, nil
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
