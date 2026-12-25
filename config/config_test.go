package config

import (
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/model"
)

func env(vars map[string]string) func(string) string {
	return func(name string) string { return vars[name] }
}

func files(contents map[string]string) func(string) ([]byte, error) {
	return func(path string) ([]byte, error) {
		if c, ok := contents[path]; ok {
			return []byte(c), nil
		}
		return nil, fs.ErrNotExist
	}
}

func TestLoadUsesDefaultsWithoutConfigFile(t *testing.T) {
	t.Parallel()
	// Arrange
	getenv := env(nil)

	// Act
	cfg, err := Load("/data", getenv, files(nil))

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DataDir != "/data" || cfg.ListenAddr != ":8080" || cfg.LogLevel != slog.LevelWarn ||
		cfg.SyncInterval != 6*time.Hour || len(cfg.Accounts) != 0 {
		t.Fatalf("cfg = %+v", cfg)
	}
}

func TestLoadReadsConfigFile(t *testing.T) {
	t.Parallel()
	// Arrange
	content := `{
	  "listen_addr": "127.0.0.1:9000",
	  "log_level": "debug",
	  "sync_interval": "30m",
	  "accounts": [{"id": "inwx-main", "adapter": "inwx", "label": "INWX",
	    "secrets": {"password": "DOMAINHAVEN_INWX_MAIN_PASSWORD"}}]
	}`

	// Act
	cfg, err := Load("/data", env(nil), files(map[string]string{"/data/config.json": content}))

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ListenAddr != "127.0.0.1:9000" || cfg.LogLevel != slog.LevelDebug || cfg.SyncInterval != 30*time.Minute {
		t.Fatalf("cfg = %+v", cfg)
	}
	if len(cfg.Accounts) != 1 || cfg.Accounts[0].Secrets["password"] != "DOMAINHAVEN_INWX_MAIN_PASSWORD" {
		t.Fatalf("accounts = %+v", cfg.Accounts)
	}
}

func TestEnvironmentOverridesConfigFile(t *testing.T) {
	t.Parallel()
	// Arrange
	getenv := env(map[string]string{EnvListenAddr: ":9090", EnvLogLevel: "WARN"})
	content := `{"listen_addr": ":7000", "log_level": "debug"}`

	// Act
	cfg, err := Load("/data", getenv, files(map[string]string{"/data/config.json": content}))

	// Assert
	if err != nil || cfg.ListenAddr != ":9090" || cfg.LogLevel != slog.LevelWarn {
		t.Fatalf("cfg = %+v, err = %v", cfg, err)
	}
}

func TestLoadRejectsUnknownFields(t *testing.T) {
	t.Parallel()
	// Arrange
	content := `{"listen_adr": ":9000"}`

	// Act
	_, err := Load("/data", env(nil), files(map[string]string{"/data/config.json": content}))

	// Assert
	if err == nil || !strings.Contains(err.Error(), "listen_adr") {
		t.Fatalf("err = %v", err)
	}
}

func TestLoadReportsAllValidationErrors(t *testing.T) {
	t.Parallel()
	// Arrange
	content := `{
	  "listen_addr": "nonsense",
	  "log_level": "loud",
	  "sync_interval": "10s",
	  "accounts": [
	    {"id": "Main", "adapter": "inwx"},
	    {"id": "dup", "adapter": "inwx"},
	    {"id": "dup", "adapter": ""},
	    {"id": "ok", "adapter": "inwx", "secrets": {"password": "hunter2"}}
	  ]
	}`

	// Act
	_, err := Load("/data", env(nil), files(map[string]string{"/data/config.json": content}))

	// Assert
	if err == nil {
		t.Fatal("want an error")
	}
	for _, part := range []string{"listen address", "log level", "sync_interval", `id "Main"`, `duplicate id "dup"`, "adapter must be set", `"hunter2"`} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error does not mention %s: %v", part, err)
		}
	}
}

func TestLoadReportsUnreadableConfigFile(t *testing.T) {
	t.Parallel()
	// Arrange
	readFile := func(string) ([]byte, error) { return nil, fs.ErrPermission }

	// Act
	_, err := Load("/data", env(nil), readFile)

	// Assert
	if !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("err = %v", err)
	}
}

