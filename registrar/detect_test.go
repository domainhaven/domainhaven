package registrar_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/registrar"
)

const prefix = "DOMAINHAVEN_"

// detectRegistry bildet die Secrets der echten Adapter nach, ohne sie zu
// importieren.
func detectRegistry(t *testing.T) *registrar.Registry {
	t.Helper()
	r := registrar.NewRegistry()
	f := func(context.Context, model.RegistrarAccount, registrar.Deps) (registrar.Reader, error) {
		return nil, nil
	}
	adapters := map[string]registrar.Credentials{
		"inwx":     {Required: []string{"user", "password"}, Optional: []string{"totp_secret"}},
		"ionos":    {Required: []string{"api_key"}},
		"ovhcloud": {Required: []string{"application_key", "application_secret", "consumer_key"}},
	}
	for name, c := range adapters {
		if err := r.Register(name, f); err != nil {
			t.Fatal(err)
		}
		if err := r.SetCredentials(name, c); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

func TestDetectBuildsCompleteAccountFromPlainAndFileVariables(t *testing.T) {
	// Arrange
	environ := []string{
		"DOMAINHAVEN_INWX_MAIN_USER=test-user",
		"DOMAINHAVEN_INWX_MAIN_PASSWORD_FILE=/run/secrets/test",
		"DOMAINHAVEN_INWX_MAIN_TOTP_SECRET=test-seed",
	}

	// Act
	d := detectRegistry(t).Detect(prefix, environ)

	// Assert
	if len(d.Sets) != 1 {
		t.Fatalf("sets = %+v", d.Sets)
	}
	set := d.Sets[0]
	a := set.Account
	if a.ID != "inwx-main" || a.Adapter != "inwx" || a.Origin != model.OriginDetected || !set.Complete() {
		t.Fatalf("set = %+v", set)
	}
	want := map[string]string{
		"user":        "DOMAINHAVEN_INWX_MAIN_USER",
		"password":    "DOMAINHAVEN_INWX_MAIN_PASSWORD",
		"totp_secret": "DOMAINHAVEN_INWX_MAIN_TOTP_SECRET",
	}
	if fmt.Sprint(a.Secrets) != fmt.Sprint(want) {
		t.Errorf("secrets = %v, want %v", a.Secrets, want)
	}
}

func TestDetectUsesAdapterAsIDWithoutAccountName(t *testing.T) {
	// Act
	d := detectRegistry(t).Detect(prefix, []string{"DOMAINHAVEN_IONOS_API_KEY=test-prefix.test-secret"})

	// Assert
	if len(d.Sets) != 1 || d.Sets[0].Account.ID != "ionos" || d.Sets[0].Account.Secrets["api_key"] != "DOMAINHAVEN_IONOS_API_KEY" {
		t.Fatalf("sets = %+v", d.Sets)
	}
}

func TestDetectReportsMissingRequiredSecretsAndKeepsTheirReference(t *testing.T) {
	// Act
	d := detectRegistry(t).Detect(prefix, []string{"DOMAINHAVEN_INWX_SHOP_EU_USER=test-user"})

	// Assert
	if len(d.Sets) != 1 {
		t.Fatalf("sets = %+v", d.Sets)
	}
	set := d.Sets[0]
	if set.Account.ID != "inwx-shop-eu" || set.Complete() || !slices.Equal(set.Missing, []string{"DOMAINHAVEN_INWX_SHOP_EU_PASSWORD"}) {
		t.Fatalf("set = %+v", set)
	}
	if set.Account.Secrets["password"] != "DOMAINHAVEN_INWX_SHOP_EU_PASSWORD" {
		t.Errorf("missing secret is not referenced: %v", set.Account.Secrets)
	}
	if _, ok := set.Account.Secrets["totp_secret"]; ok {
		t.Errorf("unset optional secret is referenced: %v", set.Account.Secrets)
	}
}

func TestDetectMatchesTheLongestSecretName(t *testing.T) {
	// Arrange
	environ := []string{
		"DOMAINHAVEN_OVHCLOUD_MAIN_APPLICATION_KEY=test-ak",
		"DOMAINHAVEN_OVHCLOUD_MAIN_APPLICATION_SECRET=test-as",
		"DOMAINHAVEN_OVHCLOUD_MAIN_CONSUMER_KEY=test-ck",
		"DOMAINHAVEN_OVHCLOUD_MAIN_ENDPOINT=ca",
	}

	// Act
	d := detectRegistry(t).Detect(prefix, environ)

	// Assert
	if len(d.Sets) != 1 || !d.Sets[0].Complete() || d.Sets[0].Account.ID != "ovhcloud-main" || d.Sets[0].Account.Endpoint != "ca" {
		t.Fatalf("sets = %+v", d.Sets)
	}
}

func TestDetectIgnoresUnsetUnrelatedAndUnknownVariables(t *testing.T) {
	// Arrange
	environ := []string{
		"PATH=/usr/bin",
		"DOMAINHAVEN_AUTH_USER=test-admin",
		"DOMAINHAVEN_LOG_LEVEL=debug",
		"DOMAINHAVEN_INWX_EMPTY_USER=",
		"DOMAINHAVEN_INWX_BLANK_PASSWORD_FILE=  ",
		"DOMAINHAVEN_INWX_MAIN_PASWORD=test-typo",
		"DOMAINHAVEN_INWX_LONELY_ENDPOINT=ote",
		"DOMAINHAVEN_INWX_MAIN_ENDPOINT_FILE=/run/secrets/test",
	}

	// Act
	d := detectRegistry(t).Detect(prefix, environ)

	// Assert
	if len(d.Sets) != 0 {
		t.Errorf("sets = %+v", d.Sets)
	}
	want := []string{"DOMAINHAVEN_INWX_LONELY_ENDPOINT", "DOMAINHAVEN_INWX_MAIN_ENDPOINT_FILE", "DOMAINHAVEN_INWX_MAIN_PASWORD"}
	if !slices.Equal(d.Ignored, want) {
		t.Errorf("ignored = %v, want %v", d.Ignored, want)
	}
}

func TestDetectionHoldsNoValues(t *testing.T) {
	// Act
	d := detectRegistry(t).Detect(prefix, []string{"DOMAINHAVEN_INWX_MAIN_USER=test-user-value", "DOMAINHAVEN_INWX_MAIN_PASWORD=test-typo-value"})

	// Assert
	if out := fmt.Sprintf("%+v", d); strings.Contains(out, "test-user-value") || strings.Contains(out, "test-typo-value") {
		t.Errorf("detection holds a value: %s", out)
	}
}

func TestMergePutsConfigFirstAndSkipsSetsItAlreadyCovers(t *testing.T) {
	// Arrange
	d := detectRegistry(t).Detect(prefix, []string{
		"DOMAINHAVEN_INWX_MAIN_USER=test-user",
		"DOMAINHAVEN_INWX_MAIN_PASSWORD=test-password",
		"DOMAINHAVEN_IONOS_SHOP_API_KEY=test-key",
		"DOMAINHAVEN_OVHCLOUD_APPLICATION_KEY=test-ak",
		"DOMAINHAVEN_INWX_CUSTOM_PW=test-custom",
		"DOMAINHAVEN_INWX_TYPO_PASWORD=test-typo",
	})
	configured := []model.RegistrarAccount{
		{ID: "inwx", Adapter: "inwx", Origin: model.OriginConfig, Secrets: map[string]string{
			"user": "DOMAINHAVEN_INWX_MAIN_USER", "password": "DOMAINHAVEN_INWX_CUSTOM_PW",
		}},
		{ID: "ovhcloud", Adapter: "ovhcloud", Origin: model.OriginConfig},
	}

	// Act
	m := d.Merge(configured)

	// Assert
	var ids []string
	for _, a := range m.Accounts {
		ids = append(ids, a.ID+"/"+string(a.Origin))
	}
	if want := []string{"inwx/config", "ovhcloud/config", "ionos-shop/detected"}; !slices.Equal(ids, want) {
		t.Errorf("accounts = %v, want %v", ids, want)
	}
	if len(m.Skipped) != 2 || m.Skipped[0].Set.Account.ID != "inwx-main" || m.Skipped[0].ConfigID != "inwx" ||
		m.Skipped[1].Set.Account.ID != "ovhcloud" || m.Skipped[1].ConfigID != "ovhcloud" {
		t.Errorf("skipped = %+v", m.Skipped)
	}
	if want := []string{"DOMAINHAVEN_INWX_TYPO_PASWORD"}; !slices.Equal(m.Unrecognised, want) {
		t.Errorf("unrecognised = %v, want %v", m.Unrecognised, want)
	}
}

func TestSetCredentialsNeedsRegisteredAdapterAndRequiredSecret(t *testing.T) {
	// Arrange
	r := registrar.NewRegistry()
	f := func(context.Context, model.RegistrarAccount, registrar.Deps) (registrar.Reader, error) {
		return nil, nil
	}
	if err := r.Register("demo", f); err != nil {
		t.Fatal(err)
	}

	// Act
	unknownErr := r.SetCredentials("other", registrar.Credentials{Required: []string{"key"}})
	emptyErr := r.SetCredentials("demo", registrar.Credentials{})

	// Assert
	if unknownErr == nil || emptyErr == nil {
		t.Errorf("errors = %v, %v", unknownErr, emptyErr)
	}
}
