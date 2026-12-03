package model

import "time"

// ContactsSchemaVersion ist die Version von contacts.json.
const ContactsSchemaVersion = 1

// Rollen der Kontakte, wie RDAP (RFC 9083) sie nennt.
const (
	RoleRegistrant = "registrant"
	RoleAdmin      = "administrative"
	RoleTech       = "technical"
)

// ContactRoles sind die Rollen, die die Detailseite zeigt, in dieser Reihenfolge.
var ContactRoles = []string{RoleRegistrant, RoleAdmin, RoleTech}

// Felder eines Kontakts; dieselben Namen stehen in Contact.Redacted.
const (
	ContactName         = "name"
	ContactOrganization = "organization"
	ContactEmail        = "email"
	ContactPhone        = "phone"
	ContactAddress      = "address"
	ContactCountry      = "country"
)

// ContactFields sind die Felder eines Kontakts in der Reihenfolge der Anzeige.
var ContactFields = []string{ContactName, ContactOrganization, ContactEmail, ContactPhone, ContactAddress, ContactCountry}

// Contact ist ein Kontakt einer Domain aus RDAP. Leere Felder hat die
// Registry nicht veröffentlicht; Redacted nennt die Felder, die sie
// ausdrücklich als geschwärzt kennzeichnet.
type Contact struct {
	Role         string   `json:"role"`
	Name         string   `json:"name,omitempty"`
	Organization string   `json:"organization,omitempty"`
	Email        string   `json:"email,omitempty"`
	Phone        string   `json:"phone,omitempty"`
	Address      string   `json:"address,omitempty"`
	Country      string   `json:"country,omitempty"`
	Redacted     []string `json:"redacted,omitempty"`
}

// Visible meldet, ob der Kontakt mindestens ein veröffentlichtes Feld hat.
func (c Contact) Visible() bool {
	return c.Name != "" || c.Organization != "" || c.Email != "" || c.Phone != "" || c.Address != "" || c.Country != ""
}

// ContactRecord ist der zwischengespeicherte RDAP-Stand einer Domain für
// die Detailseite: Kontakte und Nameserver aus der Antwort der Registry.
// Schlägt eine spätere Abfrage fehl, bleiben die Daten der letzten
// erfolgreichen stehen, und Error nennt den Grund.
type ContactRecord struct {
	CheckedAt   time.Time  `json:"checked_at"`
	LastSuccess *time.Time `json:"last_success,omitempty"`
	Server      string     `json:"server,omitempty"`
	// NoService heißt: Die Registry der Endung bietet kein RDAP an (etwa .de, .eu).
	NoService   bool       `json:"no_service,omitempty"`
	NotFound    bool       `json:"not_found,omitempty"`
	Error       string     `json:"error,omitempty"`
	Nameservers []string   `json:"nameservers,omitempty"`
	LastChanged *time.Time `json:"last_changed,omitempty"`
	Contacts    []Contact  `json:"contacts,omitempty"`
}

// ContactFor liefert den Kontakt einer Rolle, falls die Registry ihn nennt.
func (r ContactRecord) ContactFor(role string) (Contact, bool) {
	for _, c := range r.Contacts {
		if c.Role == role {
			return c, true
		}
	}
	return Contact{}, false
}

// ContactCache ist der Inhalt von contacts.json, je Domainname (Punycode).
type ContactCache struct {
	SchemaVersion int                      `json:"schema_version"`
	Domains       map[string]ContactRecord `json:"domains"`
}

// NewContactCache liefert einen leeren Cache in der aktuellen Version.
func NewContactCache() ContactCache {
	return ContactCache{SchemaVersion: ContactsSchemaVersion, Domains: map[string]ContactRecord{}}
}
