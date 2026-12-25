package secret

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"strings"
	"testing"
)

const plain = "s3cr3t-value"

func TestValueRedactsInFmt(t *testing.T) {
	t.Parallel()
	// Arrange
	v := NewValue(plain)
	formats := []string{"%v", "%+v", "%#v", "%s", "%q", "%d", "%x", "%X"}

	for _, format := range formats {
		// Act
		out := fmt.Sprintf(format, v)

		// Assert
		if strings.Contains(out, plain) || out != redacted {
			t.Errorf("Sprintf(%q) = %q, want %q", format, out, redacted)
		}
	}
}

func TestValueRedactsInsideStructs(t *testing.T) {
	t.Parallel()
	// Arrange
	wrapper := struct{ Password Value }{NewValue(plain)}

	// Act
	out := fmt.Sprintf("%+v %#v", wrapper, wrapper)

	// Assert
	if strings.Contains(out, plain) {
		t.Fatalf("struct formatting leaks the value: %s", out)
	}
}

func TestValueRedactsInSlog(t *testing.T) {
	t.Parallel()
	// Arrange
	var text, js bytes.Buffer
	v := NewValue(plain)

	// Act
	slog.New(slog.NewTextHandler(&text, nil)).Info("x", "pw", v)
	slog.New(slog.NewJSONHandler(&js, nil)).Info("x", "pw", v)

	// Assert
	for _, out := range []string{text.String(), js.String()} {
		if strings.Contains(out, plain) || !strings.Contains(out, redacted) {
			t.Errorf("log output = %s", out)
		}
	}
}

func TestValueRedactsInJSON(t *testing.T) {
	t.Parallel()
	// Arrange
	payload := map[string]Value{"pw": NewValue(plain)}

	// Act
	out, err := json.Marshal(payload)

	// Assert
	if err != nil || string(out) != `{"pw":"[REDACTED]"}` {
		t.Fatalf("json = %s, err = %v", out, err)
	}
}

func TestValueRevealReturnsPlainText(t *testing.T) {
	t.Parallel()
	// Arrange
	v := NewValue(plain)

	// Act
	got := v.Reveal()

	// Assert
	if got != plain || v.IsZero() {
		t.Fatalf("Reveal() = %q, IsZero() = %v", got, v.IsZero())
	}
}

func envBackend(vars, files map[string]string) Env {
	return Env{
		Getenv: func(name string) string { return vars[name] },
		ReadFile: func(path string) ([]byte, error) {
			if c, ok := files[path]; ok {
				return []byte(c), nil
			}
			return nil, fs.ErrNotExist
		},
	}
}

func TestEnvLookupReadsVariable(t *testing.T) {
	t.Parallel()
	// Arrange
	backend := envBackend(map[string]string{"DOMAINHAVEN_X": plain}, nil)

	// Act
	v, err := backend.Lookup(context.Background(), "DOMAINHAVEN_X")

	// Assert
	if err != nil || v.Reveal() != plain {
		t.Fatalf("Lookup = %q, %v", v.Reveal(), err)
	}
}

func TestEnvLookupFileWinsAndKeepsInnerSpaces(t *testing.T) {
	t.Parallel()
	// Arrange
	backend := envBackend(
		map[string]string{"DOMAINHAVEN_X": "ignored", "DOMAINHAVEN_X_FILE": "/run/secrets/x"},
		map[string]string{"/run/secrets/x": " spaced value \r\n"},
	)

	// Act
	v, err := backend.Lookup(context.Background(), "DOMAINHAVEN_X")

	// Assert
	if err != nil || v.Reveal() != " spaced value " {
		t.Fatalf("Lookup = %q, %v", v.Reveal(), err)
	}
}

func TestEnvLookupErrors(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		vars, files map[string]string
		ref         string
		want        error
	}{
		"unset":        {ref: "DOMAINHAVEN_X", want: ErrNotFound},
		"missing file": {vars: map[string]string{"DOMAINHAVEN_X_FILE": "/nope"}, ref: "DOMAINHAVEN_X", want: fs.ErrNotExist},
		"lowercase":    {ref: "domainhaven_x", want: ErrInvalidRef},
		"path":         {ref: "../etc/passwd", want: ErrInvalidRef},
		"empty":        {ref: "", want: ErrInvalidRef},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			backend := envBackend(tc.vars, tc.files)

			// Act
			_, err := backend.Lookup(context.Background(), tc.ref)

			// Assert
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestEnvLookupRejectsEmptyFile(t *testing.T) {
	t.Parallel()
	// Arrange
	backend := envBackend(map[string]string{"DOMAINHAVEN_X_FILE": "/f"}, map[string]string{"/f": "\n"})

	// Act
	_, err := backend.Lookup(context.Background(), "DOMAINHAVEN_X")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "is empty") {
		t.Fatalf("err = %v", err)
	}
}
