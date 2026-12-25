package sync

import (
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/model"
)

var (
	priceT0 = time.Date(2026, 11, 1, 6, 0, 0, 0, time.UTC)
	priceT1 = time.Date(2026, 11, 29, 6, 0, 0, 0, time.UTC)
)

func registrarDomain(renewal string, expires time.Time) model.Domain {
	d := model.Domain{Name: "example-org.test", Account: "inwx-main", Source: model.SourceRegistrar, Expires: &expires}
	if renewal != "" {
		d.Prices = []model.Price{{Kind: model.PriceRenewal, Amount: renewal, Currency: "EUR"}}
	}
	return d
}

func TestTrackPricesRecordsTheFirstSeenPrice(t *testing.T) {
	t.Parallel()
	// Arrange
	ds := model.Dataset{Domains: []model.Domain{registrarDomain("12.9", priceT1.AddDate(1, 0, 0))}}

	// Act
	TrackPrices(&ds, nil, priceT1, false)

	// Assert
	got := ds.Prices["example-org.test"]
	want := model.PriceSnapshot{At: priceT1, Event: model.PriceAdded, Kind: model.PriceRenewal, Amount: "12.90",
		Currency: "EUR", Source: model.SourceRegistrar, Account: "inwx-main"}
	if len(got) != 1 || got[0] != want {
		t.Errorf("history = %+v, want [%+v]", got, want)
	}
}

func TestTrackPricesRecordsNothingWhenThePriceIsUnchanged(t *testing.T) {
	t.Parallel()
	// Arrange
	expires := priceT1.AddDate(1, 0, 0)
	before := []model.Domain{registrarDomain("12.90", expires)}
	ds := model.Dataset{
		Domains: []model.Domain{registrarDomain("12.9", expires)},
		Prices:  map[string][]model.PriceSnapshot{"example-org.test": {{At: priceT0, Event: model.PriceAdded, Kind: model.PriceRenewal, Amount: "12.90", Currency: "EUR"}}},
	}

	// Act
	TrackPrices(&ds, before, priceT1, true)

	// Assert
	if n := len(ds.Prices["example-org.test"]); n != 1 {
		t.Errorf("history has %d entries, want 1: %+v", n, ds.Prices["example-org.test"])
	}
}

func TestTrackPricesRecordsAChangeOnlyWithTheSwitchOn(t *testing.T) {
	t.Parallel()
	for _, on := range []bool{false, true} {
		// Arrange
		expires := priceT1.AddDate(1, 0, 0)
		before := []model.Domain{registrarDomain("12.90", expires)}
		ds := model.Dataset{
			Domains: []model.Domain{registrarDomain("14.50", expires)},
			Prices:  map[string][]model.PriceSnapshot{"example-org.test": {{At: priceT0, Event: model.PriceAdded, Kind: model.PriceRenewal, Amount: "12.90", Currency: "EUR"}}},
		}

		// Act
		TrackPrices(&ds, before, priceT1, on)

		// Assert
		history := ds.Prices["example-org.test"]
		switch {
		case !on && len(history) != 1:
			t.Errorf("switch off: history = %+v, want only the first entry", history)
		case on && (len(history) != 2 || history[1].Event != model.PriceChanged || history[1].Amount != "14.50" || !history[1].At.Equal(priceT1)):
			t.Errorf("switch on: history = %+v, want a change to 14.50", history)
		}
	}
}

func TestTrackPricesRecordsTheRenewalPriceWhenTheExpiryMovesForward(t *testing.T) {
	t.Parallel()
	// Arrange
	oldExpiry := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	newExpiry := oldExpiry.AddDate(1, 0, 0)
	before := []model.Domain{registrarDomain("12.90", oldExpiry)}
	ds := model.Dataset{
		// Der Registrar meldet nach der Verlängerung schon den neuen Preis
		Domains: []model.Domain{registrarDomain("14.50", newExpiry)},
		Prices:  map[string][]model.PriceSnapshot{"example-org.test": {{At: priceT0, Event: model.PriceAdded, Kind: model.PriceRenewal, Amount: "12.90", Currency: "EUR"}}},
	}

	// Act
	TrackPrices(&ds, before, priceT1, false)

	// Assert
	history := ds.Prices["example-org.test"]
	if len(history) != 2 {
		t.Fatalf("history = %+v", history)
	}
	r := history[1]
	if r.Event != model.PriceRenewed || r.Amount != "12.90" || r.Expires == nil || !r.Expires.Equal(newExpiry) {
		t.Errorf("renewal = %+v, want 12.90 with the new expiry", r)
	}
}

