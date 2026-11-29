package render

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/domainhaven/domainhaven/model"
)

// Auswertungen für die Statistikseite. Sie rechnen nur mit dem, was im
// Datenbestand steht; was unbekannt ist, wird als unbekannt gezählt und
// nicht geschätzt.

// statsMonths ist die Zahl der Monate im Ablaufdiagramm, der laufende
// Monat eingeschlossen.
const statsMonths = 12

// countBucket ist eine Gruppe mit Anzahl. Key ist der Rohwert (Konto-ID,
// TLD in Punycode, Jahrzehnt) und noch nicht maskiert.
type countBucket struct {
	Key   string
	Count int
}

// monthBucket zählt die Abläufe eines Kalendermonats; Soon ist der Teil
// davon, der innerhalb von SoonDays abläuft.
type monthBucket struct {
	Start time.Time
	Count int
	Soon  int
}

// money ist ein Betrag in 1/model.AmountScale, damit beim Summieren keine
// Rundungsfehler entstehen.
type money struct {
	Currency string
	Units    int64
}

// accountCost sind die bekannten Verlängerungskosten eines Kontos, je Währung.
type accountCost struct {
	Account string
	Amounts []money
}

// triState zählt ja, nein und unbekannt.
type triState struct {
	Yes, No, Unknown int
}

// domainStat ist eine Zeile der Tabelle je Domain.
type domainStat struct {
	Domain     model.Domain
	Registered *time.Time
	Deadline   model.Deadline
	Known      bool
}

type stats struct {
	Total    int
	Accounts int

	Expired  int
	Soon     int
	InWindow int // läuft innerhalb von statsMonths ab, ohne die abgelaufenen
	Later    int
	NoExpiry int
	Months   []monthBucket

	ByAccount []countBucket
	ByTLD     []countBucket

	Costs      []accountCost
	CostTotals []money
	CostKnown  int

	// Renewals sind die erkannten Verlängerungen je Kalenderjahr
	Renewals []yearRenewals

	Lock      triState
	AutoRenew triState

	Decades         []countBucket
	RegisteredKnown int

	Domains []domainStat
}

func computeStats(ds model.Dataset, now time.Time) stats {
	now = now.UTC()
	s := stats{Total: len(ds.Domains), Months: make([]monthBucket, statsMonths)}
	first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	for i := range s.Months {
		s.Months[i].Start = first.AddDate(0, i, 0)
	}

	accounts := map[string]int{}
	tlds := map[string]int{}
	decades := map[string]int{}
	costs := map[string]map[string]int64{}

	for _, d := range ds.Domains {
		accounts[d.Account]++
		tlds[tld(d.Name)]++

		dl, ok := model.DeadlineFor(d, now)
		switch {
		case !ok:
			s.NoExpiry++
		case dl.DaysLeft < 0:
			s.Expired++
		default:
			e := dl.Expires.UTC()
			i := (e.Year()-now.Year())*12 + int(e.Month()) - int(now.Month())
			if i >= statsMonths {
				s.Later++
				break
			}
			s.InWindow++
			s.Months[i].Count++
			if dl.DaysLeft <= SoonDays {
				s.Months[i].Soon++
				s.Soon++
			}
		}

		if c, ok := renewalMoney(d); ok {
			s.CostKnown++
			if costs[d.Account] == nil {
				costs[d.Account] = map[string]int64{}
			}
			costs[d.Account][c.Currency] += c.Units
		}

		s.Lock.add(d.Locked)
		s.AutoRenew.add(d.AutoRenew)

		reg := registered(d)
		if reg != nil {
			s.RegisteredKnown++
			decades[strconv.Itoa(reg.UTC().Year()/10*10)]++
		}
		s.Domains = append(s.Domains, domainStat{Domain: d, Registered: reg, Deadline: dl, Known: ok})
	}

	s.ByAccount = sortedBuckets(accounts)
	for _, bucket := range s.ByAccount {
		if bucket.Key != "" {
			s.Accounts++
		}
	}
	s.ByTLD = sortedBuckets(tlds)
	s.Decades = sortedBuckets(decades)
	slices.SortFunc(s.Decades, func(a, b countBucket) int { return strings.Compare(a.Key, b.Key) })

	totals := map[string]int64{}
	for _, account := range sortedKeys(costs) {
		ac := accountCost{Account: account}
		for _, cur := range sortedKeys(costs[account]) {
			ac.Amounts = append(ac.Amounts, money{Currency: cur, Units: costs[account][cur]})
			totals[cur] += costs[account][cur]
		}
		s.Costs = append(s.Costs, ac)
	}
	for _, cur := range sortedKeys(totals) {
		s.CostTotals = append(s.CostTotals, money{Currency: cur, Units: totals[cur]})
	}

	s.Renewals = renewalsPerYear(ds.Prices)
	slices.SortStableFunc(s.Domains, compareByRegistration)
	return s
}

