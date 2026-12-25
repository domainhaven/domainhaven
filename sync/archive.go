package sync

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/domainhaven/domainhaven/audit"
	"github.com/domainhaven/domainhaven/model"
)

// ErrDomainNotFound meldet einen Namen, der nicht im Bestand steht.
var ErrDomainNotFound = errors.New("domain not found")

// Archiver archiviert Domains und stellt sie wieder her. Das ändert nur
// domains.json und die Seiten von DomainHaven.
type Archiver struct {
	Repo  *Repo
	Audit audit.Emitter
	Now   func() time.Time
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
