package main

import (
	"context"
	"testing"
	"time"

	dhsync "github.com/domainhaven/domainhaven/sync"
)

func TestSetupPassesTheAccountTimeLimitToTheSync(t *testing.T) {
	for value, want := range map[string]time.Duration{"": dhsync.DefaultAccountTimeout, "20m": 20 * time.Minute} {
		t.Run(want.String(), func(t *testing.T) {
			// Arrange
			e, _, _ := testEnv(map[string]string{
				"DOMAINHAVEN_DATA_DIR":           t.TempDir(),
				"DOMAINHAVEN_ACCOUNT_TIME_LIMIT": value,
			})

			// Act
			a, err := setup(context.Background(), "sync", nil, e, nil)

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			if a.syncer.AccountTimeout != want {
				t.Fatalf("AccountTimeout = %s, want %s", a.syncer.AccountTimeout, want)
			}
		})
	}
}
