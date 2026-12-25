package store

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/model"
)

// benchDataset erzeugt n Domains mit den Angaben, die ein Sync liefert.
func benchDataset(n int) model.Dataset {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	ds := model.NewDataset()
	for i := range n {
		ds.Domains = append(ds.Domains, model.Domain{
			Name: fmt.Sprintf("domain-%04d.test", i), Account: "account", Source: model.SourceRegistrar,
			Expires: new(now.AddDate(0, 0, i%720)), Locked: new(i%5 != 0), AutoRenew: new(i%7 != 0), Status: "OK",
			Cost: &model.Cost{Renewal: "9.90", Currency: "EUR"}, FetchedAt: new(now),
		})
	}
	return ds
}

func BenchmarkJSONFile(b *testing.B) {
	for _, n := range []int{100, 1000} {
		ds := benchDataset(n)
		b.Run(fmt.Sprintf("save/domains=%d", n), func(b *testing.B) {
			st := NewJSONFile(b.TempDir())
			b.ReportAllocs()
			for b.Loop() {
				if err := st.Save(context.Background(), ds); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run(fmt.Sprintf("load/domains=%d", n), func(b *testing.B) {
			st := NewJSONFile(b.TempDir())
			if err := st.Save(context.Background(), ds); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				if _, err := st.Load(context.Background()); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
