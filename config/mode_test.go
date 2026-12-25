package config

import (
	"log/slog"
	"slices"
	"strings"
	"testing"
)

func TestParseMode(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]Mode{"": ModeProd, "prod": ModeProd, "PROD": ModeProd, "dev": ModeDev, "Dev": ModeDev} {
		// Act
		got, err := ParseMode(in)

		// Assert
		if err != nil || got != want {
			t.Errorf("ParseMode(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestParseModeRefusesUnknownValues(t *testing.T) {
	t.Parallel()
	for _, in := range []string{"production", "development", "test", "1"} {
		// Act
		got, err := ParseMode(in)

		// Assert
		if err == nil || !strings.Contains(err.Error(), EnvMode) {
			t.Errorf("ParseMode(%q) = %q, %v; want an error naming %s", in, got, err, EnvMode)
		}
		if got != ModeProd {
			t.Errorf("ParseMode(%q) falls back to %q, want prod", in, got)
		}
	}
}

func TestModePolicies(t *testing.T) {
	t.Parallel()
	cases := []struct {
		mode                              Mode
		plainHTTP, version, detail, isDev bool
		level                             slog.Level
	}{
		{ModeProd, false, false, false, false, slog.LevelWarn},
		{ModeDev, true, true, true, true, slog.LevelDebug},
	}
	for _, c := range cases {
		m := c.mode
		if m.AllowsPlainHTTP() != c.plainHTTP || m.ShowsVersionWithoutSignIn() != c.version ||
			m.DetailedErrors() != c.detail || m.Dev() != c.isDev || m.DefaultLogLevel() != c.level {
			t.Errorf("%s: plain=%v version=%v detail=%v dev=%v level=%v", m, m.AllowsPlainHTTP(),
				m.ShowsVersionWithoutSignIn(), m.DetailedErrors(), m.Dev(), m.DefaultLogLevel())
		}
	}
}

func TestLoadDefaultsToProd(t *testing.T) {
	t.Parallel()
	// Act
	cfg, err := Load("/data", env(nil), files(nil))

	// Assert
	if err != nil || cfg.Mode != ModeProd || cfg.LogLevel != slog.LevelWarn {
		t.Fatalf("mode = %q, level = %v, err = %v", cfg.Mode, cfg.LogLevel, err)
	}
}

func TestLoadDevLogsAtDebugUnlessTheLevelIsSet(t *testing.T) {
	t.Parallel()
	// Act
	dev, err := Load("/data", env(map[string]string{EnvMode: "dev"}), files(nil))
	if err != nil {
		t.Fatal(err)
	}
	devWarn, err := Load("/data", env(map[string]string{EnvMode: "dev", EnvLogLevel: "warn"}), files(nil))
	if err != nil {
		t.Fatal(err)
	}
	prodDebug, err := Load("/data", env(map[string]string{EnvLogLevel: "debug"}), files(nil))
	if err != nil {
		t.Fatal(err)
	}

	// Assert
	if dev.Mode != ModeDev || dev.LogLevel != slog.LevelDebug {
		t.Errorf("dev: mode = %q, level = %v", dev.Mode, dev.LogLevel)
	}
	if devWarn.LogLevel != slog.LevelWarn {
		t.Errorf("dev with %s=warn: level = %v", EnvLogLevel, devWarn.LogLevel)
	}
	if prodDebug.Mode != ModeProd || prodDebug.LogLevel != slog.LevelDebug {
		t.Errorf("prod with %s=debug: mode = %q, level = %v", EnvLogLevel, prodDebug.Mode, prodDebug.LogLevel)
	}
}

func TestLoadRefusesUnknownMode(t *testing.T) {
	t.Parallel()
	// Act
	_, err := Load("/data", env(map[string]string{EnvMode: "staging"}), files(nil))

	// Assert
	if err == nil || !strings.Contains(err.Error(), EnvMode) {
		t.Fatalf("err = %v, want an error naming %s", err, EnvMode)
	}
}

func TestLoadReadsModeFromEnvironmentOnly(t *testing.T) {
	t.Parallel()
	// Arrange: wer config.json schreiben kann, soll nicht auf dev umschalten
	content := `{"env": "dev"}`

	// Act
	_, err := Load("/data", env(nil), files(map[string]string{"/data/config.json": content}))

	// Assert
	if err == nil {
		t.Fatal("config.json with env was accepted")
	}
}

func TestLoadAcceptsPlainHTTPNtfyOnlyInDev(t *testing.T) {
	t.Parallel()
	vars := map[string]string{EnvNtfyURL: "http://ntfy.local:8080", EnvNtfyTopic: "dh"}

	// Act
	_, prodErr := Load("/data", env(vars), files(nil))
	vars[EnvMode] = "dev"
	dev, devErr := Load("/data", env(vars), files(nil))

	// Assert
	if prodErr == nil {
		t.Error("prod accepted an http:// ntfy URL")
	}
	if devErr != nil || dev.Notify.NtfyURL != "http://ntfy.local:8080" {
		t.Errorf("dev: url = %q, err = %v", dev.Notify.NtfyURL, devErr)
	}
}

func TestModeIsReserved(t *testing.T) {
	t.Parallel()
	if !slices.Contains(ReservedEnv, EnvMode) {
		t.Fatalf("%s is not in ReservedEnv", EnvMode)
	}
}

func TestShowsInstanceDetails(t *testing.T) {
	t.Parallel()
	cases := []struct {
		auth AuthMode
		mode Mode
		want bool
	}{
		{AuthBasic, ModeProd, true},
		{AuthBasic, ModeDev, true},
		{AuthNone, ModeProd, false},
		{AuthNone, ModeDev, true},
	}
	for _, c := range cases {
		// Act
		got := Config{Auth: c.auth, Mode: c.mode}.ShowsInstanceDetails()

		// Assert
		if got != c.want || ShowsInstanceDetails(c.auth, c.mode) != c.want {
			t.Errorf("auth=%s env=%s: ShowsInstanceDetails = %v, want %v", c.auth, c.mode, got, c.want)
		}
	}
}

func TestMinPasswordLength(t *testing.T) {
	t.Parallel()
	cases := map[Mode]int{ModeProd: 12, ModeDev: 1}
	for mode, want := range cases {
		t.Run(string(mode), func(t *testing.T) {
			// Act
			got := mode.MinPasswordLength()

			// Assert
			if got != want {
				t.Fatalf("MinPasswordLength = %d, want %d", got, want)
			}
		})
	}
}
