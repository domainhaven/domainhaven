package main

import (
	"context"
	"strings"
	"testing"
)

func TestSyncDetectsManualAccountFromItsLabel(t *testing.T) {
	// Arrange
	e, _, stderr := testEnv(map[string]string{
		"DOMAINHAVEN_DATA_DIR":             t.TempDir(),
		"DOMAINHAVEN_MANUAL_HETZNER_LABEL": "Hetzner",
		"DOMAINHAVEN_LOG_LEVEL":            "info",
	})

	// Act
	code := run(context.Background(), []string{"sync"}, e)

	// Assert
	logs := stderr.String()
	if code != 0 || !strings.Contains(logs, "account=manual-hetzner") || strings.Contains(logs, "unknown variable") {
		t.Fatalf("code = %d, stderr = %q", code, logs)
	}
}

func TestSyncStopsForInvalidEnvironmentSettings(t *testing.T) {
	for name, value := range map[string]string{
		"DOMAINHAVEN_MANUAL_LABEL":    strings.Repeat("a", 65),
		"DOMAINHAVEN_SYNC_INTERVAL":   "daily",
		"DOMAINHAVEN_PRICES_WITH_VAT": "yes",
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			e, _, stderr := testEnv(map[string]string{"DOMAINHAVEN_DATA_DIR": t.TempDir(), name: value})

			// Act
			code := run(context.Background(), []string{"sync"}, e)

			// Assert
			if code != 1 || !strings.Contains(stderr.String(), name) {
				t.Fatalf("code = %d, stderr = %q", code, stderr.String())
			}
		})
	}
}
