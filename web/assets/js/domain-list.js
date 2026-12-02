// Seiten "Domains" und "Deadlines": Suche, Filter und Sortierung der Tabelle.
// Die generierte Seite enthält ein leeres Element mit data-dh-list (Texte aus
// render/strings.go als JSON), Spaltenköpfe mit data-dh-sort und in jeder
// Zeile ein leeres Element mit data-dh-row und den Werten der Domain. Ohne
// Skript bleibt die vollständige Tabelle stehen. Der Zustand steht in der URL
// (?page=domains&q=…&tld=de&sort=expiry), damit Ansichten als Lesezeichen
// taugen. Werte von außen kommen nur über textContent und value in die Seite.
(function () {
	'use strict';

	var SORT_KEYS = ['name', 'account', 'expiry', 'days', 'price'];
	var STATUS_KEYS = ['soon', 'expired', 'unlocked', 'renew-off'];
	var SOURCE_KEYS = ['api', 'manual', 'manual-rdap'];
	var PRICE_KEYS = ['yes', 'no'];
	var MAX_QUERY = 200;

	function el(tag, text, className) {
		var node = document.createElement(tag);
		if (text !== undefined && text !== null) {
			node.textContent = String(text);
		}
		if (className) {
			node.className = className;
		}
		return node;
	}

	function fill(template, vars) {
		var s = String(template || '');
		Object.keys(vars).forEach(function (name) {
			s = s.split('{' + name + '}').join(String(vars[name]));
		});
		return s;
	}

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

	// --- Zustand und URL ---

	function emptyState() {
		return { q: '', account: '', tld: '', source: '', price: '', status: [], sort: '', order: 'asc' };
	}

	// readState nimmt nur Werte an, die es in der Tabelle gibt; der Rest der
	// URL wird ignoriert.
	function readState(search, options) {
		var params = new URLSearchParams(search);
		var state = emptyState();
		state.q = (params.get('q') || '').slice(0, MAX_QUERY);
		['account', 'tld', 'source', 'price'].forEach(function (key) {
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
		return state;
	}

	// writeState ersetzt den Eintrag im Verlauf; page bleibt der erste
	// Parameter, weil markdown-pages.js die Seite aus ihm liest.
	function writeState(state) {
		var current = new URLSearchParams(location.search);
		var params = new URLSearchParams();
		params.set('page', current.get('page') || '');
		if (state.q.trim()) {
			params.set('q', state.q.trim());
		}
		['account', 'tld', 'source', 'price'].forEach(function (key) {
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
		// Kommas lesbar lassen (status=soon,expired); URLSearchParams liest sie so
		var url = '?' + params.toString().replace(/%2C/gi, ',') + location.hash;
		if (url !== location.search + location.hash) {
			history.replaceState(history.state, '', url);
		}
	}

	// --- Zeilen ---

	function readRows(table) {
		var body = table.tBodies[0];
		if (!body) {
			return [];
		}
		return Array.prototype.map.call(body.rows, function (tr, index) {
			var data = tr.querySelector('[data-dh-row]');
			var d = data ? data.dataset : {};
			var row = {
				tr: tr,
				index: index,
				name: d.dhName || '',
				display: d.dhDisplay || d.dhName || '',
				account: d.dhAccount || '',
				accountName: d.dhAccountName || d.dhAccount || '',
				tld: d.dhTld || '',
				source: d.dhSource || '',
				status: (d.dhStatus || '').split(' ').filter(Boolean),
				days: number(d.dhDays),
				price: number(d.dhPrice),
				currency: d.dhCurrency || '',
				notes: d.dhNotes || '',
			};
			row.haystack = fold([row.name, row.display, row.account, row.accountName, row.notes].join('\n'));
			return row;
		});
	}

	function matches(row, state, words) {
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

	function compareText(a, b) {
		return a.localeCompare(b, 'en-GB', { sensitivity: 'base', numeric: true });
	}

	// Wert einer Zeile für eine Sortierung; null steht immer am Ende.
	function sortValue(row, key) {
		switch (key) {
			case 'name':
				return row.display;
			case 'account':
				return row.accountName || null;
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

	// --- Bedienelemente ---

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

	function build(root, rows, texts) {
		var controls = {};
		var box = el('div', null, 'dh-list-controls');
		box.setAttribute('role', 'search');
		box.setAttribute('aria-label', texts.region || '');

		var search = el('input');
		search.type = 'search';
		search.name = 'q';
		search.autocomplete = 'off';
		search.spellcheck = false;
		search.maxLength = MAX_QUERY;
		search.setAttribute('aria-describedby', 'dh-list-q-hint');
		var searchField = field('dh-list-q', texts.search, search, 'dh-list-search');
		searchField.appendChild(el('p', texts.searchHint, 'dh-field-hint')).id = 'dh-list-q-hint';
		box.appendChild(searchField);
		controls.q = search;

		var sources = texts.sources || {};
		var options = {
			account: uniqueOptions(rows, 'account', 'accountName'),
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
		};
		var selects = box.appendChild(el('div', null, 'dh-list-selects'));
		[
			['account', texts.account, texts.anyAccount],
			['tld', texts.tld, texts.anyTld],
			['source', texts.source, texts.anySource],
			['price', texts.price, texts.anyPrice],
		].forEach(function (spec) {
			controls[spec[0]] = select(spec[0], spec[2], options[spec[0]]);
			selects.appendChild(field('dh-list-' + spec[0], spec[1], controls[spec[0]]));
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
		box.appendChild(status);

		var footer = box.appendChild(el('div', null, 'dh-list-footer'));
		var count = footer.appendChild(el('p', null, 'dh-list-count dh-mono'));
		count.setAttribute('role', 'status');
		count.setAttribute('aria-live', 'polite');
		controls.count = count;
		var clear = footer.appendChild(el('button', texts.clear, 'dh-link-button'));
		clear.type = 'button';
		controls.clear = clear;

		root.textContent = '';
		root.appendChild(box);

		return {
			controls: controls,
			options: {
				account: options.account.map(valueOf),
				tld: options.tld.map(valueOf),
				source: options.source.map(valueOf),
				price: PRICE_KEYS,
			},
		};
	}

	function valueOf(o) {
		return o.value;
	}

	// Spaltenköpfe mit data-dh-sort werden zu Knöpfen; aria-sort steht nur
	// an der Spalte, nach der gerade sortiert ist.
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
		var headers = sortHeaders(table, ui.options.sort);

		var noMatch = el('p', texts.noMatch, 'dh-empty dh-list-none');
		noMatch.hidden = true;
		table.parentNode.insertBefore(noMatch, table.nextSibling);

		var state = readState(location.search, ui.options);

		function show() {
			controls.q.value = state.q;
			['account', 'tld', 'source', 'price'].forEach(function (key) {
				controls[key].value = state[key];
			});
			STATUS_KEYS.forEach(function (key) {
				controls.status[key].checked = state.status.indexOf(key) >= 0;
			});
		}

		function apply() {
			var words = fold(state.q).split(/\s+/).filter(Boolean);
			var shown = 0;
			rows.forEach(function (row) {
				var visible = matches(row, state, words);
				row.tr.hidden = !visible;
				if (visible) {
					shown++;
				}
			});
			var ordered = rows.slice();
			if (state.sort) {
				ordered.sort(comparator(state.sort, state.order));
			}
			ordered.forEach(function (row) {
				body.appendChild(row.tr);
			});
			Object.keys(headers).forEach(function (key) {
				var h = headers[key];
				var active = key === state.sort;
				if (active) {
					h.th.setAttribute('aria-sort', state.order === 'desc' ? 'descending' : 'ascending');
				} else {
					h.th.removeAttribute('aria-sort');
				}
				h.button.querySelector('.dh-sort-arrow').textContent = active ? (state.order === 'desc' ? '↓' : '↑') : '↕';
			});
			var filtered = state.q.trim() || state.account || state.tld || state.source || state.price || state.status.length;
			controls.clear.hidden = !filtered;
			controls.count.textContent = fill(rows.length === 1 ? texts.countOne : texts.count, { n: shown, total: rows.length });
			noMatch.hidden = shown > 0;
			table.hidden = shown === 0;
		}

		var pendingUrl = 0;
		function changed(delayUrl) {
			apply();
			clearTimeout(pendingUrl);
			if (delayUrl) {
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
		['account', 'tld', 'source', 'price'].forEach(function (key) {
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
		controls.clear.addEventListener('click', function () {
			var sort = state.sort;
			var order = state.order;
			state = emptyState();
			state.sort = sort;
			state.order = order;
			show();
			changed(false);
			controls.q.focus();
		});
		Object.keys(headers).forEach(function (key) {
			headers[key].button.addEventListener('click', function () {
				if (state.sort === key) {
					state.order = state.order === 'asc' ? 'desc' : 'asc';
				} else {
					state.sort = key;
					state.order = 'asc';
				}
				changed(false);
			});
		});

		show();
		apply();
		// Unbekannte Werte aus einem alten Lesezeichen nicht weitergeben
		writeState(state);
	}

	// "/" springt in die Suche, außer beim Tippen in ein Feld
	document.addEventListener('keydown', function (event) {
		if (event.key !== '/' || event.ctrlKey || event.metaKey || event.altKey || event.defaultPrevented) {
			return;
		}
		var target = event.target;
		if (target && (target.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(target.tagName))) {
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
