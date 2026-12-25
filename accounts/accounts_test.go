package accounts

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/domainhaven/domainhaven/audit"
	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/registrar"
	dhsync "github.com/domainhaven/domainhaven/sync"
)

type stubTrigger struct{ err error }

func (s stubTrigger) Trigger() error { return s.err }

type recordingAudit struct{ events []audit.Event }

func (r *recordingAudit) Emit(_ context.Context, e audit.Event) { r.events = append(r.events, e) }

var ionosSpec = registrar.Spec{Adapter: "ionos", Label: "IONOS", Endpoints: []string{"production"},
	Secrets: []registrar.SecretSpec{{Name: "api_key", Required: true}}}

func newService(t *testing.T, sync SyncTrigger) (*Service, *recordingAudit) {
	t.Helper()
	rec := &recordingAudit{}
	return &Service{
		DataDir: t.TempDir(), ReadFile: os.ReadFile,
		Getenv: func(k string) string {
			if k == "DOMAINHAVEN_IONOS_MAIN_API_KEY_FILE" {
				return "/run/secrets/ionos"
			}
			return ""
		},
		Specs: []registrar.Spec{ionosSpec, registrar.ManualSpec}, Accounts: registrar.NewAccountSet(nil),
		Sync: sync, Audit: rec,
	}, rec
}

func TestSyncStateAfterSaving(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		sync SyncTrigger
		want string
	}{
		"started": {stubTrigger{}, SyncStarted},
		"running": {stubTrigger{err: dhsync.ErrBusy}, SyncRunning},
		"failed":  {stubTrigger{err: errors.New("boom")}, SyncFailed},
		"off":     {nil, SyncOff},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			s, _ := newService(t, c.sync)

			// Act
			res, err := s.Create(context.Background(), Input{ID: "ionos-main", Adapter: "ionos"})

			// Assert
			if err != nil || res.Sync != c.want {
				t.Fatalf("res = %+v, err = %v", res, err)
			}
		})
	}
}

func TestCreateFillsDefaultsAndReportsFileVariants(t *testing.T) {
	t.Parallel()
	// Arrange
	s, rec := newService(t, nil)

	// Act
	res, err := s.Create(context.Background(), Input{ID: " ionos-main ", Adapter: "ionos", Label: "  IONOS   work ", Endpoint: "production"})

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	a := res.Account
	if a.ID != "ionos-main" || a.Label != "IONOS work" || a.Endpoint != "production" || len(a.Secrets) != 1 {
		t.Fatalf("account = %+v", a)
	}
	if sec := a.Secrets[0]; sec.Ref != "DOMAINHAVEN_IONOS_MAIN_API_KEY" || !sec.Set || !sec.Required {
		t.Errorf("secret = %+v", sec)
	}
	if got := s.Accounts.List(); len(got) != 1 || got[0].Endpoint != "" {
		t.Errorf("stored = %+v (the default endpoint is stored empty)", got)
	}
	if len(rec.events) != 1 || rec.events[0].Action != "account.add" || rec.events[0].Outcome != audit.OutcomeSuccess || rec.events[0].Routine {
		t.Errorf("audit = %+v", rec.events)
	}
}

func TestManualAccountHasNoSecrets(t *testing.T) {
	t.Parallel()
	// Arrange
	s, _ := newService(t, nil)

	// Act
	res, err := s.Create(context.Background(), Input{ID: "hetzner", Adapter: "manual", Label: "Hetzner"})

	// Assert
	if err != nil || res.Account.API || len(res.Account.Secrets) != 0 {
		t.Fatalf("res = %+v, err = %v", res.Account, err)
	}
}

func TestFailedChangeIsAudited(t *testing.T) {
	t.Parallel()
	// Arrange
	s, rec := newService(t, nil)

	// Act
	_, err := s.Remove(context.Background(), "nope")

	// Assert
	if !errors.Is(err, ErrNotFound) || len(rec.events) != 1 || rec.events[0].Outcome != audit.OutcomeFailure {
		t.Fatalf("err = %v, audit = %+v", err, rec.events)
	}
}

func TestValidationErrorsAreAllReported(t *testing.T) {
	t.Parallel()
	// Arrange
	s, _ := newService(t, nil)

	// Act
	_, err := s.Create(context.Background(), Input{ID: "-bad", Adapter: "ionos", Endpoint: "sandbox", Secrets: map[string]string{"api_key": "x"}})

	// Assert
	got := map[string]bool{}
	for _, v := range ValidationErrors(err) {
		got[v.Field] = true
	}
	if !got["id"] || !got["endpoint"] || !got["secrets.api_key"] {
		t.Errorf("fields = %v, err = %v", got, err)
	}
}

