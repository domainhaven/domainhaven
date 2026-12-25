package config

import (
	"strings"
	"testing"
)

func TestLoadUpdateCheck(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		env  map[string]string
		file string
		want UpdateCheckMode
	}{
		{name: "default off", want: UpdateCheckOff},
		{name: "from config.json", file: `{"accounts": [], "update_check": "version"}`, want: UpdateCheckVersion},
		{name: "environment wins", env: map[string]string{EnvUpdateCheck: "all"}, file: `{"accounts": [], "update_check": "version"}`, want: UpdateCheckAll},
		{name: "security from environment", env: map[string]string{EnvUpdateCheck: "security"}, want: UpdateCheckSecurity},
		{name: "case and spaces", env: map[string]string{EnvUpdateCheck: " Off "}, want: UpdateCheckOff},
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
			if cfg.UpdateCheck != tt.want {
				t.Fatalf("UpdateCheck = %q, want %q", cfg.UpdateCheck, tt.want)
			}
		})
	}
}

func TestLoadRejectsInvalidUpdateCheck(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		env  map[string]string
		file string
		want string
	}{
		{name: "unknown value", env: map[string]string{EnvUpdateCheck: "sometimes"}, want: EnvUpdateCheck},
		{name: "old true", env: map[string]string{EnvUpdateCheck: "true"}, want: EnvUpdateCheck},
		{name: "old false", env: map[string]string{EnvUpdateCheck: "false"}, want: EnvUpdateCheck},
		{name: "unknown in config.json", file: `{"accounts": [], "update_check": "cve"}`, want: "update_check"},
		{name: "old boolean in config.json", file: `{"accounts": [], "update_check": false}`, want: "update_check"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			contents := map[string]string{}
			if tt.file != "" {
				contents["/data/config.json"] = tt.file
			}

			// Act
			_, err := Load("/data", env(tt.env), files(contents))

			// Assert
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want a message naming %s", err, tt.want)
			}
		})
	}
}

func TestUpdateCheckModeParts(t *testing.T) {
	t.Parallel()
	tests := []struct {
		mode                  UpdateCheckMode
		version, security, on bool
	}{
		{mode: UpdateCheckOff},
		{mode: UpdateCheckVersion, version: true, on: true},
		{mode: UpdateCheckSecurity, security: true, on: true},
		{mode: UpdateCheckAll, version: true, security: true, on: true},
	}
	for _, tt := range tests {
		t.Run(string(tt.mode), func(t *testing.T) {
			// Act
			version, security, on := tt.mode.Version(), tt.mode.Security(), tt.mode.On()

			// Assert
			if version != tt.version || security != tt.security || on != tt.on {
				t.Fatalf("Version, Security, On = %v, %v, %v; want %v, %v, %v", version, security, on, tt.version, tt.security, tt.on)
			}
		})
	}
}
