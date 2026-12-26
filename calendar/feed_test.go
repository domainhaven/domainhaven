package calendar

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/model"
)

var stamp = time.Date(2026, 12, 4, 10, 15, 30, 0, time.UTC)

func at(s string) *time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return &t
}

func yes() *bool { v := true; return &v }

// events teilt den entfalteten Feed in die Termine.
func events(t *testing.T, feed []byte) []string {
	t.Helper()
	s := unfold(string(feed))
	var out []string
	for _, part := range strings.Split(s, "BEGIN:VEVENT\r\n")[1:] {
		end := strings.Index(part, "END:VEVENT\r\n")
		if end < 0 {
			t.Fatalf("event without END: %q", part)
		}
		out = append(out, part[:end])
	}
	return out
}

func TestBuildWritesAValidCalendarFrame(t *testing.T) {
	t.Parallel()
	// Act
	feed := string(Build(nil, Options{Now: stamp}))

	// Assert
	if !strings.HasPrefix(feed, "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:"+ProdID+"\r\n") {
		t.Errorf("feed starts with %q", feed[:min(len(feed), 80)])
	}
	if !strings.HasSuffix(feed, "END:VCALENDAR\r\n") {
		t.Errorf("feed does not end with END:VCALENDAR")
	}
	if strings.Contains(strings.ReplaceAll(feed, "\r\n", ""), "\n") {
		t.Error("feed contains a bare LF")
	}
	for _, want := range []string{"METHOD:PUBLISH\r\n", "CALSCALE:GREGORIAN\r\n", "X-WR-CALNAME:DomainHaven: expiry dates\r\n", "REFRESH-INTERVAL;VALUE=DURATION:PT6H\r\n"} {
		if !strings.Contains(feed, want) {
			t.Errorf("feed lacks %q", want)
		}
	}
	if strings.Contains(feed, "BEGIN:VEVENT") {
		t.Error("empty portfolio has events")
	}
	// Ein VCALENDAR ohne Komponente wäre ungültig (RFC 5545 3.6)
	if !strings.Contains(feed, "BEGIN:VTIMEZONE\r\nTZID:Etc/UTC\r\n") {
		t.Error("empty calendar has no component")
	}
}

func TestBuildHasNoVersionInformation(t *testing.T) {
	t.Parallel()
	feed := string(Build([]model.Domain{{Name: "example-com.test", Expires: at("2027-01-15T12:00:00Z"), Source: model.SourceRegistrar}}, Options{Now: stamp}))
	for _, bad := range []string{"dev", "edge", "0.1", "commit"} {
		if strings.Contains(strings.ToLower(feed), bad) {
			t.Errorf("feed contains %q:\n%s", bad, feed)
		}
	}
}

func TestBuildWritesOneAllDayEventPerActiveDomain(t *testing.T) {
	t.Parallel()
	// Arrange
	domains := []model.Domain{
		{Name: "later.example", Account: "inwx-main", Source: model.SourceRegistrar, Expires: at("2027-06-01T00:00:00Z"), AutoRenew: yes()},
		{Name: "soon.example", Source: model.SourceManual, Expires: at("2027-01-15T23:30:00Z")},
		{Name: "gone.example", Source: model.SourceManual, Expires: at("2027-02-01T00:00:00Z"), ArchivedAt: at("2026-11-01T00:00:00Z")},
		{Name: "unknown.example", Source: model.SourceManual},
	}

	// Act
	got := events(t, Build(domains, Options{Now: stamp}))

	// Assert
	if len(got) != 2 {
		t.Fatalf("got %d events, want 2:\n%v", len(got), got)
	}
	first := got[0]
	for _, want := range []string{
		"UID:expiry-soon.example@domainhaven\r\n",
		"DTSTAMP:20261204T101530Z\r\n",
		"DTSTART;VALUE=DATE:20270115\r\n",
		"DTEND;VALUE=DATE:20270116\r\n",
		"SUMMARY:soon.example expires\r\n",
		`DESCRIPTION:Expiry date: 15 Jan 2027. Entered by hand. Renew it at the registrar\, or archive it in DomainHaven if you let it go.` + "\r\n",
		"TRANSP:TRANSPARENT\r\n",
	} {
		if !strings.Contains(first, want) {
			t.Errorf("first event lacks %q:\n%s", want, first)
		}
	}
	if !strings.Contains(got[1], "UID:expiry-later.example@domainhaven\r\n") ||
		!strings.Contains(got[1], "Registrar account: inwx-main. Auto-renew is on.") {
		t.Errorf("second event:\n%s", got[1])
	}
}

func TestBuildKeepsTheUIDWhenTheExpiryDateChanges(t *testing.T) {
	t.Parallel()
	// Arrange
	before := []model.Domain{{Name: "example-com.test", Source: model.SourceRegistrar, Expires: at("2027-01-15T00:00:00Z")}}
	after := []model.Domain{{Name: "example-com.test", Source: model.SourceRegistrar, Expires: at("2028-01-15T00:00:00Z")}}

	// Act
	a := events(t, Build(before, Options{Now: stamp}))[0]
	b := events(t, Build(after, Options{Now: stamp}))[0]

	// Assert
	uid := "UID:expiry-example-com.test@domainhaven\r\n"
	if !strings.Contains(a, uid) || !strings.Contains(b, uid) {
		t.Errorf("UID differs:\n%s\n%s", a, b)
	}
	if !strings.Contains(b, "DTSTART;VALUE=DATE:20280115") {
		t.Errorf("new date missing:\n%s", b)
	}
}

