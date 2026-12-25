package inwx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/registrar"
	"github.com/domainhaven/domainhaven/secret"
)

// Zugangsdaten nur für den Fake-Server; keine echten Werte.
const (
	fakeUser     = "fixture-user"
	fakePassword = "fixture-password-1"
	// testTOTPSecret ist der Testschlüssel "12345678901234567890" aus RFC 6238 in Base32
	testTOTPSecret = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
)

var fixedNow = time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)

// fakeDomRobot spielt die aufgezeichneten Antworten aus testdata/ ab und
// prüft Sitzung, Zugangsdaten und TAN wie der echte Endpunkt.
type fakeDomRobot struct {
	t         *testing.T
	loginFile string
	// pricesFile ist die Antwort auf domain.getPrices
	pricesFile string
	// pricesVAT ist der Parameter vat der letzten Anfrage von domain.getPrices
	pricesVAT any
	// listFile ersetzt die Antwort auf domain.list, etwa durch einen Fehler
	listFile string
	status   int
	totp     string

	mu       sync.Mutex
	methods  []string
	unlocked bool
}

// Die Preise hängen an der Endung. Die Domains der Fixtures stehen deshalb
// unter com.test, net.test und org.test.
func newFake(t *testing.T) *fakeDomRobot {
	return &fakeDomRobot{t: t, loginFile: "account.login.json", pricesFile: "domain.getPrices.json", status: http.StatusOK}
}

func (f *fakeDomRobot) calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.methods...)
}

func (f *fakeDomRobot) count(method string) int {
	n := 0
	for _, m := range f.calls() {
		if m == method {
			n++
		}
	}
	return n
}

