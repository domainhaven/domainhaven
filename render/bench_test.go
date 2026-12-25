package render

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/model"
)

// benchDataset erzeugt n Domains mit den Angaben, die ein Sync liefert, auf
// vier Konten verteilt.
func benchDataset(n int) model.Dataset {
	ds := model.NewDataset()
	const accounts = 4
	for i := range accounts {
		ds.Accounts = append(ds.Accounts, model.AccountStatus{ID: fmt.Sprintf("account-%d", i), Adapter: "inwx", Label: fmt.Sprintf("Account %d", i),
			LastAttempt: fixedNow, LastSuccess: new(fixedNow), Domains: n / accounts})
	}
	for i := range n {
		ds.Domains = append(ds.Domains, model.Domain{
			Name: fmt.Sprintf("domain-%04d.test", i), Account: fmt.Sprintf("account-%d", i%accounts), Source: model.SourceRegistrar,
			Expires: new(fixedNow.AddDate(0, 0, i%720-10)), Locked: new(i%5 != 0), AutoRenew: new(i%7 != 0), Status: "OK",
			Cost: &model.Cost{Renewal: "9.90", Currency: "EUR"}, FetchedAt: new(fixedNow),
		})
	}
	return ds
}

var benchSizes = []int{100, 1000}

func BenchmarkPages(b *testing.B) {
	for _, n := range benchSizes {
		b.Run(fmt.Sprintf("domains=%d", n), func(b *testing.B) {
			ds := benchDataset(n)
			b.ReportAllocs()
			for b.Loop() {
				Pages(ds, fixedNow)
			}
		})
	}
}

// BenchmarkPublish misst Publish auf einem schon gefüllten Verzeichnis; die
// Uhr läuft wie im Betrieb zwischen zwei Aufrufen weiter.
//
//   - unchanged: der Bestand ist derselbe
//   - one-domain: eine Domain wechselt die Transfersperre
//   - sync: jede Domain bekommt einen neuen Abrufzeitpunkt, alle Seiten ändern sich
//   - next-day: der Bestand ist derselbe, aber ein Tag ist vergangen
func BenchmarkPublish(b *testing.B) {
	changes := []struct {
		name  string
		step  time.Duration
		apply func(ds *model.Dataset, now time.Time)
	}{
		{"unchanged", time.Minute, func(*model.Dataset, time.Time) {}},
		{"one-domain", time.Minute, func(ds *model.Dataset, _ time.Time) { ds.Domains[0].Locked = new(!*ds.Domains[0].Locked) }},
		{"sync", time.Minute, func(ds *model.Dataset, now time.Time) {
			for i := range ds.Domains {
				ds.Domains[i].FetchedAt = new(now)
			}
		}},
		{"next-day", 24 * time.Hour, func(*model.Dataset, time.Time) {}},
	}
	for _, n := range benchSizes {
		for _, change := range changes {
			b.Run(fmt.Sprintf("domains=%d/%s", n, change.name), func(b *testing.B) {
				ds := benchDataset(n)
				now := fixedNow
				r := Renderer{Dir: b.TempDir(), Now: func() time.Time { return now }}
				if err := r.Publish(context.Background(), ds); err != nil {
					b.Fatal(err)
				}
				b.ReportAllocs()
				for b.Loop() {
					now = now.Add(change.step)
					change.apply(&ds, now)
					if err := r.Publish(context.Background(), ds); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
