package model

import (
	"testing"
	"time"
)

var (
	histT0 = time.Date(2026, 11, 1, 6, 0, 0, 0, time.UTC)
	histT1 = time.Date(2026, 11, 15, 6, 0, 0, 0, time.UTC)
	histT2 = time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)
)

func TestAppendChangesDoesNothingBeforeTheHistoryStarts(t *testing.T) {
	t.Parallel()
	// Arrange
	ds := NewDataset()

	// Act
	ds.AppendChanges("example-org.test", Change{At: histT1, Event: ChangeAdded})

	// Assert
	if ds.Changes != nil {
		t.Errorf("changes = %+v, want none before history_since", ds.Changes)
	}
}

func TestAppendChangesKeepsTheFirstEntryWhenCapped(t *testing.T) {
	t.Parallel()
	// Arrange
	since := histT0
	ds := Dataset{HistorySince: &since}
	ds.AppendChanges("example-org.test", Change{At: histT0, Event: ChangeAdded})
	for i := range MaxChangesPerDomain + 10 {
		ds.AppendChanges("example-org.test", Change{At: histT1.Add(time.Duration(i) * time.Minute), Event: ChangeUpdated, Field: ChangeFieldStatus})
	}

	// Act
	got := ds.Changes["example-org.test"]

	// Assert
	if len(got) != MaxChangesPerDomain || got[0].Event != ChangeAdded {
		t.Fatalf("len = %d, first = %+v", len(got), got[0])
	}
	if last := got[len(got)-1].At; !last.Equal(histT1.Add((MaxChangesPerDomain + 9) * time.Minute)) {
		t.Errorf("last = %v, want the newest change", last)
	}
}

func TestFormatHelpers(t *testing.T) {
	t.Parallel()
	// Arrange
	at := time.Date(2027, 3, 1, 1, 0, 0, 0, time.FixedZone("CET", 3600))
	yes, no := true, false

	// Act
	got := []string{FormatTime(&at), FormatTime(nil), FormatBool(&yes), FormatBool(&no), FormatBool(nil),
		FormatList([]string{" NS2.example-net.test", "ns1.example-net.test", "ns2.example-net.test", ""})}

	// Assert
	want := []string{"2027-03-01T00:00:00Z", "", "true", "false", "", "ns1.example-net.test, ns2.example-net.test"}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("value %d = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestDomainHistoryMergesChangesAndPricesNewestFirst(t *testing.T) {
	t.Parallel()
	// Arrange
	ds := Dataset{
		Changes: map[string][]Change{"example-org.test": {
			{At: histT0, Event: ChangeAdded},
			{At: histT2, Event: ChangeUpdated, Field: ChangeFieldLocked, Old: "true", New: "false"},
		}},
		Prices: map[string][]PriceSnapshot{"example-org.test": {
			{At: histT0, Event: PriceAdded, Kind: PriceRenewal, Amount: "9.90", Currency: "EUR"},
			{At: histT1, Event: PriceChanged, Kind: PriceRenewal, Amount: "12.90", Currency: "EUR"},
		}},
	}

	// Act
	got := ds.DomainHistory("example-org.test")

	// Assert
	if len(got) != 4 {
		t.Fatalf("len = %d, want 4", len(got))
	}
	if got[0].Change == nil || got[0].Change.Field != ChangeFieldLocked {
		t.Errorf("first = %+v, want the lock change", got[0])
	}
	if got[1].Price == nil || got[1].Price.Amount != "12.90" || got[1].PriceBefore == nil || got[1].PriceBefore.Amount != "9.90" {
		t.Errorf("second = %+v, want the price change with its previous amount", got[1])
	}
	if got[2].Change == nil || got[2].Change.Event != ChangeAdded || got[3].Price == nil || got[3].PriceBefore != nil {
		t.Errorf("same time: change before price, got %+v and %+v", got[2], got[3])
	}
}

func TestRecentChangesLeavesOutOldChangesAndPrices(t *testing.T) {
	t.Parallel()
	// Arrange
	ds := Dataset{
		Changes: map[string][]Change{
			"b.example": {{At: histT0, Event: ChangeAdded}, {At: histT2, Event: ChangeArchived}},
			"a.example": {{At: histT2, Event: ChangeAdded}, {At: histT1, Event: ChangeRestored}},
		},
		Prices: map[string][]PriceSnapshot{"a.example": {{At: histT2, Event: PriceAdded, Kind: PriceRenewal, Amount: "1.00", Currency: "EUR"}}},
	}

	// Act
	got := ds.RecentChanges(histT1, 2)

	// Assert
	if len(got) != 2 || got[0].Domain != "a.example" || got[1].Domain != "b.example" || got[1].Change.Event != ChangeArchived {
		t.Errorf("recent = %+v", got)
	}
}
