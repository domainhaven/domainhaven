package main

import (
	"context"
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/domainhaven/domainhaven/config"
	"github.com/domainhaven/domainhaven/httpapi"
	"github.com/domainhaven/domainhaven/secret"
)

// Referenzen der Zugangsdaten für die Oberfläche, jeweils auch mit _FILE.
const (
	envAuthUser     = config.EnvAuthUser
	envAuthPassword = config.EnvAuthPassword
)

// newAuth baut die Anmeldung. Ohne Anmeldung dürfen keine Zugangsdaten
// gesetzt sein: wer sie setzt, erwartet, dass sie gelten. Mit Anmeldung
// verlangt die Umgebung eine Mindestlänge des Passworts
// (config.Mode.MinPasswordLength); ein kürzeres ist ein Startfehler.
func newAuth(ctx context.Context, cfg config.Config, secrets secret.Backend) (httpapi.Authenticator, error) {
	if cfg.Auth == config.AuthNone {
		for _, ref := range []string{envAuthUser, envAuthPassword} {
			if _, err := secrets.Lookup(ctx, ref); !errors.Is(err, secret.ErrNotFound) {
				return nil, fmt.Errorf("%s=%s, but %s or %s_FILE is set; unset it or remove %s",
					config.EnvAuth, config.AuthNone, ref, ref, config.EnvAuth)
			}
		}
		return httpapi.NoAuth{}, nil
	}
	user, userErr := secrets.Lookup(ctx, envAuthUser)
	password, passwordErr := secrets.Lookup(ctx, envAuthPassword)
	if err := errors.Join(userErr, passwordErr); err != nil {
		return nil, fmt.Errorf("basic auth credentials are required: %w", err)
	}
	// Zeichen, nicht Bytes: ein Passwort mit Umlauten zählt wie getippt. Die
	// Meldung nennt weder das Passwort noch seine Länge.
	if minLength := cfg.Mode.MinPasswordLength(); utf8.RuneCountInString(password.Reveal()) < minLength {
		return nil, fmt.Errorf("the sign-in password in %s (or the file named by %s_FILE) is shorter than %d characters; "+
			"with %s=%s it needs at least %d. Generate one, for example with: openssl rand -base64 24",
			envAuthPassword, envAuthPassword, minLength, config.EnvMode, cfg.Mode, minLength)
	}
	return httpapi.NewBasicAuth(httpapi.Credentials{User: user.Reveal(), Password: password})
}
