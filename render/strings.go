package render

import (
	"fmt"
	"strings"
)

// messages enthält alle Texte der erzeugten Seiten. Eine Übersetzung ist
// ein zweiter Wert dieses Typs; ausgewählt wird über msg. Platzhalter sind
// fmt-Verben, ihre Reihenfolge steht beim Feld. Die Werte sind HTML: sie
// dürfen Auszeichnung enthalten, aber nie Daten von außen.
type messages struct {
	DateLayout     string // Go-Layout für ein Datum
	DateTimeLayout string // Go-Layout für Datum und Uhrzeit

	// count wählt Singular oder Plural; n ist schon eingesetzt.
	Count func(n int, one, other string) string

	Domain, Domains                   string
	Day, Days                         string
	RegistrarAccount, RegistrarAccnts string
	ManualDomain, ManualDomains       string

	Updated string // %s: Datum und Uhrzeit; reiner Text in updated.md
	AuthOff string // Hinweis in der Kopfzeile bei DOMAINHAVEN_AUTH=none
	DevMode string // Hinweis in der Kopfzeile bei DOMAINHAVEN_ENV=dev

	// Fußleiste: laufende Version
	FooterVersion      string // %s: Version ("0.1.0", "edge", "dev")
	FooterReleaseTitle string // title des Versionslinks bei einem Release
	FooterCommitTitle  string // title des Commit-Links
	FooterCommitDated  string // title des Commit-Links; %s: Datum des Commits

	// Kopfzeile und Fußleiste
	SkipLink      string
	HomeLabel     string // aria-label des Logos
	AddDomainLink string
	FooterNote    string

	// Hauptmenü der Kopfzeile (menu.json)
	MenuOverview, MenuDomains, MenuStats, MenuRegistrars string

	// Seite "Add domain"
	AddDomain addDomainUI

	// Übersicht
	OverviewTitle    string
	NeedLook         string // %s: Anzahl Domains, z. B. "3 domains"
	NeedLookSyncOnly string // %s: Anzahl fehlgeschlagener Konten
	AreFine, IsFine  string // %d: Anzahl; IsFine für genau eine
	NeedsLookOne     string
	NoticeNeedsLook  string // Zeilen ohne Domain oder Konto, etwa ein Update
	NoticesNeedLook  string // {n}: Anzahl
	AllFine          string
	NoDomains        string // %s: Link-Ziel der Seite "Add domain"
	SectionAttention string
	GoodSummary      string // %s: Anzahl Domains, %s: Domain, %s: Datum (je mit span für notices.js)
	ShowTable        string // %s: Link-Ziel der Domains-Seite
	LastSuccess      string // %s: Datum und Uhrzeit des letzten Erfolgs eines fehlgeschlagenen Kontos
	SyncsFailed      string // %d: Anzahl fehlgeschlagener Konten, in der Sync-Zeile
	OldestSync       string // %s: ältester letzter Erfolg, in der Sync-Zeile
	SyncDetails      string // %s: Link-Ziel der Seite "Registrars"
	SyncNever        string

	// Dashboard auf der Übersicht
	SectionExpiry    string
	BucketsLabel     string // aria-label der Gruppenliste
	BucketExpired    string // %d: Anzahl
	BucketImminent   string // %d: Anzahl, %d: Tage
	BucketComing     string // %d: Anzahl, %d: erster Tag, %d: letzter Tag
	BucketLater      string // %d: Anzahl, %d: Tage
	BucketUnknown    string // %s: Anzahl Domains
	SectionTimeline  string // %d: Monate
	TimelineLabel    string // %d: Monate; aria-label der Monatsliste
	TimelineExpiring string // für Screenreader nach der Zahl eines Monats
	TimelineLater    string // %d: Anzahl, %s: Link-Ziel der Statistik
	NextAll          string // %s: Link-Ziel der Fristen-Seite

	// Gründe und Hinweise auf der Übersicht
	TagExpired            string // %s: Anzahl Tage, z. B. "8 days"
	TagSoon               string // %s: Anzahl Tage
	TagUnlocked           string
	TagUnknown            string
	TagSyncFailed         string
	TagNotConfigured      string
	TagTransfer           string
	HintTransfer          string // %s: Registrar
	HintExpired           string // %s: Datum, %s: Registrar
	HintSoonOff           string // %s: Registrar
	HintSoonOn            string
	HintSoonManual        string // %s: Registrar
	HintUnlocked          string // %s: Registrar
	HintUnknown           string // %s: Link-Ziel der Seite "Add domain"
	HintSyncFailed        string // %s: Fehlermeldung
	HintNotConfigured     string // %s: Anzahl Domains, %s: Link-Ziel der Seite Registrars
	ArchiveAccount        string // %s: Anzahl Domains
	ArchiveAccountLabel   string // %s: Anzahl Domains, %s: Konto
	ArchiveAccountConfirm string // %s: Anzahl Domains, %s: Konto
	ArchiveAccountDone    string // %s: Anzahl Domains
	DaysLeft              string // %s: Anzahl Tage

	// Domains und ihre Unterseiten
	DomainsTitle                         string
	ViewsLabel                           string
	ViewAll                              string
	ViewByExpiry                         string
	ViewManual                           string
	DomainsLead                          string // %s: Anzahl Domains, %s: Anzahl Konten
	DomainsAbout                         string // Zusammenfassung der eingeklappten Erklärung
	DomainsMore                          string
	DeadlinesTitle                       string
	DeadlinesLead                        string // %d: Tage für "bald"
	ManualTitle                          string
	ManualLead                           string // %s: Link-Ziel der Seite "Add domain"
	ManualAbout, ManualMore, ShowDetails string
	ManualCount                          string // %s: Anzahl
	NoDomainsYet                         string
	NoManualDomains                      string

	// Archivierte Domains: Hinweis in der Liste und Marke am Namen
	ArchivedHidden  string // %s: Anzahl archivierter Domains
	ArchivedTag     string
	AccountArchived string // %s: Anzahl archivierter Domains, %s: Link-Ziel der Domains-Seite
	// Kalender-Abo unten auf der Fristen-Seite
	SectionCalendar             string
	CalendarLead                string
	CalendarAbout, CalendarMore string
	Calendar                    keyLinkUI

	// Registrare und Kontoseiten
	RegistrarsTitle                 string
	RegistrarsLead                  string // %s: Anzahl Konten
	RegistrarsAbout, RegistrarsMore string // Link-Ziel der manuellen Domains
	ConfiguredAbout                 string
	NoAccounts                      string
	SyncFailedFor                   string // %s: Kontoname, %s: Link auf die Kontoseite
	NotConfiguredFor                string // %s: Kontoname, %s: Link auf die Kontoseite
	AccountDetails                  string
	AccountFailed                   string // %s: Fehlermeldung
	AccountNotConfigured            string // %s: Link-Ziel der Seite Registrars
	NoAccountDomain                 string
	BackToAccounts                  string // %s: Link-Ziel der Registrare

	// Konten in config.json, auf der Seite Registrars
	SectionConfigured string
	ConfiguredLead    string
	AccountsUI        accountsUI

	// Suche, Filter und Sortierung der Domainliste (Domains, Deadlines)
	ListUI listUI

	// Spalten und Zeilen der Tabellen
	ColDomain, ColAccount, ColAdapter, ColDomains, ColExpires, ColDaysLeft string
	ColRegistrar, DaysUnknown                                              string
	ColLock, ColAutoRenew, ColStatus, ColRenewal, ColSource, ColAttention  string
	ColLastAttempt, ColLastSuccess, ColAccountID, ColNotes                 string
	ColRegistrarRDAP, ColRegisteredRDAP, ColChangedRDAP, ColStatusRDAP     string
	ColNameserversRDAP, ColRDAPServer, ColRDAPChecked, ColRDAPResult       string
	ColRDAPLastSuccess, RDAPNotChecked                                     string

	Locked, Unlocked, Yes, No, OK, Failed       string
	ColOrigin, OriginConfig, OriginDetected     string
	SourceAPI, SourceManual, SourceManualRDAP   string
	ExpiryFromRDAP, ExpiryByHand, ExpiryFromAPI string
	FromRDAP, FromRDAPTitle                     string // Marke an Werten, die nicht vom Registrar stammen
	Expired                                     string // %s: Anzahl Tage
	Soon                                        string // %s: Anzahl Tage

	// Statistik
	MonthLayout, YearLayout, MonthYearLayout string // Go-Layouts für die Monatsspalten
	Account, Accounts, Year, Years           string
	StatsTitle                               string
	StatsSummary                             string // %s: Anzahl Domains, %s: Anzahl Konten
	StatsInWindow                            string // %d: Anzahl
	StatsInWindowOne                         string
	StatsSoonPart                            string // %d: Anzahl, %d: Tage für "bald"
	StatsExpiredPart                         string // %d: Anzahl
	SectionExpiries, SectionByAccount        string
	SectionByTLD, SectionCosts               string
	SectionProtection, SectionRegistered     string
	SectionPerDomain                         string
	ExpiredColumn, ShowAsTable               string
	ExpiriesLater, ExpiriesUnknown           string // %d: Anzahl
	ColMonth, ColExpiring                    string
	ColWithinDays                            string // %d: Tage für "bald"
	ColRegistered, ColAge                    string
	ColPriceAdded, ColPriceRenewed           string
	SectionRenewals                          string
	RenewalsLead                             string
	ColRenewals, ColPaid, ColYear            string
	PriceOn                                  string // %s: Betrag, %s: Datum
	ExclVAT                                  string // Zusatz an Nettopreisen
	// CurrencySymbols sind die Zeichen, die en-GB vor einen Betrag setzt;
	// andere Währungen stehen als Code davor
	CurrencySymbols                          map[string]string
	ThousandsSep, DecimalSep                 string
	NoAccountKey                             string
	CostsNone                                string // %s: Link-Ziel manuelle Domains
	CostsKnown                               string // %d: Anzahl, %s: Anzahl Domains, %s: Summen, %s: Link-Ziel manuelle Domains
	RowLock, RowAutoRenew                    string
	CountLocked, CountUnlocked, CountUnknown string // %d: Anzahl
	CountOn, CountOff                        string // %d: Anzahl
	OfTotal                                  string // %d: Anzahl, %d: Gesamtzahl
	Decade                                   string // %s: erstes Jahr des Jahrzehnts
	RegisteredNone                           string
	RegisteredKnown                          string // %d: Anzahl, %s: Anzahl Domains
	PerDomainSummary                         string // %s: Anzahl Domains
	// Schlüssel für Dashboards unten auf der Statistik-Seite
	SectionWidget                       string
	WidgetLead                          string
	WidgetAbout, WidgetMore, WidgetLink string
	SummaryKey                          keyLinkUI

	// Detailseite einer Domain
	Detail detailUI

	// Änderungsverlauf auf der Detailseite und der Übersicht
	History historyUI
}