func TestDataDirPrecedence(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, flag, envValue, want string
	}{
		{"flag wins", "/flag", "/env", "/flag"},
		{"env", "", "/env", "/env"},
		{"default", "", "", DefaultDataDir},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			getenv := env(map[string]string{EnvDataDir: tc.envValue})

			// Act
			got := DataDir(tc.flag, getenv)

			// Assert
			if got != tc.want {
				t.Fatalf("DataDir = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParseLevel(t *testing.T) {
	t.Parallel()
	cases := map[string]slog.Level{"": slog.LevelInfo, "DEBUG": slog.LevelDebug, "warning": slog.LevelWarn, "error": slog.LevelError}
	for in, want := range cases {
		// Act
		got, err := ParseLevel(in)

		// Assert
		if err != nil || got != want {
			t.Errorf("ParseLevel(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
}

func TestLogFormatIsTextByDefaultAndEnvironmentOverridesFile(t *testing.T) {
	t.Parallel()
	// Arrange
	file := files(map[string]string{"/data/config.json": `{"log_format": "text"}`})
	getenv := env(map[string]string{EnvLogFormat: "JSON"})

	// Act
	defaults, errDefaults := Load("/data", env(nil), files(nil))
	overridden, errOverridden := Load("/data", getenv, file)

	// Assert
	if errDefaults != nil || defaults.LogFormat != LogFormatText {
		t.Errorf("default log format = %q, %v", defaults.LogFormat, errDefaults)
	}
	if errOverridden != nil || overridden.LogFormat != LogFormatJSON {
		t.Errorf("log format from the environment = %q, %v", overridden.LogFormat, errOverridden)
	}
}

func TestUnknownLogFormatIsAnError(t *testing.T) {
	t.Parallel()
	// Arrange
	getenv := env(map[string]string{EnvLogFormat: "logfmt"})

	// Act
	_, err := Load("/data", getenv, files(nil))

	// Assert
	if err == nil || !strings.Contains(err.Error(), `unknown log format "logfmt"`) {
		t.Fatalf("err = %v", err)
	}
}

func TestRDAPIsOnByDefaultAndCanBeSwitchedOff(t *testing.T) {
	t.Parallel()
	// Arrange
	off := files(map[string]string{"/data/config.json": `{"rdap_enabled": false}`})

	// Act
	defaults, errDefaults := Load("/data", env(nil), files(nil))
	switchedOff, errOff := Load("/data", env(nil), off)

	// Assert
	if errDefaults != nil || errOff != nil {
		t.Fatal(errDefaults, errOff)
	}
	if !defaults.RDAPEnabled || switchedOff.RDAPEnabled {
		t.Errorf("defaults = %v, switched off = %v", defaults.RDAPEnabled, switchedOff.RDAPEnabled)
	}
}

func TestAuthIsBasicByDefault(t *testing.T) {
	t.Parallel()
	// Act
	cfg, err := Load("/data", env(nil), files(nil))

	// Assert
	if err != nil || cfg.Auth != AuthBasic {
		t.Fatalf("auth = %q, err = %v", cfg.Auth, err)
	}
}

func TestAuthCanBeSwitchedOffOnlyThroughTheEnvironment(t *testing.T) {
	t.Parallel()
	for _, value := range []string{"none", "NONE", " None "} {
		t.Run(value, func(t *testing.T) {
			// Act
			cfg, err := Load("/data", env(map[string]string{EnvAuth: value}), files(nil))

			// Assert
			if err != nil || cfg.Auth != AuthNone {
				t.Fatalf("auth = %q, err = %v", cfg.Auth, err)
			}
		})
	}
}

func TestAuthKeyInConfigFileIsRefused(t *testing.T) {
	t.Parallel()
	// Arrange
	content := files(map[string]string{"/data/config.json": `{"auth": "none"}`})

	// Act
	_, err := Load("/data", env(nil), content)

	// Assert
	if err == nil {
		t.Fatal("config.json switched authentication off")
	}
}

func TestUnknownAuthValueIsAnErrorAndKeepsBasicAuth(t *testing.T) {
	t.Parallel()
	for _, value := range []string{"off", "false", "disabled", "no ne", "nonee"} {
		t.Run(value, func(t *testing.T) {
			// Act
			cfg, err := Load("/data", env(map[string]string{EnvAuth: value}), files(nil))

			// Assert
			if err == nil || !strings.Contains(err.Error(), EnvAuth) {
				t.Errorf("err = %v", err)
			}
			if cfg.Auth != AuthBasic {
				t.Errorf("auth = %q, want %q", cfg.Auth, AuthBasic)
			}
		})
	}
}

func TestUpdateAccountsKeepsOtherSettingsAndWritesAtomically(t *testing.T) {
	t.Parallel()
	// Arrange
	dir := t.TempDir()
	path := filepath.Join(dir, FileName)
	if err := os.WriteFile(path, []byte(`{"sync_interval": "1h", "log_level": "debug", "accounts": [{"id": "a", "adapter": "manual"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Act
	got, err := UpdateAccounts(dir, os.ReadFile, func(cur []model.RegistrarAccount) ([]model.RegistrarAccount, error) {
		return append(cur, model.RegistrarAccount{ID: "b", Adapter: "inwx", Secrets: map[string]string{"user": "DOMAINHAVEN_INWX_B_USER"}}), nil
	})

	// Assert
	if err != nil || len(got) != 2 {
		t.Fatalf("got = %+v, err = %v", got, err)
	}
	cfg, err := Load(dir, env(nil), os.ReadFile)
	if err != nil || cfg.SyncInterval != time.Hour || cfg.LogLevel != slog.LevelDebug || len(cfg.Accounts) != 2 || cfg.Accounts[1].Secrets["user"] != "DOMAINHAVEN_INWX_B_USER" {
		t.Fatalf("cfg = %+v, err = %v", cfg, err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("temporary files left: %v", entries)
	}
}

func TestUpdateAccountsCreatesTheFileAndRefusesInvalidResults(t *testing.T) {
	t.Parallel()
	// Arrange
	dir := t.TempDir()
	add := func(a model.RegistrarAccount) func([]model.RegistrarAccount) ([]model.RegistrarAccount, error) {
		return func(cur []model.RegistrarAccount) ([]model.RegistrarAccount, error) { return append(cur, a), nil }
	}

	// Act
	_, createErr := UpdateAccounts(dir, os.ReadFile, add(model.RegistrarAccount{ID: "a", Adapter: "manual"}))
	_, dupErr := UpdateAccounts(dir, os.ReadFile, add(model.RegistrarAccount{ID: "a", Adapter: "manual"}))
	_, refErr := UpdateAccounts(dir, os.ReadFile, add(model.RegistrarAccount{ID: "b", Adapter: "inwx", Secrets: map[string]string{"user": "not a name"}}))

	// Assert
	if createErr != nil || dupErr == nil || refErr == nil {
		t.Fatalf("create = %v, duplicate = %v, ref = %v", createErr, dupErr, refErr)
	}
	cfg, err := Load(dir, env(nil), os.ReadFile)
	if err != nil || len(cfg.Accounts) != 1 {
		t.Fatalf("cfg = %+v, err = %v", cfg, err)
	}
}

func TestUpdateAccountsLeavesAnInvalidFileAlone(t *testing.T) {
	t.Parallel()
	// Arrange
	dir := t.TempDir()
	path := filepath.Join(dir, FileName)
	if err := os.WriteFile(path, []byte(`{"listen_adr": ":1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	called := false

	// Act
	_, err := UpdateAccounts(dir, os.ReadFile, func(cur []model.RegistrarAccount) ([]model.RegistrarAccount, error) {
		called = true
		return cur, nil
	})

	// Assert
	data, _ := os.ReadFile(path)
	if !errors.Is(err, ErrFile) || called || string(data) != `{"listen_adr": ":1"}` {
		t.Fatalf("err = %v, called = %v, file = %s", err, called, data)
	}
}

func TestPriceHistoryIsOnByDefaultAndCanBeSwitchedOff(t *testing.T) {
	t.Parallel()
	// Arrange
	on := files(map[string]string{})
	off := files(map[string]string{"/data/config.json": `{"price_history": false}`})

	// Act
	defaults, err1 := Load("/data", env(nil), on)
	switchedOff, err2 := Load("/data", env(nil), off)

	// Assert
	if err1 != nil || err2 != nil {
		t.Fatal(err1, err2)
	}
	if !defaults.PriceHistory || switchedOff.PriceHistory {
		t.Errorf("defaults = %v, switched off = %v", defaults.PriceHistory, switchedOff.PriceHistory)
	}
}

func TestPricesWithVATIsOnByDefaultAndCanBeSwitchedOff(t *testing.T) {
	t.Parallel()
	// Arrange
	off := files(map[string]string{"/data/config.json": `{"prices_with_vat": false}`})

	// Act
	defaults, err1 := Load("/data", env(nil), files(nil))
	switchedOff, err2 := Load("/data", env(nil), off)

	// Assert
	if err1 != nil || err2 != nil {
		t.Fatal(err1, err2)
	}
	if !defaults.PricesWithVAT || switchedOff.PricesWithVAT {
		t.Errorf("defaults = %v, switched off = %v", defaults.PricesWithVAT, switchedOff.PricesWithVAT)
	}
}
