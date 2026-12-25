package httpapi

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/store"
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

// BenchmarkListDomains misst GET /api/domains durch den ganzen Handler, mit
// dem Datenbestand in der JSON-Datei wie im Betrieb.
func BenchmarkListDomains(b *testing.B) {
	for _, n := range []int{100, 1000} {
		b.Run(fmt.Sprintf("domains=%d", n), func(b *testing.B) {
			st := store.NewJSONFile(b.TempDir())
			if err := st.Save(context.Background(), benchDataset(n)); err != nil {
				b.Fatal(err)
			}
			h, err := NewHandler(Options{AllowedHosts: testHosts, Store: st, Auth: NoAuth{}, UI: testUI(),
				Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
			if err != nil {
				b.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodGet, "http://domainhaven.test/api/domains", nil)
			b.ReportAllocs()
			for b.Loop() {
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, req)
				if rec.Code != http.StatusOK {
					b.Fatalf("status = %d", rec.Code)
				}
			}
		})
	}
}