// enGB ist British English, die Sprache der Oberfläche.
var enGB = messages{
	DateLayout:     "2 Jan 2006",
	DateTimeLayout: "2 Jan 2006, 15:04 UTC",
	Count: func(n int, one, other string) string {
		if n == 1 {
			return "1 " + one
		}
		return fmt.Sprintf("%d %s", n, other)
	},
	Domain: "domain", Domains: "domains",
	Day: "day", Days: "days",
	RegistrarAccount: "registrar account", RegistrarAccnts: "registrar accounts",
	ManualDomain: "manual domain", ManualDomains: "manual domains",

	Updated: "updated %s",
	AuthOff: "<span class=\"dh-header-note\" title=\"Sign-in is switched off (DOMAINHAVEN_AUTH=none). Anyone who can reach this address can use DomainHaven.\">auth<span class=\"dh-wide\">entication is</span> off</span>",
	DevMode: "<span class=\"dh-header-note dh-header-note-dev\" title=\"Development mode (DOMAINHAVEN_ENV=dev): error details, version without sign-in, http:// for ntfy. Not meant for an instance that others can reach.\">DEV<span class=\"dh-wide\"> – do not run publicly</span></span>",

	FooterVersion:      "DomainHaven %s",
	FooterReleaseTitle: "Release notes of this version",
	FooterCommitTitle:  "Commit of this build",
	FooterCommitDated:  "Commit of this build, %s",

	SkipLink:       "Skip to content",
	HomeLabel:      "DomainHaven overview",
	AddDomainLink:  "add<span class=\"dh-wide\"> domain</span>",
	MenuOverview:   "overview",
	MenuDomains:    "domains",
	MenuStats:      "stats",
	MenuRegistrars: "registrars",
	FooterNote:     "DomainHaven brings your domains from everywhere to a safe haven.",

	AddDomain: addDomainUI{
		Title: "Add domain",
		Intro: "Add a domain from a registrar without an API, for example Hetzner.",
		About: "About adding a domain",
		More: "DomainHaven stores it in <code>domains.json</code> and checks it through RDAP at every sync. Domains of your registrar accounts with an API are added by the sync; you do not need to add them here. " +
			"<em>Look up</em> checks the name, looks at the domains of each registrar account with an API from its last sync and asks RDAP what the registry knows; nothing is saved. Unicode names such as <code>münchen.de</code> are converted to punycode. " +
			"<em>Account</em> is where the domain is registered, for example <code>Hetzner</code>. <em>Expires</em> is only needed where RDAP has no expiry date, for example for <code>.de</code> and <code>.eu</code>; a date from RDAP takes precedence. <em>Renewal cost</em> is the yearly price, for example <code>12.50</code>.",
		SectionLookup: "// 1. look up",
		SectionSave:   "// 2. save",
		FieldDomain:   "Domain", FieldAccount: "Account", FieldExpires: "Expires",
		FieldRenewal: "Renewal cost", FieldCurrency: "Currency", FieldNotes: "Notes",
		LookUp: "Look up", Save: "Save domain",
		Script: addScriptUI{
			LookingUp:   "Looking up …",
			Saving:      "Saving …",
			Saved:       "Saved {name}. The pages are updated.",
			ShowManual:  "Show the manual domains",
			Unreachable: "The server could not be reached.",
			Failed:      "Request failed (HTTP {status}).",

			FactExisting:    "Already in DomainHaven",
			FromManual:      "entered by hand",
			FromAPI:         "from the registrar API",
			WithAccount:     ", account {account}",
			FactAccount:     "Account {label}",
			Managed:         "manages this domain; it is added by the sync",
			NotManaged:      "does not manage this domain",
			SyncFailed:      "not synced yet; the last sync failed: {error}",
			NotSynced:       "not synced yet; the next sync fetches its domains",
			FactAccounts:    "Registrar accounts",
			NoAccounts:      "none with an API configured",
			FactRDAP:        "RDAP",
			RDAPOff:         "switched off",
			RDAPOK:          "ok, server {server}",
			FactRegistrar:   "Registrar (RDAP)",
			FactExpires:     "Expires (RDAP)",
			NotPublished:    "not published",
			FactRegistered:  "Registered (RDAP)",
			FactStatus:      "Status (RDAP)",
			FactNameservers: "Name servers (RDAP)",
		},
	},

	OverviewTitle:    "Overview",
	NeedLook:         "%s need a look.",
	NeedLookSyncOnly: "%s failed to sync.",
	AreFine:          "%d are fine.",
	IsFine:           "%d is fine.",
	NeedsLookOne:     "1 domain needs a look.",
	NoticeNeedsLook:  "1 notice needs a look.",
	NoticesNeedLook:  "{n} notices need a look.",
	AllFine:          "All domains are fine.",
	NoDomains:        "No domains yet. They appear here after the first successful sync, or <a href=\"?page=%s\">add a domain by hand</a>.",
	SectionAttention: "// needs a look",
	GoodSummary:      "All good: %s, next expiry <span class=\"dh-mono\">%s</span> on %s",
	ShowTable:        "<a href=\"?page=%s\">All domains as a table</a>",
	LastSuccess:      "last success %s",
	SyncsFailed:      "%d failed to sync",
	OldestSync:       "oldest sync %s",
	SyncDetails:      "<a href=\"?page=%s\">Sync per account</a>",
	SyncNever:        "never",

	SectionExpiry:    "// expiry",
	BucketsLabel:     "Domains by expiry",
	BucketExpired:    "%d expired",
	BucketImminent:   "%d within %d days",
	BucketComing:     "%d in %d–%d days",
	BucketLater:      "%d after %d days",
	BucketUnknown:    "%s without a known expiry date, not counted here.",
	SectionTimeline:  "// next %d months",
	TimelineLabel:    "Expiries per month, next %d months",
	TimelineExpiring: "expiring",
	TimelineLater:    "Later: %d. More in the <a href=\"?page=%s\">stats</a>.",
	NextAll:          "<a href=\"?page=%s\">All domains by expiry</a>",

	TagExpired:            "expired %s ago",
	TagSoon:               "%s left",
	TagUnlocked:           "unlocked",
	TagUnknown:            "no expiry date",
	TagSyncFailed:         "sync failed",
	TagNotConfigured:      "not configured",
	TagTransfer:           "transfer in progress",
	HintTransfer:          "A transfer of this domain is in progress. If you did not start it, stop it at %s.",
	HintExpired:           "Expired on %s. Renew it at %s if you still need it.",
	HintSoonOff:           "Auto-renew is off. Turn it on at %s or renew by hand.",
	HintSoonOn:            "Auto-renew is on. Check that the payment method at the registrar is valid.",
	HintSoonManual:        "Renew it at %s.",
	HintUnlocked:          "The transfer lock is off. Turn it on at %s unless you are moving the domain.",
	HintUnknown:           "No expiry date is known and RDAP has none. Enter it by hand on the <a href=\"?page=%s\">add domain</a> page.",
	HintSyncFailed:        "%s The data shown is from the last successful sync.",
	HintNotConfigured:     "This account is no longer configured, for example because a variable was renamed. DomainHaven keeps its %s from the last successful sync. Set it up again on the <a href=\"?page=%s\">Registrars page</a>, or archive the domains you no longer have, all at once here or one by one on their pages.",
	ArchiveAccount:        "Archive %s",
	ArchiveAccountLabel:   "Archive %s of the account %s",
	ArchiveAccountDone:    "%s archived.",
	ArchiveAccountConfirm: "Archive %s of the account %s? Archived domains are hidden from lists and reminders and stay archived even if you set the account up again. You can restore each one on its page.",
	DaysLeft:              "%s left",

	DomainsTitle:    "Domains",
	ViewsLabel:      "Domain views",
	ViewAll:         "all",
	ViewByExpiry:    "by expiry",
	ViewManual:      "entered by hand",
	DomainsLead:     "%s from %s.",
	DomainsAbout:    "About the columns and filters",
	DomainsMore:     "<em>Attention</em> lists only what differs from the usual: a missing transfer lock, auto-renew switched off and status codes other than the normal ones (<code>ok</code>, <code>active</code>, the transfer, update and delete locks and the grace periods after a registration, renewal or transfer). The domain page shows every value. The <em>Source</em> filter says where a row comes from: <em>API</em> is a registrar API, <em>manual</em> an entry by hand, <em>manual, RDAP</em> an entry by hand completed from RDAP. A value marked <span class=\"dh-from\">rdap</span> was missing from the registrar API and comes from RDAP.",
	DeadlinesTitle:  "By expiry",
	DeadlinesLead:   "Earliest first; soon means within %d days.",
	SectionCalendar: "// calendar",
	CalendarLead:    "Subscribe in your calendar app to see every expiry date there, with reminders.",
	CalendarAbout:   "About the calendar link",
	CalendarMore: "Works with Apple Calendar, Google Calendar, Outlook, Thunderbird and others. " +
		"The link contains a secret key and works without signing in: keep it secret, like a password. If it got out, create a new link; the old one stops working.",
	Calendar: keyLinkUI{
		Label:        "Calendar link",
		Loading:      "Loading the calendar link…",
		Copy:         "Copy link",
		Copied:       "Link copied.",
		CopyFailed:   "Copying did not work; select the link and copy it by hand.",
		Open:         "Open in calendar app",
		None:         "There is no calendar link yet. Create one to subscribe in your calendar app.",
		Create:       "Create link",
		Created:      "Link created. Subscribe to it in your calendar apps.",
		Reset:        "Create new link",
		ResetConfirm: "Create a new calendar link? Calendar apps that use the current link stop receiving updates until you subscribe again with the new one.",
		Resetting:    "Creating a new link…",
		ResetDone:    "New link created. Subscribe again with it in your calendar apps.",
		Unreachable:  "DomainHaven is not reachable. Check your connection and try again.",
		Failed:       "The calendar link could not be loaded (status {status}). The log of DomainHaven shows the reason.",
	},
	ManualTitle:     "Entered by hand",
	ManualLead:      "Domains of registrars without an API. <a href=\"?page=%s\">Add a domain</a>.",
	ManualAbout:     "About entries by hand",
	ManualMore:      "DomainHaven checks them through RDAP at every sync where the registry offers RDAP; an expiry date from RDAP takes precedence over one entered by hand.",
	ShowDetails:     "details",
	ManualCount:     "%s.",
	NoDomainsYet:    "No domains yet. They appear here after the first successful sync.",
	NoManualDomains: "No manual domains yet.",
	ArchivedHidden:  "%s archived: hidden here and in the overview, the deadlines and the statistics. Choose <em>Show: archived</em> to see them.",
	ArchivedTag:     "archived",
	AccountArchived: "%s of this account archived; you find them on the <a href=\"?page=%s\">domain list</a> under <em>Show: archived</em>.",

	RegistrarsTitle:      "Registrars",
	RegistrarsLead:       "%s with an API.",
	RegistrarsAbout:      "About origin and registrars without an API",
	RegistrarsMore:       "<em>Origin</em> says whether an account is set up in <code>config.json</code> or was <em>detected</em> from its credential variables. Registrars without an API, such as Hetzner, appear as accounts of the domains <a href=\"?page=%s\">entered by hand</a>.",
	NoAccounts:           "No registrar accounts with an API have been synced yet. Set the credential variables of an account, such as <code>DOMAINHAVEN_INWX_MAIN_USER</code> and <code>DOMAINHAVEN_INWX_MAIN_PASSWORD</code>, or add it under <em>configured accounts</em> below.",
	SyncFailedFor:        "<strong>Sync failed for %s.</strong> The data shown is from the last successful sync. %s",
	NotConfiguredFor:     "<strong>%s is no longer configured.</strong> Its domains from the last successful sync are kept. %s",
	AccountDetails:       "See the account page for details.",
	AccountFailed:        "<strong>The last sync failed:</strong> %s The domains below are from the last successful sync.",
	AccountNotConfigured: "<strong>This account is no longer configured.</strong> The domains below are from its last successful sync. Set it up again on the <a href=\"?page=%s\">Registrars page</a>, or archive the domains you no longer have on their pages.",
	NoAccountDomain:      "No domains for this account.",
	BackToAccounts:       "<a href=\"?page=%s\">Back to the registrars</a>",

	SectionConfigured: "// configured accounts",
	ConfiguredAbout:   "Where accounts and credentials are stored",
	ConfiguredLead: "Accounts are stored in <code>config.json</code> in the data directory. DomainHaven stores only the <em>names</em> of the environment variables that hold the credentials, never the credentials themselves. " +
		"Set the variables, or their <code>_FILE</code> variants, when you start the container. Saving here takes effect without a restart; a variable you set later needs a restart.",
	AccountsUI: accountsUI{
		Loading:       "Loading the accounts …",
		LoadFailed:    "The accounts could not be loaded.",
		None:          "No accounts in config.json yet.",
		AddTitle:      "// add account",
		EditTitle:     "// edit account {id}",
		Adapter:       "Registrar",
		ID:            "Account id",
		IDHint:        "Lowercase letters, digits and dashes, for example inwx-main. It cannot be changed later, because the domains of the account are filed under it.",
		Label:         "Label",
		LabelHint:     "Shown in the interface, for example INWX. Optional.",
		Endpoint:      "Endpoint",
		EndpointHint:  "For INWX, ote is the test system and needs a separate OTE account. For OVHcloud, eu or ca is the region of the account.",
		Default:       "{name} (default)",
		SecretsHint:   "Enter the name of the environment variable, not the secret itself. The suggestions follow the account id.",
		Optional:      "optional, leave empty if not used",
		ManualNote:    "No API: DomainHaven does not sync this account. Use its id or label as the account when you add its domains by hand.",
		ManualLink:    "Add a domain",
		Save:          "Save account",
		SaveChanges:   "Save changes",
		Cancel:        "Cancel",
		Edit:          "edit",
		Remove:        "remove",
		ConfirmRemove: "Remove the account {id} from config.json? Its domains stay in DomainHaven, marked as not configured, until you archive them or set the account up again. Nothing changes at the registrar.",
		Saving:        "Saving …",
		Removing:      "Removing …",
		Saved:         "Saved {id} to config.json.",
		Removed:       "Removed {id} from config.json.",
		SyncStarted:   "A sync has started; the pages update when it is done.",
		SyncRunning:   "A sync is already running; the change applies from the next one.",
		SyncOff:       "Sync is off (serve -no-sync); the change applies at the next sync.",
		SyncFailed:    "The sync could not be started; the log has the reason.",
		Set:           "set",
		NotSet:        "not set",
		NotSetHint:    "Set {ref} or {ref}_FILE and restart DomainHaven.",
		NoAPI:         "no API",
		Detected:      "detected from the environment",
		Adopt:         "adopt into config.json",
		AdoptTitle:    "// adopt account {id} into config.json",
		AdoptHint:     "This account was detected from its credential variables. Saving writes it to config.json, where you can give it a label and change it later.",
		Unreachable:   "The server could not be reached.",
		Failed:        "Request failed (HTTP {status}).",
		SecretLabels: map[string]string{
			"user": "User", "password": "Password", "totp_secret": "TOTP secret", "api_key": "API key",
			"application_key": "Application key", "application_secret": "Application secret", "consumer_key": "Consumer key",
		},
	},

	ListUI: listUI{
		Region:         "Search and filter the domains",
		Search:         "Search",
		SearchHint:     "Name, registrar, account or note. Press / to jump here.",
		Placeholder:    "name, registrar or note",
		Filters:        "Filters",
		FiltersActive:  "Filters ({n})",
		Account:        "Registrar",
		AnyAccount:     "all registrars",
		TLD:            "Top-level domain",
		AnyTLD:         "all",
		Source:         "Source",
		AnySource:      "all",
		Price:          "Renewal price",
		AnyPrice:       "any",
		PriceKnown:     "known",
		PriceUnknown:   "not known",
		Status:         "Show only",
		StatusSoon:     "due soon",
		StatusExpired:  "expired",
		StatusUnlocked: "unlocked",
		StatusRenewOff: "auto-renew off",
		Clear:          "Clear search and filters",
		Count:          "{n} of {total} domains",
		CountOne:       "{n} of 1 domain",
		NoMatch:        "No domain matches the search and filters.",
		Show:           "Show",
		ShowCurrent:    "current",
		ShowArchived:   "archived",
		View:           "View",
		ViewTable:      "table",
		ViewCompact:    "compact",
	},

	ColDomain: "Domain", ColAccount: "Account", ColAdapter: "Adapter", ColDomains: "Domains",
	ColRegistrar: "Registrar", DaysUnknown: "unknown",
	ColExpires: "Expires", ColDaysLeft: "Days left", ColLock: "Lock", ColAutoRenew: "Auto-renew",
	ColStatus: "Status", ColRenewal: "Renewal", ColSource: "Source", ColAttention: "Attention",
	ColOrigin: "Origin", OriginConfig: "<code>config.json</code>", OriginDetected: "detected",
	ColLastAttempt: "Last attempt", ColLastSuccess: "Last success", ColAccountID: "Account ID", ColNotes: "Notes",
	ColRegistrarRDAP: "Registrar (RDAP)", ColRegisteredRDAP: "Registered (RDAP)", ColChangedRDAP: "Last changed (RDAP)",
	ColStatusRDAP: "Status (RDAP)", ColNameserversRDAP: "Name servers (RDAP)", ColRDAPServer: "RDAP server",
	ColRDAPChecked: "RDAP checked", ColRDAPResult: "RDAP result", ColRDAPLastSuccess: "Last RDAP success",
	RDAPNotChecked: "not checked yet",

	Locked: "locked", Unlocked: "unlocked", Yes: "yes", No: "no", OK: "ok", Failed: "failed",
	SourceAPI: "API", SourceManual: "manual", SourceManualRDAP: "manual, RDAP",
	ExpiryFromRDAP: " (RDAP)", ExpiryByHand: " (entered by hand)", ExpiryFromAPI: " (registrar API)",
	FromRDAP: "rdap", FromRDAPTitle: "From RDAP: the registrar did not return this value, so DomainHaven filled it in from the public registry data",
	Expired: "expired %s ago",
	Soon:    "%s",

	MonthLayout: "Jan", YearLayout: "2006", MonthYearLayout: "Jan 2006",
	Account: "account", Accounts: "accounts", Year: "year", Years: "years",
	StatsTitle:        "Stats",
	StatsSummary:      "%s in %s.",
	StatsInWindow:     "%d expire in the next 12 months.",
	StatsInWindowOne:  "1 expires in the next 12 months.",
	StatsSoonPart:     "%d within %d days",
	StatsExpiredPart:  "%d already expired",
	SectionExpiries:   "// expiries, next 12 months",
	SectionByAccount:  "// domains per registrar",
	SectionByTLD:      "// domains per top-level domain",
	SectionCosts:      "// renewal cost per year",
	SectionProtection: "// lock and auto-renew",
	SectionRegistered: "// registered, by decade",
	SectionPerDomain:  "// per domain",
	ExpiredColumn:     "expired",
	ShowAsTable:       "Show as table",
	ExpiriesLater:     "Later: %d.",
	ExpiriesUnknown:   "No known expiry date: %d.",
	ColMonth:          "Month", ColExpiring: "Expiring", ColWithinDays: "Within %d days",
	ColRegistered: "Registered", ColAge: "Age",
	ColPriceAdded: "When added", ColPriceRenewed: "Last renewal",
	SectionRenewals: "// renewals recorded, per year",
	RenewalsLead:    "Renewals DomainHaven noticed because the expiry date moved forward, with the renewal price that applied. Domains renewed before DomainHaven knew their price are not counted.",
	ColRenewals:     "Renewals", ColPaid: "Total", ColYear: "Year",
	PriceOn:         "%s on %s",
	ExclVAT:         " excl. VAT",
	CurrencySymbols: map[string]string{"EUR": "€", "GBP": "£", "USD": "US$"},
	ThousandsSep:    ",", DecimalSep: ".",
	NoAccountKey:     "no account",
	CostsNone:        "No renewal cost is known. Of the registrar APIs DomainHaven reads, only INWX returns prices; you can enter a cost for <a href=\"?page=%s\">domains entered by hand</a>.",
	CostsKnown:       "Known for %d of %s. Total per year: %s. Prices come from the INWX API and from <a href=\"?page=%s\">domains entered by hand</a>; other registrar APIs don't return them.",
	RowLock:          "Transfer lock",
	RowAutoRenew:     "Auto-renew",
	CountLocked:      "%d locked",
	CountUnlocked:    "%d unlocked",
	CountUnknown:     "%d unknown",
	CountOn:          "%d on",
	CountOff:         "%d off",
	OfTotal:          "%d of %d",
	Decade:           "%ss",
	RegisteredNone:   "No registration date is known. Not every registrar API returns one.",
	RegisteredKnown:  "Known for %d of %s. Dates come from the registrar API or RDAP; not every registrar returns one.",
	PerDomainSummary: "%s with registration date, age, expiry and renewal price now, when added and at the last renewal, oldest first",
	SectionWidget:    "// dashboard widget",
	WidgetLead:       "A key for dashboards such as Homepage to show your key figures.",
	WidgetAbout:      "About the dashboard key",
	WidgetMore: "The widget shows the number of domains, how many expire soon and the result of the last sync. " +
		"The dashboard asks <code>api/summary</code> and sends this key in the header <code>Authorization: Bearer</code>; " +
		"<a href=\"https://github.com/domainhaven/domainhaven#homepage-dashboard\">Homepage dashboard</a> in the README has a ready configuration. " +
		"The key opens these figures without signing in: keep it secret, like a password. If it got out, create a new key; the old one stops working.",
	WidgetLink: "<a href=\"?page=%s\">Dashboard widget key</a> on the registrars page",
	SummaryKey: keyLinkUI{
		Label:        "Dashboard key",
		Loading:      "Loading the key…",
		Copy:         "Copy key",
		Copied:       "Key copied.",
		CopyFailed:   "Copying did not work; select the key and copy it by hand.",
		None:         "There is no key yet. Create one to set up a dashboard widget.",
		Create:       "Create key",
		Created:      "Key created. Put it into your dashboard.",
		Reset:        "Create new key",
		ResetConfirm: "Create a new key? Dashboards that use the current key show an error until you put in the new one.",
		Resetting:    "Creating a new key…",
		ResetDone:    "New key created. Put it into your dashboard.",
		Unreachable:  "DomainHaven is not reachable. Check your connection and try again.",
		Failed:       "The key could not be loaded (status {status}). The log of DomainHaven shows the reason.",
	},

	History: historyUI{
		Section:       "// history",
		Since:         "What changed at each sync, newest first, with the value before and after. DomainHaven keeps track of changes since %s.",
		NotStarted:    "DomainHaven starts keeping track of changes at the next sync.",
		NoneSince:     "No changes since %s.",
		SectionRecent: "// recent changes",
		RecentLead:    "Changes from the last %d days, newest first. Each domain page shows its full history.",
		Unknown:       "–",
		Added:         "Added under %s",
		AddedPlain:    "Added",
		Removed:       "No longer listed under %s",
		RemovedPlain:  "No longer listed",
		Archived:      "Archived",
		Restored:      "Restored from the archive",
		Changed:       "%s %s → %s",
		Contacts:      "Contacts changed: %s",
		Fields: map[string]string{
			"expires": "Expiry date", "created": "Registration date", "locked": "Lock",
			"auto_renew": "Auto-renew", "status": "Status", "account": "Account",
			"notes": "Notes", "nameservers": "Name servers",
		},
		On: "on", Off: "off",
		PriceAdded:   "%s recorded: %s",
		PriceChanged: "%s %s → %s",
		PriceRenewed: "Renewed until %s at %s",
		Renewed:      "Renewed at %s",
	},

	Detail: detailUI{
		RecordHeading:       "Record %d: %s",
		Back:                "<a href=\"?page=%s\">Back to all domains</a>",
		SectionRegistration: "// registration",
		SectionStatus:       "// status codes",
		SectionNotes:        "// notes",
		SectionNameservers:  "// name servers",
		SectionPrices:       "// prices",
		SectionContacts:     "// contacts (RDAP)",
		SectionTools:        "// check with external tools",
		ColItem:             "Item", ColValue: "Value",
		ColCode: "Code", ColMeaning: "Meaning", ColNameserver: "Name server",
		ColRole: "Role", ColContact: "Contact",
		RowRegistrarRDAP:  "Registrar (RDAP)",
		RowLastChanged:    "Last changed",
		RowEntered:        "Entered",
		NextStep:          "Next step:",
		RowTransfer:       "Transfer",
		FromRegistrar:     "the registrar API",
		FromRDAP:          "RDAP",
		FromManual:        "the entry by hand",
		MarkManual:        "by hand",
		SourceNote:        "From %s.",
		SourceNoteMarked:  "From %s unless marked.",
		Missing:           "No data for: %s.",
		MissingRegistered: "registration date", MissingChanged: "last change",
		MissingLock: "lock", MissingAutoRenew: "auto-renew", MissingStatus: "status codes",
		MissingNotes: "notes", MissingNameservers: "name servers", MissingPrices: "prices",
		StatusUnknown: "No explanation for this code yet.",
		PriceKinds:    map[string]string{"renewal": "Renewal price", "registration": "Registration price", "transfer": "Transfer price"},
		Roles: map[string]string{
			"registrant": "Registrant", "administrative": "Admin", "technical": "Tech",
		},
		ContactFields: map[string]string{
			"name": "Name", "organization": "Organisation", "email": "E-mail",
			"phone": "Phone", "address": "Address", "country": "Country",
		},
		NotPublished:       "not published",
		Redacted:           "redacted",
		RedactedFields:     "redacted: %s",
		ContactsNotChecked: "Not checked yet. DomainHaven fetches the contacts from RDAP at the next sync and then once a week.",
		ContactsNoService:  "The registry of .%s offers no RDAP service, so there are no contacts to show.",
		ContactsNotFound:   "The registry's RDAP service does not know this domain.",
		ContactsFailed:     "The RDAP lookup failed: %s DomainHaven tries again at the next sync.",
		ContactsNoneShown:  "The registry publishes no personal contact data for this domain. Most registries redact it for privacy. For .com and .net, contact data is held by the registrar's own RDAP service; DomainHaven asks the registry.",
		ContactsFrom:       "From %s.",
		ContactsLastFailed: "The last lookup failed (%s); this is the data from the last successful one.",
		ContactsPrivacy:    "Contact data is stored in <code>contacts.json</code> in the data directory and refreshed once a week.",
		ContactsRegistry: map[string]string{
			"de": "The .de registry (DENIC) publishes no contact data for domain holders and offers no RDAP service. The holder is known to the registrar.",
			"eu": "The .eu registry (EURid) publishes no contact data of private registrants and offers no RDAP service. The registrant is known to the registrar.",
		},
		ToolsLead:      "Plain links to each service with this domain filled in. The check starts when you open the link.",
		SectionArchive: "// archive",
		HintNotes:      "your note",
		HintCode:       "1 code",
		HintCodes:      "%d codes",
		HintServer:     "1 server",
		HintServers:    "%d servers",
		HintChange:     "1 change, on %s",
		HintChanges:    "%d changes, latest %s",
		HintNoContacts: "nothing to show",
		HintArchive:    "hide this domain",
		HintRestore:    "restore this domain",
		ArchiveLead:    "Archive: hide this domain from lists and reminders. You can restore it at any time.",
		ArchivedNote:   "<strong>Archived on %s.</strong> This domain is hidden from the overview, the deadlines and the statistics, and DomainHaven keeps its data and price history as they are. Restore it to show it again.",
		LostNote:       "<strong>Archived by the sync on %s:</strong> its registrar account was synced and no longer lists this domain, for example after a transfer. If the registrar lists it again, the next sync restores it.",
		ArchiveDone:    "Domain archived.",
		RestoreDone:    "Domain restored.",
		Archive: archiveUI{
			Archive:     "Archive domain",
			Restore:     "Restore domain",
			Saving:      "Saving …",
			Unreachable: "The server could not be reached.",
			Failed:      "Request failed (HTTP {status}).",
		},
		Tools: map[string]string{
			"SSL Labs":           "TLS certificate and configuration",
			"VirusTotal":         "reputation and malware reports",
			"Shodan":             "hosts and open ports",
			"PageSpeed Insights": "loading speed of the website",
		},
		StatusCodes: map[string]string{
			"ok":                       "Normal state: no pending operation and no restriction.",
			"active":                   "Normal state: no pending operation and no restriction.",
			"inactive":                 "No name servers are delegated, so the domain does not resolve.",
			"locked":                   "Changes and transfers are blocked.",
			"clienttransferprohibited": "The registrar blocks transfers to another registrar (transfer lock).",
			"servertransferprohibited": "The registry blocks transfers to another registrar.",
			"clientupdateprohibited":   "The registrar blocks changes to the domain's data.",
			"serverupdateprohibited":   "The registry blocks changes to the domain's data.",
			"clientdeleteprohibited":   "The registrar blocks deletion of the domain.",
			"serverdeleteprohibited":   "The registry blocks deletion of the domain.",
			"clientrenewprohibited":    "The registrar blocks renewal of the domain.",
			"serverrenewprohibited":    "The registry blocks renewal of the domain.",
			"clienthold":               "The registrar has taken the domain out of the DNS; it does not resolve.",
			"serverhold":               "The registry has taken the domain out of the DNS; it does not resolve.",
			"pendingcreate":            "A registration is in progress.",
			"pendingdelete":            "The domain is about to be deleted.",
			"pendingrenew":             "A renewal is in progress.",
			"pendingrestore":           "A restore from the redemption period is in progress.",
			"pendingtransfer":          "A transfer to another registrar is in progress.",
			"transferpending":          "A transfer of the domain is waiting to be completed.",
			"transferoutinprogress":    "A transfer to another registrar is in progress.",
			"outgoingtransfer":         "A transfer to another registrar is in progress.",
			"expired":                  "The expiry date has passed. Renew the domain at the registrar if you still need it.",
			"suspended":                "The registrar has suspended the domain; it may not resolve until the cause is settled.",
			"pendingupdate":            "A change to the domain's data is in progress.",
			"redemptionperiod":         "The domain has expired and is being deleted; it can still be restored, usually for a fee.",
			"renewperiod":              "The domain was renewed recently.",
			"autorenewperiod":          "The domain was renewed automatically at expiry; the registrar can still undo it for a short time.",
			"addperiod":                "The domain was registered recently.",
			"transferperiod":           "The domain was transferred recently.",
		},
	},
}

