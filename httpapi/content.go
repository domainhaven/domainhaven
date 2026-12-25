package httpapi

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/domainhaven/domainhaven/logsafe"
)

// Werte von Cache-Control.
const (
	// cacheNever gilt für alles aus dem Bestand: Seiten, API und Kalender
	// enthalten Domains, Notizen und Kontaktdaten aus RDAP und sollen nicht
	// im Cache des Browsers auf der Platte liegen. Der ETag dieser Antworten
	// nützt Programmen, die ohnehin eine eigene Kopie halten, etwa
	// Kalender-Apps.
	cacheNever = "no-store"
	// cacheRevalidate gilt für die Dateien der Oberfläche: der Browser
	// behält sie und fragt mit dem ETag nach. private hält sie aus
	// gemeinsamen Caches heraus, auch wenn ein Proxy die Anmeldung
	// übernimmt und die Anfrage keinen Authorization-Header trägt.
	cacheRevalidate = "private, no-cache"
)

// minCompressBytes: darunter spart gzip kaum mehr als seinen eigenen Rahmen.
const minCompressBytes = 256

// content ist der Inhalt einer Antwort mit Prüfsumme und, wenn vorbereitet,
// komprimierter Fassung.
type content struct {
	mediaType string
	body      []byte
	hash      string
	gzipped   []byte
}

func newContent(mediaType string, body []byte) content {
	sum := sha256.Sum256(body)
	// 128 Bit unterscheiden Fassungen einer Datei sicher genug
	return content{mediaType: mediaType, body: body, hash: hex.EncodeToString(sum[:16])}
}

// precompressed liefert c mit fertiger gzip-Fassung, für Inhalte, die viele
// Anfragen unverändert bekommen.
func (c content) precompressed() content {
	if c.compressible() {
		c.gzipped = gzipBytes(c.body)
	}
	return c
}

func (c content) compressible() bool {
	return len(c.body) >= minCompressBytes && isText(c.mediaType)
}

// isText nennt die Typen, die gzip kleiner macht. WOFF2 und PNG sind schon
// komprimiert.
func isText(mediaType string) bool {
	return strings.HasPrefix(mediaType, "text/") || mediaType == "application/json" || mediaType == "image/svg+xml"
}

// serve beantwortet r mit c: 304, wenn der Client diese Fassung schon hat,
// sonst der Inhalt, komprimiert, wenn der Client das annimmt. Die
// komprimierte Fassung hat einen eigenen ETag, weil ein starker ETag für
// genau eine Folge von Bytes steht.
//
// Antworten, die ein Geheimnis enthalten (Link des Kalenders, Schlüssel der
// Kennzahlen), gehen nicht hierüber, sondern über writeJSON: sie bleiben
// unkomprimiert, damit ihre Länge nichts über den Inhalt verrät.
func (c content) serve(w http.ResponseWriter, r *http.Request, cacheControl string) {
	h := w.Header()
	h.Set("Cache-Control", cacheControl)
	if isText(c.mediaType) {
		h.Add("Vary", "Accept-Encoding")
	}
	compress := c.compressible() && acceptsGzip(r)
	tag := `"` + c.hash + `"`
	if compress {
		tag = `"` + c.hash + `-gzip"`
	}
	h.Set("ETag", tag)
	if matchesETag(r, tag) {
		// Vor dem Komprimieren, damit eine Rückfrage fast nichts kostet
		w.WriteHeader(http.StatusNotModified)
		return
	}
	body := c.body
	if compress {
		if body = c.gzipped; body == nil {
			body = gzipBytes(c.body)
		}
		h.Set("Content-Encoding", "gzip")
		// ServeContent setzt die Länge bei Content-Encoding nicht selbst
		h.Set("Content-Length", strconv.Itoa(len(body)))
	}
	h.Set("Content-Type", c.mediaType)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(body))
}

// serveJSON beantwortet eine GET-Anfrage mit v als JSON über content.serve.
func serveJSON(w http.ResponseWriter, r *http.Request, log *slog.Logger, v any) {
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(v); err != nil {
		log.Error("encode response", "path", logsafe.String(r.URL.Path), "err", logsafe.Err(err))
		http.Error(w, internalMessage(r, http.StatusText(http.StatusInternalServerError), err), http.StatusInternalServerError)
		return
	}
	newContent("application/json", buf.Bytes()).serve(w, r, cacheNever)
}

// matchesETag wertet If-None-Match aus. Der Vergleich ist schwach (RFC 9110,
// 13.1.2), weil ein Proxy, der selbst komprimiert, den ETag mit W/ versieht.
func matchesETag(r *http.Request, tag string) bool {
	for _, line := range r.Header.Values("If-None-Match") {
		for candidate := range strings.SplitSeq(line, ",") {
			candidate = strings.TrimSpace(candidate)
			if candidate == "*" || strings.TrimPrefix(candidate, "W/") == tag {
				return true
			}
		}
	}
	return false
}

// acceptsGzip wertet Accept-Encoding aus; "gzip;q=0" lehnt gzip ab, und ein
// Eintrag für gzip geht vor "*".
func acceptsGzip(r *http.Request) bool {
	wildcard := false
	for _, line := range r.Header.Values("Accept-Encoding") {
		for part := range strings.SplitSeq(line, ",") {
			coding, params, _ := strings.Cut(part, ";")
			switch strings.ToLower(strings.TrimSpace(coding)) {
			case "gzip":
				return !zeroQuality(params)
			case "*":
				wildcard = !zeroQuality(params)
			}
		}
	}
	return wildcard
}

// zeroQuality meldet, ob params q=0 enthält. Was keine Zahl ist, zählt auch
// als Ablehnung: unkomprimiert versteht jeder Client.
func zeroQuality(params string) bool {
	name, value, ok := strings.Cut(params, "=")
	if !ok || !strings.EqualFold(strings.TrimSpace(name), "q") {
		return false
	}
	q, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	return err != nil || q <= 0
}

// gzipWriters: ein gzip.Writer belegt einige hundert Kilobyte.
var gzipWriters = sync.Pool{New: func() any { return gzip.NewWriter(io.Discard) }}

func gzipBytes(body []byte) []byte {
	var buf bytes.Buffer
	zw := gzipWriters.Get().(*gzip.Writer)
	defer gzipWriters.Put(zw)
	zw.Reset(&buf)
	// Schreiben in einen bytes.Buffer schlägt nicht fehl
	_, _ = zw.Write(body)
	_ = zw.Close()
	return buf.Bytes()
}
