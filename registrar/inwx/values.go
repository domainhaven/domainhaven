package inwx

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Die Feldtypen der API sind nicht verbindlich dokumentiert; deshalb wird
// jeder Wert tolerant gelesen.

func toString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case json.Number:
		return t.String()
	default:
		return fmt.Sprint(t)
	}
}

func toInt(v any) (int, bool) {
	switch t := v.(type) {
	case json.Number:
		if n, err := t.Int64(); err == nil {
			return int(n), true
		}
		if f, err := t.Float64(); err == nil {
			return int(f), true
		}
	case float64:
		return int(t), true
	case int:
		return t, true
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(t)); err == nil {
			return n, true
		}
	}
	return 0, false
}

// toBool liefert ok=false, wenn v fehlt oder nicht als Wahrheitswert lesbar ist.
func toBool(v any) (value, ok bool) {
	switch t := v.(type) {
	case bool:
		return t, true
	case json.Number:
		n, ok := toInt(t)
		return n != 0, ok
	case float64:
		return t != 0, true
	case string:
		switch strings.ToLower(strings.TrimSpace(t)) {
		case "1", "true", "yes":
			return true, true
		case "0", "false", "no":
			return false, true
		}
	}
	return false, false
}

var timeLayouts = []string{
	time.RFC3339,
	"2006-01-02T15:04:05Z0700",
	"2006-01-02T15:04:05",
	"2006-01-02 15:04:05",
	"20060102T15:04:05",
	"20060102T150405",
	"2006-01-02",
}

// parseTime versteht die üblichen ISO- und XML-RPC-Formen und Unix-Zeitstempel.
func parseTime(v any) (time.Time, bool) {
	var t time.Time
	switch val := v.(type) {
	case map[string]any:
		// JSON-RPC schickt XML-RPC-Datumswerte als {"scalar": "...", "timestamp": n, "xmlrpc_type": "datetime"}
		if s, ok := val["scalar"].(string); ok && s != "" {
			return parseTime(s)
		}
		return parseTime(val["timestamp"])
	case string:
		s := strings.TrimSpace(val)
		for _, layout := range timeLayouts {
			if parsed, err := time.Parse(layout, s); err == nil {
				t = parsed
				break
			}
		}
	case json.Number:
		n, err := val.Int64()
		if err != nil {
			return time.Time{}, false
		}
		if n > 1e11 {
			t = time.UnixMilli(n)
		} else {
			t = time.Unix(n, 0)
		}
	}
	// Platzhalter wie 0000-00-00 oder der Zeitstempel 0 sind kein Datum
	if t.Year() < 1985 {
		return time.Time{}, false
	}
	return t.UTC(), true
}

// isSecretKey erkennt Schlüssel, deren Werte nie ins Log gelangen, etwa
// Passwort, TAN oder den Auth-Code einer Domain.
func isSecretKey(key string) bool {
	k := strings.ToLower(key)
	if k == "tan" || k == "user" {
		return true
	}
	for _, part := range []string{"pass", "authcode", "secret", "token", "apikey", "cookie", "session"} {
		if strings.Contains(k, part) {
			return true
		}
	}
	return false
}

// redact bereitet eine Anfrage oder Antwort für das Debug-Log vor: Geheimes
// wird geschwärzt, Personendaten werden weggelassen, von den Kontakten
// bleibt nur die Rolle.
func redact(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			switch strings.ToLower(k) {
			case "contact", "extdata":
				out[k] = "[omitted]"
			default:
				if isSecretKey(k) {
					out[k] = "[redacted]"
				} else {
					out[k] = redact(val)
				}
			}
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = redact(val)
		}
		return out
	}
	return v
}

func redactedJSON(v any) string {
	b, err := json.Marshal(redact(v))
	if err != nil {
		return "<unencodable>"
	}
	return string(b)
}
