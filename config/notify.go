package config

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Grenzen der Einstellungen für Benachrichtigungen.
const (
	maxNotifyDays = 3650
	maxNtfyTags   = 10
)

// ntfyTopic entspricht den Topic-Namen, die ntfy annimmt.
var ntfyTopic = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// ntfyTag hält Tags kurz und ohne Steuerzeichen oder Komma.
var ntfyTag = regexp.MustCompile(`^[A-Za-z0-9_+.-]{1,64}$`)

// loadNotify liest die Einstellungen der Benachrichtigungen: Umgebung vor
// config.json vor Default. Das Token liest erst, wer verschickt.
func loadNotify(cfg *Config, f file, getenv func(string) string) error {
	var errs []error
	var err error
	if v := firstNonEmpty(getenv(EnvBaseURL), f.BaseURL); v != "" {
		cfg.BaseURL, err = ParseBaseURL(v)
		errs = append(errs, err)
	}
	n := Notify{NtfyURL: DefaultNtfyURL}
	if v := firstNonEmpty(getenv(EnvNtfyURL), f.NtfyURL); v != "" {
		n.NtfyURL, err = ParseNtfyURL(v, cfg.Mode)
		errs = append(errs, err)
	}
	if v := firstNonEmpty(getenv(EnvNtfyTopic), f.NtfyTopic); v != "" {
		if !ntfyTopic.MatchString(v) {
			errs = append(errs, errors.New("ntfy topic must be 1 to 64 letters, digits, dashes or underscores"))
		} else {
			n.Topic = v
		}
	}
	if v := firstNonEmpty(getenv(EnvNtfyPriority), f.NtfyPriority); v != "" {
		n.Priority, err = ParsePriority(v)
		errs = append(errs, err)
	}
	if v := firstNonEmpty(getenv(EnvNtfyTags), f.NtfyTags); v != "" {
		n.Tags, err = ParseTags(v)
		errs = append(errs, err)
	}
	if v := firstNonEmpty(getenv(EnvNotifyDays), f.NotifyDays); v != "" {
		n.Days, err = ParseDays(v)
		errs = append(errs, err)
	}
	cfg.Notify = n
	return errors.Join(errs...)
}

// ParseNtfyURL akzeptiert die Basis-URL eines ntfy-Servers über HTTPS, auch
// mit Pfad hinter einem Reverse Proxy; in einer Umgebung, die das erlaubt
// (dev), auch über http://, etwa einen lokalen ntfy ohne TLS. Zugangsdaten
// in der URL sind nicht erlaubt: sie gehören in das Token.
func ParseNtfyURL(s string, mode Mode) (string, error) {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil {
		return "", fmt.Errorf("ntfy URL: %w", err)
	}
	schemeOK := u.Scheme == "https" || (u.Scheme == "http" && mode.AllowsPlainHTTP())
	switch {
	case !schemeOK || u.Host == "":
		if mode.AllowsPlainHTTP() {
			return "", fmt.Errorf("ntfy URL %q must start with https:// or http://", u.Redacted())
		}
		return "", fmt.Errorf("ntfy URL %q must start with https:// (http:// only with %s=%s)", u.Redacted(), EnvMode, ModeDev)
	case u.User != nil:
		return "", fmt.Errorf("ntfy URL must not contain credentials; set %s instead", EnvNtfyToken)
	case u.RawQuery != "" || u.Fragment != "":
		return "", fmt.Errorf("ntfy URL %q must not contain a query or fragment", u.Redacted())
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// ParseBaseURL akzeptiert die Adresse der Oberfläche mit http oder https,
// auch mit Pfad.
func ParseBaseURL(s string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(s))
	switch {
	case err != nil:
		return "", fmt.Errorf("base URL: %w", err)
	case (u.Scheme != "https" && u.Scheme != "http") || u.Host == "":
		return "", fmt.Errorf("base URL %q must start with https:// or http://", u.Redacted())
	case u.User != nil:
		return "", errors.New("base URL must not contain credentials")
	case u.RawQuery != "" || u.Fragment != "":
		return "", fmt.Errorf("base URL %q must not contain a query or fragment", u.Redacted())
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// ParsePriority akzeptiert 1 bis 5 oder die Namen von ntfy: min, low,
// default, high, max (urgent).
func ParsePriority(s string) (int, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "min":
		return 1, nil
	case "2", "low":
		return 2, nil
	case "3", "default":
		return 3, nil
	case "4", "high":
		return 4, nil
	case "5", "max", "urgent":
		return 5, nil
	}
	return 0, fmt.Errorf("unknown ntfy priority %q (use 1 to 5, or min, low, default, high or max)", s)
}

// ParseTags liest eine Liste wie "domains,homelab".
func ParseTags(s string) ([]string, error) {
	var tags []string
	for t := range strings.SplitSeq(s, ",") {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		if !ntfyTag.MatchString(t) {
			return nil, fmt.Errorf("ntfy tag %q must be 1 to 64 letters, digits or _+.-", t)
		}
		tags = append(tags, t)
	}
	if len(tags) > maxNtfyTags {
		return nil, fmt.Errorf("at most %d ntfy tags, got %d", maxNtfyTags, len(tags))
	}
	return tags, nil
}

// ParseDays liest die Schwellen wie "30,14,7,1", absteigend sortiert und
// ohne Doppelte. "none" schaltet die Erinnerungen an Abläufe ab.
func ParseDays(s string) ([]int, error) {
	if v := strings.ToLower(strings.TrimSpace(s)); v == "none" || v == "off" {
		return []int{}, nil
	}
	var days []int
	for part := range strings.SplitSeq(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		d, err := strconv.Atoi(part)
		if err != nil || d < 0 || d > maxNotifyDays {
			return nil, fmt.Errorf("notify days: %q must be a whole number from 0 to %d", part, maxNotifyDays)
		}
		days = append(days, d)
	}
	if len(days) == 0 {
		return nil, errors.New("notify days must list at least one number, or be none")
	}
	slices.Sort(days)
	days = slices.Compact(days)
	slices.Reverse(days)
	return days, nil
}

// MinPublicTopicLength ist die Länge, ab der ein Topic auf dem öffentlichen
// ntfy-Server als lang genug gilt, auch wenn es ohne Anmeldung lesbar ist.
const MinPublicTopicLength = 16

// ShortPublicTopic meldet, ob Benachrichtigungen an den öffentlichen
// Standard-Server gehen und das Topic kürzer als MinPublicTopicLength ist.
// Das ist die Ersatzregel, wenn sich der Server nicht fragen lässt.
func (n Notify) ShortPublicTopic() bool {
	return n.Enabled() && n.public() && len(n.Topic) < MinPublicTopicLength
}

// OpenTopicWarns meldet, ob ein ohne Anmeldung lesbares Topic eine Warnung
// verdient: auf dem öffentlichen Server nur ein kurzes, dort ist ein langer
// zufälliger Name der übliche Schutz; auf jedem anderen Server immer.
func (n Notify) OpenTopicWarns() bool {
	return n.Enabled() && (!n.public() || len(n.Topic) < MinPublicTopicLength)
}

// public meldet, ob NtfyURL der öffentliche Standard-Server ist, ohne
// Rücksicht auf Groß- und Kleinschreibung des Hostnamens.
func (n Notify) public() bool {
	u, err := url.Parse(n.NtfyURL)
	def, defErr := url.Parse(DefaultNtfyURL)
	return err == nil && defErr == nil && strings.EqualFold(u.Hostname(), def.Hostname())
}
