package config

import (
	"strings"
	"testing"
	"time"
)

func TestLoadAccountTimeLimit(t *testing.T) {
	file := `{"accounts": [], "account_time_limit": "10m"}`
	tests := []struct {
		name, env, file string
		want            time.Duration
	}{
		{name: "default", want: DefaultAccountTimeLimit},
		{name: "from config.json", file: file, want: 10 * time.Minute},
		{name: "environment wins", file: file, env: " 15m ", want: 15 * time.Minute},
		{name: "empty counts as unset", file: file, env: " ", want: 10 * time.Minute},
		{name: "shortest", env: "1m", want: time.Minute},
		{name: "longest", env: "1h", want: time.Hour},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			contents := map[string]string{}
			if tt.file != "" {
				contents["/data/config.json"] = tt.file
			}

			// Act
			cfg, err := Load("/data", env(map[string]string{EnvAccountTimeLimit: tt.env}), files(contents))

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			if cfg.AccountTimeLimit != tt.want {
				t.Fatalf("AccountTimeLimit = %s, want %s", cfg.AccountTimeLimit, tt.want)
			}
		})
	}
}

func TestLoadRejectsInvalidAccountTimeLimit(t *testing.T) {
	for _, value := range []string{"long", "600", "59s", "61m", "0", "-6m"} {
		for source, name := range map[string]string{"environment": EnvAccountTimeLimit, "config.json": "account_time_limit"} {
			t.Run(source+" "+value, func(t *testing.T) {
				// Arrange
				variables, contents := map[string]string{}, map[string]string{}
				if source == "environment" {
					variables[EnvAccountTimeLimit] = value
				} else {
					contents["/data/config.json"] = `{"accounts": [], "account_time_limit": "` + value + `"}`
				}

				// Act
				_, err := Load("/data", env(variables), files(contents))

				// Assert
				if err == nil || !strings.Contains(err.Error(), name+": ") || !strings.Contains(err.Error(), "from 1m to 1h") {
					t.Fatalf("err = %v, want a message naming %s and the range", err, name)
				}
			})
		}
	}
}
