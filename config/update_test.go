package config

import (
	"strings"
	"testing"
)

func TestLoadUpdateCheck(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		file string
		want bool
	}{
		{name: "default on", want: true},
		{name: "off from config.json", file: `{"accounts": [], "update_check": false}`, want: false},
		{name: "environment wins", env: map[string]string{EnvUpdateCheck: "true"}, file: `{"accounts": [], "update_check": false}`, want: true},
		{name: "off from environment", env: map[string]string{EnvUpdateCheck: "false"}, want: false},
		{name: "zero is off", env: map[string]string{EnvUpdateCheck: " 0 "}, want: false},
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
				t.Fatalf("UpdateCheck = %v, want %v", cfg.UpdateCheck, tt.want)
			}
		})
	}
}

func TestLoadRejectsInvalidUpdateCheck(t *testing.T) {
	// Act
	_, err := Load("/data", env(map[string]string{EnvUpdateCheck: "sometimes"}), files(nil))

	// Assert
	if err == nil || !strings.Contains(err.Error(), EnvUpdateCheck) {
		t.Fatalf("err = %v, want a message naming %s", err, EnvUpdateCheck)
	}
}
