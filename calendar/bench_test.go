package calendar

import (
	"fmt"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/model"
)

// BenchmarkBuild misst den Kalender-Feed: ein Termin je Domain.
func BenchmarkBuild(b *testing.B) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	for _, n := range []int{100, 1000} {
		b.Run(fmt.Sprintf("domains=%d", n), func(b *testing.B) {
			domains := make([]model.Domain, 0, n)
			for i := range n {
				domains = append(domains, model.Domain{Name: fmt.Sprintf("domain-%04d.test", i), Account: "account",
					Source: model.SourceRegistrar, Expires: new(now.AddDate(0, 0, i%720))})
			}
			o := Options{Days: []int{30, 7}, BaseURL: "https://domainhaven.test", Now: now}
			b.ReportAllocs()
			for b.Loop() {
				Build(domains, o)
			}
		})
	}
}
