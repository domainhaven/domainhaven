package rdap

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/domainhaven/domainhaven/model"
)

// Kontakte stehen in einer RDAP-Antwort als Entitäten mit den Rollen
// registrant, administrative und technical und einer jCard (RFC 7095).
// Viele Registries lassen sie weg oder schwärzen Felder: entweder mit einem
// Platzhalter wie "REDACTED FOR PRIVACY" im Wert oder mit einer Liste
// "redacted" nach RFC 9537. Beides wird hier zu Contact.Redacted; der
// Platzhalter selbst wird nie als Wert übernommen.

// entityRoles sind die Rollen der Kontakt-Entitäten (RFC 9083).
var entityRoles = map[string]string{
	"registrant":     model.RoleRegistrant,
	"administrative": model.RoleAdmin,
	"technical":      model.RoleTech,
}

// redactedRoles ordnet die Präfixe der Namen in "redacted" (etwa
// "Registrant Name", "Tech Email") den Rollen zu.
var redactedRoles = map[string]string{
	"registrant":     model.RoleRegistrant,
	"administrative": model.RoleAdmin,
	"admin":          model.RoleAdmin,
	"technical":      model.RoleTech,
	"tech":           model.RoleTech,
}

// redactedFields ordnet die Feldnamen aus "redacted" den Feldern zu.
var redactedFields = map[string]string{
	"name":           model.ContactName,
	"organization":   model.ContactOrganization,
	"organisation":   model.ContactOrganization,
	"email":          model.ContactEmail,
	"e-mail":         model.ContactEmail,
	"phone":          model.ContactPhone,
	"phone ext":      model.ContactPhone,
	"fax":            model.ContactPhone,
	"fax ext":        model.ContactPhone,
	"street":         model.ContactAddress,
	"city":           model.ContactAddress,
	"postal code":    model.ContactAddress,
	"state/province": model.ContactAddress,
	"province":       model.ContactAddress,
	"country":        model.ContactCountry,
}

// redactionMarkers kennzeichnen einen Platzhalter statt eines Werts.
var redactionMarkers = []string{"redacted", "not disclosed", "data protected", "withheld", "non-public", "gdpr masked", "please query"}

// maxEntityDepth begrenzt die Verschachtelung der Entitäten.
const maxEntityDepth = 3

type redaction struct {
	Name struct {
		Type        string `json:"type"`
		Description string `json:"description"`
	} `json:"name"`
}

// parseContacts liest die Kontakte aus den Entitäten und der Liste
// "redacted". Je Rolle zählt die erste Entität.
func parseContacts(entities []entity, redacted []redaction) []model.Contact {
	byRole := map[string]*model.Contact{}
	collectContacts(entities, byRole, 0)
	for _, r := range redacted {
		role, field, ok := redactedField(r.Name.Type)
		if !ok {
			role, field, ok = redactedField(r.Name.Description)
		}
		if !ok {
			continue
		}
		c := byRole[role]
		if c == nil {
			c = &model.Contact{Role: role}
			byRole[role] = c
		}
		addRedacted(c, field)
	}
	var out []model.Contact
	for _, role := range model.ContactRoles {
		if c := byRole[role]; c != nil {
			out = append(out, *c)
		}
	}
	return out
}

func collectContacts(entities []entity, byRole map[string]*model.Contact, depth int) {
	if depth > maxEntityDepth {
		return
	}
	for _, e := range entities {
		for _, r := range e.Roles {
			role, ok := entityRoles[strings.ToLower(strings.TrimSpace(r))]
			if !ok || byRole[role] != nil {
				continue
			}
			c := contactFromVCard(e.VCard)
			c.Role = role
			byRole[role] = &c
		}
		collectContacts(e.Entities, byRole, depth+1)
	}
}

// redactedField liest "Registrant Name" als (registrant, name).
func redactedField(s string) (role, field string, ok bool) {
	s = strings.ToLower(strings.Join(strings.Fields(s), " "))
	prefix, rest, found := strings.Cut(s, " ")
	if !found {
		return "", "", false
	}
	if role, ok = redactedRoles[prefix]; !ok {
		return "", "", false
	}
	field, ok = redactedFields[rest]
	return role, field, ok
}

func addRedacted(c *model.Contact, field string) {
	if !slices.Contains(c.Redacted, field) {
		c.Redacted = append(c.Redacted, field)
	}
}

// contactFromVCard liest fn, org, email, tel und adr aus einer jCard.
func contactFromVCard(raw json.RawMessage) model.Contact {
	var c model.Contact
	var card []json.RawMessage
	if len(raw) == 0 || json.Unmarshal(raw, &card) != nil || len(card) != 2 {
		return c
	}
	var props [][]json.RawMessage
	if json.Unmarshal(card[1], &props) != nil {
		return c
	}
	set := func(field string, dst *string, value string) {
		value = cleanText(value)
		switch {
		case value == "" || *dst != "":
		case isRedactionMarker(value):
			addRedacted(&c, field)
		default:
			*dst = value
		}
	}
	for _, p := range props {
		if len(p) < 4 {
			continue
		}
		var key string
		if json.Unmarshal(p[0], &key) != nil {
			continue
		}
		switch strings.ToLower(key) {
		case "fn":
			set(model.ContactName, &c.Name, jcardText(p[3]))
		case "org":
			set(model.ContactOrganization, &c.Organization, jcardText(p[3]))
		case "email":
			set(model.ContactEmail, &c.Email, jcardText(p[3]))
		case "tel":
			set(model.ContactPhone, &c.Phone, strings.TrimPrefix(jcardText(p[3]), "tel:"))
		case "adr":
			street, country := jcardAddress(p[1], p[3])
			set(model.ContactAddress, &c.Address, street)
			set(model.ContactCountry, &c.Country, country)
		}
	}
	return c
}

// jcardText liest einen Wert, der ein String oder eine Liste von Strings ist.
func jcardText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []json.RawMessage
	if json.Unmarshal(raw, &parts) != nil {
		return ""
	}
	var out []string
	for _, p := range parts {
		if v := strings.TrimSpace(jcardText(p)); v != "" {
			out = append(out, v)
		}
	}
	return strings.Join(out, ", ")
}

// jcardAddress liest adr: sieben Teile (Postfach, Zusatz, Straße, Ort,
// Region, Postleitzahl, Land) oder nur den Parameter "label". Das Land
// steht im letzten Teil oder im Parameter "cc".
func jcardAddress(params, value json.RawMessage) (address, country string) {
	var p struct {
		Label string `json:"label"`
		CC    string `json:"cc"`
	}
	_ = json.Unmarshal(params, &p)
	var parts []json.RawMessage
	if json.Unmarshal(value, &parts) == nil && len(parts) == 7 {
		var lines []string
		for _, part := range parts[:6] {
			if v := strings.TrimSpace(jcardText(part)); v != "" {
				lines = append(lines, v)
			}
		}
		address = strings.Join(lines, ", ")
		country = strings.TrimSpace(jcardText(parts[6]))
	}
	if address == "" {
		address = p.Label
	}
	if country == "" {
		country = p.CC
	}
	return address, country
}

func isRedactionMarker(s string) bool {
	s = strings.ToLower(s)
	return slices.ContainsFunc(redactionMarkers, func(m string) bool { return strings.Contains(s, m) })
}
