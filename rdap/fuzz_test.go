package rdap

import (
	"os"
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// checkText verlangt einen Text ohne Steuer- und Formatzeichen, ohne
// Leerraum am Rand und nicht länger als maxTextLength Zeichen plus "…".
func checkText(t *testing.T, field, s string) {
	t.Helper()
	if !utf8.ValidString(s) {
		t.Fatalf("%s = %q is not valid UTF-8", field, s)
	}
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			t.Fatalf("%s = %q has control or format character %U", field, s, r)
		}
	}
	if utf8.RuneCountInString(s) > maxTextLength+1 {
		t.Fatalf("%s has %d characters", field, utf8.RuneCountInString(s))
	}
}

// FuzzParse prüft den Parser für RDAP-Antworten (RFC 9083) mit beliebigen
// Daten: kein Absturz, und alles, was er liefert, ist begrenzt und sauber.
func FuzzParse(f *testing.F) {
	recorded, err := os.ReadFile("testdata/domain-example-com.test.json")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(recorded, "example-com.test")
	for _, seed := range []string{
		`{}`, `null`, `[]`, `{"objectClassName":"entity"}`, `{"ldhName":"EXAMPLE-COM.TEST."}`,
		`{"status":["active","active","\u0000x\u202e"],"events":[{"eventAction":"expiration","eventDate":"2030-01-02T03:04:05Z"}]}`,
		`{"nameservers":[{"ldhName":"NS1.EXAMPLE-NET.TEST."},{"ldhName":"<script>"}]}`,
		`{"entities":[{"roles":["registrar"],"vcardArray":["vcard",[["fn",{},"text","Registrar\nInc"]]]}]}`,
		`{"entities":[{"roles":["registrant"],"vcardArray":["vcard",[["adr",{"cc":"DE"},"text",["","","Street","City","","12345",""]],["email",{},"text","REDACTED FOR PRIVACY"]]]}]}`,
		`{"entities":[{"entities":[{"entities":[{"entities":[{"entities":[{"roles":["registrar"],"vcardArray":["vcard",[["fn",{},"text","deep"]]]}]}]}]}]}]}`,
		`{"redacted":[{"name":{"type":"Registrant Name"}},{"name":{"description":"Tech Email"}}]}`,
		`{"entities":[{"roles":["tech"],"vcardArray":["vcard",[["org",{},"text",[[["a"]],["b"]]]]]}]}`,
	} {
		f.Add([]byte(seed), "example-com.test")
	}
	f.Fuzz(func(t *testing.T, data []byte, name string) {
		r, err := Parse(data, name)
		if err != nil {
			return
		}

		if r.Name != name {
			t.Fatalf("Name = %q, want %q", r.Name, name)
		}
		checkText(t, "Registrar", r.Registrar)
		if len(r.Status) > maxListItems || len(r.Nameservers) > maxListItems {
			t.Fatalf("%d status values, %d nameservers", len(r.Status), len(r.Nameservers))
		}
		for _, s := range r.Status {
			if s == "" {
				t.Fatal("empty status value")
			}
			checkText(t, "Status", s)
		}
		for _, ns := range r.Nameservers {
			if !asciiName.MatchString(ns) {
				t.Fatalf("nameserver %q is not an ASCII host name", ns)
			}
		}
		if !slices.IsSorted(r.Nameservers) {
			t.Fatalf("nameservers not sorted: %q", r.Nameservers)
		}
		roles := map[string]bool{}
		for _, c := range r.Contacts {
			if roles[c.Role] {
				t.Fatalf("role %q twice", c.Role)
			}
			roles[c.Role] = true
			for field, v := range map[string]string{
				"Name": c.Name, "Organization": c.Organization, "Email": c.Email,
				"Phone": c.Phone, "Address": c.Address, "Country": c.Country,
			} {
				checkText(t, "Contact."+field, v)
			}
		}
	})
}

// FuzzParseBootstrap prüft das Lesen von dns.json: Jeder Server, den die
// Datei liefert, ist eine HTTPS-URL ohne Zugangsdaten, Query und Fragment.
func FuzzParseBootstrap(f *testing.F) {
	recorded, err := os.ReadFile("testdata/dns.json")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(recorded)
	for _, seed := range []string{
		`{"services":[[["com"],["https://rdap.example/"]]]}`,
		`{"services":[[["com"],["http://rdap.example/","https://user:pw@rdap.example/","https://rdap.example/?q#f","https://rdap.example/x"]]]}`,
		`{"services":[[["COM."," net "],[]],[[],["https://a.example"]],[["x"]]]}`,
		`{"services":null}`, `[]`,
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		b, err := ParseBootstrap(data)
		if err != nil {
			return
		}
		if len(b.servers) == 0 {
			t.Fatal("no error, but no servers")
		}
		for suffix, u := range b.servers {
			if suffix == "" || suffix != strings.ToLower(suffix) || strings.HasSuffix(suffix, ".") {
				t.Fatalf("suffix %q is not normalised", suffix)
			}
			if u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || !strings.HasSuffix(u.Path, "/") {
				t.Fatalf("server for %q is %q", suffix, u)
			}
		}
		// Server liefert Kopien: eine Änderung am Ergebnis bleibt ohne Folgen
		for suffix := range b.servers {
			got, ok := b.Server("x." + suffix)
			if !ok {
				t.Fatalf("Server(x.%s) found nothing", suffix)
			}
			before := b.servers[suffix].String()
			got.Path = "/changed/"
			if b.servers[suffix].String() != before {
				t.Fatal("Server returned the stored URL instead of a copy")
			}
			break
		}
	})
}