func TestDetectedAccountsSurviveASaveAndCanBeAdopted(t *testing.T) {
	t.Parallel()
	// Arrange
	s, _ := newService(t, nil)
	detected := model.RegistrarAccount{ID: "ionos-main", Adapter: "ionos", Origin: model.OriginDetected,
		Secrets: map[string]string{"api_key": "DOMAINHAVEN_IONOS_MAIN_API_KEY"}}
	detection := registrar.Detection{Sets: []registrar.CredentialSet{{Account: detected}}}
	s.Merge = func(c []model.RegistrarAccount) []model.RegistrarAccount { return detection.Merge(c).Accounts }
	s.Accounts.Set(s.Merge(nil))

	// Act
	_, errManual := s.Create(context.Background(), Input{ID: "hetzner", Adapter: "manual"})
	afterManual := s.List(context.Background())
	_, errUpdate := s.Update(context.Background(), "ionos-main", Input{Adapter: "ionos"})
	_, errAdopt := s.Create(context.Background(), Input{ID: "ionos-main", Adapter: "ionos", Label: "IONOS",
		Secrets: map[string]string{"api_key": "DOMAINHAVEN_IONOS_MAIN_API_KEY"}})
	afterAdopt := s.List(context.Background())

	// Assert
	if errManual != nil || len(afterManual.Accounts) != 2 || afterManual.Accounts[1].Origin != "detected" {
		t.Fatalf("after manual: %+v, err = %v", afterManual.Accounts, errManual)
	}
	if !errors.Is(errUpdate, ErrNotFound) {
		t.Errorf("a detected account must not be changed in place: err = %v", errUpdate)
	}
	if errAdopt != nil || len(afterAdopt.Accounts) != 2 {
		t.Fatalf("after adopt: %+v, err = %v", afterAdopt.Accounts, errAdopt)
	}
	for _, a := range afterAdopt.Accounts {
		if a.Origin != "config" {
			t.Errorf("%s: origin = %s, want config", a.ID, a.Origin)
		}
	}
}

func TestSecretsMustBelongToTheAdapter(t *testing.T) {
	t.Parallel()
	// Arrange
	s, _ := newService(t, nil)
	legacy := model.RegistrarAccount{ID: "ionos-main", Adapter: "ionos",
		Secrets: map[string]string{"api_key": "DOMAINHAVEN_LEGACY_KEY"}}
	s.Accounts.Set([]model.RegistrarAccount{legacy})
	if err := os.WriteFile(s.DataDir+"/config.json", []byte(`{"accounts":[{"id":"ionos-main","adapter":"ionos","secrets":{"api_key":"DOMAINHAVEN_LEGACY_KEY"}}]}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Act
	_, errForeign := s.Create(context.Background(), Input{ID: "ionos-work", Adapter: "ionos",
		Secrets: map[string]string{"api_key": "DOMAINHAVEN_INWX_MAIN_PASSWORD"}})
	_, errOwn := s.Create(context.Background(), Input{ID: "ionos-work", Adapter: "ionos",
		Secrets: map[string]string{"api_key": "DOMAINHAVEN_IONOS_SHARED_API_KEY"}})
	_, errKept := s.Update(context.Background(), "ionos-main", Input{Adapter: "ionos", Label: "IONOS",
		Secrets: map[string]string{"api_key": "DOMAINHAVEN_LEGACY_KEY"}})

	// Assert
	if fields := ValidationErrors(errForeign); len(fields) != 1 || fields[0].Field != "secrets.api_key" {
		t.Errorf("foreign variable: err = %v", errForeign)
	}
	if errOwn != nil {
		t.Errorf("own variable: err = %v", errOwn)
	}
	if errKept != nil {
		t.Errorf("unchanged variable from config.json: err = %v", errKept)
	}
}

func TestSecretsMustNotUseAccountSettingNames(t *testing.T) {
	for _, ref := range []string{"DOMAINHAVEN_IONOS_WORK_LABEL", "DOMAINHAVEN_IONOS_WORK_ENDPOINT"} {
		t.Run(ref, func(t *testing.T) {
			// Arrange
			s, _ := newService(t, nil)

			// Act
			_, err := s.Create(context.Background(), Input{ID: "ionos-work", Adapter: "ionos",
				Secrets: map[string]string{"api_key": ref}})

			// Assert
			if fields := ValidationErrors(err); len(fields) != 1 || fields[0].Field != "secrets.api_key" {
				t.Fatalf("err = %v", err)
			}
		})
	}
}
