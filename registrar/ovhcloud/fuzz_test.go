package ovhcloud

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"
)

// FuzzParseResponses prüft die Auswertung von GET /domain und
// GET /domain/{serviceName} mit beliebigen Antworten, dekodiert wie in
// client.listNames und client.try: kein Absturz, nur gültige ASCII-Namen,
// Datumswerte ab 1985 in UTC, ein Status ohne Steuerzeichen.
func FuzzParseResponses(f *testing.F) {
	list, err := os.ReadFile("testdata/domain.json")
	if err != nil {
		f.Fatal(err)
	}
	detail, err := os.ReadFile("testdata/domain.example-com.test.json")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(list, detail)
	f.Add([]byte(`["BÜCHER.test","XN--BCHER-KVA.TEST.",1,null,{"a":1},"<b>.de"]`),
		[]byte(`{"expirationDate":"2030-01-02","renewalState":"automatic_renew","state":"ok\u0000\u202e","suspensionState":"suspended","transferLockStatus":true}`))
	f.Add([]byte(`[]`), []byte(`{"expirationDate":"0001-01-01T00:00:00Z","state":["x"]}`))
	r := &Reader{log: slog.New(slog.DiscardHandler)}
	f.Fuzz(func(t *testing.T, listData, detailData []byte) {
		var raw []json.RawMessage
		_ = json.NewDecoder(bytes.NewReader(listData)).Decode(&raw)
		var d domainDetail
		detailOK := json.NewDecoder(bytes.NewReader(detailData)).Decode(&d) == nil

		for _, entry := range raw {
			var s string
			_ = json.Unmarshal(entry, &s)
			name, ok := asciiName(s)
			if !ok {
				continue
			}
			if len(name) > 253 || !aceName.MatchString(name) {
				t.Fatalf("asciiName(%q) = %q", s, name)
			}
			if !detailOK {
				continue
			}
			got := r.mapDetail(name, d)
			if got.Name != name {
				t.Fatalf("mapDetail changed the name to %q", got.Name)
			}
			if got.Expires != nil && (got.Expires.Year() < 1985 || got.Expires.Location() != time.UTC) {
				t.Fatalf("Expires of %s is %v", name, got.Expires)
			}
			if !utf8.ValidString(got.Status) {
				t.Fatalf("status %q is not valid UTF-8", got.Status)
			}
			for _, c := range got.Status {
				if unicode.IsControl(c) {
					t.Fatalf("status %q has a control character", got.Status)
				}
			}
		}
	})
}
