package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/domainhaven/domainhaven/config"
)

// healthTimeout begrenzt die Prüfung, damit sie vor dem Timeout von Docker endet.
const healthTimeout = 3 * time.Second

// healthcheck ruft /healthz des lokalen Servers auf. Das Image enthält weder
// Shell noch curl; der Container prüft sich deshalb mit dem eigenen Binary.
// Die Adresse kommt aus derselben Konfiguration wie bei serve.
func healthcheck(ctx context.Context, args []string, e env) error {
	flags := flag.NewFlagSet("healthcheck", flag.ContinueOnError)
	flags.SetOutput(e.stderr)
	dataDirFlag := flags.String("data-dir", "", "data directory (env "+config.EnvDataDir+", default "+config.DefaultDataDir+")")
	if err := flags.Parse(args); err != nil {
		return err
	}
	cfg, err := config.Load(config.DataDir(*dataDirFlag, e.getenv), e.getenv, e.readFile)
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	host, port, err := net.SplitHostPort(cfg.ListenAddr)
	if err != nil {
		return fmt.Errorf("listen address: %w", err)
	}
	// Lauscht der Server auf allen Adressen, ist er über Loopback erreichbar
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
	}

	ctx, cancel := context.WithTimeout(ctx, healthTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort(host, port)+"/healthz", nil)
	if err != nil {
		return err
	}
	// Ohne Proxy aus der Umgebung: geprüft wird der eigene Server
	client := &http.Client{Transport: &http.Transport{Proxy: nil}}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<10))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status %s", resp.Status)
	}
	fmt.Fprintln(e.stdout, "ok")
	return nil
}
