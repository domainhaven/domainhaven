// Reine Funktionen der Oberfläche, ohne DOM: Texte, URL-Zustand, Filter und
// Sortierung der Domainliste, Konten und Domainabfrage. Die Seitenskripte
// (domain-list.js, registrars.js, add-domain.js) holen sie aus
// window.DomainHavenCore; Node lädt dieselbe Datei für die Tests in web/tests/.
// Die Datei ist ein klassisches Skript statt eines ES-Moduls, weil Module erst
// nach dem Parsen laufen und das erste "mdp:rendered" verpassen könnten.
(function (root, factory) {
	'use strict';
	var core = factory();
	if (typeof module === 'object' && module.exports) {
		module.exports = core;
	} else {
		root.DomainHavenCore = core;
	}
})(this, function () {
	'use strict';

	// --- Texte und URLs ---

	function fill(template, vars) {
		var s = String(template || '');
		Object.keys(vars || {}).forEach(function (name) {
			s = s.split('{' + name + '}').join(String(vars[name]));
		});
		return s;
	}

	// Text zu key aus texts; fehlt er, steht der Schlüssel selbst da
	function translate(texts, key, vars) {
		return fill(typeof texts[key] === 'string' ? texts[key] : key, vars);
	}

	// Ohne Zugangsdaten in der URL: Wurde die Seite als http://user:pass@host/
	// geöffnet, lehnt fetch relative URLs sonst ab
	function apiUrl(path, loc) {
		return new URL(path, loc.origin + loc.pathname).href;
	}

	// --- Domainliste ---

	var SORT_KEYS = ['name', 'account', 'expiry', 'days', 'price'];
	var STATUS_KEYS = ['soon', 'expired', 'unlocked', 'renew-off'];
	var SOURCE_KEYS = ['api', 'manual', 'manual-rdap'];
	var PRICE_KEYS = ['yes', 'no'];
	var SELECT_KEYS = ['account', 'tld', 'source', 'price', 'show'];
	var MAX_QUERY = 200;
	// Ab dieser Zeilenzahl dauert ein Filterlauf mit Layout länger als ein
	// Tastendruck darf; dann filtert erst eine Tipppause von FILTER_DELAY ms
	var LONG_LIST = 200;
	var FILTER_DELAY = 150;
	// Ansichten der Liste; die erste ist der Standard und steht nicht in der URL
	var VIEW_KEYS = ['table', 'compact'];
	var VIEW_STORAGE_KEY = 'domainhaven.list.view';

	function fold(s) {
		return String(s || '').toLocaleLowerCase('en-GB');
	}

	function number(s) {
		if (s === undefined || s === '') {
			return null;
		}
		var n = Number(s);
		return isFinite(n) ? n : null;
	}

	function emptyState() {
		return { q: '', account: '', tld: '', source: '', price: '', show: '', status: [], sort: '', order: 'asc', view: '' };
	}

	// Ansicht beim Laden: aus der URL, sonst die zuletzt in diesem Browser
	// gewählte, sonst die Tabelle
	function pickView(fromUrl, stored) {
		if (VIEW_KEYS.indexOf(fromUrl) >= 0) {
			return fromUrl;
		}
		return VIEW_KEYS.indexOf(stored) >= 0 ? stored : VIEW_KEYS[0];
	}

	// localStorage kann fehlen oder gesperrt sein (privates Fenster,
	// Cookies aus); dann gilt die Ansicht nur für diese Seite
	function readStoredView(storage) {
		try {
			return storage.getItem(VIEW_STORAGE_KEY) || '';
		} catch (e) {
			return '';
		}
	}

	function storeView(storage, view) {
		try {
			storage.setItem(VIEW_STORAGE_KEY, view);
			return true;
		} catch (e) {
			return false;
		}
	}

	// readState nimmt nur Werte an, die es in der Tabelle gibt; der Rest der
	// URL wird ignoriert.
	function readState(search, options) {
		var params = new URLSearchParams(search);
		var state = emptyState();
		state.q = (params.get('q') || '').slice(0, MAX_QUERY);
		SELECT_KEYS.forEach(function (key) {
			var value = params.get(key) || '';
			if (options[key].indexOf(value) >= 0) {
				state[key] = value;
			}
		});
		state.status = (params.get('status') || '').split(',').filter(function (s, i, all) {
			return STATUS_KEYS.indexOf(s) >= 0 && all.indexOf(s) === i;
		});
		var sort = params.get('sort') || '';
		if (options.sort.indexOf(sort) >= 0) {
			state.sort = sort;
			state.order = params.get('order') === 'desc' ? 'desc' : 'asc';
		}
		var view = params.get('view') || '';
		if (VIEW_KEYS.indexOf(view) >= 0) {
			state.view = view;
		}
		return state;
	}

	// stateUrl liefert die URL zum Zustand; page bleibt der erste Parameter,
	// weil markdown-pages.js die Seite aus ihm liest.
	function stateUrl(state, search, hash) {
		var current = new URLSearchParams(search);
		var params = new URLSearchParams();
		params.set('page', current.get('page') || '');
		if (state.q.trim()) {
			params.set('q', state.q.trim());
		}
		SELECT_KEYS.forEach(function (key) {
			if (state[key]) {
				params.set(key, state[key]);
			}
		});
		if (state.status.length) {
			params.set('status', state.status.join(','));
		}
		if (state.sort) {
			params.set('sort', state.sort);
			if (state.order === 'desc') {
				params.set('order', 'desc');
			}
		}
		if (state.view && state.view !== VIEW_KEYS[0]) {
			params.set('view', state.view);
		}
		// Kommas lesbar lassen (status=soon,expired); URLSearchParams liest sie so
		return '?' + params.toString().replace(/%2C/gi, ',') + hash;
	}

	// Werte einer Zeile aus den data-dh-*-Attributen ihres data-dh-row-Elements
	function rowData(d, index) {
		var row = {
			index: index,
			name: d.dhName || '',
			display: d.dhDisplay || d.dhName || '',
			account: d.dhAccount || '',
			accountName: d.dhAccountName || d.dhAccount || '',
			registrar: d.dhRegistrar || '',
			tld: d.dhTld || '',
			source: d.dhSource || '',
			status: (d.dhStatus || '').split(' ').filter(Boolean),
			days: number(d.dhDays),
			price: number(d.dhPrice),
			currency: d.dhCurrency || '',
			notes: d.dhNotes || '',
			archived: d.dhArchived === 'yes',
		};
		row.accountLabel = registrarLabel(row.registrar, row.accountName);
		row.haystack = fold([row.name, row.display, row.account, row.accountName, row.registrar, row.notes].join('\n'));
		return row;
	}

	// "INWX · INWX (demo)" für Filter und Sortierung; heißt das Konto wie
	// der Registrar, steht der Name nur einmal da
	function registrarLabel(registrar, accountName) {
		if (!registrar || fold(registrar) === fold(accountName)) {
			return accountName;
		}
		return accountName ? registrar + ' · ' + accountName : registrar;
	}

	function searchWords(q) {
		return fold(q).split(/\s+/).filter(Boolean);
	}

	// Archivierte Domains stehen nur in der Ansicht "Show: archived domains",
	// die übrigen nur in der Standardansicht
	function inView(row, state) {
		return row.archived === (state.show === 'archived');
	}

	// Zahl der Zeilen in der gewählten Ansicht, vor Suche und Filtern
	function viewTotal(rows, state) {
		return rows.filter(function (row) {
			return inView(row, state);
		}).length;
	}

	function matches(row, state, words) {
		if (!inView(row, state)) {
			return false;
		}
		for (var i = 0; i < words.length; i++) {
			if (row.haystack.indexOf(words[i]) < 0) {
				return false;
			}
		}
		if (state.account && row.account !== state.account) {
			return false;
		}
		if (state.tld && row.tld !== state.tld) {
			return false;
		}
		if (state.source && row.source !== state.source) {
			return false;
		}
		if (state.price === 'yes' && row.price === null) {
			return false;
		}
		if (state.price === 'no' && row.price !== null) {
			return false;
		}
		// Mehrere Befunde: jede Domain mit mindestens einem davon
		if (state.status.length && !state.status.some(function (s) {
			return row.status.indexOf(s) >= 0;
		})) {
			return false;
		}
		return true;
	}

	function isFiltered(state) {
		return Boolean(state.q.trim() || state.account || state.tld || state.source || state.price || state.show || state.status.length);
	}

	// Ein Collator für alle Vergleiche: localeCompare mit Optionen kostet je
	// Aufruf so viel wie ein neuer Collator
	var collator = new Intl.Collator('en-GB', { sensitivity: 'base', numeric: true });

	function compareText(a, b) {
		return collator.compare(a, b);
	}

	// Wert einer Zeile für eine Sortierung; null steht immer am Ende.
	function sortValue(row, key) {
		switch (key) {
			case 'name':
				return row.display;
			case 'account':
				return row.accountLabel || null;
			case 'expiry':
			case 'days':
				return row.days;
		}
		return row.price;
	}

	function comparator(key, order) {
		var sign = order === 'desc' ? -1 : 1;
		return function (a, b) {
			var va = sortValue(a, key);
			var vb = sortValue(b, key);
			if (va === null || vb === null) {
				return va === vb ? a.index - b.index : (va === null ? 1 : -1);
			}
			var result;
			if (key === 'price' && a.currency !== b.currency) {
				// Beträge verschiedener Währungen nicht gegeneinander rechnen
				result = compareText(a.currency, b.currency);
			} else if (typeof va === 'string') {
				result = compareText(va, vb);
			} else {
				result = va - vb;
			}
			if (result === 0 && key === 'account') {
				result = compareText(a.display, b.display);
			}
			return result * sign || a.index - b.index;
		};
	}

	// Zeilen in der angezeigten Reihenfolge; ohne Sortierung wie in der Seite
	function orderRows(rows, state) {
		var ordered = rows.slice();
		if (state.sort) {
			ordered.sort(comparator(state.sort, state.order));
		}
		return ordered;
	}

	// Kennung der Reihenfolge von orderRows: nur wenn sie sich ändert, müssen
	// die Zeilen neu angehängt werden; Suche und Filter blenden nur aus
	function orderKey(state) {
		return state.sort ? state.sort + ' ' + state.order : '';
	}

	// Wartezeit vor dem Filtern beim Tippen; 0 filtert sofort
	function filterDelay(rowCount) {
		return rowCount > LONG_LIST ? FILTER_DELAY : 0;
	}

	// Ein Klick auf die aktive Spalte dreht die Richtung, sonst aufsteigend
	function nextSort(state, key) {
		if (state.sort === key) {
			return { sort: key, order: state.order === 'asc' ? 'desc' : 'asc' };
		}
		return { sort: key, order: 'asc' };
	}

	// "Clear filters" behält Sortierung und Ansicht
	function clearedState(state) {
		var cleared = emptyState();
		cleared.sort = state.sort;
		cleared.order = state.order;
		cleared.view = state.view;
		return cleared;
	}

	// aria-sort steht nur an der Spalte, nach der gerade sortiert ist
	function sortMark(state, key) {
		if (key !== state.sort) {
			return { ariaSort: null, arrow: '↕' };
		}
		return state.order === 'desc' ? { ariaSort: 'descending', arrow: '↓' } : { ariaSort: 'ascending', arrow: '↑' };
	}

	function countText(texts, shown, total) {
		return fill(total === 1 ? texts.countOne : texts.count, { n: shown, total: total });
	}

	function uniqueOptions(rows, valueKey, labelKey) {
		var seen = {};
		var list = [];
		rows.forEach(function (row) {
			var value = row[valueKey];
			if (value && !seen[value]) {
				seen[value] = true;
				list.push({ value: value, label: row[labelKey] || value });
			}
		});
		return list.sort(function (a, b) {
			return compareText(a.label, b.label);
		});
	}

	// Auswahl je Filter, nur mit Werten, die in den Zeilen vorkommen
	function filterOptions(rows, texts) {
		var sources = texts.sources || {};
		return {
			account: uniqueOptions(rows, 'account', 'accountLabel'),
			tld: uniqueOptions(rows, 'tld', 'tld').map(function (o) {
				return { value: o.value, label: '.' + o.label };
			}),
			source: SOURCE_KEYS.filter(function (key) {
				return rows.some(function (row) {
					return row.source === key;
				});
			}).map(function (key) {
				return { value: key, label: sources[key] || key };
			}),
			price: [{ value: 'yes', label: texts.priceKnown }, { value: 'no', label: texts.priceUnknown }],
			// Die Ansicht der archivierten Domains gibt es nur, wenn es welche gibt
			show: rows.some(function (row) {
				return row.archived;
			}) ? [{ value: 'archived', label: texts.showArchived }] : [],
		};
	}

	// --- Archivieren (Detailseite) ---

	// Inhalt von data-dh-archive; null, wenn er nicht taugt
	function parseArchive(json) {
		var data;
		try {
			data = JSON.parse(json);
		} catch (e) {
			return null;
		}
		if (!data || typeof data.domain !== 'string' || !data.domain) {
			return null;
		}
		return { domain: data.domain, archived: data.archived === true, texts: data.texts || {} };
	}

	// Archivieren, wenn die Domain aktiv ist, sonst wiederherstellen
	function archivePath(domain, archived) {
		return 'api/domains/' + encodeURIComponent(domain) + '/' + (archived ? 'restore' : 'archive');
	}

	function archiveLabel(texts, archived) {
		return translate(texts, archived ? 'restore' : 'archive');
	}

	function archiveError(texts, res) {
		return res.data && res.data.error ? res.data.error : translate(texts, 'failed', { status: res.status });
	}

	// --- Kalender-Abo (Fristen-Seite) ---

	var CALENDAR_PATH = /^calendar\.ics\?token=[A-Za-z0-9_-]{1,128}$/;

	// Texte aus data-dh-calendar; ungültiges JSON ergibt keine Texte, dann
	// stehen die Schlüssel da
	function parseCalendarTexts(json) {
		var data;
		try {
			data = JSON.parse(json);
		} catch (e) {
			return {};
		}
		return data && typeof data === 'object' ? data : {};
	}

	// Volle Adresse des Feeds aus der Antwort von GET /api/calendar, relativ
	// zur Oberfläche; null, wenn die Antwort nicht die erwartete Form hat
	function calendarUrl(data, loc) {
		if (!data || typeof data.path !== 'string' || !CALENDAR_PATH.test(data.path)) {
			return null;
		}
		return apiUrl(data.path, loc);
	}

	// true für die Antwort {} von GET /api/calendar oder GET /api/summary/key:
	// es gibt noch keinen Schlüssel, und erst ein POST legt einen an
	function noKeyYet(data) {
		return !!data && typeof data === 'object' && !Array.isArray(data) && Object.keys(data).length === 0;
	}

	// webcal:// öffnet die Kalender-App mit dem Abo statt der Datei im Browser
	function webcalUrl(url) {
		return url.replace(/^https?:/, 'webcal:');
	}

	// --- Schlüssel für Dashboards (Statistik-Seite) ---

	var SUMMARY_KEY = /^[A-Za-z0-9_-]{1,128}$/;

	// Schlüssel aus der Antwort von GET /api/summary/key; null, wenn die
	// Antwort nicht die erwartete Form hat
	function summaryKey(data) {
		if (!data || typeof data.key !== 'string' || !SUMMARY_KEY.test(data.key)) {
			return null;
		}
		return data.key;
	}

	// --- Hinweise (Übersicht und Kopfzeile) ---

	var NOTICE_LEVELS = {
		alarm: { role: 'problem', glyph: '✕', text: 'levelAlarm' },
		soon: { role: 'soon', glyph: '▲', text: 'levelSoon' },
		info: { role: 'info', glyph: 'i', text: 'levelInfo' },
	};

	function hasLevel(level) {
		return Object.prototype.hasOwnProperty.call(NOTICE_LEVELS, level);
	}

	var NOTICE_PAGE_LINK = /^\?page=[A-Za-z0-9_][A-Za-z0-9_.-]{0,199}$/;

	// Nur Seiten der Oberfläche und https-Adressen; alles andere fällt weg
	function noticeLink(link) {
		if (typeof link !== 'string') {
			return '';
		}
		if (NOTICE_PAGE_LINK.test(link)) {
			return link;
		}
		var url;
		try {
			url = new URL(link);
		} catch (e) {
			return '';
		}
		return url.protocol === 'https:' ? url.href : '';
	}

	function isExternalLink(link) {
		return link.indexOf('https:') === 0;
	}

	// Antwort von GET /api/notices oder POST /api/notices/dismiss; Einträge
	// ohne Kennung oder Titel fallen weg, eine unbekannte Stufe gilt als
	// info. null, wenn die Antwort nicht die erwartete Form hat.
	function parseNotices(data) {
		if (!data || typeof data !== 'object' || !Array.isArray(data.notices)) {
			return null;
		}
		var texts = data.texts && typeof data.texts === 'object' ? data.texts : {};
		var list = [];
		data.notices.forEach(function (n) {
			if (!n || typeof n.id !== 'string' || !n.id || typeof n.title !== 'string' || !n.title) {
				return;
			}
			list.push({
				id: n.id,
				level: hasLevel(n.level) ? n.level : 'info',
				title: n.title,
				body: typeof n.body === 'string' ? n.body : '',
				link: noticeLink(n.link),
			});
		});
		return { notices: list, texts: texts };
	}

	// Rolle, Zeichen und Wort einer Stufe
	function noticeMark(texts, level) {
		var l = NOTICE_LEVELS[hasLevel(level) ? level : 'info'];
		return { role: l.role, glyph: l.glyph, text: translate(texts, l.text) };
	}

	// Klassen der Zeile: Farbe am Rand nur für das, was Handlung braucht
	function noticeRowClass(level) {
		var role = NOTICE_LEVELS[hasLevel(level) ? level : 'info'].role;
		return role === 'info' ? 'dh-row dh-notice' : 'dh-row dh-row-' + role + ' dh-notice';
	}

	// Text des Zählers in der Kopfzeile; leer ohne Hinweise
	function noticeCount(texts, n) {
		if (!n) {
			return '';
		}
		return n === 1 ? translate(texts, 'countOne') : translate(texts, 'count', { n: n });
	}

	// Der Zähler nimmt die Alarmfarbe nur, wenn ein Hinweis Handlung braucht
	function noticesNeedAction(list) {
		return list.some(function (n) {
			return n.level !== 'info';
		});
	}

	function dismissBody(ids) {
		return JSON.stringify({ ids: ids });
	}

	function noticeError(texts, res) {
		return res.data && res.data.error ? res.data.error : translate(texts, 'failed', { status: res.status });
	}

	// Verteilt die Hinweise auf die Zeilen der Liste: keys sind die
	// Anfänge der Kennungen (data-dh-notice) in der Reihenfolge der Zeilen.
	// Ein Hinweis gehört zur ersten freien Zeile, deren Schlüssel seine
	// Kennung beginnt. Hinweise ohne Zeile kommen nach oben, wenn sie Handlung
	// brauchen (alarm), sonst ans Ende.
	function placeNotices(list, keys) {
		var matched = keys.map(function () {
			return null;
		});
		var before = [];
		var after = [];
		list.forEach(function (n) {
			var i = keys.findIndex(function (key, j) {
				return key !== '' && !matched[j] && n.id.indexOf(key) === 0;
			});
			if (i >= 0) {
				matched[i] = n;
			} else if (n.level === 'alarm') {
				before.push(n);
			} else {
				after.push(n);
			}
		});
		return { matched: matched, before: before, after: after };
	}

	// "/" springt in die Suche, außer beim Tippen in ein Feld
	function isSearchShortcut(event) {
		if (event.key !== '/' || event.ctrlKey || event.metaKey || event.altKey || event.defaultPrevented) {
			return false;
		}
		var target = event.target;
		return !(target && (target.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(target.tagName)));
	}

	// --- Konten (Seite "Registrars") ---

	// Gleiche Regel wie registrar.DefaultRef in Go
	function defaultRef(adapter, id, name) {
		var prefix = 'DOMAINHAVEN_' + adapter + '_';
		if (id !== adapter) {
			var rest = id.indexOf(adapter + '-') === 0 ? id.slice(adapter.length + 1) : id;
			prefix += (rest || 'main').replace(/-/g, '_') + '_';
		}
		return (prefix + name).toUpperCase();
	}

	// Erste freie ID: inwx-main, dann inwx-2, inwx-3 …
	function freeId(data, adapter) {
		var taken = {};
		data.accounts.forEach(function (a) {
			taken[a.id] = true;
		});
		var candidate = adapter + '-main';
		for (var n = 2; taken[candidate]; n++) {
			candidate = adapter + '-' + n;
		}
		return candidate;
	}

	function findSpec(data, adapter) {
		for (var i = 0; i < data.adapters.length; i++) {
			if (data.adapters[i].adapter === adapter) {
				return data.adapters[i];
			}
		}
		return null;
	}

	function secretLabel(texts, name) {
		var labels = texts.secretLabels || {};
		return labels[name] || name;
	}

	function syncText(texts, sync) {
		switch (sync) {
			case 'started':
				return translate(texts, 'syncStarted');
			case 'running':
				return translate(texts, 'syncRunning');
			case 'off':
				return translate(texts, 'syncOff');
			case 'failed':
				return translate(texts, 'syncFailed');
		}
		return '';
	}

	function errorText(texts, res) {
		return res.data && res.data.error ? res.data.error : translate(texts, 'requestFailed', { status: res.status });
	}

	function hasMissingSecret(account) {
		return account.secrets.some(function (s) {
			return !s.set;
		});
	}

	function accountMeta(texts, account) {
		var meta = [account.id, account.adapter];
		if (account.endpoint) {
			meta.push(account.endpoint);
		}
		if (!account.api) {
			meta.push(translate(texts, 'noApi'));
		}
		if (account.origin === 'detected') {
			meta.push(translate(texts, 'detected'));
		}
		return meta.join(' · ');
	}

	// mode ist 'edit' (Konto aus config.json), 'adopt' (erkanntes Konto in
	// config.json übernehmen) oder leer (neues Konto)
	function formTitle(texts, account, mode) {
		if (mode === 'edit') {
			return translate(texts, 'editTitle', { id: account.id });
		}
		if (account !== null) {
			return translate(texts, 'adoptTitle', { id: account.id });
		}
		return translate(texts, 'addTitle');
	}

	function secretFieldLabel(texts, secret) {
		return secretLabel(texts, secret.name) + (secret.required ? '*' : ' (' + translate(texts, 'optional') + ')');
	}

	// Gespeicherter Verweis eines Kontos für ein Secret, sonst null
	function existingRef(account, adapter, name) {
		var ref = null;
		if (account && account.adapter === adapter) {
			account.secrets.forEach(function (x) {
				if (x.name === name) {
					ref = x.ref;
				}
			});
		}
		return ref;
	}

	// Fehler je Feld aus einer Antwort mit fields oder einem einzelnen field
	function fieldErrors(data) {
		return (data && data.fields) || (data && data.field ? [{ field: data.field, error: data.error }] : []);
	}

	// --- Domain abfragen und anlegen (Seite "Add domain") ---

	function formValue(data, name) {
		var v = data.get(name);
		return typeof v === 'string' ? v.trim() : '';
	}

	function day(iso) {
		return iso ? String(iso).slice(0, 10) : '';
	}

	function requestError(res) {
		return res.data && res.data.error ? res.data.error : 'Request failed (HTTP ' + res.status + ').';
	}

	function lookupTitle(data) {
		return data.unicode === data.domain ? data.domain : data.unicode + ' (' + data.domain + ')';
	}

	// Antwort eines Kontos: aus seinen Domains des letzten erfolgreichen
	// Syncs (synced_at); ohne erfolgreichen Sync gibt es keine Antwort
	function accountText(a) {
		if (a.synced_at) {
			return a.managed ? 'manages this domain; it is added by the sync' : 'does not manage this domain';
		}
		return a.error ? 'not synced yet; the last sync failed: ' + a.error : 'not synced yet; the next sync fetches its domains';
	}

	// Zeilen [Bezeichnung, Text] des Abfrageergebnisses; leere Texte zeigt
	// die Seite nicht
	function lookupFacts(data) {
		var facts = [];
		(data.existing || []).forEach(function (e) {
			facts.push(['Already in DomainHaven', (e.source === 'manual' ? 'entered by hand' : 'from the registrar API') + (e.account ? ', account ' + e.account : '')]);
		});
		(data.accounts || []).forEach(function (a) {
			facts.push(['Account ' + a.label, accountText(a)]);
		});
		if (!data.accounts || data.accounts.length === 0) {
			facts.push(['Registrar accounts', 'none with an API configured']);
		}
		var rdap = data.rdap;
		if (!rdap) {
			facts.push(['RDAP', 'switched off']);
		} else {
			if (rdap.last_success) {
				facts.push(['Registrar (RDAP)', rdap.registrar]);
				facts.push(['Expires (RDAP)', day(rdap.expires) || 'not published']);
				facts.push(['Registered (RDAP)', day(rdap.registered)]);
				facts.push(['Status (RDAP)', (rdap.status || []).join(', ')]);
				facts.push(['Name servers (RDAP)', (rdap.nameservers || []).join(', ')]);
			}
			facts.push(['RDAP', rdap.error || 'ok, server ' + rdap.server]);
		}
		return facts.filter(function (fact) {
			return fact[1] !== undefined && fact[1] !== null && fact[1] !== '';
		});
	}

	// Domain ins Speicherformular übernehmen, wenn es sie noch nicht gibt
	function lookupPrefill(data) {
		if (data.existing && data.existing.length > 0) {
			return null;
		}
		return data.unicode || data.domain;
	}

	function saveBody(data) {
		return {
			domain: formValue(data, 'domain'),
			account: formValue(data, 'account'),
			expires: formValue(data, 'expires'),
			renewal: formValue(data, 'renewal_cost'),
			currency: formValue(data, 'currency'),
			notes: formValue(data, 'notes'),
		};
	}

	return {
		fill: fill,
		translate: translate,
		apiUrl: apiUrl,
		list: {
			SORT_KEYS: SORT_KEYS,
			STATUS_KEYS: STATUS_KEYS,
			SOURCE_KEYS: SOURCE_KEYS,
			PRICE_KEYS: PRICE_KEYS,
			SELECT_KEYS: SELECT_KEYS,
			MAX_QUERY: MAX_QUERY,
			VIEW_KEYS: VIEW_KEYS,
			VIEW_STORAGE_KEY: VIEW_STORAGE_KEY,
			pickView: pickView,
			registrarLabel: registrarLabel,
			readStoredView: readStoredView,
			storeView: storeView,
			inView: inView,
			viewTotal: viewTotal,
			fold: fold,
			number: number,
			emptyState: emptyState,
			readState: readState,
			stateUrl: stateUrl,
			rowData: rowData,
			searchWords: searchWords,
			matches: matches,
			isFiltered: isFiltered,
			compareText: compareText,
			comparator: comparator,
			orderRows: orderRows,
			orderKey: orderKey,
			filterDelay: filterDelay,
			nextSort: nextSort,
			clearedState: clearedState,
			sortMark: sortMark,
			countText: countText,
			uniqueOptions: uniqueOptions,
			filterOptions: filterOptions,
			isSearchShortcut: isSearchShortcut,
		},
		accounts: {
			defaultRef: defaultRef,
			freeId: freeId,
			findSpec: findSpec,
			secretLabel: secretLabel,
			syncText: syncText,
			errorText: errorText,
			hasMissingSecret: hasMissingSecret,
			accountMeta: accountMeta,
			formTitle: formTitle,
			secretFieldLabel: secretFieldLabel,
			existingRef: existingRef,
			fieldErrors: fieldErrors,
		},
		archive: {
			parseArchive: parseArchive,
			archivePath: archivePath,
			archiveLabel: archiveLabel,
			archiveError: archiveError,
		},
		notices: {
			noticeLink: noticeLink,
			isExternalLink: isExternalLink,
			parseNotices: parseNotices,
			noticeMark: noticeMark,
			noticeRowClass: noticeRowClass,
			noticeCount: noticeCount,
			noticesNeedAction: noticesNeedAction,
			dismissBody: dismissBody,
			noticeError: noticeError,
			placeNotices: placeNotices,
		},
		calendar: {
			parseCalendarTexts: parseCalendarTexts,
			calendarUrl: calendarUrl,
			noKeyYet: noKeyYet,
			webcalUrl: webcalUrl,
		},
		summary: {
			summaryKey: summaryKey,
		},
		lookup: {
			formValue: formValue,
			day: day,
			requestError: requestError,
			lookupTitle: lookupTitle,
			lookupFacts: lookupFacts,
			lookupPrefill: lookupPrefill,
			saveBody: saveBody,
		},
	};
});
