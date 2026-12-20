// Command vulnreport setzt aus den JSON-Ausgaben von Trivy und govulncheck
// die Datei vulnerabilities.json zusammen, die es je Release im Branch
// vulnerability-reports gibt (Aufbau in docs/releases.md).
// scripts/check.sh report ruft es auf; im Image ist es nicht.
//
//	vulnreport -trivy trivy.json -govulncheck govulncheck.json \
//	  -version 0.1.0 -image ghcr.io/domainhaven/domainhaven -digest sha256:… \
//	  -tool trivy=0.77.0 -tool govulncheck=v1.10.0 \
//	  [-previous alt.json] -o vulnerabilities.json
//
// Mit -previous bleibt generated_at der alten Datei, wenn sich die Funde
// nicht geändert haben; die Datei ist dann byte-gleich und der Workflow
// lädt sie nicht neu hoch.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/domainhaven/domainhaven/store"
	"github.com/domainhaven/domainhaven/update"
)

func main() {
	if err := run(os.Args[1:], time.Now, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "vulnreport:", err)
		os.Exit(1)
	}
}

// tools sammelt -tool name=version.
type tools map[string]string

func (t tools) String() string { return fmt.Sprint(map[string]string(t)) }

func (t tools) Set(s string) error {
	name, version, ok := strings.Cut(s, "=")
	if !ok || name == "" || version == "" {
		return fmt.Errorf("want name=version, not %q", s)
	}
	t[name] = version
	return nil
}

func run(args []string, now func() time.Time, stderr io.Writer) error {
	fs := flag.NewFlagSet("vulnreport", flag.ContinueOnError)
	fs.SetOutput(stderr)
	trivyPath := fs.String("trivy", "", "JSON output of trivy image --format json")
	govulnPath := fs.String("govulncheck", "", "JSON output of govulncheck -format json")
	version := fs.String("version", "", "scanned version without v, e.g. 0.1.0")
	image := fs.String("image", "", "scanned image without tag")
	digest := fs.String("digest", "", "digest of the scanned image")
	previous := fs.String("previous", "", "the current vulnerabilities.json of the release (optional)")
	out := fs.String("o", "", "output file")
	used := tools{}
	fs.Var(used, "tool", "name=version of a scanner; repeatable")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *trivyPath == "" || *govulnPath == "" || *out == "" {
		return errors.New("-trivy, -govulncheck and -o are required")
	}
	v, ok := update.ParseVersion(*version)
	if !ok {
		return fmt.Errorf("-version %q is not a version", *version)
	}
	if !strings.HasPrefix(*digest, "sha256:") {
		return fmt.Errorf("-digest %q is not a sha256 digest", *digest)
	}

	trivyData, err := os.ReadFile(*trivyPath)
	if err != nil {
		return err
	}
	trivy, err := update.ParseTrivy(trivyData)
	if err != nil {
		return err
	}
	govulnData, err := os.ReadFile(*govulnPath)
	if err != nil {
		return err
	}
	govuln, err := update.ParseGovulncheck(govulnData)
	if err != nil {
		return err
	}

	r := update.Report{
		SchemaVersion: update.ReportSchema,
		Version:       v.String(),
		Image:         *image,
		Digest:        *digest,
		GeneratedAt:   now().UTC().Truncate(time.Second),
		Tools:         used,
		Findings:      update.MergeFindings(trivy, govuln),
	}
	if *previous != "" {
		if old, ok := readPrevious(*previous, r.Version, stderr); ok &&
			update.SameFindings(old.Findings, r.Findings) && old.Digest == r.Digest {
			r.GeneratedAt = old.GeneratedAt.UTC()
		}
	}
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	if err := store.WriteFileAtomic(*out, append(data, '\n')); err != nil {
		return err
	}
	fmt.Fprintf(stderr, "%s: %d findings for %s\n", *out, len(r.Findings), r.Version)
	return nil
}

// readPrevious liest die bisherige Datei; fehlt sie oder passt sie nicht,
// gilt sie als nicht vorhanden.
func readPrevious(path, version string, stderr io.Writer) (update.Report, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			fmt.Fprintln(stderr, "previous report ignored:", err)
		}
		return update.Report{}, false
	}
	old, err := update.ParseReport(data, version)
	if err != nil {
		fmt.Fprintln(stderr, "previous report ignored:", err)
		return update.Report{}, false
	}
	return old, true
}
