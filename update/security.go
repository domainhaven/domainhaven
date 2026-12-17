package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/domainhaven/domainhaven/logsafe"
)

// Adressen der Sicherheitsabfrage, alle ohne Token lesbar. Die Repository-
// Advisories enthalten nur veröffentlichte Meldungen; Code-Scanning-
// Ergebnisse sind nicht öffentlich und werden nicht abgefragt.
const (
	// APIBase ist die Wurzel der GitHub-API.
	APIBase = "https://" + APIHost
	// repoAPI ist das Repository in der API.
	repoAPI = "/repos/domainhaven/domainhaven"
	// advisoriesPath listet die veröffentlichten Advisories des Repositorys.
	advisoriesPath = repoAPI + "/security-advisories?state=published&per_page=100"
)

// AssetHosts sind die Hosts, auf die GitHub den Download eines Release-
// Assets weiterleitet. Der HTTP-Client der Abfrage erlaubt nur sie und
// APIHost.
var AssetHosts = []string{"release-assets.githubusercontent.com", "objects.githubusercontent.com"}

// Advisories sind groß (mit Beschreibung); ihre Antwort darf größer sein.
const maxAdvisoriesBody = 8 << 20

// Advisory ist eine veröffentlichte Sicherheitsmeldung, die die laufende
// Version betrifft.
type Advisory struct {
	ID       string `json:"id"`
	Summary  string `json:"summary,omitempty"`
	Severity string `json:"severity,omitempty"` // critical, high, medium, low
	URL      string `json:"url"`
	// Patched ist die kleinste Version mit der Korrektur, die neuer als die
	// laufende ist; leer, wenn die Meldung keine nennt
	Patched string `json:"patched,omitempty"`
}

// SecurityStatus fasst zusammen, was zur Sicherheit der laufenden
// Version bekannt ist. Ohne Befund ist alles leer.
type SecurityStatus struct {
	Advisories []AdvisoryNotice
	// Vulns ist nil, wenn es keine (gezeigten) Funde gibt
	Vulns *VulnSummary
}

// AdvisoryNotice ist eine Meldung mit der Version, die sie behebt.
type AdvisoryNotice struct {
	Advisory
	// FixedIn ist die Version mit der Korrektur, wenn sie schon
	// veröffentlicht ist; leer sonst
	FixedIn string
}

// VulnSummary fasst die Funde aus ReportAsset der laufenden Version zusammen.
type VulnSummary struct {
	Count, Critical, High int
	// ReportURL ist das Release der laufenden Version mit der Datei
	ReportURL string
	// Fixed ist die Zahl der Funde, die im neuesten Release nicht mehr
	// vorkommen; FixedIn ist dann dessen Version
	Fixed   int
	FixedIn string
	FixURL  string
}

// Notice ist ein neuer Befund für die Benachrichtigung: jede Advisory und
// jeder Fund mit HIGH oder CRITICAL, je einmal.
type Notice struct {
	ID       string
	Severity string
	Summary  string // Text der Advisory oder Paket des Fundes
	URL      string
	FixedIn  string
}

// securityState ist der Teil der Cache-Datei zur Sicherheit. Er gilt nur für
// die Version For; nach einem Update beginnt er von vorn.
type securityState struct {
	For            string     `json:"for"`
	AdvisoriesETag string     `json:"advisories_etag,omitempty"`
	Advisories     []Advisory `json:"advisories,omitempty"`
	// ReleaseETag gilt für das Release der laufenden Version
	ReleaseETag string `json:"release_etag,omitempty"`
	// CurrentAsset und LatestAsset sind die IDs der zuletzt gelesenen
	// ReportAsset; null heißt keine
	CurrentAsset int64 `json:"current_asset,omitempty"`
	// Current sind die Funde der laufenden Version
	Current     []Finding `json:"current,omitempty"`
	LatestAsset int64     `json:"latest_asset,omitempty"`
	// LatestKeys sind die Funde des neuesten Releases (Kennung und Paket)
	LatestKeys []string `json:"latest_keys,omitempty"`
	// LatestFor ist die Version, zu der LatestKeys gehören
	LatestFor string `json:"latest_for,omitempty"`
	// Notified sind die Kennungen, zu denen schon eine Benachrichtigung ging
	Notified []string `json:"notified,omitempty"`
}

