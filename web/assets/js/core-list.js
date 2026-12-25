// Reine Funktionen der Domainliste (Seiten "Domains" und "Deadlines"):
// URL-Zustand, Filter, Sortierung und Ansicht. domain-list.js holt sie aus
// window.DomainHavenCore.list; core.js muss vorher geladen sein.
(function (root, factory) {
	'use strict';
	if (typeof module === 'object' && module.exports) {
		module.exports = factory(require('./core.js'));
	} else {
		Object.assign(root.DomainHavenCore, factory(root.DomainHavenCore));
	}
})(this, function (core) {
	'use strict';

	var fill = core.fill;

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
	// Unter dieser Breite ist die kompakte Ansicht voreingestellt; dieselbe
	// Grenze wie die zweizeilige kompakte Ansicht in app.css
	var NARROW_QUERY = '(max-width: 40rem)';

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

	// Ansicht, die jemand gewählt hat: aus der URL, sonst die zuletzt in
	// diesem Browser gewählte; leer, wenn keine gewählt ist
	function pickView(fromUrl, stored) {
		if (VIEW_KEYS.indexOf(fromUrl) >= 0) {
			return fromUrl;
		}
		return VIEW_KEYS.indexOf(stored) >= 0 ? stored : '';
	}

	// Gezeigte Ansicht: die gewählte, sonst auf schmalen Bildschirmen
	// (NARROW_QUERY) die kompakte und sonst die Tabelle. Die Voreinstellung
	// kommt nicht in URL und localStorage, damit ein Lesezeichen vom Telefon
	// am Rechner wieder die Tabelle zeigt.
	function shownView(view, narrow) {
		if (view) {
			return view;
		}
		return narrow ? 'compact' : VIEW_KEYS[0];
	}

	// Zahl der gewählten Filter ohne die Suche; "Filters (2)" und ein
	// offener Filterbereich zeigen sie
	function activeFilters(state) {
		return (
			SELECT_KEYS.filter(function (key) {
				return state[key];
			}).length + state.status.length
		);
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

	// "IONOS · Shop" für Filter und Sortierung. Heißt das Konto wie der
	// Registrar oder steckt dessen Name schon darin ("INWX (demo)"), steht
	// nur das Konto da; dieselbe Regel wie registrarCell in render/list.go
	function registrarLabel(registrar, accountName) {
		if (!registrar || fold(registrar) === fold(accountName) || String(accountName).indexOf(registrar) >= 0) {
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
		if (
			state.status.length &&
			!state.status.some(function (s) {
				return row.status.indexOf(s) >= 0;
			})
		) {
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
				return va === vb ? a.index - b.index : va === null ? 1 : -1;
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

	// Zeilen, die wieder erscheinen, kommen in Teilen von REVEAL_CHUNK je
	// Bild: Hunderte auf einmal sperren die Seite für ein neues Layout
	// länger, als ein Bild dauern darf (#113)
	var REVEAL_CHUNK = 100;

	// revealer zeigt Elemente in Teilen: den ersten sofort, die übrigen über
	// schedule (requestAnimationFrame), je einen Teil pro Aufruf. Ein neuer
	// Lauf und cancel verwerfen, was noch wartet. show bekommt die Elemente
	// in ihrer Reihenfolge.
	function revealer(schedule, unschedule, size) {
		var pending = 0;
		var queue = [];
		function cancel() {
			if (pending) {
				unschedule(pending);
				pending = 0;
			}
			queue = [];
		}
		function step(show) {
			pending = 0;
			queue.splice(0, size).forEach(show);
			if (queue.length) {
				pending = schedule(function () {
					step(show);
				});
			}
		}
		return {
			run: function (items, show) {
				cancel();
				queue = items.slice();
				step(show);
			},
			cancel: cancel,
			pending: function () {
				return queue.length;
			},
		};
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
			price: [
				{ value: 'yes', label: texts.priceKnown },
				{ value: 'no', label: texts.priceUnknown },
			],
			// Die Ansicht der archivierten Domains gibt es nur, wenn es welche gibt
			show: rows.some(function (row) {
				return row.archived;
			})
				? [{ value: 'archived', label: texts.showArchived }]
				: [],
		};
	}

	// "/" springt in die Suche, außer beim Tippen in ein Feld
	function isSearchShortcut(event) {
		if (event.key !== '/' || event.ctrlKey || event.metaKey || event.altKey || event.defaultPrevented) {
			return false;
		}
		var target = event.target;
		return !(target && (target.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(target.tagName)));
	}

	return {
		list: {
			SORT_KEYS: SORT_KEYS,
			STATUS_KEYS: STATUS_KEYS,
			SOURCE_KEYS: SOURCE_KEYS,
			PRICE_KEYS: PRICE_KEYS,
			SELECT_KEYS: SELECT_KEYS,
			MAX_QUERY: MAX_QUERY,
			VIEW_KEYS: VIEW_KEYS,
			VIEW_STORAGE_KEY: VIEW_STORAGE_KEY,
			NARROW_QUERY: NARROW_QUERY,
			pickView: pickView,
			shownView: shownView,
			activeFilters: activeFilters,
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
			REVEAL_CHUNK: REVEAL_CHUNK,
			revealer: revealer,
			nextSort: nextSort,
			clearedState: clearedState,
			sortMark: sortMark,
			countText: countText,
			uniqueOptions: uniqueOptions,
			filterOptions: filterOptions,
			isSearchShortcut: isSearchShortcut,
		},
	};
});
