package rdap

import (
	"slices"
	"testing"

	"github.com/domainhaven/domainhaven/model"
)

// Antwort einer Registry mit einem sichtbaren Tech-Kontakt, einem Halter
// mit Platzhaltern und einer Liste "redacted" nach RFC 9537.
const contactsResponse = `{
  "objectClassName": "domain",
  "ldhName": "example-org.test",
  "entities": [
    {"roles": ["registrar"], "vcardArray": ["vcard", [["fn", {}, "text", "Example Registrar"]]],
     "entities": [
       {"roles": ["technical"], "vcardArray": ["vcard", [
         ["version", {}, "text", "4.0"],
         ["fn", {}, "text", "Hostmaster"],
         ["org", {}, "text", "Example Hosting Ltd"],
         ["email", {}, "text", "hostmaster@example-net.test"],
         ["tel", {"type": "voice"}, "uri", "tel:+44.2012345678"],
         ["adr", {}, "text", ["", "", "1 High Street", "London", "", "N1 1AA", "GB"]]
       ]]}
     ]},
    {"roles": ["registrant"], "vcardArray": ["vcard", [
      ["fn", {}, "text", "REDACTED FOR PRIVACY"],
      ["org", {}, "text", "Example Org"],
      ["adr", {"cc": "DE"}, "text", ["", "", "", "", "", "", ""]],
      ["email", {}, "text", "Please query the RDAP service of the registrar of record"]
    ]]}
  ],
  "redacted": [
    {"name": {"type": "Registrant Phone"}, "method": "removal"},
    {"name": {"type": "Admin Email"}, "method": "removal"},
    {"name": {"description": "Tech Phone Ext"}, "method": "removal"},
    {"name": {"type": "Registry Domain ID"}, "method": "removal"}
  ]
}`

func TestParseReadsContactsAndRedactions(t *testing.T) {
	t.Parallel()
	// Act
	r, err := Parse([]byte(contactsResponse), "example-org.test")

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	roles := make([]string, 0, len(r.Contacts))
	for _, c := range r.Contacts {
		roles = append(roles, c.Role)
	}
	if !slices.Equal(roles, []string{model.RoleRegistrant, model.RoleAdmin, model.RoleTech}) {
		t.Fatalf("roles = %v", roles)
	}
	registrant, admin, tech := r.Contacts[0], r.Contacts[1], r.Contacts[2]
	if registrant.Name != "" || registrant.Organization != "Example Org" || registrant.Country != "DE" {
		t.Errorf("registrant = %+v", registrant)
	}
	if !slices.Equal(registrant.Redacted, []string{model.ContactName, model.ContactEmail, model.ContactPhone}) {
		t.Errorf("registrant redacted = %v", registrant.Redacted)
	}
	if admin.Visible() || !slices.Equal(admin.Redacted, []string{model.ContactEmail}) {
		t.Errorf("admin = %+v, want only a redacted e-mail", admin)
	}
	want := model.Contact{Role: model.RoleTech, Name: "Hostmaster", Organization: "Example Hosting Ltd", Email: "hostmaster@example-net.test",
		Phone: "+44.2012345678", Address: "1 High Street, London, N1 1AA", Country: "GB", Redacted: []string{model.ContactPhone}}
	if tech.Name != want.Name || tech.Organization != want.Organization || tech.Email != want.Email || tech.Phone != want.Phone ||
		tech.Address != want.Address || tech.Country != want.Country || !slices.Equal(tech.Redacted, want.Redacted) {
		t.Errorf("tech = %+v\nwant %+v", tech, want)
	}
}

func TestParseWithoutContactsLeavesThemEmpty(t *testing.T) {
	t.Parallel()
	// Act
	r, err := Parse(fixture(t, "domain-example-com.test.json"), "example-com.test")

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Contacts) != 0 {
		t.Errorf("contacts = %+v, want none (only registrar and abuse entities)", r.Contacts)
	}
}

func TestContactValuesAreCleaned(t *testing.T) {
	t.Parallel()
	// Arrange
	data := `{"ldhName": "example-org.test", "entities": [{"roles": ["registrant"], "vcardArray": ["vcard", [
	  ["fn", {}, "text", "Mallory\u202e<script>\n"]]]}]}`

	// Act
	r, err := Parse([]byte(data), "example-org.test")

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Contacts) != 1 || r.Contacts[0].Name != "Mallory <script>" {
		t.Errorf("contacts = %+v", r.Contacts)
	}
}
