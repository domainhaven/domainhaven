// Felder mit Schlüssel und Knöpfen zum Kopieren und für einen neuen
// Schlüssel: der Link zum Kalender-Abo auf der Fristen-Seite
// (data-dh-calendar, mit Knopf zum Öffnen in der Kalender-App) und der
// Schlüssel für Dashboards auf der Statistik-Seite (data-dh-summary-key).
// Die generierten Seiten enthalten nur ein leeres Element mit den Texten aus
// render/strings.go als JSON im Attribut. Den Wert holt das Skript über die
// API, damit der Schlüssel nicht in den erzeugten Seiten steht; ein POST
// erzeugt einen neuen. Antworten prüft core.js; Texte kommen nur über
// textContent und value in die Seite.
(function () {
	'use strict';

	var core = window.DomainHavenCore;

	// Die Arten von Feldern: Attribut, API-Pfade, Wert aus der Antwort (null,
	// wenn sie nicht die erwartete Form hat) und optional die Adresse für den
	// Knopf zum Öffnen.
	var KINDS = [
		{
			attr: 'data-dh-calendar',
			get: 'api/calendar',
			reset: 'api/calendar/reset',
			value: function (data) {
				return core.calendar.calendarUrl(data, location);
			},
			openUrl: core.calendar.webcalUrl,
		},
		{
			attr: 'data-dh-summary-key',
			get: 'api/summary/key',
			reset: 'api/summary/key/reset',
			value: core.summary.summaryKey,
		},
	];

	function request(kind, method) {
		var init = { method: method, credentials: 'same-origin', headers: { Accept: 'application/json' } };
		if (method === 'POST') {
			init.headers['Content-Type'] = 'application/json';
			init.body = '{}';
		}
		return fetch(core.apiUrl(method === 'POST' ? kind.reset : kind.get, location), init).then(function (response) {
			return response.json().catch(function () {
				return {};
			}).then(function (data) {
				return { ok: response.ok, status: response.status, data: data };
			});
		});
	}

	function button(label) {
		var b = document.createElement('button');
		b.type = 'button';
		b.className = 'dh-keylink-button';
		b.textContent = label;
		return b;
	}

	// Kopiert über die Auswahl im Feld
	function copySelection(input) {
		input.focus();
		input.select();
		return document.execCommand('copy') ? Promise.resolve() : Promise.reject(new Error('copy'));
	}

	// Kopiert über die Zwischenablage-API; die gibt es nur in sicheren
	// Kontexten (HTTPS, localhost), und manche Browser verweigern sie
	// trotzdem. Dann über die Auswahl im Feld, die danach markiert bleibt.
	function copy(input) {
		if (navigator.clipboard && window.isSecureContext) {
			return navigator.clipboard.writeText(input.value).catch(function () {
				return copySelection(input);
			});
		}
		return copySelection(input);
	}

	function setup(root, kind) {
		var texts = core.calendar.parseCalendarTexts(root.getAttribute(kind.attr));
		var t = function (key, vars) {
			return core.translate(texts, key, vars);
		};

		var row = document.createElement('div');
		row.className = 'dh-keylink-row';
		var input = document.createElement('input');
		input.type = 'text';
		input.readOnly = true;
		input.className = 'dh-keylink-value';
		input.setAttribute('aria-label', t('label'));
		input.spellcheck = false;
		input.autocomplete = 'off';
		var copyButton = button(t('copy'));
		var open = null;
		if (kind.openUrl) {
			open = document.createElement('a');
			open.className = 'dh-keylink-button';
			open.textContent = t('open');
		}
		var resetButton = button(t('reset'));
		var status = document.createElement('p');
		status.className = 'dh-keylink-status';
		status.setAttribute('role', 'status');
		status.setAttribute('aria-live', 'polite');

		// empty: es gibt noch keinen Schlüssel. Dann steht nur der Knopf zum
		// Erzeugen da; GET legt keinen an.
		var empty = false;

		function setEmpty(value) {
			empty = value;
			input.hidden = value;
			copyButton.hidden = value;
			if (open) {
				open.hidden = value;
			}
			resetButton.textContent = t(value ? 'create' : 'reset');
			row.hidden = false;
		}

		function showEmpty() {
			setEmpty(true);
			status.textContent = t('none');
		}

		function show(res) {
			var value = res.ok ? kind.value(res.data) : null;
			if (!value) {
				status.textContent = core.archive.archiveError(texts, res);
				return false;
			}
			input.value = value;
			if (open) {
				open.href = kind.openUrl(value);
			}
			setEmpty(false);
			return true;
		}

		copyButton.addEventListener('click', function () {
			copy(input).then(function () {
				status.textContent = t('copied');
			}, function () {
				status.textContent = t('copyFailed');
			});
		});
		input.addEventListener('focus', function () {
			input.select();
		});
		resetButton.addEventListener('click', function () {
			// Beim ersten Schlüssel verliert niemand etwas; dann ohne Rückfrage
			var first = empty;
			if (!first && !window.confirm(t('resetConfirm'))) {
				return;
			}
			resetButton.disabled = true;
			status.textContent = t('resetting');
			request(kind, 'POST').then(function (res) {
				if (show(res)) {
					status.textContent = t(first ? 'created' : 'resetDone');
				}
				resetButton.disabled = false;
			}, function () {
				status.textContent = t('unreachable');
				resetButton.disabled = false;
			});
		});

		row.appendChild(input);
		row.appendChild(copyButton);
		if (open) {
			row.appendChild(open);
		}
		row.appendChild(resetButton);
		row.hidden = true;
		root.textContent = '';
		root.appendChild(row);
		root.appendChild(status);

		status.textContent = t('loading');
		request(kind, 'GET').then(function (res) {
			if (res.ok && core.calendar.noKeyYet(res.data)) {
				showEmpty();
			} else if (show(res)) {
				status.textContent = '';
			}
		}, function () {
			status.textContent = t('unreachable');
		});
	}

	document.addEventListener('mdp:rendered', function (event) {
		if (!event.detail || event.detail.region !== 'main') {
			return;
		}
		KINDS.forEach(function (kind) {
			var root = document.querySelector('main [' + kind.attr + ']');
			if (root) {
				setup(root, kind);
			}
		});
	});
})();
