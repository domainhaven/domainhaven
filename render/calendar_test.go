package render

import (
	"encoding/json"
	"html"
	"regexp"
	"strings"
	"testing"

	"github.com/domainhaven/domainhaven/model"
)

var calendarAttr = regexp.MustCompile(`data-dh-calendar="([^"]*)"`)

func TestDeadlinesOfferTheCalendarLinkAboveTheList(t *testing.T) {
	t.Parallel()
	for name, ds := range map[string]model.Dataset{"with domains": sampleDataset(), "empty": model.NewDataset()} {
		t.Run(name, func(t *testing.T) {
			// Act
			page := string(Pages(ds, fixedNow)[PageDeadlines])

			// Assert
			section := strings.Index(page, `<h2 class="dh-label" id="calendar">// calendar</h2>`)
			if section < 0 {
				t.Fatalf("no calendar section:\n%s", page)
			}
			if table := strings.Index(page, "|---"); table >= 0 && table < section {
				t.Error("calendar section is not above the list")
			}
			m := calendarAttr.FindStringSubmatch(page)
			if m == nil {
				t.Fatalf("no data-dh-calendar:\n%s", page)
			}
			var texts map[string]string
			if err := json.Unmarshal([]byte(html.UnescapeString(m[1])), &texts); err != nil {
				t.Fatal(err)
			}
			for _, key := range []string{"label", "copy", "copied", "copyFailed", "open", "reset", "resetConfirm", "resetting", "resetDone", "loading", "unreachable", "failed"} {
				if texts[key] == "" {
					t.Errorf("text %q missing", key)
				}
			}
			if !strings.Contains(texts["failed"], "{status}") {
				t.Errorf("failed text lacks {status}: %q", texts["failed"])
			}
			if strings.Contains(page, "token=") {
				t.Error("the page contains a token")
			}
		})
	}
}

func TestCalendarTextsArePlain(t *testing.T) {
	t.Parallel()
	c := Calendar()
	for _, s := range []string{c.Name, c.Description, c.Summary, c.Category} {
		if s == "" || strings.ContainsAny(s, "<>&") {
			t.Errorf("text %q is empty or contains markup", s)
		}
	}
	if !strings.Contains(c.Summary, "%s") {
		t.Errorf("summary lacks the domain placeholder: %q", c.Summary)
	}
}
