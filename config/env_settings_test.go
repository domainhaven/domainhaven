package config

import (
	"strings"
	"testing"
	"time"
)

type settings struct {
	interval               time.Duration
	rdap, history, withVAT bool
}

func settingsOf(c Config) settings {
	return settings{interval: c.SyncInterval, rdap: c.RDAPEnabled, history: c.PriceHistory, withVAT: c.PricesWithVAT}
}

func TestLoadSyncAndSwitchSettings(t *testing.T) {
	defaults := settings{interval: DefaultSyncInterval, rdap: true, history: true, withVAT: true}
	off := `{"accounts": [], "sync_interval": "1h", "rdap_enabled": false, "price_history": false, "prices_with_vat": false}`
	on := `{"accounts": [], "rdap_enabled": true, "price_history": true, "prices_with_vat": true}`
	tests := []struct {
		name string
		env  map[string]string
		file string
		want settings
	}{
		{name: "defaults", want: defaults},
		{name: "from config.json", file: off, want: settings{interval: time.Hour}},
		{name: "environment only", env: map[string]string{EnvSyncInterval: "90m", EnvRDAPEnabled: "false", EnvPriceHistory: "false", EnvPricesWithVAT: "false"},
			want: settings{interval: 90 * time.Minute}},
		{name: "environment wins over off", file: off,
			env:  map[string]string{EnvSyncInterval: "2h", EnvRDAPEnabled: "true", EnvPriceHistory: "true", EnvPricesWithVAT: "true"},
			want: settings{interval: 2 * time.Hour, rdap: true, history: true, withVAT: true}},
		{name: "environment wins over on", file: on,
			env:  map[string]string{EnvRDAPEnabled: "false", EnvPriceHistory: "false", EnvPricesWithVAT: "false"},
			want: settings{interval: DefaultSyncInterval}},
		{name: "environment wins over an invalid interval", file: `{"accounts": [], "sync_interval": "soon"}`,
			env: map[string]string{EnvSyncInterval: "6h"}, want: defaults},
		{name: "empty counts as unset", file: off,
			env:  map[string]string{EnvSyncInterval: " ", EnvRDAPEnabled: "", EnvPriceHistory: " ", EnvPricesWithVAT: ""},
			want: settings{interval: time.Hour}},
		{name: "case and spaces", env: map[string]string{EnvRDAPEnabled: " FALSE ", EnvPriceHistory: "True", EnvSyncInterval: " 1m "},
			want: settings{interval: time.Minute, history: true, withVAT: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			contents := map[string]string{}
			if tt.file != "" {
				contents["/data/config.json"] = tt.file
			}

			// Act
			cfg, err := Load("/data", env(tt.env), files(contents))

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			if got := settingsOf(cfg); got != tt.want {
				t.Fatalf("settings = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestLoadRejectsInvalidSyncAndSwitchSettings(t *testing.T) {
	tests := []struct {
		name, variable, value string
	}{
		{"not a duration", EnvSyncInterval, "daily"},
		{"number without unit", EnvSyncInterval, "3600"},
		{"interval too short", EnvSyncInterval, "59s"},
		{"negative interval", EnvSyncInterval, "-1h"},
		{"rdap as number", EnvRDAPEnabled, "0"},
		{"history as word", EnvPriceHistory, "no"},
		{"vat as number", EnvPricesWithVAT, "1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Act
			_, err := Load("/data", env(map[string]string{tt.variable: tt.value}), files(nil))

			// Assert
			if err == nil || !strings.Contains(err.Error(), tt.variable) {
				t.Fatalf("err = %v, want a message naming %s", err, tt.variable)
			}
		})
	}
}
