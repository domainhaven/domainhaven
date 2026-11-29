package model

import (
	"regexp"
	"strings"
	"time"
)

// PriceKind ist die Art eines Preises.
type PriceKind string

const (
	PriceRenewal      PriceKind = "renewal"
	PriceRegistration PriceKind = "registration"
	PriceTransfer     PriceKind = "transfer"
)

// Price ist ein Preis für eine Domain. Amount ist ein Dezimalstring wie
// "12.50", nie float, damit keine Rundungsfehler entstehen.
type Price struct {
	Kind     PriceKind `json:"kind"`
	Amount   string    `json:"amount"`
	Currency string    `json:"currency"`
	// VAT sagt, ob der Betrag Mehrwertsteuer enthält; leer heißt unbekannt
	// (etwa bei einem von Hand eingetragenen Preis).
	VAT VAT `json:"vat,omitempty"`
}

// VAT sagt, ob ein Preis Mehrwertsteuer enthält.
type VAT string

const (
	VATIncluded VAT = "included"
	VATExcluded VAT = "excluded"
)

// PriceEvent sagt, warum ein Preis im Verlauf steht.
type PriceEvent string

const (
	// PriceAdded ist der erste bekannte Preis einer Art für die Domain.
	PriceAdded PriceEvent = "added"
	// PriceChanged ist ein geänderter Preis beim Sync (nur mit price_history).
	PriceChanged PriceEvent = "changed"
	// PriceRenewed ist der Verlängerungspreis, der galt, als sich das
	// Ablaufdatum nach vorn verschoben hat.
	PriceRenewed PriceEvent = "renewed"
)

// PriceSnapshot ist ein Eintrag im Preisverlauf einer Domain.
type PriceSnapshot struct {
	At       time.Time  `json:"at"`
	Event    PriceEvent `json:"event"`
	Kind     PriceKind  `json:"kind"`
	Amount   string     `json:"amount"`
	Currency string     `json:"currency"`
	Source   Source     `json:"source"`
	Account  string     `json:"account,omitempty"`
	VAT      VAT        `json:"vat,omitempty"`
	// Expires ist bei "renewed" das neue Ablaufdatum.
	Expires *time.Time `json:"expires,omitempty"`
}

// amountPattern lässt bis zu vier Nachkommastellen zu, weil manche
// Registrare Preise mit mehr als zwei Stellen führen.
var amountPattern = regexp.MustCompile(`^[0-9]{1,9}(\.[0-9]{1,4})?$`)

var currencyPattern = regexp.MustCompile(`^[A-Z]{3}$`)

// AmountScale ist die Zahl der Einheiten je Währungseinheit in AmountUnits.
const AmountScale = 10000

// NormalizeAmount bringt einen Betrag in eine feste Form: ohne führende
// Nullen, mit mindestens zwei Nachkommastellen und ohne überflüssige Nullen
// dahinter ("12.5" und "12.500" werden "12.50"). ok ist false, wenn s kein
// Betrag ist.
func NormalizeAmount(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if !amountPattern.MatchString(s) {
		return "", false
	}
	whole, frac, _ := strings.Cut(s, ".")
	whole = strings.TrimLeft(whole, "0")
	if whole == "" {
		whole = "0"
	}
	frac = strings.TrimRight(frac, "0")
	for len(frac) < 2 {
		frac += "0"
	}
	return whole + "." + frac, true
}

// AmountUnits liefert einen Betrag als Ganzzahl in 1/AmountScale, damit
// Summen ohne Rundungsfehler entstehen.
func AmountUnits(s string) (int64, bool) {
	n, ok := NormalizeAmount(s)
	if !ok {
		return 0, false
	}
	whole, frac, _ := strings.Cut(n, ".")
	frac += strings.Repeat("0", 4-len(frac))
	var units int64
	for _, r := range whole + frac {
		units = units*10 + int64(r-'0')
	}
	return units, true
}

// ValidCurrency meldet, ob c ein dreistelliger Währungscode in Großbuchstaben ist.
func ValidCurrency(c string) bool { return currencyPattern.MatchString(c) }

// CurrentPrices liefert die aktuellen Preise der Domain in normalisierter
// Form, höchstens einen je Art: den von Hand eingetragenen
// Verlängerungspreis vor dem der Registrar-API. Ungültige Beträge fallen weg.
func (d Domain) CurrentPrices() []Price {
	var out []Price
	add := func(p Price) {
		amount, ok := NormalizeAmount(p.Amount)
		if !ok || !ValidCurrency(p.Currency) || p.Kind == "" {
			return
		}
		for _, have := range out {
			if have.Kind == p.Kind {
				return
			}
		}
		out = append(out, Price{Kind: p.Kind, Amount: amount, Currency: p.Currency, VAT: p.VAT})
	}
	if d.Cost != nil {
		add(Price{Kind: PriceRenewal, Amount: d.Cost.Renewal, Currency: d.Cost.Currency})
	}
	for _, p := range d.Prices {
		add(p)
	}
	return out
}

// RenewalPrice liefert den aktuellen Verlängerungspreis, falls bekannt.
func (d Domain) RenewalPrice() (Price, bool) {
	for _, p := range d.CurrentPrices() {
		if p.Kind == PriceRenewal {
			return p, true
		}
	}
	return Price{}, false
}

// PriceSource ist die Herkunft der Preise einer Domain für den Verlauf.
func (d Domain) PriceSource() Source {
	switch d.Source {
	case SourceManual, SourceRegistrar:
		return d.Source
	}
	return SourceUnknown
}

// PriceSummary fasst den Verlauf des Verlängerungspreises zusammen: den
// Preis bei der Aufnahme und den der letzten erkannten Verlängerung.
type PriceSummary struct {
	Added       *PriceSnapshot
	LastRenewal *PriceSnapshot
}

// SummarizePrices liest Aufnahme und letzte Verlängerung aus history.
func SummarizePrices(history []PriceSnapshot) PriceSummary {
	var s PriceSummary
	for i := range history {
		p := &history[i]
		if p.Kind != PriceRenewal {
			continue
		}
		switch p.Event {
		case PriceAdded:
			if s.Added == nil {
				s.Added = p
			}
		case PriceRenewed:
			s.LastRenewal = p
		}
	}
	return s
}