func (f *fakeDomRobot) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Method string         `json:"method"`
		Params map[string]any `json:"params"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	f.methods = append(f.methods, req.Method)
	f.mu.Unlock()
	if f.status != http.StatusOK {
		w.WriteHeader(f.status)
		return
	}

	switch req.Method {
	case "account.login":
		if req.Params["user"] != fakeUser || req.Params["pass"] != fakePassword {
			f.serveFile(w, "account.login.failed.json")
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "domrobot", Value: "session-1", Path: "/"})
		f.serveFile(w, f.loginFile)
	case "account.unlock":
		want, _ := totp(f.totp, fixedNow)
		if !f.hasSession(r) || req.Params["tan"] != want {
			f.serveFile(w, "account.login.failed.json")
			return
		}
		f.mu.Lock()
		f.unlocked = true
		f.mu.Unlock()
		f.serveFile(w, "account.unlock.json")
	case "domain.getPrices":
		f.mu.Lock()
		f.pricesVAT = req.Params["vat"]
		f.mu.Unlock()
		if !f.hasSession(r) {
			f.serveFile(w, "session.invalid.json")
			return
		}
		f.serveFile(w, f.pricesFile)
	case "account.logout":
		f.serveFile(w, "account.logout.json")
	case "domain.list":
		f.mu.Lock()
		locked := f.loginFile == "account.login.tfa.json" && !f.unlocked
		f.mu.Unlock()
		if f.listFile != "" {
			f.serveFile(w, f.listFile)
			return
		}
		if !f.hasSession(r) || locked {
			f.serveFile(w, "session.invalid.json")
			return
		}
		f.serveDomainPage(w, int(req.Params["page"].(float64)), int(req.Params["pagelimit"].(float64)))
	default:
		f.t.Errorf("unexpected method %q", req.Method)
		w.WriteHeader(http.StatusBadRequest)
	}
}

func (f *fakeDomRobot) hasSession(r *http.Request) bool {
	c, err := r.Cookie("domrobot")
	return err == nil && c.Value == "session-1"
}

func (f *fakeDomRobot) serveFile(w http.ResponseWriter, name string) {
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		f.t.Fatal(err)
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(data)
}

// serveDomainPage schneidet aus der aufgezeichneten Liste die angefragte Seite.
func (f *fakeDomRobot) serveDomainPage(w http.ResponseWriter, page, limit int) {
	data, err := os.ReadFile(filepath.Join("testdata", "domain.list.json"))
	if err != nil {
		f.t.Fatal(err)
	}
	var full struct {
		Code    int    `json:"code"`
		Msg     string `json:"msg"`
		ResData struct {
			Count  string            `json:"count"`
			Domain []json.RawMessage `json:"domain"`
		} `json:"resData"`
	}
	if err := json.Unmarshal(data, &full); err != nil {
		f.t.Fatal(err)
	}
	start := min((page-1)*limit, len(full.ResData.Domain))
	end := min(start+limit, len(full.ResData.Domain))
	full.ResData.Domain = full.ResData.Domain[start:end]
	_ = json.NewEncoder(w).Encode(full)
}

type harness struct {
	fake   *fakeDomRobot
	reader *Reader
	logs   *bytes.Buffer
}

func newHarness(t *testing.T, fake *fakeDomRobot, opts Options) harness {
	t.Helper()
	srv := httptest.NewTLSServer(fake)
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	logs := &bytes.Buffer{}
	opts.AccountID = "inwx-test"
	opts.URL = srv.URL + "/jsonrpc/"
	if opts.User.IsZero() {
		opts.User = secret.NewValue(fakeUser)
	}
	if opts.Password.IsZero() {
		opts.Password = secret.NewValue(fakePassword)
	}
	opts.HTTPClient = registrar.NewHTTPWith(srv.Client().Transport, 5*time.Second, 0).Client(u.Host)
	opts.Logger = slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	opts.Now = func() time.Time { return fixedNow }
	return harness{fake: fake, reader: New(opts), logs: logs}
}

func byName(domains []model.Domain) map[string]model.Domain {
	m := make(map[string]model.Domain, len(domains))
	for _, d := range domains {
		m[d.Name] = d
	}
	return m
}

func TestListDomainsMapsRecordedResponse(t *testing.T) {
	t.Parallel()
	// Arrange
	h := newHarness(t, newFake(t), Options{})

	// Act
	domains, err := h.reader.ListDomains(context.Background())

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, d := range domains {
		names = append(names, d.Name)
	}
	if strings.Join(names, ",") != "shop.com.test,shop.net.test,shop.org.test,xn--bcher-kva.example" {
		t.Fatalf("names = %v", names)
	}
	got := byName(domains)
	org := got["shop.org.test"]
	if org.Expires == nil || !org.Expires.Equal(time.Date(2027, 10, 30, 23, 0, 0, 0, time.UTC)) {
		t.Errorf("shop.org.test expires = %v", org.Expires)
	}
	if org.Created == nil || !org.Created.Equal(time.Date(2015, 10, 1, 12, 15, 47, 0, time.UTC)) {
		t.Errorf("shop.org.test created = %v", org.Created)
	}
	if org.Locked == nil || !*org.Locked || org.AutoRenew == nil || !*org.AutoRenew || org.Status != "OK" {
		t.Errorf("shop.org.test = %+v", org)
	}
	if org.Account != "inwx-test" || org.Source != model.SourceRegistrar || org.FetchedAt == nil || !org.FetchedAt.Equal(fixedNow) {
		t.Errorf("shop.org.test origin = %+v", org)
	}
	idn := got["xn--bcher-kva.example"]
	if idn.Locked == nil || *idn.Locked || idn.AutoRenew == nil || *idn.AutoRenew || idn.Expires == nil {
		t.Errorf("idn = %+v", idn)
	}
	net := got["shop.net.test"]
	if net.Expires != nil || net.Locked != nil || net.AutoRenew != nil || net.Status != "TRANSFER PENDING" {
		t.Errorf("shop.net.test = %+v", net)
	}
}

func TestListDomainsPagesThroughTheList(t *testing.T) {
	t.Parallel()
	// Arrange
	h := newHarness(t, newFake(t), Options{PageSize: 2})

	// Act
	domains, err := h.reader.ListDomains(context.Background())

	// Assert
	if err != nil || len(domains) != 4 {
		t.Fatalf("domains = %d, err = %v", len(domains), err)
	}
	if n := h.fake.count("domain.list"); n != 3 {
		t.Errorf("domain.list calls = %d, want 3", n)
	}
}

func TestOnlyAllowlistedMethodsAreCalledAndSessionEnds(t *testing.T) {
	t.Parallel()
	// Arrange
	h := newHarness(t, newFake(t), Options{})

	// Act
	if _, err := h.reader.ListDomains(context.Background()); err != nil {
		t.Fatal(err)
	}

	// Assert
	calls := h.fake.calls()
	for _, m := range calls {
		if !readMethods[m] {
			t.Errorf("called %q, which is not on the allowlist", m)
		}
	}
	if calls[0] != "account.login" || calls[len(calls)-1] != "account.logout" {
		t.Errorf("calls = %v", calls)
	}
}

func TestCallRefusesMethodsOutsideTheAllowlist(t *testing.T) {
	t.Parallel()
	for _, method := range []string{"domain.check", "domain.getalldomainprices", "account.info", "contact.list", "nameserver.info"} {
		t.Run(method, func(t *testing.T) {
			// Arrange
			h := newHarness(t, newFake(t), Options{})
			c, err := newClient(h.reader.opts.URL, h.reader.opts.HTTPClient, h.reader.log, h.reader.opts.Now)
			if err != nil {
				t.Fatal(err)
			}

			// Act
			_, err = c.call(context.Background(), method, map[string]any{"domain": "shop.org.test"})

			// Assert
			if err == nil || !strings.Contains(err.Error(), "allowlist") {
				t.Fatalf("err = %v", err)
			}
			if len(h.fake.calls()) != 0 {
				t.Errorf("request reached the server: %v", h.fake.calls())
			}
		})
	}
}

func TestTwoFactorAccountIsUnlockedWithTOTP(t *testing.T) {
	t.Parallel()
	// Arrange
	fake := newFake(t)
	fake.loginFile = "account.login.tfa.json"
	fake.totp = testTOTPSecret
	h := newHarness(t, fake, Options{TOTPSecret: secret.NewValue(testTOTPSecret)})

	// Act
	domains, err := h.reader.ListDomains(context.Background())

	// Assert
	if err != nil || len(domains) != 4 || fake.count("account.unlock") != 1 {
		t.Fatalf("domains = %d, err = %v, calls = %v", len(domains), err, fake.calls())
	}
}

func TestTwoFactorAccountWithoutSecretFails(t *testing.T) {
	t.Parallel()
	// Arrange
	fake := newFake(t)
	fake.loginFile = "account.login.tfa.json"
	h := newHarness(t, fake, Options{})

	// Act
	_, err := h.reader.ListDomains(context.Background())

	// Assert
	if err == nil || !strings.Contains(err.Error(), "totp_secret") {
		t.Fatalf("err = %v", err)
	}
	if fake.count("account.logout") != 1 {
		t.Errorf("session was not closed: %v", fake.calls())
	}
}

func TestLoginFailureExplainsWithoutLeakingThePassword(t *testing.T) {
	t.Parallel()
	// Arrange
	h := newHarness(t, newFake(t), Options{Password: secret.NewValue("wrong-password-xyz")})

	// Act
	_, err := h.reader.ListDomains(context.Background())

	// Assert
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != 2200 || !strings.Contains(err.Error(), "check the user and password secrets") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), "wrong-password-xyz") || strings.Contains(h.logs.String(), "wrong-password-xyz") {
		t.Error("password leaked")
	}
	if h.fake.count("account.logout") != 0 {
		t.Errorf("logout without session: %v", h.fake.calls())
	}
}

func TestDebugLogRedactsSecretsAndPersonalData(t *testing.T) {
	t.Parallel()
	// Arrange
	h := newHarness(t, newFake(t), Options{})

	// Act
	if _, err := h.reader.ListDomains(context.Background()); err != nil {
		t.Fatal(err)
	}

	// Assert
	logs := h.logs.String()
	if !strings.Contains(logs, "raw response") {
		t.Fatalf("no debug output: %s", logs)
	}
	for _, leak := range []string{fakePassword, fakeUser, "TOP-SECRET-AUTH", "Erika", "Musterweg", "BIRTH-DATE"} {
		if strings.Contains(logs, leak) {
			t.Errorf("log contains %q", leak)
		}
	}
}

func TestHTTPErrorIsReported(t *testing.T) {
	t.Parallel()
	// Arrange
	fake := newFake(t)
	fake.status = http.StatusBadGateway
	h := newHarness(t, fake, Options{})

	// Act
	_, err := h.reader.ListDomains(context.Background())

	// Assert
	if err == nil || !strings.Contains(err.Error(), "HTTP 502") {
		t.Fatalf("err = %v", err)
	}
}

func TestTOTPMatchesRFC6238(t *testing.T) {
	t.Parallel()
	cases := map[int64]string{59: "287082", 1111111109: "081804", 2000000000: "279037"}
	for unix, want := range cases {
		// Act
		got, err := totp(testTOTPSecret, time.Unix(unix, 0))

		// Assert
		if err != nil || got != want {
			t.Errorf("totp(%d) = %q, %v, want %q", unix, got, err, want)
		}
	}
}

func TestTOTPRejectsInvalidSecret(t *testing.T) {
	t.Parallel()
	// Act
	_, err := totp("not base32!", fixedNow)

	// Assert
	if err == nil {
		t.Fatal("want error")
	}
}

func TestParseTime(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in   any
		want time.Time
		ok   bool
	}{
		{"2027-01-15", time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC), true},
		{"20270115T00:00:00", time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC), true},
		{"2027-01-15T10:00:00+01:00", time.Date(2027, 1, 15, 9, 0, 0, 0, time.UTC), true},
		{json.Number("1824937200"), time.Unix(1824937200, 0).UTC(), true},
		{map[string]any{"timestamp": json.Number("1824937200")}, time.Unix(1824937200, 0).UTC(), true},
		{"0000-00-00", time.Time{}, false},
		{"soon", time.Time{}, false},
		{nil, time.Time{}, false},
	}
	for _, tc := range cases {
		// Act
		got, ok := parseTime(tc.in)

		// Assert
		if ok != tc.ok || !got.Equal(tc.want) {
			t.Errorf("parseTime(%v) = %v, %v, want %v, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

type mapSecrets map[string]string

func (m mapSecrets) Lookup(_ context.Context, ref string) (secret.Value, error) {
	if v, ok := m[ref]; ok {
		return secret.NewValue(v), nil
	}
	return secret.Value{}, secret.ErrNotFound
}

func factoryDeps() registrar.Deps {
	return registrar.Deps{
		Secrets: mapSecrets{"DOMAINHAVEN_INWX_TEST_USER": fakeUser, "DOMAINHAVEN_INWX_TEST_PASSWORD": fakePassword},
		HTTP:    registrar.NewHTTP(),
		Logger:  slog.New(slog.DiscardHandler),
	}
}

func testAccount() model.RegistrarAccount {
	return model.RegistrarAccount{
		ID: "inwx-test", Adapter: AdapterName, Endpoint: "ote",
		Secrets: map[string]string{SecretUser: "DOMAINHAVEN_INWX_TEST_USER", SecretPassword: "DOMAINHAVEN_INWX_TEST_PASSWORD"},
	}
}

func TestFactoryUsesTheOTEEndpointAndOnlyItsHost(t *testing.T) {
	t.Parallel()
	// Act
	r, err := Factory(context.Background(), testAccount(), factoryDeps())

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	reader := r.(*Reader)
	if reader.opts.URL != "https://api.ote.domrobot.com/jsonrpc/" {
		t.Errorf("url = %q", reader.opts.URL)
	}
	// Der Guard lehnt fremde Hosts ab, bevor eine Verbindung entsteht
	_, err = reader.opts.HTTPClient.Get("https://shop.org.test/")
	if !errors.Is(err, registrar.ErrHostNotAllowed) {
		t.Errorf("foreign host: err = %v", err)
	}
}

func TestFactoryRejectsBadAccounts(t *testing.T) {
	t.Parallel()
	cases := map[string]func(a *model.RegistrarAccount){
		"unknown endpoint": func(a *model.RegistrarAccount) { a.Endpoint = "staging.portfolio.test" },
		"missing password": func(a *model.RegistrarAccount) { delete(a.Secrets, SecretPassword) },
		"unknown secret":   func(a *model.RegistrarAccount) { a.Secrets["api_key"] = "DOMAINHAVEN_X" },
		"unset variable":   func(a *model.RegistrarAccount) { a.Secrets[SecretTOTPSecret] = "DOMAINHAVEN_INWX_TEST_TOTP" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			account := testAccount()
			mutate(&account)

			// Act
			_, err := Factory(context.Background(), account, factoryDeps())

			// Assert
			if err == nil {
				t.Fatal("want error")
			}
		})
	}
}

func TestListDomainsAddsPricesFromTheAccountPriceList(t *testing.T) {
	t.Parallel()
	// Arrange
	h := newHarness(t, newFake(t), Options{})

	// Act
	domains, err := h.reader.ListDomains(context.Background())

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	got := byName(domains)
	wantOrg := []model.Price{
		{Kind: model.PriceRenewal, Amount: "12.90", Currency: "EUR", VAT: model.VATExcluded},
		{Kind: model.PriceRegistration, Amount: "11.90", Currency: "EUR", VAT: model.VATExcluded},
		{Kind: model.PriceTransfer, Amount: "0.00", Currency: "EUR", VAT: model.VATExcluded},
	}
	if !slices.Equal(got["shop.org.test"].Prices, wantOrg) {
		t.Errorf("shop.org.test prices = %+v", got["shop.org.test"].Prices)
	}
	if p, _ := got["xn--bcher-kva.example"].RenewalPrice(); p.Amount != "29.90" {
		t.Errorf("idn renewal = %+v", p)
	}
	if got["shop.com.test"].Prices[0].Amount != "10.71" {
		t.Errorf("shop.com.test prices = %+v", got["shop.com.test"].Prices)
	}
	// Ohne Währung oder mit Exponent bleibt der Preis unbekannt
	if len(got["shop.net.test"].Prices) != 0 {
		t.Errorf("shop.net.test prices = %+v", got["shop.net.test"].Prices)
	}
	if h.fake.count("domain.getPrices") != 1 || h.fake.count("account.login") != 1 {
		t.Errorf("calls = %v", h.fake.calls())
	}
}

func TestListDomainsKeepsDomainsWhenPricesFail(t *testing.T) {
	t.Parallel()
	// Arrange
	fake := newFake(t)
	fake.pricesFile = "domain.getPrices.denied.json"
	h := newHarness(t, fake, Options{})

	// Act
	domains, err := h.reader.ListDomains(context.Background())

	// Assert
	if err != nil || len(domains) != 4 {
		t.Fatalf("domains = %d, err = %v", len(domains), err)
	}
	for _, d := range domains {
		if d.Prices != nil {
			t.Errorf("%s: prices = %+v", d.Name, d.Prices)
		}
	}
	if !strings.Contains(h.logs.String(), "domain prices not read") {
		t.Errorf("missing warning: %s", h.logs.String())
	}
}

func TestTLDCandidatesCoverMultiLabelSuffixes(t *testing.T) {
	t.Parallel()
	// Arrange
	domains := []model.Domain{{Name: "shop.example.co.uk"}, {Name: "example.test"}}

	// Act
	got := tldCandidates(domains)

	// Assert
	want := []string{"co.uk", "example.co.uk", "test", "uk"}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestPricesForPrefersTheLongestSuffix(t *testing.T) {
	t.Parallel()
	// Arrange
	table := map[string][]model.Price{
		"uk":    {{Kind: model.PriceRenewal, Amount: "9.00", Currency: "EUR"}},
		"co.uk": {{Kind: model.PriceRenewal, Amount: "7.00", Currency: "EUR"}},
	}

	// Act
	got := pricesFor(table, "example.co.uk")

	// Assert
	if len(got) != 1 || got[0].Amount != "7.00" {
		t.Errorf("got %+v", got)
	}
}

func TestListDomainsAsksForPricesWithVATWhenSwitchedOn(t *testing.T) {
	t.Parallel()
	for _, withVAT := range []bool{true, false} {
		// Arrange
		h := newHarness(t, newFake(t), Options{PricesWithVAT: withVAT})

		// Act
		domains, err := h.reader.ListDomains(context.Background())

		// Assert
		if err != nil {
			t.Fatal(err)
		}
		want := model.VATExcluded
		if withVAT {
			want = model.VATIncluded
		}
		if h.fake.pricesVAT != withVAT {
			t.Errorf("withVAT %v: request vat = %v", withVAT, h.fake.pricesVAT)
		}
		if p, _ := byName(domains)["shop.org.test"].RenewalPrice(); p.VAT != want {
			t.Errorf("withVAT %v: price = %+v, want vat %q", withVAT, p, want)
		}
	}
}

// paddedList antwortet auf domain.list mit vollen Seiten aus Einträgen von
// je itemBytes Bytes und nennt mehr Domains, als je kommen.
func paddedList(itemBytes int) http.HandlerFunc {
	pad := strings.Repeat("x", itemBytes)
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Params struct {
				Page      int `json:"page"`
				PageLimit int `json:"pagelimit"`
			} `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		items := make([]map[string]string, req.Params.PageLimit)
		for i := range items {
			items[i] = map[string]string{"domain": "shop.com.test", "pad": pad}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 1000, "resData": map[string]any{"count": 100000, "domain": items}})
	}
}

