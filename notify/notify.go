// Package notify verschickt Benachrichtigungen: Erinnerungen an Abläufe und
// Meldungen über fehlgeschlagene Syncs. Der Kanal steckt hinter Notifier;
// ntfy ist die erste Implementierung.
package notify

import "context"

// Prioritäten wie bei ntfy: 1 (min) bis 5 (max). Null heißt Default des Kanals.
const (
	PriorityMin     = 1
	PriorityLow     = 2
	PriorityDefault = 3
	PriorityHigh    = 4
	PriorityMax     = 5
)

// Message ist eine Benachrichtigung. Alle Texte sind Klartext.
type Message struct {
	Title string
	Body  string
	// Priority ist 1 bis 5; null heißt Default
	Priority int
	// Tags sind Schlagworte; ntfy zeigt bekannte als Emoji
	Tags []string
	// Click ist ein Link, der beim Antippen öffnet; optional
	Click string
}

// Notifier verschickt eine Benachrichtigung. Ein Fehler nennt nie
// Zugangsdaten und keine Antwort des Dienstes.
type Notifier interface {
	Notify(ctx context.Context, m Message) error
}
