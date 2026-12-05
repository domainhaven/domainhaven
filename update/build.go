// Package update kennt die laufende Version (Build-Infos aus -ldflags) und
// fragt höchstens einmal am Tag bei GitHub nach, ob es eine neuere Version
// gibt. Die Fußleiste zeigt die Version (nur mit Anmeldung), Hinweise auf
// Updates und Sicherheitsmeldungen gehen über ntfy.
package update

import (
	"regexp"
	"time"
)

// Repository ist die öffentliche Adresse des Projekts; Links in der
// Fußleiste, Benachrichtigungen und die Abfrage der Releases zeigen dorthin.
const Repository = "https://github.com/domainhaven/domainhaven"

// Kind ist die Art eines Builds.
type Kind int

const (
	// KindDev ist ein lokaler Build ohne Version ("dev").
	KindDev Kind = iota
	// KindEdge ist das edge-Image aus main (jeder Push mit Code-Änderung).
	KindEdge
	// KindRelease ist ein Build aus einem Versions-Tag.
	KindRelease
)

// Kennungen, die die Workflows statt einer Version übergeben.
const (
	VersionDev  = "dev"
	VersionEdge = "edge"
)

var commitPattern = regexp.MustCompile(`^[0-9a-f]{7,40}$`)

// Build sind die Build-Infos des laufenden Binaries. main übergibt sie;
// es gibt sie nicht als globalen Zustand in anderen Paketen.
type Build struct {
	Version string // "0.1.0", "edge" oder "dev"
	Commit  string // voller Commit-Hash, "unknown" ohne
	Date    string // Commit-Datum (RFC 3339), "unknown" ohne
}

// Kind bestimmt die Art des Builds. Alles, was keine gültige SemVer-Version
// und nicht "edge" ist, gilt als lokaler Build.
func (b Build) Kind() Kind {
	if _, ok := ParseVersion(b.Version); ok {
		return KindRelease
	}
	if b.Version == VersionEdge {
		return KindEdge
	}
	return KindDev
}

// Label ist die Version, wie die Oberfläche sie zeigt: "0.1.0" ohne "v",
// sonst "edge" oder "dev".
func (b Build) Label() string {
	switch b.Kind() {
	case KindRelease:
		v, _ := ParseVersion(b.Version)
		return v.String()
	case KindEdge:
		return VersionEdge
	}
	return VersionDev
}

// ShortCommit sind die ersten sieben Zeichen des Commits; leer, wenn der
// Commit unbekannt oder kein Hash ist.
func (b Build) ShortCommit() string {
	if !commitPattern.MatchString(b.Commit) {
		return ""
	}
	return b.Commit[:7]
}

// ReleaseURL zeigt auf die Release-Notes eines Release-Builds; leer sonst.
func (b Build) ReleaseURL() string {
	if b.Kind() != KindRelease {
		return ""
	}
	return ReleaseURL(b.Label())
}

// CommitURL zeigt auf den Commit des Builds; leer, wenn er unbekannt ist.
func (b Build) CommitURL() string {
	if b.ShortCommit() == "" {
		return ""
	}
	return Repository + "/commit/" + b.Commit
}

// BuiltOn ist das Datum des Commits; null, wenn es unbekannt ist.
func (b Build) BuiltOn() time.Time {
	t, err := time.Parse(time.RFC3339, b.Date)
	if err != nil {
		return time.Time{}
	}
	return t
}

// ReleaseURL ist die Seite eines Releases auf GitHub. version ist eine
// geprüfte Version ohne "v"; die Tags heißen vX.Y.Z.
func ReleaseURL(version string) string {
	return Repository + "/releases/tag/v" + version
}

// StaleAfter ist das Alter, ab dem ein Build ohne Versionsnummer als alt
// gilt. Solche Builds (edge, dev) fragen weder nach Updates noch nach
// Sicherheitsmeldungen; ihr Alter ist der Hinweis, den sie ohne Netz geben
// können.
const StaleAfter = 30 * 24 * time.Hour

// StaleIn meldet, wie lange es ab now dauert, bis der Build als alt gilt;
// null oder negativ, wenn er es schon ist. ok ist false für Release-Builds
// und für Builds ohne bekanntes Datum: sie werden nie als alt gemeldet.
func (b Build) StaleIn(now time.Time) (wait time.Duration, ok bool) {
	built := b.BuiltOn()
	if b.Kind() == KindRelease || built.IsZero() {
		return 0, false
	}
	return built.Add(StaleAfter).Sub(now), true
}

// Stale meldet, ob der Build keine Versionsnummer hat und älter als
// StaleAfter ist, und sein Alter in ganzen Tagen.
func (b Build) Stale(now time.Time) (days int, stale bool) {
	wait, ok := b.StaleIn(now)
	if !ok || wait > 0 {
		return 0, false
	}
	return int(now.Sub(b.BuiltOn()) / (24 * time.Hour)), true
}
