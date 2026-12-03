package model

import "time"

// NotifySchemaVersion ist die Version von notifications.json.
const NotifySchemaVersion = 1

// NotifyState merkt sich, welche Benachrichtigungen schon verschickt sind,
// damit jede nur einmal kommt. Der Zustand liegt in einer eigenen Datei
// neben domains.json: er gehört nicht zum Bestand und wird nicht über die
// API ausgeliefert.
type NotifyState struct {
	SchemaVersion int `json:"schema_version"`
	// Expiry sind die verschickten Erinnerungen je Domainname (Punycode)
	Expiry map[string]ExpiryReminder `json:"expiry"`
	// Accounts sind die Konten, deren fehlgeschlagener Sync gemeldet ist,
	// je Konto-ID
	Accounts map[string]SyncAlert `json:"accounts"`
}

// ExpiryReminder sind die verschickten Erinnerungen an ein Ablaufdatum.
// Ändert sich das Datum, etwa nach einer Verlängerung, gelten sie nicht
// mehr, und die Schwellen beginnen von vorn.
type ExpiryReminder struct {
	Expires time.Time `json:"expires"`
	// Days sind die Schwellen in Tagen, die schon erledigt sind
	Days []int `json:"days"`
}

// SyncAlert ist ein gemeldeter Fehler beim Sync eines Kontos. Er bleibt
// stehen, bis der Sync wieder gelingt; so kommt je Fehlerserie eine Meldung.
type SyncAlert struct {
	Since time.Time `json:"since"`
}

// NewNotifyState liefert einen leeren Zustand in der aktuellen Version.
func NewNotifyState() NotifyState {
	return NotifyState{SchemaVersion: NotifySchemaVersion, Expiry: map[string]ExpiryReminder{}, Accounts: map[string]SyncAlert{}}
}
