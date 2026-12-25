package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/model"
)

func TestContactsMissingFileIsAnEmptyCache(t *testing.T) {
	t.Parallel()
	// Arrange
	s := NewContactsJSON(t.TempDir())

	// Act
	c, err := s.LoadContacts(context.Background())

	// Assert
	if err != nil || c.SchemaVersion != model.ContactsSchemaVersion || c.Domains == nil || len(c.Domains) != 0 {
		t.Errorf("LoadContacts = %+v, %v", c, err)
	}
}

func TestContactsRoundTrip(t *testing.T) {
	t.Parallel()
	// Arrange
	dir := t.TempDir()
	s := NewContactsJSON(dir)
	at := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	want := model.NewContactCache()
	want.Domains["example-org.test"] = model.ContactRecord{CheckedAt: at, LastSuccess: &at, Nameservers: []string{"ns1.example-net.test"},
		Contacts: []model.Contact{{Role: model.RoleTech, Email: "hostmaster@example-net.test", Redacted: []string{model.ContactPhone}}}}

	// Act
	err := s.SaveContacts(context.Background(), want)
	got, loadErr := s.LoadContacts(context.Background())

	// Assert
	if err != nil || loadErr != nil {
		t.Fatal(err, loadErr)
	}
	rec := got.Domains["example-org.test"]
	if !rec.CheckedAt.Equal(at) || rec.Contacts[0].Email != "hostmaster@example-net.test" || rec.Nameservers[0] != "ns1.example-net.test" {
		t.Errorf("record = %+v", rec)
	}
	if _, err := os.Stat(filepath.Join(dir, ContactsFile)); err != nil {
		t.Errorf("file: %v", err)
	}
}

func TestContactsRejectAnUnknownSchemaVersion(t *testing.T) {
	t.Parallel()
	// Arrange
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ContactsFile), []byte(`{"schema_version": 99, "domains": {}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Act
	_, err := NewContactsJSON(dir).LoadContacts(context.Background())

	// Assert
	if !errors.Is(err, ErrSchemaVersion) {
		t.Errorf("err = %v, want ErrSchemaVersion", err)
	}
}
