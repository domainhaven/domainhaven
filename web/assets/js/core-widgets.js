// Reine Funktionen der kleinen Bausteine: Hinweise (notices.js), Knopf zum
// Archivieren (archive.js), Kalender-Abo und Dashboard-Schlüssel (keys.js),
// Tage bis zum Ablauf (days.js).
// Sie hängen sich an window.DomainHavenCore; core.js muss vorher geladen sein.
(function (root, factory) {
	'use strict';
	if (typeof module === 'object' && module.exports) {
		module.exports = factory(require('./core.js'));
	} else {
		Object.assign(root.DomainHavenCore, factory(root.DomainHavenCore));
	}
})(this, function (core) {
	'use strict';

	var translate = core.translate;
	var apiUrl = core.apiUrl;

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

	// Inhalt von data-dh-archive-account; null, wenn er nicht taugt
	function parseArchiveAccount(json) {
		var data;
		try {
			data = JSON.parse(json);
		} catch (e) {
			return null;
		}
		if (!data || typeof data.account !== 'string' || !data.account || !data.texts || !data.texts.button) {
			return null;
		}
		return { account: data.account, texts: data.texts };
	}

	function archiveAccountPath(account) {
		return 'api/accounts/' + encodeURIComponent(account) + '/archive';
	}

	// Meldung über das Neuladen hinweg, für dieselbe Seite und nur einmal
	function keepDone(win, text) {
		try {
			win.sessionStorage.setItem('dh-done', win.location.search + '\n' + text);
		} catch (e) {
			// ohne Speicher keine Meldung
		}
	}

	function takeDone(win) {
		try {
			var kept = win.sessionStorage.getItem('dh-done').split('\n');
			win.sessionStorage.removeItem('dh-done');
			return kept[0] === win.location.search ? kept[1] : '';
		} catch (e) {
			// nichts gemerkt
			return '';
		}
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

	// --- Tage bis zum Ablauf (Listen und Detailseite) ---

	var DAY_MS = 86400000;

	// Gruppen wie bucketFor in render/dashboard.go
	var DAYS_GROUPS = {
		expired: { state: 'expired', role: 'problem', glyph: '✕', className: 'dh-days dh-days-expired dh-mark dh-mark-problem' },
		imminent: { state: 'soon', role: 'soon', glyph: '▲', className: 'dh-days dh-days-imminent dh-mark dh-mark-soon' },
		coming: { state: 'later', role: '', glyph: '', className: 'dh-days dh-days-coming' },
		later: { state: 'later', role: '', glyph: '', className: 'dh-days dh-days-later' },
	};

	// Inhalt von data-dh-days-ui; null, wenn er nicht taugt
	function parseDaysTexts(json) {
		var data;
		try {
			data = JSON.parse(json);
		} catch (e) {
			return null;
		}
		if (!data || typeof data.soonDays !== 'number' || typeof data.comingDays !== 'number') {
			return null;
		}
		return data;
	}

	// Tage von now (ms) bis until, angebrochene ganz wie model.DeadlineFor;
	// null ohne gültigen Zeitpunkt
	function daysUntil(until, now) {
		var at = Date.parse(until);
		if (Number.isNaN(at)) {
			return null;
		}
		// + 0 macht aus -0 eine 0
		return Math.ceil((at - now) / DAY_MS) + 0;
	}

	function daysGroup(texts, days) {
		if (days < 0) {
			return DAYS_GROUPS.expired;
		}
		if (days <= texts.soonDays) {
			return DAYS_GROUPS.imminent;
		}
		return days <= texts.comingDays ? DAYS_GROUPS.coming : DAYS_GROUPS.later;
	}

	function countDays(texts, n) {
		return n === 1 ? translate(texts, 'one') : translate(texts, 'other', { n: n });
	}

	// Anzeige der Tage. Zeichen und Farbe nur für abgelaufen und bald fällig;
	// opts.plain (archiviert) ohne beides, opts.left ist die Detailseite
	function daysView(texts, days, opts) {
		var group = daysGroup(texts, days);
		var o = opts || {};
		var marked = !o.plain && group.role !== '';
		var view = { state: group.state, role: marked ? group.role : '', glyph: marked ? group.glyph : '', className: group.className, text: '' };
		if (days < 0) {
			view.text = translate(texts, 'expired', { days: countDays(texts, -days) });
		} else if (marked) {
			view.text = translate(texts, 'soon', { days: countDays(texts, days) });
		} else if (o.left) {
			view.text = translate(texts, 'left', { days: countDays(texts, days) });
		} else {
			view.text = countDays(texts, days);
		}
		if (o.left && !marked) {
			view.className = days < 0 ? '' : 'dh-mono';
		} else if (o.plain) {
			view.className = 'dh-days';
		}
		return view;
	}

	// data-dh-status einer Zeile mit dem Zustand der Frist davor
	function daysStatus(status, state) {
		var rest = String(status || '')
			.split(' ')
			.filter(function (s) {
				return s && s !== 'expired' && s !== 'soon';
			});
		return (state === 'later' ? rest : [state].concat(rest)).join(' ');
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
		return { ids: ids };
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

	// Die eingeklappte Zeile "All good" ohne die Domains, die durch einen
	// Hinweis eine eigene Zeile haben (rowless: die Hinweise ohne Zeile der
	// Seite). names sind die Namen der Zeilen in "All good"; das Ergebnis
	// sagt je Zeile, ob sie ausgeblendet wird, wie viele bleiben und welche
	// als erste abläuft (-1, wenn keine bleibt). others sind die Hinweise ohne
	// Zeile, die zu keiner dieser Domains gehören.
	function leaveOutReminded(names, rowless) {
		var reminded = rowless.map(function (n) {
			var match = /^expiry:([^:]+):/.exec(n.id);
			return match ? match[1] : '';
		});
		var hidden = names.map(function (name) {
			return reminded.indexOf(name) >= 0;
		});
		return {
			hidden: hidden,
			count: hidden.filter(function (h) {
				return !h;
			}).length,
			next: hidden.indexOf(false),
			others: rowless.filter(function (_n, i) {
				return names.indexOf(reminded[i]) < 0;
			}),
		};
	}

	// Ein Text mit Anzahl aus data-dh-one und data-dh-other ({n})
	function countText(one, other, n) {
		return n === 1 ? one : other.replace('{n}', String(n));
	}

	// Die Zahlen und Texte hinter dem Satz über der Liste (data-dh-summary der
	// Übersicht); null, wenn sie nicht die erwartete Form haben
	function parseSummary(json) {
		var data;
		try {
			data = JSON.parse(json);
		} catch (e) {
			return null;
		}
		return data && typeof data === 'object' && data.texts ? data : null;
	}

	// Der Satz über der Liste, wie writeSummary (render/overview.go) ihn
	// bildet, ergänzt um die Zeilen der Hinweise: reminded Domains mit
	// Erinnerungszeile, others die übrigen Zeilen ohne Domain oder Konto der
	// Seite. alarm ist der hervorgehobene Teil, rest der Rest.
	function summaryLine(summary, reminded, others) {
		var texts = summary.texts;
		function text(t, n) {
			return countText(t.one, t.other, n);
		}
		var domains = summary.domains + reminded;
		if (domains) {
			return { alarm: text(texts.domains, domains), rest: text(texts.fine, summary.fine - reminded) };
		}
		if (summary.accounts) {
			return { alarm: text(texts.accounts, summary.accounts), rest: '' };
		}
		if (!others.length) {
			return { alarm: '', rest: texts.allFine };
		}
		var line = text(texts.notices, others.length);
		return noticesNeedAction(others) ? { alarm: line, rest: '' } : { alarm: '', rest: line };
	}

	return {
		archive: {
			parseArchive: parseArchive,
			archivePath: archivePath,
			archiveLabel: archiveLabel,
			parseArchiveAccount: parseArchiveAccount,
			archiveAccountPath: archiveAccountPath,
			keepDone: keepDone,
			takeDone: takeDone,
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
			placeNotices: placeNotices,
			leaveOutReminded: leaveOutReminded,
			countText: countText,
			parseSummary: parseSummary,
			summaryLine: summaryLine,
		},
		days: {
			parseDaysTexts: parseDaysTexts,
			daysUntil: daysUntil,
			daysView: daysView,
			daysStatus: daysStatus,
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
	};
});