// addDomainUI sind die Texte der Seite "Add domain". Wie messages HTML; die
// Beschriftungen der Felder bilden über showdown-forms die Feldnamen, die
// core-forms.js liest, und dürfen deshalb nur mit core-forms.js zusammen wechseln.
type addDomainUI struct {
	Title, Intro, About, More               string
	SectionLookup                           string
	SectionSave                             string
	FieldDomain, FieldAccount, FieldExpires string
	FieldRenewal, FieldCurrency, FieldNotes string
	LookUp, Save                            string
	Script                                  addScriptUI
}

// addScriptUI sind die Texte, die add-domain.js als JSON im Attribut
// data-dh-add bekommt; Klartext, kein HTML. {name} setzt das Skript ein.
type addScriptUI struct {
	LookingUp   string `json:"lookingUp"`
	Saving      string `json:"saving"`
	Saved       string `json:"saved"`
	ShowManual  string `json:"showManual"`
	Unreachable string `json:"unreachable"`
	Failed      string `json:"failed"`

	// Ergebnis der Abfrage (core-forms.js: lookupFacts); {account},
	// {label}, {error} und {server} setzt das Skript ein
	FactExisting    string `json:"factExisting"`
	FromManual      string `json:"fromManual"`
	FromAPI         string `json:"fromApi"`
	WithAccount     string `json:"withAccount"`
	FactAccount     string `json:"factAccount"`
	Managed         string `json:"managed"`
	NotManaged      string `json:"notManaged"`
	SyncFailed      string `json:"syncFailed"`
	NotSynced       string `json:"notSynced"`
	FactAccounts    string `json:"factAccounts"`
	NoAccounts      string `json:"noAccounts"`
	FactRDAP        string `json:"factRdap"`
	RDAPOff         string `json:"rdapOff"`
	RDAPOK          string `json:"rdapOk"`
	FactRegistrar   string `json:"factRegistrar"`
	FactExpires     string `json:"factExpires"`
	NotPublished    string `json:"notPublished"`
	FactRegistered  string `json:"factRegistered"`
	FactStatus      string `json:"factStatus"`
	FactNameservers string `json:"factNameservers"`
}