func TestTrackPricesIgnoresSmallExpiryCorrections(t *testing.T) {
	t.Parallel()
	// Arrange
	expires := priceT1.AddDate(1, 0, 0)
	before := []model.Domain{registrarDomain("12.90", expires)}
	ds := model.Dataset{
		Domains: []model.Domain{registrarDomain("12.90", expires.Add(2*time.Hour))},
		Prices:  map[string][]model.PriceSnapshot{"example-org.test": {{Event: model.PriceAdded, Kind: model.PriceRenewal, Amount: "12.90", Currency: "EUR"}}},
	}

	// Act
	TrackPrices(&ds, before, priceT1, true)

	// Assert
	if n := len(ds.Prices["example-org.test"]); n != 1 {
		t.Errorf("history = %+v", ds.Prices["example-org.test"])
	}
}

func TestTrackPricesRecordsAManualCostAsAdded(t *testing.T) {
	t.Parallel()
	// Arrange
	d := model.Domain{Name: "example.test", Account: "Hetzner", Source: model.SourceManual, Cost: &model.Cost{Renewal: "5", Currency: "EUR"}}
	ds := model.Dataset{Domains: []model.Domain{d}}

	// Act
	TrackPrices(&ds, nil, priceT1, true)

	// Assert
	got := ds.Prices["example.test"]
	if len(got) != 1 || got[0].Source != model.SourceManual || got[0].Amount != "5.00" {
		t.Errorf("history = %+v", got)
	}
}

func TestTrackPricesKeepsTheHistoryBounded(t *testing.T) {
	t.Parallel()
	// Arrange
	history := make([]model.PriceSnapshot, maxSnapshotsPerDomain)
	history[0] = model.PriceSnapshot{Event: model.PriceAdded, Kind: model.PriceRenewal, Amount: "1.00", Currency: "EUR"}
	for i := 1; i < len(history); i++ {
		history[i] = model.PriceSnapshot{Event: model.PriceChanged, Kind: model.PriceRenewal, Amount: "2.00", Currency: "EUR"}
	}
	ds := model.Dataset{
		Domains: []model.Domain{registrarDomain("3.00", priceT1.AddDate(1, 0, 0))},
		Prices:  map[string][]model.PriceSnapshot{"example-org.test": history},
	}

	// Act
	TrackPrices(&ds, nil, priceT1, true)

	// Assert
	got := ds.Prices["example-org.test"]
	if len(got) != maxSnapshotsPerDomain || got[0].Event != model.PriceAdded || got[len(got)-1].Amount != "3.00" {
		t.Errorf("len = %d, first = %+v, last = %+v", len(got), got[0], got[len(got)-1])
	}
}

func TestTrackPricesRecordsASwitchFromGrossToNetAsAChange(t *testing.T) {
	t.Parallel()
	// Arrange
	expires := priceT1.AddDate(1, 0, 0)
	d := registrarDomain("12.90", expires)
	d.Prices[0].VAT = model.VATExcluded
	ds := model.Dataset{
		Domains: []model.Domain{d},
		Prices: map[string][]model.PriceSnapshot{"example-org.test": {{At: priceT0, Event: model.PriceAdded, Kind: model.PriceRenewal,
			Amount: "12.90", Currency: "EUR", VAT: model.VATIncluded}}},
	}

	// Act
	TrackPrices(&ds, []model.Domain{d}, priceT1, true)

	// Assert
	history := ds.Prices["example-org.test"]
	if len(history) != 2 || history[1].VAT != model.VATExcluded {
		t.Errorf("history = %+v", history)
	}
}
