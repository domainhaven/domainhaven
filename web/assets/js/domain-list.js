// Seiten "Domains" und "Deadlines": Suche, Filter und Sortierung der Tabelle.
// Die generierte Seite enthält ein leeres Element mit data-dh-list (Texte aus
// render/strings.go als JSON), Spaltenköpfe mit data-dh-sort und in jeder
// Zeile ein leeres Element mit data-dh-row und den Werten der Domain. Ohne
// Skript bleibt die vollständige Tabelle stehen. Der Zustand steht in der URL
// (?page=domains&q=…&tld=de&sort=expiry), damit Ansichten als Lesezeichen
// taugen. Werte von außen kommen nur über textContent und value in die Seite.
// Filter, Sortierung und URL-Zustand stehen als reine Funktionen in core-list.js.
// Die Ansicht (Tabelle oder kompakt) steht ebenfalls in der URL (view=compact)
// und zusätzlich in localStorage, damit der Browser sie sich merkt. Ohne
// gewählte Ansicht ist unter 40rem die kompakte voreingestellt, sonst die
// Tabelle. Die Filter liegen hinter einem Knopf und sind beim Laden offen,
// wenn einer gewählt ist.
(function () {
	'use strict';

	var core = window.DomainHavenCore;
	var list = core.list;
	var SORT_KEYS = list.SORT_KEYS;
	var STATUS_KEYS = list.STATUS_KEYS;
	var SELECT_KEYS = list.SELECT_KEYS;
	var MAX_QUERY = list.MAX_QUERY;

	var el = core.el;

	// writeState ersetzt den Eintrag im Verlauf
	function writeState(state) {
		var url = list.stateUrl(state, location.search, location.hash);
		if (url !== location.search + location.hash) {
			history.replaceState(history.state, '', url);
		}
	}

	function readRows(table) {
		var body = table.tBodies[0];
		if (!body) {
			return [];
		}
		return Array.prototype.map.call(body.rows, function (tr, index) {
			var data = tr.querySelector('[data-dh-row]');
			var row = list.rowData(data ? data.dataset : {}, index);
			row.tr = tr;
			return row;
		});
	}

	// --- Bedienelemente ---

	function field(id, labelText, control, className) {
		var wrap = el('div', null, 'dh-list-field' + (className ? ' ' + className : ''));
		var label = el('label', labelText);
		label.htmlFor = id;
		control.id = id;
		wrap.appendChild(label);
		wrap.appendChild(control);
		return wrap;
	}

	function select(name, anyLabel, options) {
		var node = el('select');
		node.name = name;
		node.appendChild(new Option(anyLabel, ''));
		options.forEach(function (o) {
			node.appendChild(new Option(o.label, o.value));
		});
		return node;
	}

	// Eine Zeile mit Suche, dem Knopf für die Filter, Zähler, Ansicht und
	// "Clear"; die Filter klappen darunter auf (Disclosure-Muster: Knopf mit
	// aria-expanded und aria-controls).
	function build(root, rows, texts) {
		var controls = {};
		var box = el('div', null, 'dh-list-controls');
		box.setAttribute('role', 'search');
		box.setAttribute('aria-label', texts.region || '');
		var bar = box.appendChild(el('div', null, 'dh-list-bar'));

		var search = el('input');
		search.type = 'search';
		search.name = 'q';
		search.autocomplete = 'off';
		search.spellcheck = false;
		search.maxLength = MAX_QUERY;
		search.placeholder = texts.placeholder || '';
		search.setAttribute('aria-describedby', 'dh-list-q-hint');
		var searchField = field('dh-list-q', texts.search, search, 'dh-list-search');
		searchField.appendChild(el('p', texts.searchHint, 'dh-visually-hidden')).id = 'dh-list-q-hint';
		bar.appendChild(searchField);
		controls.q = search;

		var toggle = bar.appendChild(el('button', texts.filters, 'dh-list-toggle'));
		toggle.type = 'button';
		toggle.setAttribute('aria-controls', 'dh-list-filters');
		toggle.setAttribute('aria-expanded', 'false');
		controls.toggle = toggle;

		var count = bar.appendChild(el('p', null, 'dh-list-count dh-mono'));
		count.setAttribute('role', 'status');
		count.setAttribute('aria-live', 'polite');
		controls.count = count;

		var views = bar.appendChild(el('div', null, 'dh-list-view'));
		views.setAttribute('role', 'group');
		views.setAttribute('aria-labelledby', 'dh-list-view-label');
		views.appendChild(el('span', texts.view, 'dh-list-view-label')).id = 'dh-list-view-label';
		controls.view = {};
		[
			['table', texts.viewTable],
			['compact', texts.viewCompact],
		].forEach(function (spec) {
			var button = views.appendChild(el('button', spec[1], 'dh-view-button'));
			button.type = 'button';
			button.value = spec[0];
			controls.view[spec[0]] = button;
		});
		var clear = bar.appendChild(el('button', texts.clear, 'dh-link-button dh-list-clear'));
		clear.type = 'button';
		controls.clear = clear;

		var panel = box.appendChild(el('div', null, 'dh-list-filters'));
		panel.id = 'dh-list-filters';
		panel.hidden = true;
		controls.panel = panel;

		var options = list.filterOptions(rows, texts);
		var selects = panel.appendChild(el('div', null, 'dh-list-selects'));
		[
			['account', texts.account, texts.anyAccount],
			['tld', texts.tld, texts.anyTld],
			['source', texts.source, texts.anySource],
			['price', texts.price, texts.anyPrice],
			['show', texts.show, texts.showCurrent],
		].forEach(function (spec) {
			controls[spec[0]] = select(spec[0], spec[2], options[spec[0]]);
			var wrap = selects.appendChild(field('dh-list-' + spec[0], spec[1], controls[spec[0]]));
			// Ohne archivierte Domains gibt es nichts umzuschalten
			wrap.hidden = options[spec[0]].length === 0;
		});

		var status = el('fieldset', null, 'dh-list-status');
		status.appendChild(el('legend', texts.status));
		controls.status = {};
		[
			['soon', texts.statusSoon],
			['expired', texts.statusExpired],
			['unlocked', texts.statusUnlocked],
			['renew-off', texts.statusRenewOff],
		].forEach(function (spec) {
			var label = el('label');
			var check = el('input');
			check.type = 'checkbox';
			check.name = 'status';
			check.value = spec[0];
			label.appendChild(check);
			label.appendChild(document.createTextNode(' ' + spec[1]));
			status.appendChild(label);
			controls.status[spec[0]] = check;
		});
		panel.appendChild(status);

		root.textContent = '';
		root.appendChild(box);

		return {
			controls: controls,
			options: {
				account: options.account.map(valueOf),
				tld: options.tld.map(valueOf),
				source: options.source.map(valueOf),
				price: list.PRICE_KEYS,
				show: options.show.map(valueOf),
			},
		};
	}

	function valueOf(o) {
		return o.value;
	}

	// Jede Zelle bekommt den Schlüssel ihrer Spalte (data-dh-col aus dem
	// Kopf), damit die kompakte Ansicht per CSS wählen kann, was sie zeigt;
	// leere Zellen ("–") lässt sie weg.
	function tagColumns(table) {
		var keys = Array.prototype.map.call(table.querySelectorAll('thead th'), function (th) {
			var marker = th.querySelector('[data-dh-col]');
			var key = marker ? marker.getAttribute('data-dh-col') : '';
			if (key) {
				th.setAttribute('data-dh-col', key);
			}
			return key;
		});
		Array.prototype.forEach.call(table.tBodies[0].rows, function (tr) {
			Array.prototype.forEach.call(tr.cells, function (td, i) {
				if (keys[i]) {
					td.setAttribute('data-dh-col', keys[i]);
				}
				// "–" für unbekannt, leer für "nichts auffällig" (Attention)
				var text = td.textContent.trim();
				if (text === '–' || text === '') {
					td.setAttribute('data-dh-empty', '');
				}
			});
		});
	}

	function storage() {
		try {
			return window.localStorage;
		} catch (e) {
			return null;
		}
	}

	// Spaltenköpfe mit data-dh-sort werden zu Knöpfen
	function sortHeaders(table, available) {
		var headers = {};
		Array.prototype.forEach.call(table.querySelectorAll('thead th'), function (th) {
			var marker = th.querySelector('[data-dh-sort]');
			var key = marker && marker.getAttribute('data-dh-sort');
			if (!key || SORT_KEYS.indexOf(key) < 0) {
				return;
			}
			var button = el('button', null, 'dh-sort');
			button.type = 'button';
			button.appendChild(el('span', th.textContent.trim()));
			button.appendChild(el('span', '', 'dh-sort-arrow')).setAttribute('aria-hidden', 'true');
			th.textContent = '';
			th.appendChild(button);
			headers[key] = { th: th, button: button };
			available.push(key);
		});
		return headers;
	}

	// --- Ablauf ---

	function setup(root) {
		var texts;
		try {
			texts = JSON.parse(root.getAttribute('data-dh-list')) || {};
		} catch (e) {
			return;
		}
		var table = null;
		var tables = document.querySelectorAll('main table');
		for (var i = 0; i < tables.length && !table; i++) {
			if (root.compareDocumentPosition(tables[i]) & Node.DOCUMENT_POSITION_FOLLOWING) {
				table = tables[i];
			}
		}
		var rows = table ? readRows(table) : [];
		if (!rows.length) {
			return;
		}
		var body = table.tBodies[0];
		var ui = build(root, rows, texts);
		var controls = ui.controls;
		ui.options.sort = [];
		tagColumns(table);
		var headers = sortHeaders(table, ui.options.sort);

		// Die Hülle von markdown-pages verschwindet mit der Tabelle. Per Skript
		// statt mit :has(table[hidden]) in app.css: diese Regel ließ den Browser
		// bei jeder ein- oder ausgeblendeten Zeile neu rechnen (#113).
		var wrapper = table.closest('.mdp-table') || table;
		var noMatch = el('p', texts.noMatch, 'dh-empty dh-list-none');
		noMatch.hidden = true;
		// Hinter der Hülle, damit die Meldung nicht mit ihr verschwindet
		wrapper.parentNode.insertBefore(noMatch, wrapper.nextSibling);

		var state = list.readState(location.search, ui.options);
		state.view = list.pickView(state.view, list.readStoredView(storage()));
		// Ohne gewählte Ansicht folgt die Liste der Breite des Fensters
		var narrow = window.matchMedia(list.NARROW_QUERY);

		function showFilters(open) {
			controls.toggle.setAttribute('aria-expanded', String(open));
			controls.panel.hidden = !open;
		}
		showFilters(list.activeFilters(state) > 0);

		function show() {
			controls.q.value = state.q;
			SELECT_KEYS.forEach(function (key) {
				controls[key].value = state[key];
			});
			STATUS_KEYS.forEach(function (key) {
				controls.status[key].checked = state.status.indexOf(key) >= 0;
			});
		}

		// Reihenfolge, in der die Zeilen gerade stehen; null vor dem ersten Lauf
		var shownOrder = null;
		// Die Zeilen in dieser Reihenfolge, damit sie von oben her erscheinen
		var ordered = rows;
		var reveal = list.revealer(window.requestAnimationFrame.bind(window), window.cancelAnimationFrame.bind(window), list.REVEAL_CHUNK);

		// Nur bei neuer Sortierung: Zeilen umhängen und Spaltenköpfe markieren.
		// Beides bei jedem Tastendruck wäre für lange Listen zu teuer.
		function reorder() {
			var key = list.orderKey(state);
			if (key === shownOrder) {
				return;
			}
			shownOrder = key;
			ordered = list.orderRows(rows, state);
			ordered.forEach(function (row) {
				body.appendChild(row.tr);
			});
			Object.keys(headers).forEach(function (name) {
				var h = headers[name];
				var mark = list.sortMark(state, name);
				if (mark.ariaSort) {
					h.th.setAttribute('aria-sort', mark.ariaSort);
				} else {
					h.th.removeAttribute('aria-sort');
				}
				h.button.querySelector('.dh-sort-arrow').textContent = mark.arrow;
			});
		}

		var delay = list.filterDelay(rows.length);
		var pendingFilter = 0;

		function apply() {
			// Ein noch wartender Filterlauf ist damit erledigt
			clearTimeout(pendingFilter);
			// Teile eines früheren Laufs gelten nicht mehr
			reveal.cancel();
			var words = list.searchWords(state.q);
			var shown = 0;
			var visible = new Set();
			rows.forEach(function (row) {
				if (list.matches(row, state, words)) {
					visible.add(row);
					shown++;
				} else {
					row.tr.hidden = true;
				}
			});
			reorder();
			// Ausblenden geht auf einmal; was wieder erscheint, kommt in Teilen,
			// von oben in der gezeigten Reihenfolge. Zahl und Leermeldung
			// stimmen sofort.
			reveal.run(
				ordered.filter(function (row) {
					return visible.has(row) && row.tr.hidden;
				}),
				function (row) {
					row.tr.hidden = false;
				},
			);
			var view = list.shownView(state.view, narrow.matches);
			table.classList.toggle('dh-view-compact', view === 'compact');
			list.VIEW_KEYS.forEach(function (key) {
				controls.view[key].setAttribute('aria-pressed', String(view === key));
			});
			var active = list.activeFilters(state);
			var label = active ? core.fill(texts.filtersActive, { n: active }) : texts.filters;
			// Nur bei neuer Zahl schreiben: kein DOM-Wechsel je Tastendruck
			if (controls.toggle.textContent !== label) {
				controls.toggle.textContent = label;
			}
			controls.clear.hidden = !list.isFiltered(state);
			controls.count.textContent = list.countText(texts, shown, list.viewTotal(rows, state));
			noMatch.hidden = shown > 0;
			table.hidden = shown === 0;
			wrapper.hidden = shown === 0;
		}

		var pendingUrl = 0;
		function changed(typing) {
			if (typing && delay) {
				clearTimeout(pendingFilter);
				pendingFilter = setTimeout(apply, delay);
			} else {
				apply();
			}
			clearTimeout(pendingUrl);
			if (typing) {
				// Beim Tippen nicht jede Taste in die URL schreiben
				pendingUrl = setTimeout(function () {
					writeState(state);
				}, 300);
			} else {
				writeState(state);
			}
		}

		controls.q.addEventListener('input', function () {
			state.q = controls.q.value.slice(0, MAX_QUERY);
			changed(true);
		});
		SELECT_KEYS.forEach(function (key) {
			controls[key].addEventListener('change', function () {
				state[key] = controls[key].value;
				changed(false);
			});
		});
		STATUS_KEYS.forEach(function (key) {
			controls.status[key].addEventListener('change', function () {
				state.status = STATUS_KEYS.filter(function (k) {
					return controls.status[k].checked;
				});
				changed(false);
			});
		});
		list.VIEW_KEYS.forEach(function (key) {
			controls.view[key].addEventListener('click', function () {
				state.view = key;
				list.storeView(storage(), key);
				changed(false);
			});
		});
		controls.toggle.addEventListener('click', function () {
			showFilters(controls.panel.hidden);
		});
		narrow.addEventListener('change', function () {
			if (!state.view) {
				apply();
			}
		});
		controls.clear.addEventListener('click', function () {
			state = list.clearedState(state);
			show();
			// Fokus vor dem Einblenden: focus() erzwingt ein Layout, und das ist
			// mit einer Zeile billig, mit hundert nicht (#113)
			controls.q.focus();
			changed(false);
		});
		Object.keys(headers).forEach(function (key) {
			headers[key].button.addEventListener('click', function () {
				var next = list.nextSort(state, key);
				state.sort = next.sort;
				state.order = next.order;
				changed(false);
			});
		});

		show();
		apply();
		// Unbekannte Werte aus einem alten Lesezeichen nicht weitergeben
		writeState(state);
	}

	document.addEventListener('keydown', function (event) {
		if (!list.isSearchShortcut(event)) {
			return;
		}
		var search = document.getElementById('dh-list-q');
		if (search) {
			event.preventDefault();
			search.focus();
		}
	});

	document.addEventListener('mdp:rendered', function (event) {
		if (!event.detail || event.detail.region !== 'main') {
			return;
		}
		var root = document.querySelector('main [data-dh-list]');
		if (root) {
			setup(root);
		}
	});
})();