// accountsUI sind die Texte des Formulars für Konten. registrars.js baut
// Liste und Formular und bekommt sie als JSON in einem data-Attribut; anders
// als in messages sind sie Klartext, kein HTML. {id}, {name}, {ref} und
// {status} setzt das Skript ein.
type accountsUI struct {
	Loading       string            `json:"loading"`
	LoadFailed    string            `json:"loadFailed"`
	None          string            `json:"none"`
	AddTitle      string            `json:"addTitle"`
	EditTitle     string            `json:"editTitle"`
	Adapter       string            `json:"adapter"`
	ID            string            `json:"id"`
	IDHint        string            `json:"idHint"`
	Label         string            `json:"label"`
	LabelHint     string            `json:"labelHint"`
	Endpoint      string            `json:"endpoint"`
	EndpointHint  string            `json:"endpointHint"`
	Default       string            `json:"default"`
	SecretsHint   string            `json:"secretsHint"`
	Optional      string            `json:"optional"`
	ManualNote    string            `json:"manualNote"`
	ManualLink    string            `json:"manualLink"`
	Save          string            `json:"save"`
	SaveChanges   string            `json:"saveChanges"`
	Cancel        string            `json:"cancel"`
	Edit          string            `json:"edit"`
	Remove        string            `json:"remove"`
	ConfirmRemove string            `json:"confirmRemove"`
	Saving        string            `json:"saving"`
	Removing      string            `json:"removing"`
	Saved         string            `json:"saved"`
	Removed       string            `json:"removed"`
	SyncStarted   string            `json:"syncStarted"`
	SyncRunning   string            `json:"syncRunning"`
	SyncOff       string            `json:"syncOff"`
	SyncFailed    string            `json:"syncFailed"`
	Set           string            `json:"set"`
	NotSet        string            `json:"notSet"`
	NotSetHint    string            `json:"notSetHint"`
	NoAPI         string            `json:"noApi"`
	Detected      string            `json:"detected"`
	Adopt         string            `json:"adopt"`
	AdoptTitle    string            `json:"adoptTitle"`
	AdoptHint     string            `json:"adoptHint"`
	Unreachable   string            `json:"unreachable"`
	Failed        string            `json:"failed"`
	SecretLabels  map[string]string `json:"secretLabels"`
}