func newLimitClient(t *testing.T, h http.Handler) *client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c, err := newClient(srv.URL, srv.Client(), slog.New(slog.NewTextHandler(io.Discard, nil)), func() time.Time { return fixedNow })
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestResponseLargerThanTheLimitIsRefused(t *testing.T) {
	t.Parallel()
	// Arrange: eine Seite mit einem Eintrag über der Grenze
	c := newLimitClient(t, paddedList(maxResponseBytes))

	// Act
	_, err := c.listDomains(context.Background(), 1)

	// Assert
	if !errors.Is(err, errTooLarge) {
		t.Fatalf("err = %v, want errTooLarge", err)
	}
}

func TestAllPagesTogetherAreLimited(t *testing.T) {
	t.Parallel()
	// Arrange: jede Seite liegt unter der Grenze einer Antwort, alle
	// zusammen darüber
	c := newLimitClient(t, paddedList(maxListBytes/5))

	// Act
	_, err := c.listDomains(context.Background(), 1)

	// Assert
	if err == nil || !strings.Contains(err.Error(), "all pages together") {
		t.Fatalf("err = %v", err)
	}
}

func TestResponseWithinTheLimitIsRead(t *testing.T) {
	t.Parallel()
	// Arrange: zwei volle Seiten, dann eine halbe
	var page int
	full := paddedList(1 << 20)
	c := newLimitClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page++
		if page == 3 {
			_, _ = io.WriteString(w, `{"code":1000,"resData":{"domain":[]}}`)
			return
		}
		full(w, r)
	}))

	// Act
	domains, err := c.listDomains(context.Background(), 2)

	// Assert
	if err != nil || len(domains) != 4 {
		t.Fatalf("domains = %d, err = %v", len(domains), err)
	}
}

