package render

import (
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/registrar/inwx"
	"github.com/domainhaven/domainhaven/registrar/ionos"
	"github.com/domainhaven/domainhaven/registrar/ovhcloud"
)

func TestDomainNameTLDSetsTheEndingApart(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"example-com.test":    `<span class="dh-sld">example&#45;com</span><span class="dh-tld">&#46;test</span>`,
		"shop.example.co":     `<span class="dh-sld">shop&#46;example</span><span class="dh-tld">&#46;co</span>`,
		"xn--mnchen-3ya.test": `<span class="dh-sld">münchen</span><span class="dh-tld">&#46;test</span>`,
		"localhost":           `localhost`,
		"trailing.":           `trailing&#46;`,
	}
	for name, want := range cases {
		// Act
		got := domainNameTLD(name)

		// Assert
		if got != want {
			t.Errorf("domainNameTLD(%q) = %s, want %s", name, got, want)
		}
	}
}

func TestDomainLinkTLDWithoutDetailPageIsPlainText(t *testing.T) {
	t.Parallel()
	// Act
	got := domainLinkTLD("bad name.example")

	// Assert
	if strings.Contains(got, "<a ") || !strings.HasPrefix(got, `<span class="dh-domain"><span class="dh-sld">`) {
		t.Errorf("domainLinkTLD = %s", got)
	}
}

func TestRegistrarLabelsMatchTheAdapterSpecs(t *testing.T) {
	t.Parallel()
	for _, spec := range []struct{ adapter, label string }{
		{inwx.Spec.Adapter, inwx.Spec.Label},
		{ionos.Spec.Adapter, ionos.Spec.Label},
		{ovhcloud.Spec.Adapter, ovhcloud.Spec.Label},
	} {
		if got := registrarLabels[spec.adapter]; got != spec.label {
			t.Errorf("registrarLabels[%q] = %q, want %q", spec.adapter, got, spec.label)
		}
	}
	if len(registrarLabels) != 3 {
		t.Errorf("registrarLabels has %d entries, want 3", len(registrarLabels))
	}
}

func TestRegistrarCellNamesRegistrarAndAccount(t *testing.T) {
	t.Parallel()
	// Arrange
	accounts := []model.AccountStatus{
		{ID: "inwx-main", Adapter: "inwx", Label: "INWX"},
		{ID: "inwx-demo", Adapter: "inwx", Label: "INWX (demo)"},
		{ID: "ionos-shop", Adapter: "ionos"},
		{ID: "by-hand", Adapter: "manual", Label: "Hetzner"},
	}
	cases := map[string]string{
		"inwx-main":  `<span class="dh-registrar"><a href="?page=account-inwx-main">INWX</a></span>`,
		"inwx-demo":  `<span class="dh-registrar"><a href="?page=account-inwx-demo">INWX &#40;demo&#41;</a></span>`,
		"ionos-shop": `<span class="dh-registrar">IONOS</span> <span class="dh-registrar-account"><a href="?page=account-ionos-shop">ionos&#45;shop</a></span>`,
		"by-hand":    `<span class="dh-registrar"><a href="?page=account-by-hand">Hetzner</a></span>`,
		"Hetzner":    `<span class="dh-registrar">Hetzner</span>`,
		"":           `–`,
	}
	for id, want := range cases {
		// Act
		got := registrarCell(id, accounts)

		// Assert
		if got != want {
			t.Errorf("registrarCell(%q) = %s, want %s", id, got, want)
		}
	}
	if got := registrarName("", accounts); got != "" {
		t.Errorf("registrarName of no account = %q", got)
	}
}

func TestDomainsAndDeadlinesShowTheRegistrarColumn(t *testing.T) {
	t.Parallel()
	// Act
	pages := Pages(sampleDataset(), fixedNow)

	// Assert
	for _, name := range []string{PageDomains, PageDeadlines} {
		page := string(pages[name])
		if !strings.Contains(page, `data-dh-sort="account">Registrar</span>`) {
			t.Errorf("%s has no Registrar heading", name)
		}
		if got := rowAttrs(t, page, "late.example")["registrar"]; got != "INWX" {
			t.Errorf("%s: registrar = %q", name, got)
		}
	}
}

func TestEveryListColumnCarriesItsKey(t *testing.T) {
	t.Parallel()
	// Act
	pages := Pages(sampleDataset(), fixedNow)

	// Assert
	keys := regexp.MustCompile(`data-dh-col="([a-z]+)"`)
	want := map[string][]string{
		PageDomains:              {sortName, sortAccount, sortExpiry, sortDays, colAttention, sortPrice},
		PageDeadlines:            {sortExpiry, sortDays, sortName, sortAccount, colRenew, colSource},
		AccountPage("inwx-main"): {sortName, sortExpiry, sortDays, colAttention, sortPrice},
	}
	for name, order := range want {
		var got []string
		for _, m := range keys.FindAllStringSubmatch(string(pages[name]), -1) {
			got = append(got, m[1])
		}
		if !slices.Equal(got, order) {
			t.Errorf("%s: column keys = %v, want %v", name, got, order)
		}
	}
}