// listUI sind die Texte für Suche, Filter und Sortierung der Domainliste.
// domain-list.js baut damit die Bedienelemente und bekommt sie als JSON im
// Attribut data-dh-list; wie accountsUI Klartext, kein HTML. {n} und
// {total} setzt das Skript ein. Sources ergänzt die Seite aus den
// Quellen-Texten der Tabellen, damit Filter und Spalte gleich heißen.
type listUI struct {
	Region         string            `json:"region"`
	Search         string            `json:"search"`
	SearchHint     string            `json:"searchHint"`
	Placeholder    string            `json:"placeholder"`
	Filters        string            `json:"filters"`
	FiltersActive  string            `json:"filtersActive"`
	Account        string            `json:"account"`
	AnyAccount     string            `json:"anyAccount"`
	TLD            string            `json:"tld"`
	AnyTLD         string            `json:"anyTld"`
	Source         string            `json:"source"`
	AnySource      string            `json:"anySource"`
	Sources        map[string]string `json:"sources"`
	Price          string            `json:"price"`
	AnyPrice       string            `json:"anyPrice"`
	PriceKnown     string            `json:"priceKnown"`
	PriceUnknown   string            `json:"priceUnknown"`
	Status         string            `json:"status"`
	StatusSoon     string            `json:"statusSoon"`
	StatusExpired  string            `json:"statusExpired"`
	StatusUnlocked string            `json:"statusUnlocked"`
	StatusRenewOff string            `json:"statusRenewOff"`
	Clear          string            `json:"clear"`
	Count          string            `json:"count"`
	CountOne       string            `json:"countOne"`
	NoMatch        string            `json:"noMatch"`
	Show           string            `json:"show"`
	ShowCurrent    string            `json:"showCurrent"`
	ShowArchived   string            `json:"showArchived"`
	View           string            `json:"view"`
	ViewTable      string            `json:"viewTable"`
	ViewCompact    string            `json:"viewCompact"`
}

