package registrar

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/secret"
)

// Teile der Variablennamen, die Detect auswertet. Ein Konto wird aus
// <prefix><ADAPTER>[_<NAME>]_<SECRET>[_FILE] erkannt, z. B.
// DOMAINHAVEN_INWX_MAIN_PASSWORD_FILE; <prefix><ADAPTER>[_<NAME>]_ENDPOINT
// wählt den Endpunkt und <prefix><ADAPTER>[_<NAME>]_LABEL das Label. Ein
// Konto ohne API hat keine Secrets; es entsteht allein aus
// <prefix>MANUAL[_<NAME>]_LABEL. Endpunkt und Label sind keine Geheimnisse
// und haben kein _FILE.
const (
	fileSuffix     = "_FILE"
	endpointSuffix = "ENDPOINT"
	labelSuffix    = "LABEL"
)

// IsAccountSetting meldet, ob Detect die Variable name als Endpunkt oder
// Label eines Kontos liest.
func IsAccountSetting(name string) bool {
	return strings.HasSuffix(name, "_"+endpointSuffix) || strings.HasSuffix(name, "_"+labelSuffix)
}

// isSetting meldet, ob field ein Endpunkt oder Label ist, kein Secret.
func isSetting(field string) bool { return field == endpointSuffix || field == labelSuffix }

// Detection ist das Ergebnis von Detect: Zugangsdaten, die in der Umgebung
// stehen, gruppiert nach Adapter und Kontoname. Sie enthält nur Namen von
// Variablen, nie Werte.
type Detection struct {
	Sets []CredentialSet
	// Invalid sind Variablen mit ungültigem Wert, je mit dem Grund; der
	// Start bricht dann ab.
	Invalid []error
	// Ignored sind Variablen mit dem Präfix eines Adapters, aus denen sich
	// kein Konto ergibt: ein unbekanntes Secret, nur ein Endpunkt oder Label
	// bei einem Adapter mit API, ein Endpunkt ohne API oder eine
	// zu lange ID. Sie können auch eigene Namen aus config.json sein.
	Ignored []string
	// Unknown sind gesetzte Variablen mit dem Präfix, die zu keinem Adapter
	// gehören. Darunter sind die Einstellungen der Instanz selbst; wer sie
	// kennt, zieht sie ab (config.KnownEnv). Der Rest sind vermutlich
	// Tippfehler.
	Unknown []string
}

// CredentialSet sind die Variablen eines erkannten Kontos.
type CredentialSet struct {
	// Account referenziert alle Pflicht-Secrets, auch fehlende, damit der Sync
	// den fehlenden Namen meldet, und die gesetzten optionalen.
	Account model.RegistrarAccount
	// Found sind die gesetzten Variablen, sortiert.
	Found []string
	// Missing sind die Referenzen der Pflicht-Secrets, die weder als REF noch
	// als REF_FILE gesetzt sind.
	Missing []string
}

// Complete meldet, ob alle Pflicht-Secrets gesetzt sind.
func (s CredentialSet) Complete() bool { return len(s.Missing) == 0 }