func TestDaysLeftFollowsTheDashboardBuckets(t *testing.T) {
	t.Parallel()
	// Arrange
	in := func(days int) model.Domain {
		return model.Domain{Name: "x.example", Expires: ptr(fixedNow.AddDate(0, 0, days))}
	}
	archived := func(d model.Domain) model.Domain {
		at := fixedNow
		d.ArchivedAt = &at
		return d
	}
	cases := []struct {
		name string
		d    model.Domain
		want string
	}{
		{"unknown", model.Domain{Name: "x.example"}, `<span class="dh-days dh-days-unknown">unknown</span>`},
		{"expired", in(-3), `<span class="dh-days dh-days-expired dh-mark dh-mark-problem"><span aria-hidden="true">✕</span> expired 3 days ago</span>`},
		{"imminent", in(ImminentDays), `<span class="dh-days dh-days-imminent dh-mark dh-mark-soon"><span aria-hidden="true">▲</span> 30 days</span>`},
		{"coming", in(ImminentDays + 1), `<span class="dh-days dh-days-coming">31 days</span>`},
		{"coming end", in(ComingDays), `<span class="dh-days dh-days-coming">90 days</span>`},
		{"later", in(ComingDays + 1), `<span class="dh-days dh-days-later">91 days</span>`},
		{"one day", in(1), `<span class="dh-days dh-days-imminent dh-mark dh-mark-soon"><span aria-hidden="true">▲</span> 1 day</span>`},
		{"archived expired", archived(in(-3)), `<span class="dh-days">expired 3 days ago</span>`},
		{"archived soon", archived(in(5)), `<span class="dh-days">5 days</span>`},
	}
	for _, c := range cases {
		// Act
		got := daysLeft(c.d, fixedNow)

		// Assert
		if got != c.want {
			t.Errorf("%s: daysLeft = %s, want %s", c.name, got, c.want)
		}
	}
}

func TestDaysLeftBucketsAgreeWithTheDashboard(t *testing.T) {
	t.Parallel()
	// Arrange
	classes := map[expiryBucket]string{
		bucketExpired: "dh-days-expired", bucketImminent: "dh-days-imminent",
		bucketComing: "dh-days-coming", bucketLater: "dh-days-later",
	}
	for days := -5; days <= ComingDays+5; days++ {
		d := model.Domain{Name: "x.example", Expires: ptr(fixedNow.Add(time.Duration(days) * 24 * time.Hour))}
		dl, ok := model.DeadlineFor(d, fixedNow)

		// Act
		got := daysLeft(d, fixedNow)

		// Assert
		if want := classes[bucketFor(dl, ok)]; !strings.Contains(got, want+`"`) && !strings.Contains(got, want+" ") {
			t.Errorf("%d days: %s lacks %s", days, got, want)
		}
	}
}

func TestListTextsCarryTheViewSwitch(t *testing.T) {
	t.Parallel()
	// Act
	texts, _, ok := listTexts(t, string(Pages(sampleDataset(), fixedNow)[PageDomains]))

	// Assert
	if !ok || texts["view"] != msg.ListUI.View || texts["viewTable"] != msg.ListUI.ViewTable || texts["viewCompact"] != msg.ListUI.ViewCompact {
		t.Errorf("list texts lack the view switch: %v", texts)
	}
}

func TestAttentionCellShowsOnlyWhatDiffersFromTheUsual(t *testing.T) {
	t.Parallel()
	// Arrange
	yes, no := true, false
	cases := []struct {
		name string
		d    model.Domain
		want string
	}{
		{"all usual", model.Domain{Locked: &yes, AutoRenew: &yes, Status: "ok, clientTransferProhibited"}, ""},
		{"unknown", model.Domain{}, ""},
		{"unlocked", model.Domain{Locked: &no}, `<span class="dh-mark dh-mark-problem"><span aria-hidden="true">✕</span> unlocked</span>`},
		{"renew off", model.Domain{AutoRenew: &no}, `<span class="dh-attention-item">auto-renew off</span>`},
		{"odd status only", model.Domain{Status: "ACTIVE, TRANSFER_OUT_IN_PROGRESS"}, `<span class="dh-attention-item dh-mono">TRANSFER&#95;OUT&#95;IN&#95;PROGRESS</span>`},
		{"status from RDAP", model.Domain{RDAP: &model.RDAPInfo{Status: []string{"active", "client hold"}}}, `<span class="dh-attention-item dh-mono">client hold</span> <span class="dh-from"`},
		{"all three", model.Domain{Locked: &no, AutoRenew: &no, Status: "expired, suspended"}, `unlocked</span> <span class="dh-attention-item">auto-renew off</span> <span class="dh-attention-item dh-mono">expired&#44; suspended</span>`},
	}
	for _, c := range cases {
		// Act
		got := attentionCell(c.d)

		// Assert
		if (c.want == "" && got != "") || !strings.Contains(got, c.want) {
			t.Errorf("%s: attentionCell = %q, want %q", c.name, got, c.want)
		}
	}
}
