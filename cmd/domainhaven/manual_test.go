package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/registrar"
)

// offlineInternet beantwortet die Referenzdateien und RDAP aus den Fixtures
// der Pakete. Jede andere URL ist ein Testfehler: serve darf nichts
// anderes erreichen.
type offlineInternet struct {
	t     *testing.T
	files map[string]string
	mu    sync.Mutex
	other []string
}

func newOfflineInternet(t *testing.T) *offlineInternet {
	return &offlineInternet{t: t, files: map[string]string{
		"https://publicsuffix.org/list/public_suffix_list.dat":       "../../domainname/testdata/public_suffix_list.dat",
		"https://data.iana.org/rdap/dns.json":                        "../../rdap/testdata/dns.json",
		"https://rdap.registry.test/com/v1/domain/example-com.test":  "../../rdap/testdata/domain-example-com.test.json",
		"https://rdap.registry.test/com/v1/domain/fixture.example":   "",
		"https://rdap.registry.test/com/v1/domain/nonexistent.local": "",
	}}
}

func (o *offlineInternet) RoundTrip(req *http.Request) (*http.Response, error) {
	path, known := o.files[req.URL.String()]
	if !known || path == "" {
		o.mu.Lock()
		o.other = append(o.other, req.URL.String())
		o.mu.Unlock()
		return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}, Request: req}, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		o.t.Error(err)
		return nil, err
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(data)), Header: http.Header{}, Request: req}, nil
}

func (o *offlineInternet) unexpected() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]string(nil), o.other...)
}

// startServe startet serve und liefert die Basis-URL und eine Funktion,
// die serve beendet und den Exit-Code prüft.
func startServe(t *testing.T, dir string, internet *offlineInternet, args ...string) (string, func()) {
	t.Helper()
	base, stop, _ := startServeWithEnv(t, map[string]string{
		"DOMAINHAVEN_DATA_DIR": dir, "DOMAINHAVEN_AUTH_USER": "admin", "DOMAINHAVEN_AUTH_PASSWORD": "test-only-password",
	}, internet, args...)
	return base, stop
}

// startServeWithEnv ist startServe mit eigenen Umgebungsvariablen. stderr
// darf erst nach stop gelesen werden, solange schreibt serve hinein.
func startServeWithEnv(t *testing.T, vars map[string]string, internet *offlineInternet, args ...string) (string, func(), *bytes.Buffer) {
	t.Helper()
	return startServeWith(t, vars, internet, nil, args...)
}