// Detect sucht in environ ("NAME=Wert" wie os.Environ) nach Zugangsdaten der
// Adapter mit Credentials und nach den Labels der Konten ohne API. Eine
// leere Variable zählt als nicht gesetzt, eine
// _FILE-Variable nur mit Leerzeichen ebenso; Dateien werden nicht gelesen.
// Der Adapter steht im Namen, deshalb muss Detect keinen Registrar fragen.
// Gesetzte Variablen mit dem Präfix, die zu keinem Adapter gehören, stehen
// in Detection.Unknown.
func (r *Registry) Detect(prefix string, environ []string) Detection {
	type key struct{ adapter, name string }
	type group struct {
		found     []string
		endpoint  string
		label     string
		hasSecret bool
	}
	groups := map[key]*group{}
	setRefs := map[string]bool{}
	var d Detection
	var ignored, unknown []string

	for _, kv := range environ {
		name, value, _ := strings.Cut(kv, "=")
		base, isFile := strings.CutSuffix(name, fileSuffix)
		if isFile {
			value = strings.TrimSpace(value)
		}
		if value == "" || !strings.HasPrefix(name, prefix) {
			continue
		}
		if !strings.HasPrefix(base, prefix) || !secret.ValidRef(base) {
			unknown = append(unknown, name)
			continue
		}
		adapter, rest, ok := r.adapterOf(strings.TrimPrefix(base, prefix))
		if !ok {
			unknown = append(unknown, name)
			continue
		}
		account, field, ok := fieldOf(r.credentials[adapter], rest)
		if !ok || (isFile && isSetting(field)) || (adapter == AdapterManual && field == endpointSuffix) {
			ignored = append(ignored, name)
			continue
		}
		label := ""
		if field == labelSuffix {
			var valid bool
			label, valid = CleanLabel(value)
			if label == "" {
				continue
			}
			if !valid {
				d.Invalid = append(d.Invalid, fmt.Errorf("%s: use at most %d printable characters", name, MaxLabelLength))
				continue
			}
		}
		k := key{adapter, account}
		g := groups[k]
		if g == nil {
			g = &group{}
			groups[k] = g
		}
		g.found = append(g.found, name)
		switch field {
		case labelSuffix:
			g.label = label
		case endpointSuffix:
			g.endpoint = strings.TrimSpace(value)
		default:
			g.hasSecret = true
			setRefs[base] = true
		}
	}

	for k, g := range groups {
		id := k.adapter
		if k.name != "" {
			id += "-" + strings.ToLower(strings.ReplaceAll(k.name, "_", "-"))
		}
		// Ein Konto ohne API entsteht aus dem Label, jedes andere aus Secrets
		complete := g.hasSecret || (k.adapter == AdapterManual && g.label != "")
		if !complete || !model.ValidAccountID(id) {
			ignored = append(ignored, g.found...)
			continue
		}
		refPrefix := prefix + strings.ToUpper(k.adapter) + "_"
		if k.name != "" {
			refPrefix += k.name + "_"
		}
		creds := r.credentials[k.adapter]
		set := CredentialSet{
			Account: model.RegistrarAccount{
				ID:       id,
				Adapter:  k.adapter,
				Label:    g.label,
				Endpoint: g.endpoint,
				Secrets:  map[string]string{},
				Origin:   model.OriginDetected,
			},
			Found: slices.Sorted(slices.Values(g.found)),
		}
		for _, s := range creds.Required {
			ref := refPrefix + strings.ToUpper(s)
			set.Account.Secrets[s] = ref
			if !setRefs[ref] {
				set.Missing = append(set.Missing, ref)
			}
		}
		for _, s := range creds.Optional {
			if ref := refPrefix + strings.ToUpper(s); setRefs[ref] {
				set.Account.Secrets[s] = ref
			}
		}
		if len(set.Account.Secrets) == 0 {
			set.Account.Secrets = nil
		}
		d.Sets = append(d.Sets, set)
	}
	slices.SortFunc(d.Sets, func(a, b CredentialSet) int { return cmp.Compare(a.Account.ID, b.Account.ID) })
	slices.Sort(ignored)
	d.Ignored = ignored
	slices.Sort(unknown)
	d.Unknown = unknown
	return d
}

// Candidates liefert zu einer Variable mit dem Präfix eines Adapters die
// Namen, die Detect an ihrer Stelle erkannt hätte: der Anfang des Namens,
// Teil für Teil gekürzt, mit jedem Secret des Adapters (sowie LABEL und
// ENDPOINT) am
// Ende. Wer einen Tippfehler meldet, sucht darin den ähnlichsten. Ohne
// passenden Adapter ist die Liste leer.
func (r *Registry) Candidates(prefix, name string) []string {
	base, isFile := strings.CutSuffix(name, fileSuffix)
	adapter, rest, ok := r.adapterOf(strings.TrimPrefix(base, prefix))
	if !ok || !strings.HasPrefix(base, prefix) {
		return nil
	}
	c := r.credentials[adapter]
	fields := make([]string, 0, 2+len(c.Required)+len(c.Optional))
	for _, s := range slices.Concat(c.Required, c.Optional) {
		fields = append(fields, strings.ToUpper(s))
	}
	if !isFile {
		fields = append(fields, labelSuffix)
		if adapter != AdapterManual {
			fields = append(fields, endpointSuffix)
		}
	}
	suffix := ""
	if isFile {
		suffix = fileSuffix
	}
	segments := strings.Split(rest, "_")
	var out []string
	for keep := range len(segments) + 1 {
		head := prefix + strings.ToUpper(adapter) + "_"
		if keep > 0 {
			head += strings.Join(segments[:keep], "_") + "_"
		}
		for _, f := range fields {
			out = append(out, head+f+suffix)
		}
	}
	return out
}

