// Package rdap fragt Domaindaten über RDAP (RFC 9083) ab. Die Server
// kommen ausschließlich aus dem Bootstrap-Verzeichnis der IANA (RFC 9224);
// eine URL aus Benutzereingaben oder aus einer RDAP-Antwort wird nie
// aufgerufen. Nur HTTPS.
package rdap

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// BootstrapURL ist das Bootstrap-Verzeichnis der IANA für Domains.
const BootstrapURL = "https://data.iana.org/rdap/dns.json"

// Bootstrap ordnet Endungen (meist TLDs) ihren RDAP-Server zu.
type Bootstrap struct {
	servers map[string]*url.URL
}

type bootstrapFile struct {
	Services [][][]string `json:"services"`
}

// ParseBootstrap liest dns.json. Je Endung zählt die erste HTTPS-URL;
// Einträge nur mit HTTP-URLs entfallen.
func ParseBootstrap(data []byte) (*Bootstrap, error) {
	var f bootstrapFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("rdap bootstrap: %w", err)
	}
	b := &Bootstrap{servers: map[string]*url.URL{}}
	for _, service := range f.Services {
		if len(service) != 2 {
			continue
		}
		server := firstHTTPS(service[1])
		if server == nil {
			continue
		}
		for _, entry := range service[0] {
			entry = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(entry)), ".")
			if entry != "" {
				b.servers[entry] = server
			}
		}
	}
	if len(b.servers) == 0 {
		return nil, errors.New("rdap bootstrap: no usable services")
	}
	return b, nil
}

func firstHTTPS(urls []string) *url.URL {
	for _, raw := range urls {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			continue
		}
		if !strings.HasSuffix(u.Path, "/") {
			u.Path += "/"
		}
		u.RawPath = ""
		return u
	}
	return nil
}

// Server liefert den RDAP-Server für einen ASCII-Domainnamen über die
// längste passende Endung.
func (b *Bootstrap) Server(name string) (*url.URL, bool) {
	labels := strings.Split(name, ".")
	for i := 1; i < len(labels); i++ {
		if u, ok := b.servers[strings.Join(labels[i:], ".")]; ok {
			copied := *u
			return &copied, true
		}
	}
	return nil, false
}
