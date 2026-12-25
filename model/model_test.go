package model

import (
	"testing"
	"time"
)

func TestDeadlineForCountsStartedDays(t *testing.T) {
	t.Parallel()
	// Arrange
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	expires := now.Add(36 * time.Hour)
	d := Domain{Name: "example-org.test", Expires: &expires}

	// Act
	deadline, ok := DeadlineFor(d, now)

	// Assert
	if !ok || deadline.DaysLeft != 2 || deadline.Domain != "example-org.test" {
		t.Fatalf("deadline = %+v, ok = %v", deadline, ok)
	}
}

func TestDeadlineForExpiredDomainIsNegative(t *testing.T) {
	t.Parallel()
	// Arrange
	now := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	expires := now.Add(-72 * time.Hour)

	// Act
	deadline, ok := DeadlineFor(Domain{Expires: &expires}, now)

	// Assert
	if !ok || deadline.DaysLeft != -3 {
		t.Fatalf("deadline = %+v, ok = %v", deadline, ok)
	}
}

func TestDeadlineForWithoutExpiry(t *testing.T) {
	t.Parallel()
	// Act
	_, ok := DeadlineFor(Domain{Name: "example-org.test"}, time.Now())

	// Assert
	if ok {
		t.Fatal("want no deadline without expiry date")
	}
}

func TestExpiryDatePrefersRDAPOverTheManualDate(t *testing.T) {
	t.Parallel()
	// Arrange
	manual := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	fromRDAP := time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC)
	withRDAP := Domain{Expires: &manual, Source: SourceManual, RDAP: &RDAPInfo{Expires: &fromRDAP}}
	withoutRDAPDate := Domain{Expires: &manual, Source: SourceManual, RDAP: &RDAPInfo{Error: "no RDAP service"}}

	// Act
	got1, src1 := withRDAP.ExpiryDate()
	got2, src2 := withoutRDAPDate.ExpiryDate()

	// Assert
	if !got1.Equal(fromRDAP) || src1 != SourceRDAP {
		t.Errorf("with RDAP = %v, %s", got1, src1)
	}
	if !got2.Equal(manual) || src2 != SourceManual {
		t.Errorf("without RDAP date = %v, %s", got2, src2)
	}
}

func TestExpiryDateKeepsTheRegistrarDateAndNamesAFilledSource(t *testing.T) {
	t.Parallel()
	// Arrange
	fromRegistrar := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	fromRDAP := time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC)
	registrar := Domain{Expires: &fromRegistrar, Source: SourceRegistrar, RDAP: &RDAPInfo{Expires: &fromRDAP}}
	filled := Domain{Expires: &fromRDAP, Source: SourceRegistrar, FilledFrom: map[string]Source{FieldExpires: SourceRDAP}}

	// Act
	got1, src1 := registrar.ExpiryDate()
	got2, src2 := filled.ExpiryDate()

	// Assert
	if !got1.Equal(fromRegistrar) || src1 != SourceRegistrar {
		t.Errorf("registrar = %v, %s", got1, src1)
	}
	if !got2.Equal(fromRDAP) || src2 != SourceRDAP {
		t.Errorf("filled = %v, %s", got2, src2)
	}
}

func TestArchivedFollowsArchivedAt(t *testing.T) {
	t.Parallel()
	// Arrange
	at := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)

	// Act and assert
	if (Domain{}).Archived() {
		t.Error("a domain without archived_at is archived")
	}
	if !(Domain{ArchivedAt: &at}).Archived() {
		t.Error("a domain with archived_at is not archived")
	}
}
