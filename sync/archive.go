package sync

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/domainhaven/domainhaven/audit"
	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/registrar"
)

// ErrDomainNotFound meldet einen Namen, der nicht im Bestand steht.
var ErrDomainNotFound = errors.New("domain not found")

// Archiver archiviert Domains und stellt sie wieder her. Das ändert nur
// domains.json und die Seiten von DomainHaven.
type Archiver struct {
	Repo *Repo
	// Accounts sind die konfigurierten Konten; RemoveAccountDomains entfernt
	// nur Domains eines Kontos, das nicht darunter ist
	Accounts registrar.AccountLister
	Audit    audit.Emitter
	Now      func() time.Time
}

// ArchiveResult ist der Stand einer Domain nach dem Archivieren oder
// Wiederherstellen; Records zählt ihre Datensätze.
type ArchiveResult struct {
	Domain     string     `json:"domain"`
	Archived   bool       `json:"archived"`
	ArchivedAt *time.Time `json:"archived_at,omitempty"`
	Records    int        `json:"records"`
}

// SetArchived archiviert alle Datensätze von name (Punycode) oder stellt
// sie wieder her. Ein schon archivierter Datensatz behält seinen
// Zeitpunkt, damit ein zweiter Klick nichts verschiebt.
func (a *Archiver) SetArchived(ctx context.Context, name string, archived bool) (ArchiveResult, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	now := a.now()
	res := ArchiveResult{Domain: name, Archived: archived}
	_, err := a.Repo.Update(ctx, func(ds *model.Dataset) error {
		for i := range ds.Domains {
			d := &ds.Domains[i]
			if d.Name != name {
				continue
			}
			res.Records++
			switch {
			case !archived:
				d.ArchivedAt, d.LostAt = nil, nil
			case d.ArchivedAt == nil:
				at := now
				d.ArchivedAt = &at
			}
			if d.ArchivedAt != nil && (res.ArchivedAt == nil || d.ArchivedAt.Before(*res.ArchivedAt)) {
				res.ArchivedAt = d.ArchivedAt
			}
		}
		if res.Records == 0 {
			return ErrDomainNotFound
		}
		return nil
	})

	action := "domain.restore"
	if archived {
		action = "domain.archive"
	}
	outcome, detail := audit.OutcomeSuccess, map[string]any{"domain": name, "records": res.Records}
	if err != nil {
		outcome = audit.OutcomeFailure
		detail["error"] = err.Error()
	}
	if a.Audit != nil {
		a.Audit.Emit(ctx, audit.Event{Time: now, Action: action, Outcome: outcome, Detail: detail})
	}
	if err != nil {
		return ArchiveResult{}, err
	}
	return res, nil
}

func (a *Archiver) now() time.Time {
	if a.Now != nil {
		return a.Now().UTC()
	}
	return time.Now().UTC()
}

// ErrAccountNotFound meldet ein Konto, von dem nichts im Bestand steht.
var ErrAccountNotFound = errors.New("account not found")

// ErrAccountConfigured meldet ein Konto, das noch konfiguriert ist: seine
// Domains holt der nächste Sync wieder, entfernen hätte keinen Bestand.
var ErrAccountConfigured = errors.New("account is still configured")

// AccountDomainsResult ist das Ergebnis von RemoveAccountDomains; Domains
// zählt die entfernten Datensätze.
type AccountDomainsResult struct {
	Account string `json:"account"`
	Domains int    `json:"domains"`
}

// RemoveAccountDomains entfernt die Registrar-Domains eines Kontos, das
// nicht mehr konfiguriert ist, und seinen Status aus domains.json. Das ist
// der bewusste Schritt, den der Sync nie von selbst macht. Preis- und
// Änderungsverlauf bleiben stehen; fügt der Benutzer das Konto wieder
// hinzu, holt der nächste Sync seine Domains neu.
func (a *Archiver) RemoveAccountDomains(ctx context.Context, id string) (AccountDomainsResult, error) {
	now := a.now()
	res := AccountDomainsResult{Account: id}
	_, err := a.Repo.Update(ctx, func(ds *model.Dataset) error {
		if a.configured(id) {
			return ErrAccountConfigured
		}
		statuses := len(ds.Accounts)
		ds.Accounts = slices.DeleteFunc(ds.Accounts, func(st model.AccountStatus) bool { return st.ID == id })
		before := len(ds.Domains)
		ds.Domains = slices.DeleteFunc(ds.Domains, func(d model.Domain) bool {
			return d.Source == model.SourceRegistrar && d.Account == id
		})
		res.Domains = before - len(ds.Domains)
		if res.Domains == 0 && statuses == len(ds.Accounts) {
			return ErrAccountNotFound
		}
		return nil
	})

	outcome, detail := audit.OutcomeSuccess, map[string]any{"domains": res.Domains}
	if err != nil {
		outcome = audit.OutcomeFailure
		detail["error"] = err.Error()
	}
	if a.Audit != nil {
		a.Audit.Emit(ctx, audit.Event{Time: now, Action: "account.domains.remove", Outcome: outcome, Account: id, Detail: detail})
	}
	if err != nil {
		return AccountDomainsResult{}, err
	}
	return res, nil
}

func (a *Archiver) configured(id string) bool {
	if a.Accounts == nil {
		return false
	}
	return slices.ContainsFunc(a.Accounts.List(), func(acc model.RegistrarAccount) bool { return acc.ID == id })
}
