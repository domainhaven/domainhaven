package main

import (
	"context"
	"strings"
	"testing"

	"github.com/domainhaven/domainhaven/summary"
)

// subcommands sind alle Unterbefehle aus der Hilfe.
var subcommands = []string{"serve", "sync", "healthcheck", "notify-test", "calendar-reset", summary.ResetCommand, "version"}

func TestSubcommandHelpExitsZero(t *testing.T) {
	for _, command := range subcommands {
		for _, flag := range []string{"-h", "--help"} {
			t.Run(command+" "+flag, func(t *testing.T) {
				// Arrange
				e, stdout, stderr := testEnv(nil)

				// Act
				code := run(context.Background(), []string{command, flag}, e)

				// Assert
				if code != 0 || !strings.HasPrefix(stdout.String(), "Usage of "+command+":") || stderr.Len() != 0 {
					t.Errorf("code = %d, stdout = %q, stderr = %q", code, stdout.String(), stderr.String())
				}
			})
		}
	}
}

func TestSubcommandUnknownFlagExitsTwo(t *testing.T) {
	for _, command := range subcommands {
		t.Run(command, func(t *testing.T) {
			// Arrange
			e, stdout, stderr := testEnv(nil)

			// Act
			code := run(context.Background(), []string{command, "-frobnicate"}, e)

			// Assert
			want := "flag provided but not defined: -frobnicate\nUsage of " + command + ":"
			if code != 2 || !strings.HasPrefix(stderr.String(), want) || stdout.Len() != 0 {
				t.Errorf("code = %d, stdout = %q, stderr = %q", code, stdout.String(), stderr.String())
			}
		})
	}
}
