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
	// Accounts sind die konfigurierten Konten; ihre Domains archiviert
	// ArchiveAccount nicht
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

// ErrAccountConfigured meldet ein Konto, das noch konfiguriert ist: seine
// Domains holt der Sync, sie lassen sich nicht alle auf einmal archivieren.
var ErrAccountConfigured = errors.New("account is still configured")

// ErrNoUnconfiguredAccount meldet eine ID, unter der kein nicht mehr
// konfiguriertes Konto mit Domains steht.
var ErrNoUnconfiguredAccount = errors.New("no unconfigured account with domains under this id")

// AccountArchiveResult zählt die Datensätze, die ArchiveAccount archiviert hat.
type AccountArchiveResult struct {
	Account string `json:"account"`
	Domains int    `json:"domains"`
}

// ArchiveAccount archiviert alle aktiven Domains eines Kontos, das nicht mehr
// konfiguriert ist, und entfernt seinen Status. Sie gelten als vom Benutzer
// archiviert (ohne LostAt) und kommen auch nicht von selbst zurück, wenn das
// Konto wieder eingerichtet wird.
func (a *Archiver) ArchiveAccount(ctx context.Context, id string) (AccountArchiveResult, error) {
	now := a.now()
	res := AccountArchiveResult{Account: id}
	_, err := a.Repo.Update(ctx, func(ds *model.Dataset) error {
		// Die Konfiguration gilt, auch wenn der letzte Sync sie noch nicht kennt
		if a.Accounts != nil && slices.ContainsFunc(a.Accounts.List(), func(c model.RegistrarAccount) bool { return c.ID == id }) {
			return ErrAccountConfigured
		}
		i := slices.IndexFunc(ds.Accounts, func(st model.AccountStatus) bool { return st.ID == id && st.NotConfigured })
		if i < 0 {
			return ErrNoUnconfiguredAccount
		}
		ds.Accounts = slices.Delete(ds.Accounts, i, i+1)
		for j := range ds.Domains {
			d := &ds.Domains[j]
			if d.Source != model.SourceRegistrar || d.Account != id || d.Archived() {
				continue
			}
			at := now
			d.ArchivedAt = &at
			res.Domains++
		}
		return nil
	})

	event := audit.Event{Time: now, Action: "account.archive", Outcome: audit.OutcomeSuccess, Account: id, Detail: map[string]any{"domains": res.Domains}}
	if err != nil {
		event.Outcome = audit.OutcomeFailure
		event.Detail["error"] = err.Error()
	}
	if a.Audit != nil {
		a.Audit.Emit(ctx, event)
	}
	if err != nil {
		return AccountArchiveResult{}, err
	}
	return res, nil
}

func (a *Archiver) now() time.Time {
	if a.Now != nil {
		return a.Now().UTC()
	}
	return time.Now().UTC()
}
