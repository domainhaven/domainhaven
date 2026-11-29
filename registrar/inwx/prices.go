package inwx

import (
	"encoding/json"
	"log/slog"
	"slices"
	"strings"

	"github.com/domainhaven/domainhaven/model"
)

// priceFields ordnet die Felder von domain.getPrices den Preisarten zu.
var priceFields = []struct {
	field string
	kind  model.PriceKind
}{
	{"renewalPrice", model.PriceRenewal},
	{"createPrice", model.PriceRegistration},
	{"transferPrice", model.PriceTransfer},
}

// tldCandidates sind alle Endungen der Domains, die eine TLD bei INWX sein
// können: für example.co.uk "co.uk" und "uk". So muss DomainHaven nicht
// wissen, wie INWX zweistufige Endungen führt.
func tldCandidates(domains []model.Domain) []string {
	seen := map[string]bool{}
	var out []string
	for _, d := range domains {
		labels := strings.Split(d.Name, ".")
		for i := 1; i < len(labels); i++ {
			suffix := strings.Join(labels[i:], ".")
			if !seen[suffix] {
				seen[suffix] = true
				out = append(out, suffix)
			}
		}
	}
	slices.Sort(out)
	return out
}

// parsePrices liest die Antwort von domain.getPrices in eine Tabelle je
// TLD. Beträge werden als Dezimalstring übernommen, nie über float: der
// Client dekodiert Zahlen als json.Number. Einträge ohne gültige Währung
// oder mit unlesbarem Betrag fallen weg.
func parsePrices(items []map[string]any, vat model.VAT, log *slog.Logger) map[string][]model.Price {
	table := map[string][]model.Price{}
	for _, item := range items {
		tld := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(toString(item["tld"]))), ".")
		currency := strings.ToUpper(strings.TrimSpace(toString(item["currency"])))
		if tld == "" || !model.ValidCurrency(currency) {
			continue
		}
		var prices []model.Price
		for _, f := range priceFields {
			raw, present := item[f.field]
			if !present || raw == nil {
				continue
			}
			amount, ok := decimal(raw)
			if !ok {
				log.Warn("unreadable price skipped", "tld", tld, "field", f.field)
				continue
			}
			prices = append(prices, model.Price{Kind: f.kind, Amount: amount, Currency: currency, VAT: vat})
		}
		if len(prices) > 0 {
			table[tld] = prices
		}
	}
	return table
}

// decimal liest einen Betrag aus json.Number oder string. Exponenten wie
// 1e2 werden abgelehnt statt umgerechnet.
func decimal(v any) (string, bool) {
	var s string
	switch t := v.(type) {
	case json.Number:
		s = t.String()
	case string:
		s = t
	default:
		return "", false
	}
	return model.NormalizeAmount(s)
}

// pricesFor sucht die längste Endung von name in table.
func pricesFor(table map[string][]model.Price, name string) []model.Price {
	labels := strings.Split(name, ".")
	for i := 1; i < len(labels); i++ {
		if prices, ok := table[strings.Join(labels[i:], ".")]; ok {
			return slices.Clone(prices)
		}
	}
	return nil
}
