package registrar_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/registrar"
)

func TestDetectReadsAccountLabels(t *testing.T) {
	tests := []struct {
		name    string
		environ []string
		id      string
		label   string
	}{
		{name: "label of an API account",
			environ: []string{"DOMAINHAVEN_IONOS_MAIN_API_KEY=x", "DOMAINHAVEN_IONOS_MAIN_LABEL=  IONOS   private "},
			id:      "ionos-main", label: "IONOS private"},
		{name: "account without an API from its label",
			environ: []string{"DOMAINHAVEN_MANUAL_HETZNER_LABEL=Hetzner"}, id: "manual-hetzner", label: "Hetzner"},
		{name: "account without an API and without a name",
			environ: []string{"DOMAINHAVEN_MANUAL_LABEL=Other"}, id: "manual", label: "Other"},
		{name: "blank label counts as unset",
			environ: []string{"DOMAINHAVEN_IONOS_MAIN_API_KEY=x", "DOMAINHAVEN_IONOS_MAIN_LABEL=  "}, id: "ionos-main"},
		{name: "label as long as allowed",
			environ: []string{"DOMAINHAVEN_MANUAL_LABEL=" + strings.Repeat("ü", registrar.MaxLabelLength)},
			id:      "manual", label: strings.Repeat("ü", registrar.MaxLabelLength)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			r := detectRegistry(t)

			// Act
			d := r.Detect(prefix, tt.environ)

			// Assert
			if len(d.Sets) != 1 || len(d.Invalid) != 0 || len(d.Unknown) != 0 || len(d.Ignored) != 0 {
				t.Fatalf("Detect = %+v, want one set", d)
			}
			a := d.Sets[0].Account
			if a.ID != tt.id || a.Label != tt.label || a.Origin != model.OriginDetected || !d.Sets[0].Complete() {
				t.Fatalf("account = %+v, want id %q and label %q", a, tt.id, tt.label)
			}
		})
	}
}

func TestDetectRejectsInvalidLabels(t *testing.T) {
	for name, value := range map[string]string{
		"too long":          strings.Repeat("a", registrar.MaxLabelLength+1),
		"control character": "a\x07b",
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			r := detectRegistry(t)

			// Act
			d := r.Detect(prefix, []string{"DOMAINHAVEN_MANUAL_LABEL=" + value})

			// Assert
			if len(d.Invalid) != 1 || !strings.Contains(d.Invalid[0].Error(), "DOMAINHAVEN_MANUAL_LABEL") || len(d.Sets) != 0 {
				t.Fatalf("Detect = %+v, want one error naming the variable", d)
			}
		})
	}
}

func TestDetectIgnoresLabelVariablesWithoutAnAccount(t *testing.T) {
	// Arrange
	r := detectRegistry(t)
	environ := []string{"DOMAINHAVEN_IONOS_MAIN_LABEL=IONOS", "DOMAINHAVEN_MANUAL_ENDPOINT=eu",
		"DOMAINHAVEN_MANUAL_LABEL_FILE=/run/secrets/label", "DOMAINHAVEN_MANUAL_HETZNER_LABLE=Hetzner"}

	// Act
	d := r.Detect(prefix, environ)

	// Assert
	want := slices.Sorted(slices.Values([]string{"DOMAINHAVEN_IONOS_MAIN_LABEL", "DOMAINHAVEN_MANUAL_ENDPOINT",
		"DOMAINHAVEN_MANUAL_LABEL_FILE", "DOMAINHAVEN_MANUAL_HETZNER_LABLE"}))
	if len(d.Sets) != 0 || !slices.Equal(d.Ignored, want) {
		t.Fatalf("Detect = %+v, want %v ignored", d, want)
	}
	if got := r.Candidates(prefix, "DOMAINHAVEN_MANUAL_HETZNER_LABLE"); !slices.Contains(got, "DOMAINHAVEN_MANUAL_HETZNER_LABEL") {
		t.Errorf("Candidates lacks the label: %v", got)
	}
}

func TestConfigAccountWinsOverDetectedManualAccount(t *testing.T) {
	// Arrange
	d := detectRegistry(t).Detect(prefix, []string{"DOMAINHAVEN_MANUAL_HETZNER_LABEL=From environment"})
	configured := []model.RegistrarAccount{{ID: "manual-hetzner", Adapter: registrar.AdapterManual, Label: "From file"}}

	// Act
	m := d.Merge(configured)

	// Assert
	if len(m.Accounts) != 1 || m.Accounts[0].Label != "From file" || len(m.Skipped) != 1 {
		t.Fatalf("Merge = %+v, want the account of config.json only", m)
	}
}
