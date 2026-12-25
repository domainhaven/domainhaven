// Package model enthält die Datentypen von DomainHaven.
package model

import (
	"math"
	"regexp"
	"time"
)

// CurrentSchemaVersion ist die Version von domains.json, die diese Version
// schreibt. Version 2 bringt die Preise vom Registrar (Domain.Prices) und
// den Preisverlauf (Dataset.Prices); store liest Version 1 weiter.
const CurrentSchemaVersion = 2

// Source sagt, woher ein Datensatz stammt.
type Source string

const (
	SourceRegistrar Source = "registrar"
	SourceManual    Source = "manual"
	SourceRDAP      Source = "rdap"
	// SourceUnknown steht an Preisen, deren Herkunft nicht bekannt ist.
	SourceUnknown Source = "unknown"
)

// Domain ist eine Domain im Portfolio. Name ist immer Punycode (ASCII).
type Domain struct {
	Name      string     `json:"name"`
	Account   string     `json:"account,omitempty"`
	Status    string     `json:"status,omitempty"`
	Locked    *bool      `json:"locked,omitempty"`
	Expires   *time.Time `json:"expires,omitempty"`
	Created   *time.Time `json:"created,omitempty"`
	AutoRenew *bool      `json:"auto_renew,omitempty"`
	// Cost ist der von Hand eingetragene Verlängerungspreis.
	Cost *Cost `json:"cost,omitempty"`
	// Prices sind die aktuellen Preise, die die Registrar-API meldet.
	Prices    []Price    `json:"prices,omitempty"`
	Source    Source     `json:"source"`
	FetchedAt *time.Time `json:"fetched_at,omitempty"`
	// Notes sind Notizen zu einer manuell eingetragenen Domain.
	Notes string `json:"notes,omitempty"`
	// RDAP sind die Daten der letzten RDAP-Abfrage; nur bei manuellen Domains.
	RDAP *RDAPInfo `json:"rdap,omitempty"`
	// FilledFrom nennt bei Registrar-Domains die Felder, die der Registrar
	// leer ließ und die aus einer anderen Quelle stammen, mit ihrem
	// JSON-Namen als Schlüssel, etwa {"created": "rdap"}. Ein Feld ohne
	// Eintrag stammt vom Registrar.
	FilledFrom map[string]Source `json:"filled_from,omitempty"`
	// RDAPCheckedAt ist die letzte RDAP-Abfrage zum Ergänzen, auch wenn sie
	// nichts ergab; sie bestimmt, wann wieder gefragt wird.
	RDAPCheckedAt *time.Time `json:"rdap_checked_at,omitempty"`
	// ArchivedAt ist der Zeitpunkt, zu dem der Benutzer die Domain
	// archiviert hat oder der Sync sie archiviert, weil ihr Konto sie nicht
	// mehr nennt.
	// Archivierte Domains fehlen in Übersicht, Fristen und
	// Statistik und werden nicht mehr über RDAP abgefragt; ihre Daten und
	// ihr Preisverlauf bleiben stehen. Das Feld ist optional, deshalb
	// bleibt die Schemaversion 2.
	ArchivedAt *time.Time `json:"archived_at,omitempty"`
	// LostAt ist der Zeitpunkt, zu dem der Sync die Domain archiviert hat,
	// weil ihr Konto abgerufen wurde und sie nicht mehr nannte. Nennt der
	// Registrar sie wieder, holt der Sync sie aus dem Archiv; eine vom
	// Benutzer archivierte Domain bleibt archiviert. Optional, deshalb bleibt
	// die Schemaversion 2.
	LostAt *time.Time `json:"lost_at,omitempty"`
}

// Archived meldet, ob die Domain archiviert ist.
func (d Domain) Archived() bool { return d.ArchivedAt != nil }

// JSON-Namen der Felder, die aus RDAP ergänzt werden können.
const (
	FieldCreated = "created"
	FieldExpires = "expires"
	FieldStatus  = "status"
)

// FilledBy liefert die Quelle eines ergänzten Feldes oder "", wenn der Wert
// vom Registrar stammt oder fehlt.
func (d Domain) FilledBy(field string) Source { return d.FilledFrom[field] }

// RDAPInfo ist das Ergebnis der RDAP-Abfragen einer Domain. Schlägt eine
// Abfrage fehl, bleiben die Daten der letzten erfolgreichen stehen, und
// Error nennt den Grund.
type RDAPInfo struct {
	Registrar   string     `json:"registrar,omitempty"`
	Status      []string   `json:"status,omitempty"`
	Nameservers []string   `json:"nameservers,omitempty"`
	Registered  *time.Time `json:"registered,omitempty"`
	Expires     *time.Time `json:"expires,omitempty"`
	LastChanged *time.Time `json:"last_changed,omitempty"`
	Server      string     `json:"server,omitempty"`
	CheckedAt   time.Time  `json:"checked_at"`
	LastSuccess *time.Time `json:"last_success,omitempty"`
	Error       string     `json:"error,omitempty"`
}

// ExpiryDate liefert das Ablaufdatum und seine Quelle. Bei manuellen
// Domains geht das Datum aus RDAP dem von Hand eingetragenen vor; bei
// Registrar-Domains gilt immer das Datum des Registrars.
func (d Domain) ExpiryDate() (*time.Time, Source) {
	if d.Source == SourceManual && d.RDAP != nil && d.RDAP.Expires != nil {
		return d.RDAP.Expires, SourceRDAP
	}
	if d.Expires == nil {
		return nil, ""
	}
	if src := d.FilledBy(FieldExpires); src != "" {
		return d.Expires, src
	}
	return d.Expires, d.Source
}