// msg ist die Sprache der erzeugten Seiten.
var msg = enGB

// AuthOffNote ist der Hinweis in der Kopfzeile, wenn die Anmeldung aus ist (HTML).
func AuthOffNote() string { return msg.AuthOff }

// DevModeNote ist der Hinweis in der Kopfzeile in der Entwicklungsumgebung (HTML).
func DevModeNote() string { return msg.DevMode }

// Money setzt einen Betrag (Dezimalstring wie "1234.50") mit Währung so,
// wie en-GB ihn schreibt: "€1,234.50", "£12.00", "CHF 12.00". Der Betrag
// wird nicht gerundet; mehr als zwei Nachkommastellen bleiben stehen.
func Money(amount, currency string) string {
	whole, frac, _ := strings.Cut(amount, ".")
	var grouped strings.Builder
	for i, r := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			grouped.WriteString(msg.ThousandsSep)
		}
		grouped.WriteRune(r)
	}
	n := grouped.String()
	if frac != "" {
		n += msg.DecimalSep + frac
	}
	if sym, ok := msg.CurrencySymbols[currency]; ok {
		return sym + n
	}
	return currency + " " + n
}

// detailUI sind die Texte der Detailseite einer Domain. Wie messages HTML:
// Platzhalter sind fmt-Verben, Daten von außen kommen maskiert hinein.
// StatusCodes erklärt die Statuscodes nach RFC 5731 und RFC 8056; der
// Schlüssel ist der Code in Kleinbuchstaben ohne Leerzeichen
// ("clienttransferprohibited"), damit EPP- und RDAP-Schreibweise passen.
type detailUI struct {
	RecordHeading                       string // %d: Nummer, %s: Konto
	Back                                string // %s: Link-Ziel der Domains-Seite
	SectionRegistration, SectionStatus  string
	SectionNotes, SectionNameservers    string
	SectionPrices                       string
	SectionContacts, SectionTools       string
	ColItem, ColValue                   string
	ColCode, ColMeaning, ColNameserver  string
	ColRole, ColContact                 string
	RowRegistrarRDAP, RowLastChanged    string
	RowEntered                          string
	FromRegistrar, FromRDAP, FromManual string
	MarkManual, NextStep, RowTransfer   string
	SourceNote, SourceNoteMarked        string // %s: Quelle
	Missing                             string // %s: Liste
	MissingRegistered, MissingChanged   string
	MissingLock, MissingAutoRenew       string
	MissingStatus, MissingNotes         string
	MissingNameservers, MissingPrices   string
	StatusUnknown                       string
	PriceKinds                          map[string]string
	Roles, ContactFields                map[string]string
	NotPublished, Redacted              string
	RedactedFields                      string // %s: Liste der Felder
	ContactsNotChecked                  string
	ContactsNoService                   string // %s: Endung
	ContactsNotFound                    string
	ContactsFailed                      string // %s: Fehlermeldung
	ContactsNoneShown                   string
	ContactsFrom                        string // %s: RDAP-Server
	ContactsLastFailed                  string // %s: Fehlermeldung
	ContactsPrivacy                     string
	ContactsRegistry                    map[string]string // je Endung, deren Registry keine Kontakte veröffentlicht
	ToolsLead                           string
	SectionArchive, ArchiveLead         string
	HintNotes, HintCode, HintCodes      string
	HintServer, HintServers             string
	HintChange, HintChanges             string // %s: Datum; %d: Anzahl
	HintNoContacts                      string
	HintArchive, HintRestore            string
	ArchivedNote                        string // %s: Zeitpunkt des Archivierens
	LostNote                            string // %s: Zeitpunkt, zu dem der Sync die Domain archiviert hat
	ArchiveDone, RestoreDone            string
	Archive                             archiveUI
	Tools                               map[string]string
	StatusCodes                         map[string]string
}

