package main

import (
	"context"
	"fmt"

	"github.com/domainhaven/domainhaven/render"
)

// syncOnce führt einen Sync aus. Der Exit-Code ist 1, wenn ein Konto oder
// das Schreiben der Dateien fehlgeschlagen ist.
func syncOnce(ctx context.Context, args []string, e env) int {
	a, err := setup("sync", args, e, nil)
	if err != nil {
		fmt.Fprintln(e.stderr, "domainhaven sync:", err)
		return 1
	}
	res, err := a.syncer.Run(ctx)
	for _, st := range res.Accounts {
		if st.Error != "" {
			fmt.Fprintf(e.stdout, "%s: failed: %s\n", st.ID, st.Error)
		} else {
			fmt.Fprintf(e.stdout, "%s: %s\n", st.ID, render.Count(st.Domains, "domain"))
		}
	}
	if err != nil {
		fmt.Fprintln(e.stderr, "domainhaven sync:", err)
		return 1
	}
	fmt.Fprintf(e.stdout, "%s, %d of %d accounts failed\n", render.Count(res.Domains, "domain"), res.Failed(), len(res.Accounts))
	if res.Failed() > 0 {
		return 1
	}
	return 0
}