// Cost ist der Verlängerungspreis einer Domain. Renewal ist ein Dezimalstring
// (z. B. "12.50"), damit keine Rundungsfehler durch float entstehen.
type Cost struct {
	Renewal  string `json:"renewal"`
	Currency string `json:"currency"`
}

// RegistrarAccount ist ein Zugang bei einem Registrar. Secrets enthält nur
// Referenzen (z. B. Namen von Umgebungsvariablen), nie Werte.
type RegistrarAccount struct {
	ID      string `json:"id"`
	Adapter string `json:"adapter"`
	Label   string `json:"label,omitempty"`
	// Endpoint wählt einen der bekannten API-Endpunkte des Adapters (z. B.
	// "ote" für das Testsystem von INWX). Leer heißt Produktivsystem.
	Endpoint string            `json:"endpoint,omitempty"`
	Secrets  map[string]string `json:"secrets,omitempty"`
	// Origin sagt, woher das Konto stammt. Es steht nie in config.json:
	// wer Konten zurückschreibt, soll erkannte Konten nicht festschreiben.
	Origin AccountOrigin `json:"-"`
}

// AccountOrigin sagt, woher ein Registrar-Konto stammt.
type AccountOrigin string

const (
	// OriginConfig ist ein Konto aus config.json.
	OriginConfig AccountOrigin = "config"
	// OriginDetected ist ein Konto, das aus den Namen der
	// Umgebungsvariablen mit Zugangsdaten erkannt wurde.
	OriginDetected AccountOrigin = "detected"
)

// accountIDPattern hält IDs kurz und für Dateinamen und URLs geeignet.
var accountIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// ValidAccountID meldet, ob id als Konto-ID erlaubt ist.
func ValidAccountID(id string) bool { return accountIDPattern.MatchString(id) }

// Name liefert das Label oder, falls leer, die ID.
func (a RegistrarAccount) Name() string {
	if a.Label != "" {
		return a.Label
	}
	return a.ID
}

// Dataset ist der Inhalt von domains.json.
type Dataset struct {
	SchemaVersion int             `json:"schema_version"`
	Domains       []Domain        `json:"domains"`
	Accounts      []AccountStatus `json:"accounts,omitempty"`
	// Prices ist der Preisverlauf je Domainname (Punycode). Er bleibt
	// stehen, wenn eine Domain aus dem Bestand verschwindet.
	Prices map[string][]PriceSnapshot `json:"prices,omitempty"`
	// Changes ist der Änderungsverlauf je Domainname (Punycode), ohne
	// Preise. Wie der Preisverlauf bleibt er stehen, wenn eine Domain aus
	// dem Bestand verschwindet. Optional, deshalb bleibt die Schemaversion 2.
	Changes map[string][]Change `json:"changes,omitempty"`
	// HistorySince ist der Beginn des Änderungsverlaufs. Fehlt es, ist der
	// nächste Lauf der Ausgangsstand und schreibt keine Änderungen, damit
	// das Update keine Flut von Scheinänderungen erzeugt.
	HistorySince *time.Time `json:"history_since,omitempty"`
}

// AccountStatus ist das Ergebnis des letzten Syncs eines Registrar-Kontos.
// Error ist leer, wenn der letzte Versuch gelungen ist. Nach einem Fehler
// bleiben die Domains aus dem letzten erfolgreichen Sync stehen.
type AccountStatus struct {
	ID      string `json:"id"`
	Adapter string `json:"adapter"`
	Label   string `json:"label,omitempty"`
	// Origin fehlt in Daten älterer Versionen; leer heißt config.json.
	Origin      AccountOrigin `json:"origin,omitempty"`
	LastAttempt time.Time     `json:"last_attempt"`
	LastSuccess *time.Time    `json:"last_success,omitempty"`
	Error       string        `json:"error,omitempty"`
	// NotConfigured heißt: das Konto steht nicht mehr in der Konfiguration
	// (etwa eine umbenannte Variable). Seine Domains bleiben stehen, bis der
	// Benutzer sie archiviert oder das Konto wieder einrichtet.
	NotConfigured bool `json:"not_configured,omitempty"`
	Domains       int  `json:"domains"`
}

// NewDataset liefert einen leeren Datenbestand in der aktuellen Schemaversion.
func NewDataset() Dataset {
	return Dataset{SchemaVersion: CurrentSchemaVersion, Domains: []Domain{}}
}

// Deadline wird aus Domain.Expires abgeleitet und nicht gespeichert.
type Deadline struct {
	Domain   string    `json:"domain"`
	Expires  time.Time `json:"expires"`
	DaysLeft int       `json:"days_left"`
}

// DeadlineFor berechnet die Frist einer Domain relativ zu now. ok ist false,
// wenn kein Ablaufdatum bekannt ist. Angebrochene Tage zählen als ganzer Tag.
func DeadlineFor(d Domain, now time.Time) (deadline Deadline, ok bool) {
	expires, _ := d.ExpiryDate()
	if expires == nil {
		return Deadline{}, false
	}
	days := int(math.Ceil(expires.Sub(now).Hours() / 24))
	return Deadline{Domain: d.Name, Expires: *expires, DaysLeft: days}, true
}
