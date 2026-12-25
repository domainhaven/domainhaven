package main

import (
	"context"
	"fmt"

	"github.com/domainhaven/domainhaven/summary"
)

// calendarReset erzeugt einen neuen Link zum Kalender-Abo, etwa wenn der
// alte in falsche Hände geraten ist. Das Token steht nicht in der Ausgabe:
// sie kann in Logs landen. Den neuen Link zeigt die Seite Deadlines; ein
// laufender Server liest das neue Token beim nächsten Abruf.
func calendarReset(ctx context.Context, args []string, e env) error {
	a, err := setup(ctx, "calendar-reset", args, e, nil)
	if err != nil {
		return err
	}
	if _, err := a.calendar.ResetToken(ctx); err != nil {
		return err
	}
	fmt.Fprintln(e.stdout, "new calendar link created; the old link stops working. "+
		"Copy the new link from the calendar section of the by-expiry list (Deadlines) and subscribe again in your calendar apps.")
	return nil
}

// summaryKeyReset erzeugt einen neuen Schlüssel für Dashboards, etwa wenn
// der alte in falsche Hände geraten ist. Der Schlüssel steht nicht in der
// Ausgabe: sie kann in Logs landen. Den neuen zeigt die Statistik-Seite;
// ein laufender Server liest ihn beim nächsten Abruf.
func summaryKeyReset(ctx context.Context, args []string, e env) error {
	a, err := setup(ctx, summary.ResetCommand, args, e, nil)
	if err != nil {
		return err
	}
	if _, err := a.summary.ResetKey(ctx); err != nil {
		return err
	}
	fmt.Fprintln(e.stdout, "new summary key created; the old key stops working. "+
		"Copy the new key from // dashboard widget on the stats page and put it into your dashboard.")
	return nil
}
