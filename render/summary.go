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

// Summary sind die Kennzahlen für Dashboards (GET /api/summary): dieselben
// Zahlen wie auf Übersicht und Statistik, als JSON. Felder, die ein
// Dashboard über einen Pfad wie "sync.failed" anspricht, sind immer da;
// Listen und Tabellen sind leer statt null.
type Summary struct {
	// Domains ist die Zahl der aktiven Domains, ohne archivierte
	Domains int `json:"domains"`
	// ExpiringSoon läuft in 0 bis SoonDays Tagen ab
	ExpiringSoon int `json:"expiring_soon"`
	Expired      int `json:"expired"`
	NoExpiry     int `json:"no_expiry"`
	Unlocked     int `json:"unlocked"`
	// NeedsAttention sind die Domains unter "// needs a look" der
	// Übersicht: abgelaufen, bald fällig, entsperrt oder ohne Ablaufdatum
	NeedsAttention int `json:"needs_attention"`
	// NextExpiry ist die nächste Domain, die noch nicht abgelaufen ist;
	// nil, wenn es keine gibt
	NextExpiry *SummaryExpiry `json:"next_expiry"`
	Sync       SummarySync    `json:"sync"`
	// RenewalCost ist die Summe der bekannten Verlängerungspreise je
	// Währung, als Dezimalzahl ohne Rundung ("123.40")
	RenewalCost map[string]string `json:"renewal_cost"`
	// RenewalCostKnown ist die Zahl der Domains mit bekanntem Preis
	RenewalCostKnown int `json:"renewal_cost_known"`
}

// SummaryExpiry ist der nächste Ablauf.
type SummaryExpiry struct {
	// Domain ist der Name in Unicode, soweit domainname es zulässt
	Domain   string    `json:"domain"`
	Expires  time.Time `json:"expires"`
	DaysLeft int       `json:"days_left"`
}

// Werte von SummarySync.State.
const (
	SyncStateOK     = "ok"
	SyncStateFailed = "failed"
	// SyncStateNone: kein Registrar-Konto, etwa nur Domains von Hand
	SyncStateNone = "none"
)

// SummarySync ist der Stand des letzten Syncs über alle Registrar-Konten.
type SummarySync struct {
	State string `json:"state"`
	// LastAttempt ist der jüngste Versuch eines Kontos; nil ohne Konten
	LastAttempt    *time.Time       `json:"last_attempt"`
	Accounts       int              `json:"accounts"`
	Failed         int              `json:"failed"`
	FailedAccounts []SummaryAccount `json:"failed_accounts"`
	// NotConfigured zählt die Konten, die nicht mehr konfiguriert sind, deren
	// Domains DomainHaven aber behält; sie zählen nicht in Accounts, und
	// State bleibt davon unberührt
	NotConfigured         int              `json:"not_configured"`
	NotConfiguredAccounts []SummaryAccount `json:"not_configured_accounts"`
}

// SummaryAccount ist ein Konto, dessen letzter Sync fehlschlug. Der
// Fehlertext steht nicht darin: ein Dashboard zeigt ihn womöglich mehr
// Leuten, als die Oberfläche sehen.
type SummaryAccount struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	LastSuccess *time.Time `json:"last_success"`
}

// Summarize rechnet die Kennzahlen aus ds; archivierte Domains zählen
// nicht mit.
func Summarize(ds model.Dataset, now time.Time) Summary {
	active := ActiveDataset(ds)
	s := Summary{
		Domains:     len(active.Domains),
		RenewalCost: map[string]string{},
		Sync:        summarizeSync(active.Accounts),
	}
	costs := map[string]int64{}
	var next *overviewRow
	for _, d := range active.Domains {
		row := classify(d, now)
		if row.finding != findingNone {
			s.NeedsAttention++
		}
		switch {
		case !row.known:
			s.NoExpiry++
		case row.deadline.DaysLeft < 0:
			s.Expired++
		default:
			if row.deadline.DaysLeft <= SoonDays {
				s.ExpiringSoon++
			}
			if next == nil || compareExpiry(row, *next) < 0 {
				next = &row
			}
		}
		if d.Locked != nil && !*d.Locked {
			s.Unlocked++
		}
		if m, ok := renewalMoney(d); ok {
			s.RenewalCostKnown++
			costs[m.Currency] += m.Units
		}
	}
	if next != nil {
		s.NextExpiry = &SummaryExpiry{Domain: DisplayName(next.domain.Name), Expires: next.deadline.Expires.UTC(), DaysLeft: next.deadline.DaysLeft}
	}
	for cur, units := range costs {
		s.RenewalCost[cur] = decimal(units)
	}
	return s
}

func summarizeSync(accounts []model.AccountStatus) SummarySync {
	sync := SummarySync{State: SyncStateNone, FailedAccounts: []SummaryAccount{}, NotConfiguredAccounts: []SummaryAccount{}}
	for _, st := range accounts {
		if sync.LastAttempt == nil || st.LastAttempt.After(*sync.LastAttempt) {
			last := st.LastAttempt.UTC()
			sync.LastAttempt = &last
		}
		acc := SummaryAccount{ID: st.ID, Name: accountName(st), LastSuccess: st.LastSuccess}
		switch {
		case st.NotConfigured:
			sync.NotConfiguredAccounts = append(sync.NotConfiguredAccounts, acc)
			continue
		case st.Error != "":
			sync.FailedAccounts = append(sync.FailedAccounts, acc)
		}
		sync.Accounts++
	}
	byName := func(a, b SummaryAccount) int {
		return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.ID, b.ID))
	}
	slices.SortFunc(sync.FailedAccounts, byName)
	slices.SortFunc(sync.NotConfiguredAccounts, byName)
	sync.Failed = len(sync.FailedAccounts)
	sync.NotConfigured = len(sync.NotConfiguredAccounts)
	switch {
	case sync.Failed > 0:
		sync.State = SyncStateFailed
	case sync.Accounts > 0:
		sync.State = SyncStateOK
	}
	return sync
}

// compareExpiry ordnet wie "// next to expire" des Dashboards: früheste
// zuerst, bei gleichem Datum nach Name.
func compareExpiry(a, b overviewRow) int {
	return cmp.Or(a.deadline.Expires.Compare(b.deadline.Expires), strings.Compare(a.domain.Name, b.domain.Name))
}

// decimal schreibt einen Betrag in 1/model.AmountScale als Dezimalzahl mit
// Punkt und mindestens zwei Nachkommastellen, ohne Tausendertrennzeichen
// und ohne Rundung, wie money.String, aber für Maschinen.
func decimal(units int64) string {
	frac := strings.TrimRight(fmt.Sprintf("%04d", units%model.AmountScale), "0")
	for len(frac) < 2 {
		frac += "0"
	}
	return strconv.FormatInt(units/model.AmountScale, 10) + "." + frac
}