func TestBuildTakesTheEarliestExpiryPerName(t *testing.T) {
	t.Parallel()
	domains := []model.Domain{
		{Name: "example-com.test", Account: "a", Source: model.SourceRegistrar, Expires: at("2027-03-01T00:00:00Z")},
		{Name: "example-com.test", Account: "b", Source: model.SourceRegistrar, Expires: at("2027-02-01T00:00:00Z")},
	}
	got := events(t, Build(domains, Options{Now: stamp}))
	if len(got) != 1 || !strings.Contains(got[0], "DTSTART;VALUE=DATE:20270201") || !strings.Contains(got[0], "Registrar account: b.") {
		t.Errorf("got %v", got)
	}
}

func TestBuildShowsUnicodeNamesAndKeepsPunycodeInTheUID(t *testing.T) {
	t.Parallel()
	domains := []model.Domain{{Name: "xn--bcher-kva.example", Source: model.SourceManual, Expires: at("2027-01-15T00:00:00Z")}}
	got := events(t, Build(domains, Options{Now: stamp}))[0]
	if !strings.Contains(got, "SUMMARY:bücher.example expires\r\n") || !strings.Contains(got, "UID:expiry-xn--bcher-kva.example@domainhaven\r\n") {
		t.Errorf("event:\n%s", got)
	}
}

func TestBuildAddsAnAlarmPerReminderDayAt9(t *testing.T) {
	t.Parallel()
	// Arrange
	domains := []model.Domain{{Name: "example-com.test", Source: model.SourceManual, Expires: at("2027-01-15T00:00:00Z")}}

	// Act
	got := events(t, Build(domains, Options{Days: []int{30, 1, 0}, Now: stamp}))[0]

	// Assert
	if n := strings.Count(got, "BEGIN:VALARM\r\nACTION:DISPLAY\r\n"); n != 3 {
		t.Errorf("got %d alarms, want 3:\n%s", n, got)
	}
	for _, want := range []string{
		"DESCRIPTION:example-com.test expires in 30 days\r\nTRIGGER:-P29DT15H\r\n",
		"DESCRIPTION:example-com.test expires tomorrow\r\nTRIGGER:-P0DT15H\r\n",
		"DESCRIPTION:example-com.test expires today\r\nTRIGGER:PT9H\r\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("event lacks %q:\n%s", want, got)
		}
	}
}

func TestBuildWithoutReminderDaysHasNoAlarms(t *testing.T) {
	t.Parallel()
	domains := []model.Domain{{Name: "example-com.test", Source: model.SourceManual, Expires: at("2027-01-15T00:00:00Z")}}
	if got := string(Build(domains, Options{Days: []int{}, Now: stamp})); strings.Contains(got, "VALARM") {
		t.Errorf("feed has alarms:\n%s", got)
	}
}

func TestBuildLinksTheDetailPageWithABaseURL(t *testing.T) {
	t.Parallel()
	domains := []model.Domain{{Name: "example-com.test", Source: model.SourceManual, Expires: at("2027-01-15T00:00:00Z")}}

	with := events(t, Build(domains, Options{BaseURL: "https://dh.portfolio.test/app/", Now: stamp}))[0]
	without := events(t, Build(domains, Options{Now: stamp}))[0]

	if !strings.Contains(with, "URL:https://dh.portfolio.test/app/?page=domain-example-com.test\r\n") {
		t.Errorf("event lacks link:\n%s", with)
	}
	if strings.Contains(without, "URL:") {
		t.Errorf("event without base URL has a link:\n%s", without)
	}
}

func TestBuildIsStableForTheSamePortfolio(t *testing.T) {
	t.Parallel()
	domains := []model.Domain{
		{Name: "b.example", Source: model.SourceManual, Expires: at("2027-01-15T00:00:00Z")},
		{Name: "a.example", Source: model.SourceManual, Expires: at("2027-01-15T00:00:00Z")},
		{Name: "c.example", Source: model.SourceManual, Expires: at("2026-01-15T00:00:00Z")},
	}
	first := Build(domains, Options{Now: stamp})
	for range 5 {
		if !bytes.Equal(Build(domains, Options{Now: stamp}), first) {
			t.Fatal("feed differs between runs")
		}
	}
	got := events(t, first)
	for i, name := range []string{"c.example", "a.example", "b.example"} {
		if !strings.Contains(got[i], "UID:expiry-"+name+"@") {
			t.Errorf("event %d is not %s", i, name)
		}
	}
}

func TestTrigger(t *testing.T) {
	t.Parallel()
	tests := map[int]string{0: "PT9H", -3: "PT9H", 1: "-P0DT15H", 7: "-P6DT15H", 30: "-P29DT15H"}
	for d, want := range tests {
		if got := trigger(d); got != want {
			t.Errorf("trigger(%d) = %q, want %q", d, got, want)
		}
	}
}
