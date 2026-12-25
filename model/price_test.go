package model

import (
	"slices"
	"testing"
)

func TestNormalizeAmountGivesOneFormPerValue(t *testing.T) {
	t.Parallel()
	cases := map[string]string{"12": "12.00", "12.5": "12.50", "12.500": "12.50", "012.34": "12.34", "0.1": "0.10", "9.9900": "9.99", "1.2345": "1.2345", " 7.10 ": "7.10"} //nolint:gocritic // Leerzeichen um " 7.10 " sind Absicht: Eingaben werden getrimmt
	for in, want := range cases {
		// Act
		got, ok := NormalizeAmount(in)

		// Assert
		if !ok || got != want {
			t.Errorf("NormalizeAmount(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
}

func TestNormalizeAmountRejectsWhatIsNotAPlainAmount(t *testing.T) {
	t.Parallel()
	for _, in := range []string{"", "-5", "1,50", "abc", ".5", "1e3", "1.23456", "NaN", "1234567890"} {
		// Act
		_, ok := NormalizeAmount(in)

		// Assert
		if ok {
			t.Errorf("%q accepted", in)
		}
	}
}

func TestAmountUnitsSumWithoutFloatRounding(t *testing.T) {
	t.Parallel()
	// Arrange: 0.1 + 0.2 ist mit float64 nicht 0.3
	a, _ := AmountUnits("0.1")
	b, _ := AmountUnits("0.20")

	// Act
	sum := a + b

	// Assert
	if want, _ := AmountUnits("0.30"); sum != want || sum != 3000 {
		t.Errorf("sum = %d, want 3000", sum)
	}
}

func TestCurrentPricesPrefersTheManualCostAndDropsInvalidOnes(t *testing.T) {
	t.Parallel()
	// Arrange
	d := Domain{
		Cost: &Cost{Renewal: "9.9", Currency: "EUR"},
		Prices: []Price{
			{Kind: PriceRenewal, Amount: "12.00", Currency: "EUR"},
			{Kind: PriceTransfer, Amount: "abc", Currency: "EUR"},
			{Kind: PriceRegistration, Amount: "5", Currency: "eur"},
		},
	}

	// Act
	got := d.CurrentPrices()

	// Assert
	want := []Price{{Kind: PriceRenewal, Amount: "9.90", Currency: "EUR"}}
	if !slices.Equal(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestSummarizePricesFindsFirstAddedAndLastRenewal(t *testing.T) {
	t.Parallel()
	// Arrange
	history := []PriceSnapshot{
		{Event: PriceAdded, Kind: PriceTransfer, Amount: "1.00"},
		{Event: PriceAdded, Kind: PriceRenewal, Amount: "10.00"},
		{Event: PriceRenewed, Kind: PriceRenewal, Amount: "10.00"},
		{Event: PriceChanged, Kind: PriceRenewal, Amount: "11.00"},
		{Event: PriceRenewed, Kind: PriceRenewal, Amount: "11.00"},
	}

	// Act
	s := SummarizePrices(history)

	// Assert
	if s.Added == nil || s.Added.Amount != "10.00" || s.LastRenewal == nil || s.LastRenewal.Amount != "11.00" {
		t.Errorf("summary = %+v", s)
	}
}