func TestTwoFactorSetupRequiredNamesTheTOTPSecret(t *testing.T) {
	t.Parallel()
	// Arrange: Benutzer und Passwort stimmen, INWX verlangt aber eine
	// Zwei-Faktor-Anmeldung, die noch nicht eingerichtet ist
	fake := newFake(t)
	fake.listFile = "2fa.setup.required.json"
	h := newHarness(t, fake, Options{})

	// Act
	_, err := h.reader.ListDomains(context.Background())

	// Assert
	if !errors.Is(err, ErrTwoFactorSetupRequired) {
		t.Fatalf("err = %v, want ErrTwoFactorSetupRequired", err)
	}
	for _, want := range []string{"Error_2faSetupRequired", "TOTP_SECRET", "docs/registrars/inwx.md"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err lacks %q: %v", want, err)
		}
	}
	if strings.Contains(err.Error(), "check the user and password") {
		t.Errorf("err points at user and password: %v", err)
	}
}

func TestRejectedTANSaysTheTOTPSecretNoLongerMatches(t *testing.T) {
	t.Parallel()
	// Arrange: INWX kennt ein anderes Secret als das konfigurierte
	fake := newFake(t)
	fake.loginFile = "account.login.tfa.json"
	fake.totp = "JBSWY3DPEHPK3PXP"
	h := newHarness(t, fake, Options{TOTPSecret: secret.NewValue(testTOTPSecret)})

	// Act
	_, err := h.reader.ListDomains(context.Background())

	// Assert
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Method != "account.unlock" || !strings.Contains(err.Error(), "no longer matches the one registered at INWX") {
		t.Fatalf("err = %v", err)
	}
	if errors.Is(err, ErrTwoFactorSetupRequired) {
		t.Errorf("rejected TAN reported as missing setup: %v", err)
	}
}
