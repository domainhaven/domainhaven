package inwx

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/model"
)

// decodeResData dekodiert eine Antwort wie client.call und liefert die
// Einträge der Liste field aus resData.
func decodeResData(data []byte, field string) ([]map[string]any, bool) {
	var raw map[string]any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if dec.Decode(&raw) != nil {
		return nil, false
	}
	res, _ := raw["resData"].(map[string]any)
	list, _ := res[field].([]any)
	var out []map[string]any
	for _, v := range list {
		if m, ok := v.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out, true
}

// FuzzParseResponses prüft die Auswertung von domain.list und
// domain.getPrices mit beliebigen Antworten: kein Absturz, nur gültige
// ASCII-Namen, Datumswerte ab 1985 in UTC, Beträge in normalisierter Form.
func FuzzParseResponses(f *testing.F) {
	list, err := os.ReadFile("testdata/domain.list.json")
	if err != nil {
		f.Fatal(err)
	}
	prices, err := os.ReadFile("testdata/domain.getPrices.json")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(list, prices)
	f.Add([]byte(`{"code":1000,"resData":{"domain":[{"domain-ace":"XN--BCHER-KVA.TEST.","status":"OK","transferLock":"1","renewalMode":"AUTORENEW","exDate":"2027-01-01 00:00:00","crDate":1700000000}]}}`),
		[]byte(`{"code":1000,"resData":{"price":[{"tld":".DE","currency":"eur","renewalPrice":"0012.500","createPrice":1e2,"transferPrice":-1}]}}`))
	f.Add([]byte(`{"resData":{"domain":[{"domain":"<b>x</b>.de"},{"domainAce":"-a.test"},null,1,{"exDate":{"x":1}}]}}`),
		[]byte(`{"resData":{"price":[{"tld":"","currency":"EUR"},{"tld":"com","currency":"EURO","renewalPrice":"1"}]}}`))
	r := &Reader{log: slog.New(slog.DiscardHandler)}
	f.Fuzz(func(t *testing.T, listData, priceData []byte) {
		var domains []model.Domain
		items, _ := decodeResData(listData, "domain")
		for _, item := range items {
			d, ok := r.parseDomain(item)
			if !ok {
				continue
			}
			if len(d.Name) > 253 || !aceName.MatchString(d.Name) {
				t.Fatalf("parseDomain accepted the name %q", d.Name)
			}
			checkDate(t, d.Name, "Created", d.Created)
			checkDate(t, d.Name, "Expires", d.Expires)
			domains = append(domains, d)
		}

		priceItems, _ := decodeResData(priceData, "price")
		table := parsePrices(priceItems, model.VATExcluded, r.log)
		for tld, ps := range table {
			if tld == "" || len(ps) == 0 {
				t.Fatalf("price table has the entry %q with %d prices", tld, len(ps))
			}
			for _, p := range ps {
				if !model.ValidCurrency(p.Currency) {
					t.Fatalf("price for %q has the currency %q", tld, p.Currency)
				}
				if n, ok := model.NormalizeAmount(p.Amount); !ok || n != p.Amount {
					t.Fatalf("price for %q has the amount %q, normalised %q, %v", tld, p.Amount, n, ok)
				}
			}
		}
		for _, d := range domains {
			_ = pricesFor(table, d.Name)
		}
		_ = tldCandidates(domains)
	})
}

// checkDate verlangt ein fehlendes Datum oder eines ab 1985 in UTC.
func checkDate(t *testing.T, name, field string, v *time.Time) {
	t.Helper()
	if v != nil && (v.Year() < 1985 || v.Location() != time.UTC) {
		t.Fatalf("%s of %s is %v", field, name, v)
	}
}
