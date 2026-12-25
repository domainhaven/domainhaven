package sync

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/model"
)

// BenchmarkTrackChanges misst den häufigsten Lauf: nichts hat sich geändert.
func BenchmarkTrackChanges(b *testing.B) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	for _, n := range []int{100, 1000} {
		b.Run(fmt.Sprintf("domains=%d", n), func(b *testing.B) {
			ds := model.NewDataset()
			ds.HistorySince = &now
			for i := range n {
				ds.Domains = append(ds.Domains, model.Domain{Name: fmt.Sprintf("domain-%04d.test", i), Account: "account",
					Source: model.SourceRegistrar, Expires: new(now.AddDate(0, 0, i%720)), Locked: new(true), Status: "OK"})
			}
			before := slices.Clone(ds.Domains)
			b.ReportAllocs()
			for b.Loop() {
				TrackChanges(&ds, before, now)
			}
		})
	}
}