// adapterOf trennt den Adapter vom Rest des Namens. Bei Adaptern, deren
// Name Anfang eines anderen ist, gewinnt der längere.
func (r *Registry) adapterOf(name string) (adapter, rest string, ok bool) {
	// Konten ohne API haben keine Credentials, werden aber auch erkannt
	for _, a := range slices.Sorted(slices.Values(append(slices.Collect(maps.Keys(r.credentials)), AdapterManual))) {
		if after, found := strings.CutPrefix(name, strings.ToUpper(a)+"_"); found && len(a) > len(adapter) {
			adapter, rest, ok = a, after, true
		}
	}
	return adapter, rest, ok
}

// fieldOf trennt Kontoname und Secret (oder ENDPOINT, LABEL) am Ende von rest. Das
// längste passende Secret gewinnt, damit ein Name wie APPLICATION_SECRET
// nicht an einem kürzeren Secret hängen bleibt.
func fieldOf(c Credentials, rest string) (account, field string, ok bool) {
	candidates := make([]string, 0, 2+len(c.Required)+len(c.Optional))
	candidates = append(candidates, endpointSuffix, labelSuffix)
	for _, s := range slices.Concat(c.Required, c.Optional) {
		candidates = append(candidates, strings.ToUpper(s))
	}
	for _, f := range candidates {
		if len(f) <= len(field) {
			continue
		}
		if rest == f {
			account, field, ok = "", f, true
		} else if name, found := strings.CutSuffix(rest, "_"+f); found {
			account, field, ok = name, f, true
		}
	}
	if ok && !isSetting(field) {
		field = strings.ToLower(field)
	}
	return account, field, ok
}

// Merged sind die Konten aus config.json und die erkannten zusammen.
type Merged struct {
	// Accounts sind erst die Konten aus config.json, dann die erkannten.
	Accounts []model.RegistrarAccount
	// Detected sind die erkannten Sets, die als Konto übernommen wurden.
	Detected []CredentialSet
	// Skipped sind die erkannten Sets, hinter denen ein Konto aus
	// config.json steht.
	Skipped []Skip
	// Unrecognised sind die Variablen aus Detection.Ignored, die config.json
	// auch nicht referenziert: vermutlich Tippfehler.
	Unrecognised []string
	// Unknown sind die Variablen aus Detection.Unknown, die config.json nicht
	// referenziert.
	Unknown []string
}

// Skip ist ein erkanntes Set, das einem Konto aus config.json weicht.
type Skip struct {
	Set CredentialSet
	// ConfigID ist die ID des Kontos aus config.json.
	ConfigID string
	// Reason sagt auf Englisch, warum; für das Log.
	Reason string
}

// Merge hängt die erkannten Konten an configured an. Konten aus config.json
// haben Vorrang: ein Set entfällt, wenn ein Konto dort dieselbe ID hat oder
// eine Variable des Sets referenziert, denn dann sind es dieselben
// Zugangsdaten. Wer config.json zur Laufzeit ändert, ruft Merge erneut auf.
func (d Detection) Merge(configured []model.RegistrarAccount) Merged {
	refs := map[string]string{}
	ids := map[string]bool{}
	for _, a := range configured {
		ids[a.ID] = true
		for _, ref := range a.Secrets {
			refs[ref] = a.ID
		}
	}
	m := Merged{Accounts: slices.Clone(configured)}
	for _, set := range d.Sets {
		if skip, ok := skipFor(set, ids, refs); ok {
			m.Skipped = append(m.Skipped, skip)
			continue
		}
		m.Accounts = append(m.Accounts, set.Account)
		m.Detected = append(m.Detected, set)
	}
	for _, name := range d.Ignored {
		if _, ok := refs[strings.TrimSuffix(name, fileSuffix)]; !ok {
			m.Unrecognised = append(m.Unrecognised, name)
		}
	}
	for _, name := range d.Unknown {
		if _, ok := refs[strings.TrimSuffix(name, fileSuffix)]; !ok {
			m.Unknown = append(m.Unknown, name)
		}
	}
	return m
}

func skipFor(set CredentialSet, ids map[string]bool, refs map[string]string) (Skip, bool) {
	for _, name := range slices.Sorted(maps.Values(set.Account.Secrets)) {
		if id, ok := refs[name]; ok {
			return Skip{Set: set, ConfigID: id, Reason: "config.json already references " + name}, true
		}
	}
	if ids[set.Account.ID] {
		return Skip{Set: set, ConfigID: set.Account.ID, Reason: "config.json has an account with the same id"}, true
	}
	return Skip{}, false
}