// historyUI sind die Texte des Änderungsverlaufs. Wie messages HTML:
// Platzhalter sind fmt-Verben, Werte kommen maskiert hinein.
type historyUI struct {
	Section       string
	Since         string // %s: Beginn des Verlaufs
	NotStarted    string
	NoneSince     string // %s: Beginn des Verlaufs
	SectionRecent string
	RecentLead    string // %d: Tage
	Unknown       string // Wert, der vorher oder nachher fehlt
	Added         string // %s: Konto
	AddedPlain    string
	Removed       string // %s: Konto
	RemovedPlain  string
	Archived      string
	Restored      string
	Changed       string            // %s: Feld, %s: alter Wert, %s: neuer Wert
	Contacts      string            // %s: Rollen
	Fields        map[string]string // je model.ChangeField…
	On, Off       string            // Auto-renew
	PriceAdded    string            // %s: Preisart, %s: Betrag
	PriceChanged  string            // %s: Preisart, %s: alter Betrag, %s: neuer Betrag
	PriceRenewed  string            // %s: neues Ablaufdatum, %s: Betrag
	Renewed       string            // %s: Betrag, ohne bekanntes Ablaufdatum
}

// archiveUI sind die Texte des Knopfs zum Archivieren auf der Detailseite.
// archive.js bekommt sie als JSON im Attribut data-dh-archive; Klartext,
// kein HTML. {status} setzt das Skript ein.
type archiveUI struct {
	Archive     string `json:"archive"`
	Restore     string `json:"restore"`
	Done        string `json:"done"` // Meldung nach dem Neuladen
	Saving      string `json:"saving"`
	Unreachable string `json:"unreachable"`
	Failed      string `json:"failed"`
}

// keyLinkUI sind die Texte eines Felds mit Schlüssel: der Kalender-Link auf
// der Fristen-Seite (data-dh-calendar) und der Schlüssel für Dashboards auf
// der Statistik-Seite (data-dh-summary-key). keys.js bekommt sie als JSON
// im Attribut; Klartext, kein HTML. {status} setzt das Skript ein. Ohne
// Open gibt es den Knopf zum Öffnen nicht.
type keyLinkUI struct {
	Label        string `json:"label"`
	Loading      string `json:"loading"`
	Copy         string `json:"copy"`
	Copied       string `json:"copied"`
	CopyFailed   string `json:"copyFailed"`
	Open         string `json:"open,omitempty"`
	None         string `json:"none"`
	Create       string `json:"create"`
	Created      string `json:"created"`
	Reset        string `json:"reset"`
	ResetConfirm string `json:"resetConfirm"`
	Resetting    string `json:"resetting"`
	ResetDone    string `json:"resetDone"`
	Unreachable  string `json:"unreachable"`
	Failed       string `json:"failed"`
}

// CalendarText sind die Texte im Kalender-Feed; Klartext, kein HTML.
// Beschreibung und Erinnerungen je Termin kommen aus NotifyText, damit
// Kalender und ntfy dasselbe sagen.
type CalendarText struct {
	Name        string // Name des Kalenders in der App
	Description string // Beschreibung des Kalenders
	Summary     string // Titel des Termins; %s: Domainname
	Category    string
}

var calendarEnGB = CalendarText{
	Name:        "DomainHaven: expiry dates",
	Description: "Expiry dates of the domains in DomainHaven.",
	Summary:     "%s expires",
	Category:    "DomainHaven",
}

// Calendar liefert die Texte des Kalender-Feeds.
func Calendar() CalendarText { return calendarEnGB }

