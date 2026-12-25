package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
)

// errUsage steht für falsche Flags. Meldung und Hilfe hat parseFlags dann
// schon geschrieben.
var errUsage = errors.New("usage error")

// parseFlags liest die Flags eines Unterbefehls. Die Hilfe auf -h geht nach
// stdout, die Meldung zu einem falschen Flag samt Hilfe nach stderr.
func parseFlags(flags *flag.FlagSet, args []string, e env) error {
	var out bytes.Buffer
	flags.SetOutput(&out)
	switch err := flags.Parse(args); {
	case errors.Is(err, flag.ErrHelp):
		_, _ = e.stdout.Write(out.Bytes())
		return err
	case err != nil:
		_, _ = e.stderr.Write(out.Bytes())
		return errUsage
	}
	return nil
}

// exitCode ist der Exit-Code eines Unterbefehls, der mit err endet: 0 bei
// Erfolg und nach der Hilfe, 2 bei falschen Flags, sonst 1 mit der Meldung
// auf stderr.
func exitCode(e env, command string, err error) int {
	switch {
	case err == nil, errors.Is(err, flag.ErrHelp):
		return 0
	case errors.Is(err, errUsage):
		return 2
	}
	fmt.Fprintf(e.stderr, "domainhaven %s: %v\n", command, err)
	return 1
}