// startServeWith ist startServeWithEnv; adjust ändert env vor dem Start.
func startServeWith(t *testing.T, vars map[string]string, internet *offlineInternet, adjust func(*env), args ...string) (string, func(), *bytes.Buffer) {
	t.Helper()
	e, _, stderr := fileEnv(vars, fakeRegistry(t))
	e.http = registrar.NewHTTPWith(internet, 5*time.Second, 0)
	if adjust != nil {
		adjust(&e)
	}
	addr := make(chan string, 1)
	e.listen = func(network, address string) (net.Listener, error) {
		ln, err := net.Listen(network, address)
		if err == nil {
			addr <- ln.Addr().String()
		}
		return ln, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() { done <- run(ctx, append([]string{"serve"}, args...), e) }()
	var base string
	select {
	case a := <-addr:
		base = "http://" + a
	case code := <-done:
		cancel()
		t.Fatalf("serve exited with %d: %s", code, stderr.String())
	}
	return base, func() {
		cancel()
		select {
		case code := <-done:
			if code != 0 {
				t.Errorf("serve exit code = %d, stderr = %s", code, stderr.String())
			}
		case <-time.After(10 * time.Second):
			t.Fatal("serve did not stop")
		}
	}, stderr
}

func call(t *testing.T, method, url, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.SetBasicAuth("admin", "test-only-password")
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(data)
}

// pollTimeout ist die Grenze, nach der ein Test beim Warten aufgibt. Sie ist
// großzügig, weil sie nur beim Fehlschlag zählt: unter Last braucht ein Server
// länger.
const pollTimeout = 30 * time.Second

// poll ruft cond auf, bis sie true liefert oder pollTimeout abläuft.
func poll(cond func() bool) bool {
	for deadline := time.Now().Add(pollTimeout); time.Now().Before(deadline); {
		if cond() {
			return true
		}
		// Echtes Warten: der Server läuft mit echten Sockets und Dateien und
		// meldet dem Test nicht, wann er so weit ist; synctest kann das nicht
		// steuern
		time.Sleep(20 * time.Millisecond)
	}
	return false
}

func waitFor(t *testing.T, url, want string) string {
	t.Helper()
	var body string
	if poll(func() bool {
		_, body = call(t, http.MethodGet, url, "")
		return strings.Contains(body, want)
	}) {
		return body
	}
	t.Fatalf("%s never contained %q:\n%s", url, want, body)
	return ""
}

func TestServeLooksUpAndAddsAManualDomainOffline(t *testing.T) {
	// Arrange
	dir := dataDirWithConfig(t, `{"listen_addr": "127.0.0.1:0", "accounts": [{"id": "demo", "adapter": "fake"}]}`)
	internet := newOfflineInternet(t)
	base, stop := startServe(t, dir, internet)
	waitFor(t, base+"/pages/overview.md", "fixture&#46;example")

	// Act
	lookupStatus, lookupBody := call(t, http.MethodPost, base+"/api/domains/lookup", `{"domain": "EXAMPLE-com.test"}`)
	addStatus, addBody := call(t, http.MethodPost, base+"/api/domains", `{"domain": "example-com.test", "account": "Hetzner", "renewal": "9.90", "currency": "EUR", "notes": "Billing yearly"}`)
	againStatus, _ := call(t, http.MethodPost, base+"/api/domains", `{"domain": "Example-Com.test", "account": "Hetzner"}`)
	_, manualPage := call(t, http.MethodGet, base+"/pages/manual.md", "")
	_, domainsPage := call(t, http.MethodGet, base+"/pages/domains.md", "")
	_, addPage := call(t, http.MethodGet, base+"/pages/add-domain.md", "")
	stop()

	// Assert
	var lookup struct {
		Domain   string `json:"domain"`
		Accounts []struct {
			ID      string `json:"id"`
			Managed bool   `json:"managed"`
		} `json:"accounts"`
		RDAP struct {
			Registrar string `json:"registrar"`
		} `json:"rdap"`
	}
	if lookupStatus != http.StatusOK || json.Unmarshal([]byte(lookupBody), &lookup) != nil {
		t.Fatalf("lookup = %d %s", lookupStatus, lookupBody)
	}
	if lookup.Domain != "example-com.test" || len(lookup.Accounts) != 1 || lookup.Accounts[0].Managed || lookup.RDAP.Registrar != "Example Registrar GmbH <script>" {
		t.Errorf("lookup = %+v", lookup)
	}
	if addStatus != http.StatusCreated || againStatus != http.StatusConflict {
		t.Errorf("add = %d %s, again = %d", addStatus, addBody, againStatus)
	}
	for _, want := range []string{`class="dh-domain"><a href="?page=domain-example-com.test">example&#45;com&#46;test`, "Example Registrar GmbH &#60;script&#62;", " (RDAP)</span>", "&#8364;9&#46;90", "Billing yearly"} {
		if !strings.Contains(manualPage, want) {
			t.Errorf("manual page lacks %q:\n%s", want, manualPage)
		}
	}
	if !strings.Contains(domainsPage, `data-dh-source="manual&#45;rdap"`) || !strings.Contains(domainsPage, "fixture&#46;example") {
		t.Errorf("domains page:\n%s", domainsPage)
	}
	if !strings.Contains(addPage, ":::form") {
		t.Errorf("add-domain page not served:\n%s", addPage)
	}
	for _, u := range internet.unexpected() {
		if !strings.HasPrefix(u, "https://rdap.registry.test/") {
			t.Errorf("unexpected request to %s", u)
		}
	}
	data, _ := os.ReadFile(filepath.Join(dir, "domains.json"))
	if !strings.Contains(string(data), `"source": "manual"`) {
		t.Errorf("domains.json:\n%s", data)
	}
	if _, err := os.Stat(filepath.Join(dir, "cache", "public_suffix_list.dat")); err != nil {
		t.Errorf("public suffix list not cached: %v", err)
	}
}

func TestServeWithoutSyncRendersTheStoredData(t *testing.T) {
	// Arrange
	dir := dataDirWithConfig(t, `{"listen_addr": "127.0.0.1:0", "rdap_enabled": false, "accounts": [{"id": "demo", "adapter": "broken"}]}`)
	stored := `{"schema_version": 1, "domains": [{"name": "beispiel.test", "account": "Hetzner", "source": "manual"}]}`
	if err := os.WriteFile(filepath.Join(dir, "domains.json"), []byte(stored), 0o600); err != nil {
		t.Fatal(err)
	}
	internet := newOfflineInternet(t)
	base, stop := startServe(t, dir, internet, "-no-sync")

	// Act
	_, manualPage := call(t, http.MethodGet, base+"/pages/manual.md", "")
	syncStatus, _ := call(t, http.MethodPost, base+"/api/sync", `{}`)
	stop()

	// Assert
	if !strings.Contains(manualPage, `class="dh-domain"><a href="?page=domain-beispiel.test">beispiel&#46;test`) || !strings.Contains(manualPage, "not checked yet") {
		t.Errorf("manual page:\n%s", manualPage)
	}
	if syncStatus == http.StatusAccepted {
		t.Error("POST /api/sync accepted without scheduler")
	}
	if got := internet.unexpected(); len(got) != 0 {
		t.Errorf("requests = %v", got)
	}
}

func TestPreviewDataLoadsAndRenders(t *testing.T) {
	// Arrange
	dir := t.TempDir()
	for _, name := range []string{"config.json", "domains.json"} {
		data, err := os.ReadFile(filepath.Join("..", "..", "examples", "preview", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	e, _, stderr := fileEnv(map[string]string{"DOMAINHAVEN_DATA_DIR": dir}, nil)

	// Act
	a, err := setup(context.Background(), "serve", nil, e, nil)
	if err == nil {
		err = a.repo.Republish(context.Background())
	}

	// Assert
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	domains, _ := os.ReadFile(filepath.Join(dir, "pages", "domains.md"))
	if !strings.Contains(string(domains), "bücher&#45;beispiel&#46;example") || !strings.Contains(string(domains), "11 domains") || !strings.Contains(string(domains), "demo&#45;shop&#46;example") || !strings.Contains(string(domains), "OVHcloud &#40;demo&#41;") {
		t.Errorf("domains page:\n%s", domains)
	}
}