func (t *triState) add(v *bool) {
	switch {
	case v == nil:
		t.Unknown++
	case *v:
		t.Yes++
	default:
		t.No++
	}
}

// tld ist das letzte Label des Namens, in Punycode.
func tld(name string) string {
	name = strings.TrimSuffix(strings.ToLower(name), ".")
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		return name[i+1:]
	}
	return name
}

// registered ist das Registrierungsdatum vom Registrar oder, falls es
// fehlt, aus RDAP.
func registered(d model.Domain) *time.Time {
	reg, _ := registeredFrom(d)
	return reg
}

// registeredFrom liefert das Registrierungsdatum mit der Quelle eines
// ergänzten Werts; "" heißt vom Registrar.
func registeredFrom(d model.Domain) (*time.Time, model.Source) {
	if d.Created != nil {
		return d.Created, d.FilledBy(model.FieldCreated)
	}
	if d.RDAP != nil && d.RDAP.Registered != nil {
		return d.RDAP.Registered, model.SourceRDAP
	}
	return nil, ""
}

// ageYears sind die vollen Jahre seit der Registrierung.
func ageYears(reg, now time.Time) int {
	reg, now = reg.UTC(), now.UTC()
	years := now.Year() - reg.Year()
	if now.Month() < reg.Month() || (now.Month() == reg.Month() && now.Day() < reg.Day()) {
		years--
	}
	return max(years, 0)
}

// renewalMoney ist der aktuelle Verlängerungspreis einer Domain, von Hand
// eingetragen oder von der Registrar-API. Was kein gültiger Betrag ist,
// zählt als unbekannt.
func renewalMoney(d model.Domain) (money, bool) {
	p, ok := d.RenewalPrice()
	if !ok {
		return money{}, false
	}
	return toMoney(p.Amount, p.Currency)
}

func toMoney(amount, currency string) (money, bool) {
	units, ok := model.AmountUnits(amount)
	if !ok || !model.ValidCurrency(currency) {
		return money{}, false
	}
	return money{Currency: currency, Units: units}, true
}

// yearRenewals sind die erkannten Verlängerungen eines Kalenderjahres.
type yearRenewals struct {
	Year    int
	Count   int
	Amounts []money
}

// renewalsPerYear summiert die Einträge "renewed" des Preisverlaufs je
// Jahr und Währung, neuestes Jahr zuerst.
func renewalsPerYear(history map[string][]model.PriceSnapshot) []yearRenewals {
	sums := map[int]map[string]int64{}
	counts := map[int]int{}
	for _, snaps := range history {
		for _, s := range snaps {
			if s.Event != model.PriceRenewed || s.Kind != model.PriceRenewal {
				continue
			}
			m, ok := toMoney(s.Amount, s.Currency)
			if !ok {
				continue
			}
			year := s.At.UTC().Year()
			if sums[year] == nil {
				sums[year] = map[string]int64{}
			}
			sums[year][m.Currency] += m.Units
			counts[year]++
		}
	}
	out := make([]yearRenewals, 0, len(sums))
	for year, byCurrency := range sums {
		yr := yearRenewals{Year: year, Count: counts[year]}
		for _, cur := range sortedKeys(byCurrency) {
			yr.Amounts = append(yr.Amounts, money{Currency: cur, Units: byCurrency[cur]})
		}
		out = append(out, yr)
	}
	slices.SortFunc(out, func(a, b yearRenewals) int { return cmp.Compare(b.Year, a.Year) })
	return out
}

// String setzt den Betrag ohne Rundung: zwei Nachkommastellen, mehr nur,
// wenn sie nicht null sind.
func (m money) String() string {
	frac := strings.TrimRight(fmt.Sprintf("%04d", m.Units%model.AmountScale), "0")
	for len(frac) < 2 {
		frac += "0"
	}
	return Money(strconv.FormatInt(m.Units/model.AmountScale, 10)+"."+frac, m.Currency)
}

// sortedBuckets sortiert nach Anzahl absteigend, bei Gleichstand nach Key.
func sortedBuckets(counts map[string]int) []countBucket {
	buckets := make([]countBucket, 0, len(counts))
	for k, n := range counts {
		buckets = append(buckets, countBucket{Key: k, Count: n})
	}
	slices.SortFunc(buckets, func(a, b countBucket) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), strings.Compare(a.Key, b.Key))
	})
	return buckets
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// Älteste Registrierung zuerst, Domains ohne Datum am Ende.
func compareByRegistration(a, b domainStat) int {
	switch {
	case a.Registered == nil && b.Registered == nil:
		return strings.Compare(a.Domain.Name, b.Domain.Name)
	case a.Registered == nil:
		return 1
	case b.Registered == nil:
		return -1
	}
	return cmp.Or(a.Registered.Compare(*b.Registered), strings.Compare(a.Domain.Name, b.Domain.Name))
}
