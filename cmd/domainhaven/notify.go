package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"sync/atomic"

	"github.com/domainhaven/domainhaven/config"
	"github.com/domainhaven/domainhaven/logsafe"
	"github.com/domainhaven/domainhaven/notify"
	"github.com/domainhaven/domainhaven/registrar"
	"github.com/domainhaven/domainhaven/secret"
)

// newNotifier baut den Kanal für Benachrichtigungen, oder nil, solange
// kein Topic gesetzt ist. Das Token ist optional; eine Datei hinter _FILE,
// die sich nicht lesen lässt, ist aber ein Fehler. http:// geht nur, wenn
// mode es erlaubt; config.Load hat die URL schon danach geprüft.
func newNotifier(ctx context.Context, cfg config.Notify, mode config.Mode, secrets secret.Backend, httpClient *registrar.HTTP) (notify.Notifier, error) {
	if !cfg.Enabled() {
		return nil, nil
	}
	u, err := url.Parse(cfg.NtfyURL)
	if err != nil {
		return nil, fmt.Errorf("config: ntfy URL: %w", err)
	}
	token, err := secrets.Lookup(ctx, config.EnvNtfyToken)
	if err != nil && !errors.Is(err, secret.ErrNotFound) {
		return nil, fmt.Errorf("ntfy token: %w", err)
	}
	client := httpClient.Client(u.Host)
	if mode.AllowsPlainHTTP() {
		client = httpClient.ClientAllowingHTTP(u.Host)
	}
	return &notify.Ntfy{URL: cfg.NtfyURL, Topic: cfg.Topic, Token: token, Priority: cfg.Priority, Tags: cfg.Tags,
		Client: client}, nil
}

// topicAccess fragt den ntfy-Server, ob sich das Topic ohne Anmeldung lesen
// lässt; notify.Ntfy erfüllt es.
type topicAccess interface {
	Access(ctx context.Context) (notify.Access, error)
}

// checkTopicAccess fragt einmal beim Start und warnt. Lässt sich der Server
// nicht fragen, gilt für den öffentlichen Server die Länge des Topics. open
// wird nur bei einer bestätigten Warnung wahr, für den Hinweis in der
// Oberfläche. Weder Topic noch Länge stehen im Log.
func checkTopicAccess(ctx context.Context, log *slog.Logger, cfg config.Notify, ntfy topicAccess, open *atomic.Bool) {
	access, err := ntfy.Access(ctx)
	// Beim Herunterfahren abgebrochen: es gibt nichts zu melden
	if ctx.Err() != nil {
		return
	}
	switch access {
	case notify.AccessOpen:
		if !cfg.OpenTopicWarns() {
			return
		}
		open.Store(true)
		log.Warn("the ntfy topic can be read without signing in: anyone who can reach the server and knows the topic name "+
			"can read these notifications, and publish to it unless the server forbids that",
			"server", cfg.NtfyURL,
			"fix", fmt.Sprintf("allow only signed-in users to use the topic (access rules on your own server, a reserved topic on ntfy.sh) "+
				"and set %s, or on ntfy.sh set %s to at least %d random characters",
				config.EnvNtfyToken, config.EnvNtfyTopic, config.MinPublicTopicLength))
	case notify.AccessUnknown:
		log.Info("could not ask the ntfy server whether the topic can be read without signing in",
			"server", cfg.NtfyURL, "err", logsafe.Err(err))
		if cfg.ShortPublicTopic() {
			log.Warn("the ntfy topic is short for the public server: there, anyone who knows a topic name can read it "+
				"unless it is reserved; use a long random topic, a reserved topic or your own ntfy server",
				"server", cfg.NtfyURL, "min_length", config.MinPublicTopicLength,
				"fix", fmt.Sprintf("set %s to at least %d random characters, or use your own server with %s",
					config.EnvNtfyTopic, config.MinPublicTopicLength, config.EnvNtfyURL))
		}
	}
}

// notifyTest schickt eine Testnachricht an das eingestellte Topic. Ein
// Unterbefehl statt eines Knopfs in der Oberfläche: er läuft im Container
// mit docker exec, zeigt einen Fehler direkt an und braucht keinen neuen
// Endpunkt in der API.
func notifyTest(ctx context.Context, args []string, e env) error {
	a, err := setup(ctx, "notify-test", args, e, nil)
	if err != nil {
		return err
	}
	if a.notifier == nil {
		return fmt.Errorf("notifications are off; set %s (see README.md)", config.EnvNtfyTopic)
	}
	if err := notify.Test(ctx, a.notifier, e.buildInfo().Label(), a.cfg.BaseURL); err != nil {
		return err
	}
	fmt.Fprintf(e.stdout, "test notification sent to %s\n", a.cfg.Notify.NtfyURL)
	return nil
}