// assets sind die IDs der ReportAsset aus einer Release-Antwort.
type releaseAssets struct {
	Assets []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	} `json:"assets"`
}

func (r releaseAssets) report() int64 {
	for _, a := range r.Assets {
		if a.Name == ReportAsset {
			return a.ID
		}
	}
	return 0
}

// Security liefert, was zur Sicherheit der laufenden Version bekannt ist.
func (c *Checker) Security() SecurityStatus {
	if c == nil {
		return SecurityStatus{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.securityStatus()
}

// securityStatus wertet den Cache aus. Aufruf mit c.mu.
func (c *Checker) securityStatus() SecurityStatus {
	s := c.st.Sec
	if s == nil || s.For != c.Current.String() {
		return SecurityStatus{}
	}
	var out SecurityStatus
	latest, hasLatest := ParseVersion(c.st.Latest)
	for _, a := range s.Advisories {
		n := AdvisoryNotice{Advisory: a}
		if p, ok := ParseVersion(a.Patched); ok && hasLatest && p.Compare(latest) <= 0 {
			n.FixedIn = p.String()
		}
		out.Advisories = append(out.Advisories, n)
	}
	var v VulnSummary
	fixedKeys := map[string]bool{}
	newer := hasLatest && latest.Compare(c.Current) > 0 && s.LatestFor == latest.String() && s.LatestAsset != 0
	if newer {
		for _, k := range s.LatestKeys {
			fixedKeys[k] = true
		}
	}
	for _, f := range s.Current {
		if !f.Shown() {
			continue
		}
		v.Count++
		switch f.Severity {
		case SeverityCritical:
			v.Critical++
		case SeverityHigh:
			v.High++
		}
		if newer && !fixedKeys[f.key()] {
			v.Fixed++
		}
	}
	if v.Count == 0 {
		return out
	}
	v.ReportURL = ReleaseURL(c.Current.String())
	if v.Fixed > 0 {
		v.FixedIn = latest.String()
		v.FixURL = ReleaseURL(v.FixedIn)
	}
	out.Vulns = &v
	return out
}

// SecurityNotices liefert alle Befunde zur laufenden Version, auch die, zu
// denen schon eine Benachrichtigung ging: die Hinweise in der Oberfläche
// bleiben, bis sie jemand wegklickt.
func (c *Checker) SecurityNotices() []Notice {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.notices(func(string) bool { return false })
}

// pendingNotices sind die Befunde ohne Benachrichtigung. Aufruf mit c.mu.
func (c *Checker) pendingNotices() []Notice {
	s := c.st.Sec
	if s == nil {
		return nil
	}
	return c.notices(func(id string) bool { return slices.Contains(s.Notified, id) })
}

// notices sind die Befunde ohne die, für die skip true liefert. Aufruf mit c.mu.
func (c *Checker) notices(skip func(id string) bool) []Notice {
	s := c.st.Sec
	if s == nil {
		return nil
	}
	status := c.securityStatus()
	var out []Notice
	for _, a := range status.Advisories {
		if !skip(a.ID) {
			out = append(out, Notice{ID: a.ID, Severity: strings.ToUpper(a.Severity), Summary: a.Summary, URL: a.URL, FixedIn: a.FixedIn})
		}
	}
	fixedIn := ""
	if status.Vulns != nil {
		fixedIn = status.Vulns.FixedIn
	}
	for _, f := range s.Current {
		if (f.Severity != SeverityCritical && f.Severity != SeverityHigh) || skip(f.ID) {
			continue
		}
		if slices.ContainsFunc(out, func(n Notice) bool { return n.ID == f.ID }) {
			continue
		}
		out = append(out, Notice{ID: f.ID, Severity: f.Severity, Summary: f.Package, URL: ReleaseURL(c.Current.String()), FixedIn: fixedIn})
	}
	return out
}

// checkSecurity fragt Advisories und die Fund-Dateien ab. latestAsset ist
// die ReportAsset des neuesten Releases aus der Antwort davor (null: keine
// oder unverändert). Fehler stehen im Log; der Rest des Caches bleibt.
func (c *Checker) checkSecurity(ctx context.Context, latestAsset *int64) {
	c.mu.Lock()
	s := c.sec()
	advETag, relETag, curAsset, oldLatest, oldLatestFor := s.AdvisoriesETag, s.ReleaseETag, s.CurrentAsset, s.LatestAsset, s.LatestFor
	latestVersion := c.st.Latest
	c.mu.Unlock()
	current := c.Current.String()

	var errs []error
	advisories, newAdvETag, err := c.fetchAdvisories(ctx, advETag)
	if err != nil {
		errs = append(errs, err)
	} else if advisories != nil {
		c.mu.Lock()
		s.Advisories, s.AdvisoriesETag = *advisories, newAdvETag
		c.mu.Unlock()
	}

	// Die Fund-Datei der laufenden Version; ist sie das neueste Release,
	// steht ihr Asset schon in der Antwort auf releases/latest
	var curID *int64
	if latestVersion == current && latestAsset != nil {
		curID = latestAsset
	} else if latestVersion != current {
		var newRelETag string
		curID, newRelETag, err = c.fetchReleaseAsset(ctx, relETag)
		if err != nil {
			errs = append(errs, err)
		} else {
			c.mu.Lock()
			s.ReleaseETag = newRelETag
			c.mu.Unlock()
		}
	}
	if curID != nil && *curID == 0 && curAsset != 0 {
		c.mu.Lock()
		s.CurrentAsset, s.Current = 0, nil
		c.mu.Unlock()
	} else if curID != nil && *curID != curAsset {
		findings, err := c.fetchReport(ctx, *curID, current)
		if err != nil {
			errs = append(errs, err)
		} else {
			c.mu.Lock()
			s.CurrentAsset, s.Current = *curID, findings
			c.mu.Unlock()
		}
	}

	// Die Fund-Datei des neuesten Releases, wenn es neuer ist: was dort
	// fehlt, behebt das Update
	if v, ok := ParseVersion(latestVersion); ok && v.Compare(c.Current) > 0 && latestAsset != nil &&
		(*latestAsset != oldLatest || oldLatestFor != latestVersion) {
		if *latestAsset == 0 {
			c.mu.Lock()
			s.LatestAsset, s.LatestKeys, s.LatestFor = 0, nil, latestVersion
			c.mu.Unlock()
		} else if findings, err := c.fetchReport(ctx, *latestAsset, latestVersion); err != nil {
			errs = append(errs, err)
		} else {
			keys := make([]string, 0, len(findings))
			for _, f := range findings {
				keys = append(keys, f.key())
			}
			c.mu.Lock()
			s.LatestAsset, s.LatestKeys, s.LatestFor = *latestAsset, keys, latestVersion
			c.mu.Unlock()
		}
	}

	c.mu.Lock()
	c.save()
	c.mu.Unlock()
	for _, err := range errs {
		c.logger().Warn("security check incomplete; trying again at the next check", "err", logsafe.Err(err))
	}
}

// sec liefert den Sicherheitsteil des Caches für die laufende Version und
// legt ihn an. Aufruf mit c.mu.
func (c *Checker) sec() *securityState {
	if c.st.Sec == nil || c.st.Sec.For != c.Current.String() {
		c.st.Sec = &securityState{For: c.Current.String()}
	}
	return c.st.Sec
}

// notifySecurity meldet neue Befunde einmal. Ein Fehler lässt sie offen.
// Ohne OnSecurity steht nur eine knappe Zeile im Log: Anzahl und die
// Version mit der Korrektur, keine Kennungen und keine Pakete.
func (c *Checker) notifySecurity(ctx context.Context) {
	if c.OnSecurity == nil {
		c.mu.Lock()
		status := c.securityStatus()
		c.mu.Unlock()
		c.logSecuritySummary(ctx, status)
		return
	}
	c.mu.Lock()
	pending := c.pendingNotices()
	c.mu.Unlock()
	if len(pending) == 0 {
		return
	}
	if err := c.OnSecurity(ctx, pending); err != nil {
		c.logger().Warn("security notification not sent; trying again at the next check", "err", logsafe.Err(err))
		return
	}
	c.logger().Info("security notification sent", "notices", len(pending))
	c.mu.Lock()
	s := c.sec()
	for _, n := range pending {
		s.Notified = append(s.Notified, n.ID)
	}
	c.save()
	c.mu.Unlock()
}

// fetchAdvisories holt die Advisories und behält die, die die laufende
// Version betreffen. nil heißt unverändert (304).
func (c *Checker) fetchAdvisories(ctx context.Context, etag string) (*[]Advisory, string, error) {
	status, body, newETag, err := c.get(ctx, c.apiBase()+advisoriesPath, "application/vnd.github+json", etag, maxAdvisoriesBody)
	if err != nil {
		return nil, "", fmt.Errorf("advisories: %w", err)
	}
	switch status {
	case http.StatusNotModified:
		return nil, etag, nil
	case http.StatusOK:
	default:
		return nil, "", fmt.Errorf("advisories: GitHub answered %d", status)
	}
	var list []struct {
		GHSAID          string  `json:"ghsa_id"`
		HTMLURL         string  `json:"html_url"`
		Summary         string  `json:"summary"`
		Severity        string  `json:"severity"`
		WithdrawnAt     *string `json:"withdrawn_at"`
		Vulnerabilities []struct {
			Range   string `json:"vulnerable_version_range"`
			Patched string `json:"patched_versions"`
		} `json:"vulnerabilities"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, "", fmt.Errorf("parse advisories: %w", err)
	}
	out := []Advisory{}
	for _, a := range list {
		if a.WithdrawnAt != nil || !validGHSA(a.GHSAID) {
			continue
		}
		hit := false
		var patched string
		for _, v := range a.Vulnerabilities {
			ok, err := InRange(c.Current, v.Range)
			if err != nil {
				c.logger().Warn("advisory has a version range this build does not understand", "id", a.GHSAID, "range", v.Range)
				continue
			}
			if !ok {
				continue
			}
			hit = true
			if p := lowestAbove(c.Current, v.Patched); p != "" {
				if old, ok := ParseVersion(patched); !ok || mustParse(p).Compare(old) < 0 {
					patched = p
				}
			}
		}
		if !hit {
			continue
		}
		out = append(out, Advisory{
			ID: a.GHSAID, Summary: truncate(a.Summary, 200), Severity: strings.ToLower(a.Severity),
			// Die Adresse selbst bauen, nicht aus der Antwort übernehmen
			URL:     Repository + "/security/advisories/" + a.GHSAID,
			Patched: patched,
		})
	}
	return &out, newETag, nil
}

// fetchReleaseAsset holt das Release der laufenden Version und darin die ID
// von ReportAsset (null: keine). nil heißt unverändert (304).
func (c *Checker) fetchReleaseAsset(ctx context.Context, etag string) (*int64, string, error) {
	url := c.apiBase() + repoAPI + "/releases/tags/v" + c.Current.String()
	status, body, newETag, err := c.get(ctx, url, "application/vnd.github+json", etag, maxResponseBody)
	if err != nil {
		return nil, "", fmt.Errorf("release v%s: %w", c.Current, err)
	}
	var id int64
	switch status {
	case http.StatusNotModified:
		return nil, etag, nil
	case http.StatusNotFound:
		return &id, newETag, nil
	case http.StatusOK:
	default:
		return nil, "", fmt.Errorf("release v%s: GitHub answered %d", c.Current, status)
	}
	var rel releaseAssets
	if err := json.Unmarshal(body, &rel); err != nil {
		return nil, "", fmt.Errorf("parse release v%s: %w", c.Current, err)
	}
	id = rel.report()
	return &id, newETag, nil
}

// fetchReport lädt ReportAsset über die API (GitHub leitet auf einen der
// AssetHosts weiter) und liefert die Funde.
func (c *Checker) fetchReport(ctx context.Context, id int64, version string) ([]Finding, error) {
	url := c.apiBase() + repoAPI + "/releases/assets/" + strconv.FormatInt(id, 10)
	status, body, _, err := c.get(ctx, url, "application/octet-stream", "", maxResponseBody)
	if err != nil {
		return nil, fmt.Errorf("%s of v%s: %w", ReportAsset, version, err)
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("%s of v%s: GitHub answered %d", ReportAsset, version, status)
	}
	r, err := ParseReport(body, version)
	if err != nil {
		return nil, err
	}
	findings := r.Findings
	if findings == nil {
		findings = []Finding{}
	}
	return findings, nil
}

func (c *Checker) apiBase() string {
	if c.APIBase != "" {
		return c.APIBase
	}
	return APIBase
}

// InRange prüft v gegen einen Versionsbereich, wie GitHub ihn in Advisories
// schreibt: Bedingungen mit Komma getrennt, etwa ">= 0.1.0, < 0.1.2",
// "<= 0.2.0" oder "= 0.1.0". Eine Version ohne Operator heißt "=".
func InRange(v Version, r string) (bool, error) {
	r = strings.TrimSpace(r)
	if r == "" {
		return false, errors.New("empty range")
	}
	for _, part := range strings.Split(r, ",") {
		part = strings.TrimSpace(part)
		op := ""
		for _, o := range []string{">=", "<=", ">", "<", "="} {
			if strings.HasPrefix(part, o) {
				op = o
				break
			}
		}
		bound, ok := ParseVersion(strings.TrimSpace(strings.TrimPrefix(part, op)))
		if !ok {
			return false, fmt.Errorf("bad range %q", r)
		}
		c := v.Compare(bound)
		var hold bool
		switch op {
		case ">=":
			hold = c >= 0
		case "<=":
			hold = c <= 0
		case ">":
			hold = c > 0
		case "<":
			hold = c < 0
		default:
			hold = c == 0
		}
		if !hold {
			return false, nil
		}
	}
	return true, nil
}

// lowestAbove liest patched_versions ("0.1.2", ">= 0.1.2" oder mehrere mit
// Komma) und liefert die kleinste Version über v; leer, wenn keine.
func lowestAbove(v Version, patched string) string {
	var best Version
	found := false
	for _, part := range strings.Split(patched, ",") {
		p, ok := ParseVersion(strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(part), "<>= ")))
		if !ok || p.Compare(v) <= 0 {
			continue
		}
		if !found || p.Compare(best) < 0 {
			best, found = p, true
		}
	}
	if !found {
		return ""
	}
	return best.String()
}

func mustParse(s string) Version {
	v, _ := ParseVersion(s)
	return v
}

// validGHSA prüft die Kennung, bevor sie in eine Adresse kommt.
func validGHSA(id string) bool {
	parts := strings.Split(id, "-")
	if len(parts) != 4 || parts[0] != "GHSA" {
		return false
	}
	for _, p := range parts[1:] {
		if len(p) != 4 {
			return false
		}
		for _, r := range p {
			if (r < '0' || r > '9') && (r < 'a' || r > 'z') {
				return false
			}
		}
	}
	return true
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// logSecuritySummary schreibt eine Zeile, wenn die laufende Version
// betroffen ist. Die Einzelheiten gehen nur über OnSecurity hinaus.
func (c *Checker) logSecuritySummary(ctx context.Context, status SecurityStatus) {
	vulns, fixedIn := 0, ""
	if status.Vulns != nil {
		vulns, fixedIn = status.Vulns.Count, status.Vulns.FixedIn
	}
	for _, a := range status.Advisories {
		if a.FixedIn != "" {
			fixedIn = newest(fixedIn, a.FixedIn)
		}
	}
	if len(status.Advisories) == 0 && vulns == 0 {
		return
	}
	c.logger().InfoContext(ctx, "security notices for this version; update to the version named in fixed_in, if any",
		"advisories", len(status.Advisories), "vulnerabilities", vulns, "fixed_in", fixedIn)
}

// newest liefert die höhere der beiden Versionen; eine, die sich nicht
// lesen lässt, verliert.
func newest(a, b string) string {
	va, okA := ParseVersion(a)
	vb, okB := ParseVersion(b)
	switch {
	case !okB:
		return a
	case !okA || vb.Compare(va) > 0:
		return b
	}
	return a
}
