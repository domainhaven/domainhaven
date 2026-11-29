// Package secret liest Geheimnisse über austauschbare Backends und hält
// Werte in einem Typ, der sich beim Loggen und Formatieren selbst schwärzt.
package secret

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"strings"
)

const redacted = "[REDACTED]"

// ErrNotFound bedeutet, dass zur Referenz kein Wert gesetzt ist.
var ErrNotFound = errors.New("secret not found")

// ErrInvalidRef bedeutet, dass die Referenz nicht dem erlaubten Format entspricht.
var ErrInvalidRef = errors.New("invalid secret reference")

// Value hält einen geheimen Wert. Nur Reveal gibt ihn heraus; fmt, slog und
// encoding/json sehen immer nur "[REDACTED]".
type Value struct {
	v string
}

// NewValue verpackt s als geheimen Wert.
func NewValue(s string) Value { return Value{v: s} }

// Reveal gibt den Klartext zurück. Nur dort aufrufen, wo er gebraucht wird.
func (s Value) Reveal() string { return s.v }

// IsZero meldet, ob kein Wert gesetzt ist.
func (s Value) IsZero() bool { return s.v == "" }

func (Value) String() string   { return redacted }
func (Value) GoString() string { return redacted }

// Format deckt alle Verben ab, auch %d oder %x, bei denen fmt sonst die
// Struct-Felder ausgeben würde.
func (Value) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, redacted) }

func (Value) LogValue() slog.Value { return slog.StringValue(redacted) }

func (Value) MarshalJSON() ([]byte, error) { return []byte(`"` + redacted + `"`), nil }

func (Value) MarshalText() ([]byte, error) { return []byte(redacted), nil }

// Backend löst eine Referenz in einen Wert auf.
type Backend interface {
	Lookup(ctx context.Context, ref string) (Value, error)
}

// refPattern beschränkt Referenzen auf übliche Namen von Umgebungsvariablen.
var refPattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,127}$`)

// ValidRef meldet, ob ref als Referenz erlaubt ist.
func ValidRef(ref string) bool { return refPattern.MatchString(ref) }

// Env liest Geheimnisse aus Umgebungsvariablen. Ist REF_FILE gesetzt, wird der
// Wert aus dieser Datei gelesen (Container-Secrets) und hat Vorrang vor REF.
type Env struct {
	Getenv   func(string) string
	ReadFile func(string) ([]byte, error)
}

// Lookup implementiert Backend.
func (e Env) Lookup(_ context.Context, ref string) (Value, error) {
	if !ValidRef(ref) {
		return Value{}, fmt.Errorf("%w: %q", ErrInvalidRef, ref)
	}
	if path := strings.TrimSpace(e.Getenv(ref + "_FILE")); path != "" {
		data, err := e.ReadFile(path)
		if err != nil {
			return Value{}, fmt.Errorf("%s_FILE: %w", ref, err)
		}
		// Nur den Zeilenumbruch am Ende entfernen, Leerzeichen können Teil des Werts sein
		value := strings.TrimRight(string(data), "\r\n")
		if value == "" {
			return Value{}, fmt.Errorf("%s_FILE: %s is empty", ref, path)
		}
		return NewValue(value), nil
	}
	if value := e.Getenv(ref); value != "" {
		return NewValue(value), nil
	}
	return Value{}, fmt.Errorf("%w: set %s or %s_FILE", ErrNotFound, ref, ref)
}
