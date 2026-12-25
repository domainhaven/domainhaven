package ionos

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"testing"
	"time"
)

// FuzzParseResponses prüft die Auswertung von GET /v1/domainitems und der
// Details einer Domain mit beliebigen Antworten, dekodiert wie in
// client.try: kein Absturz, nur gültige ASCII-Namen, Datumswerte ab 1985 in
// UTC.
func FuzzParseResponses(f *testing.F) {
	list, err := os.ReadFile("testdata/domainitems.json")
	if err != nil {
		f.Fatal(err)
	}
	detail, err := os.ReadFile("testdata/domainitem.11111111-1111-4111-8111-111111111111.json")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(list, detail)
	f.Add([]byte(`{"count":"x","domains":[{"id":"1","name":"BÜCHER.test","encodedName":""},{"name":"<x>.de"},null]}`),
		[]byte(`{"transferLock":"TRUE","autoRenew":1,"cancelOnExpire":"true","expirationDate":"1970-01-01T00:00:00Z","status":{"provisioningStatus":{"type":["x"],"setToExpireOn":"2030-02-03T04:05:06+02:00"},"processStatus":null}}`))
	f.Add([]byte(`{"domains":[{"encodedName":"XN--BCHER-KVA.TEST."}]}`), []byte(`{"status":{"provisioningStatus":{}}}`))
	r := &Reader{log: slog.New(slog.DiscardHandler)}
	f.Fuzz(func(t *testing.T, listData, detailData []byte) {
		var page listPage
		_ = json.NewDecoder(bytes.NewReader(listData)).Decode(&page)
		var d domainDetail
		detailOK := json.NewDecoder(bytes.NewReader(detailData)).Decode(&d) == nil

		for _, item := range page.Domains {
			name, ok := asciiName(item.EncodedName, item.Name)
			if !ok {
				continue
			}
			if len(name) > 253 || !aceName.MatchString(name) {
				t.Fatalf("asciiName(%q, %q) = %q", item.EncodedName, item.Name, name)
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
		}
	})
}