// NotifyText sind die Texte der Benachrichtigungen. Anders als messages
// sind sie Klartext, kein HTML: ntfy zeigt sie unverändert an. Platzhalter
// sind fmt-Verben, ihre Reihenfolge steht beim Feld.
type NotifyText struct {
	DateLayout     string
	DateTimeLayout string
	// Erinnerung an einen Ablauf; %s ist der Domainname, %d die Tage
	ExpiresToday     string
	ExpiresTomorrow  string
	ExpiresInDays    string
	ExpiredDaysAgo   string
	ExpiredYesterday string
	// Text der Erinnerung; %s ist das Ablaufdatum, dann die Herkunft
	ExpiryBody   string
	FromAccount  string // %s ist die Konto-ID
	FromManual   string
	AutoRenewOn  string
	AutoRenewOff string
	ExpiryHint   string
	// Sammelmeldung für viele Abläufe auf einmal; %d ist die Zahl
	ExpirySummaryTitle string
	ExpirySummaryLine  string // %s Domain, %s Frist, %s Datum
	ExpirySummaryMore  string // %d weitere
	ExpirySummaryHint  string
	InDays             string // %d
	Today              string
	Tomorrow           string
	DaysAgo            string // %d
	Yesterday          string
	// Sync eines Kontos; %s ist der Name des Kontos
	SyncFailedTitle    string
	SyncFailedBody     string // %s Name, %s Adapter, %s Zeit
	SyncRecoveredTitle string
	SyncRecoveredBody  string // %s Name, %s Adapter, %s Zeit
	// Testnachricht von domainhaven notify-test
	TestTitle string
	TestBody  string // %s ist die Version
	// Neue Version; %s ist die neue Version, dann die laufende
	UpdateTitle string
	UpdateBody  string
	// Sicherheit; Titel %s: laufende Version. Zeilen: Kennung, Schwere,
	// Zusammenfassung oder Paket, dann Fix oder SecurityNoFix
	SecurityTitle   string
	SecurityLine    string // %s Kennung, %s Schwere, %s Text, %s Fix
	SecurityFixedIn string // %s: Version
	SecurityNoFix   string
	SecurityHint    string
	// Funde aus dem Image ohne Update-Check: Version des Pakets mit der
	// Korrektur (%s) oder keine; KnownUpTo %s: Datum der SBOM im Image
	SecurityUpstreamFix   string
	SecurityUpstreamNoFix string
	SecurityKnownUpTo     string
	// Alter Build ohne Versionsnummer; Titel %s: Art des Builds (edge, dev),
	// %d: Alter in Tagen. Text %s: Datum des Commits
	OldBuildTitle string
	OldBuildBody  string
	// Das ntfy-Topic ist ohne Anmeldung lesbar
	OpenTopicTitle string
	OpenTopicBody  string
}

// notifyEnGB sind die Texte der Benachrichtigungen in British English.
var notifyEnGB = NotifyText{
	DateLayout:            enGB.DateLayout,
	DateTimeLayout:        enGB.DateTimeLayout,
	ExpiresToday:          "%s expires today",
	ExpiresTomorrow:       "%s expires tomorrow",
	ExpiresInDays:         "%s expires in %d days",
	ExpiredDaysAgo:        "%s expired %d days ago",
	ExpiredYesterday:      "%s expired yesterday",
	ExpiryBody:            "Expiry date: %s. %s.",
	FromAccount:           "Registrar account: %s",
	FromManual:            "Entered by hand",
	AutoRenewOn:           "Auto-renew is on.",
	AutoRenewOff:          "Auto-renew is off.",
	ExpiryHint:            "Renew it at the registrar, or archive it in DomainHaven if you let it go.",
	ExpirySummaryTitle:    "%d domains expire soon",
	ExpirySummaryLine:     "%s: %s (%s)",
	ExpirySummaryMore:     "…and %d more.",
	ExpirySummaryHint:     "Open the by-expiry list in DomainHaven for all of them.",
	InDays:                "expires in %d days",
	Today:                 "expires today",
	Tomorrow:              "expires tomorrow",
	DaysAgo:               "expired %d days ago",
	Yesterday:             "expired yesterday",
	SyncFailedTitle:       "Sync failed: %s",
	SyncFailedBody:        "DomainHaven could not fetch the domains of %s (%s) at %s. The domains from the last successful sync are kept. The account page shows the error and what to check.",
	SyncRecoveredTitle:    "Sync working again: %s",
	SyncRecoveredBody:     "DomainHaven fetched the domains of %s (%s) again at %s.",
	TestTitle:             "DomainHaven test notification",
	TestBody:              "Notifications from DomainHaven %s reach this topic. You will hear from it when a domain is about to expire or a registrar sync fails.",
	UpdateTitle:           "DomainHaven %s is available",
	UpdateBody:            "A new version of DomainHaven is out: %s. This instance runs %s. Open the release notes to see what changed.",
	SecurityTitle:         "Security notice for DomainHaven %s",
	SecurityLine:          "%s (%s): %s – %s.",
	SecurityFixedIn:       "fixed in %s",
	SecurityNoFix:         "no fix released yet",
	SecurityHint:          "Open the notification for the details.",
	SecurityUpstreamFix:   "fixed upstream in %s; a newer DomainHaven image picks it up",
	SecurityUpstreamNoFix: "no upstream fix yet",
	SecurityKnownUpTo:     "Known vulnerabilities as of %s, when this image was built.",
	OldBuildTitle:         "This %s build of DomainHaven is %d days old",
	OldBuildBody:          "Its code is from %s. A build without a version number does not check for updates or security notices. Pull the current image and start the container again, or switch to a released version.",
	OpenTopicTitle:        "Your ntfy topic is open",
	OpenTopicBody:         "Anyone who can reach the ntfy server and knows the topic name can read your notifications without signing in. Protect it with access rules on your own server, a reserved topic on ntfy.sh, or at least a long random topic.",
}

// Notifications liefert die Texte der Benachrichtigungen.
func Notifications() NotifyText { return notifyEnGB }

// ExpiryTitle ist der Titel einer Erinnerung an einen Ablauf, für ntfy und
// die Hinweise in der Oberfläche. name ist der Domainname in Unicode, days
// sind die Resttage, negativ nach dem Ablauf.
func (t NotifyText) ExpiryTitle(name string, days int) string {
	switch {
	case days == 0:
		return fmt.Sprintf(t.ExpiresToday, name)
	case days == 1:
		return fmt.Sprintf(t.ExpiresTomorrow, name)
	case days > 1:
		return fmt.Sprintf(t.ExpiresInDays, name, days)
	case days == -1:
		return fmt.Sprintf(t.ExpiredYesterday, name)
	}
	return fmt.Sprintf(t.ExpiredDaysAgo, name, -days)
}

// NoticesText sind die Texte der Hinweise in der Oberfläche (notices.js).
// Die API schickt sie mit jeder Antwort von /api/notices, weil der Zähler
// in der Kopfzeile auf jeder Seite steht; Klartext, kein HTML. {n} und
// {status} setzt das Skript ein.
type NoticesText struct {
	Count       string `json:"count"`    // Zähler in der Kopfzeile; {n}
	CountOne    string `json:"countOne"` // dasselbe für genau einen Hinweis
	CountTitle  string `json:"countTitle"`
	Dismiss     string `json:"dismiss"`
	DismissAll  string `json:"dismissAll"`
	DismissHint string `json:"dismissHint"`
	Saving      string `json:"saving"`
	Unreachable string `json:"unreachable"`
	Failed      string `json:"failed"`
	// Kurzform der Stufe vor dem Titel, für Screenreader und ohne Farbe
	LevelAlarm string `json:"levelAlarm"`
	LevelSoon  string `json:"levelSoon"`
	LevelInfo  string `json:"levelInfo"`
}

var noticesEnGB = NoticesText{
	Count:       "{n} notices",
	CountOne:    "1 notice",
	CountTitle:  "Show the notices on the overview",
	Dismiss:     "Dismiss",
	DismissAll:  "Dismiss all",
	DismissHint: "A dismissed notice comes back only when something new happens, such as the next reminder before an expiry date.",
	Saving:      "Saving…",
	Unreachable: "DomainHaven is not reachable. Check your connection and try again.",
	Failed:      "The notice could not be dismissed (status {status}). The log of DomainHaven shows the reason.",
	LevelAlarm:  "needs a look",
	LevelSoon:   "due soon",
	LevelInfo:   "for your information",
}

// Notices liefert die Texte der Hinweise in der Oberfläche.
func Notices() NoticesText { return noticesEnGB }

// archiveAccountUI sind die Texte des Knopfs, der alle Domains eines Kontos
// archiviert (data-dh-archive-account); Klartext, kein HTML.
type archiveAccountUI struct {
	Button      string `json:"button"`
	Label       string `json:"label"`
	Confirm     string `json:"confirm"`
	Done        string `json:"done"`
	Saving      string `json:"saving"`
	Unreachable string `json:"unreachable"`
	Failed      string `json:"failed"`
}
