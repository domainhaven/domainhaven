package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"

	"github.com/domainhaven/domainhaven/config"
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
