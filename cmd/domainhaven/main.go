// Command domainhaven ist der Einstiegspunkt: Unterbefehle und Verdrahtung
// aller Komponenten. Hier entstehen alle Abhängigkeiten; es gibt keinen
// globalen Zustand außer den Build-Infos.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/domainhaven/domainhaven/registrar"
	"github.com/domainhaven/domainhaven/summary"
	"github.com/domainhaven/domainhaven/update"
)

// Build-Infos, gesetzt per -ldflags "-X main.version=...". Nur main liest
// sie und gibt sie über env weiter.
var (
	version = "dev"
	commit  = "unknown"
	date    = "unknown"
)

const usage = `Usage: domainhaven <command> [flags]

Commands:
  serve        run the web server and the sync scheduler (default command in the container)
  sync         run one sync of all registrar accounts and exit
  healthcheck  check that the local server answers on /healthz (container health check)
  notify-test  send a test notification to the configured ntfy topic and exit
  calendar-reset
               create a new calendar subscription link; the old link stops working
  summary-key-reset
               create a new key for dashboards (/api/summary); the old key stops working
  version      print version information
`

// env sind die Verbindungen zur Außenwelt; Tests ersetzen sie.
type env struct {
	getenv func(string) string
	// environ listet alle Variablen für die Erkennung von Konten; nil heißt
	// keine Erkennung
	environ  func() []string
	readFile func(string) ([]byte, error)
	stdout   io.Writer
	stderr   io.Writer
	// registry ist optional; ohne sie gelten die eingebauten Adapter
	registry *registrar.Registry
	// listen ist optional; Tests erfahren darüber die Adresse
	listen func(network, address string) (net.Listener, error)
	now    func() time.Time
	// build sind die Build-Infos; leere Felder heißen dev und unknown
	build update.Build
	// updateURL ersetzt in Tests die Adresse der Releases-API
	updateURL string
	// http ist optional; Tests setzen einen Transport ohne Netz ein
	http *registrar.HTTP
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], env{getenv: os.Getenv, environ: os.Environ, readFile: os.ReadFile, stdout: os.Stdout, stderr: os.Stderr,
		build: update.Build{Version: version, Commit: commit, Date: date}})
	stop()
	os.Exit(code)
}

// buildInfo sind die Build-Infos mit den Defaults für leere Felder.
func (e env) buildInfo() update.Build {
	b := e.build
	if b.Version == "" {
		b.Version = update.VersionDev
	}
	if b.Commit == "" {
		b.Commit = "unknown"
	}
	if b.Date == "" {
		b.Date = "unknown"
	}
	return b
}

func run(ctx context.Context, args []string, e env) int {
	if len(args) == 0 {
		fmt.Fprint(e.stderr, usage)
		return 2
	}
	switch args[0] {
	case "serve":
		return exitCode(e, args[0], serve(ctx, args[1:], e))
	case "sync":
		return syncOnce(ctx, args[1:], e)
	case "healthcheck":
		return exitCode(e, args[0], healthcheck(ctx, args[1:], e))
	case "notify-test":
		return exitCode(e, args[0], notifyTest(ctx, args[1:], e))
	case "calendar-reset":
		return exitCode(e, args[0], calendarReset(ctx, args[1:], e))
	case summary.ResetCommand:
		return exitCode(e, args[0], summaryKeyReset(ctx, args[1:], e))
	case "version":
		return exitCode(e, args[0], printVersion(args[1:], e))
	case "-h", "--help", "help":
		fmt.Fprint(e.stdout, usage)
		return 0
	}
	fmt.Fprintf(e.stderr, "unknown command %q\n\n%s", args[0], usage)
	return 2
}

// printVersion gibt Version, Commit und Datum des Builds aus.
func printVersion(args []string, e env) error {
	if err := parseFlags(flag.NewFlagSet("version", flag.ContinueOnError), args, e); err != nil {
		return err
	}
	b := e.buildInfo()
	fmt.Fprintf(e.stdout, "domainhaven %s (commit %s, built %s)\n", b.Version, b.Commit, b.Date)
	return nil
}
