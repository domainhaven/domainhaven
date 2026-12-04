// Fristen-Seite: Link zum Kalender-Abo mit Knöpfen zum Kopieren, zum
// Öffnen in der Kalender-App und für einen neuen Link. Die generierte Seite
// enthält ein leeres Element mit data-dh-calendar (Texte aus
// render/strings.go als JSON). Den Link holt das Skript über GET
// /api/calendar, damit das Token nicht in den erzeugten Seiten steht; POST
// /api/calendar/reset erzeugt einen neuen. Adressen prüft core.js; Texte
// kommen nur über textContent und value in die Seite.
(function () {
	'use strict';

	var core = window.DomainHavenCore;
	var calendarCore = core.calendar;

	function request(method) {
		var path = method === 'POST' ? 'api/calendar/reset' : 'api/calendar';
		var init = { method: method, credentials: 'same-origin', headers: { Accept: 'application/json' } };
		if (method === 'POST') {
			init.headers['Content-Type'] = 'application/json';
			init.body = '{}';
		}
		return fetch(core.apiUrl(path, location), init).then(function (response) {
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
		b.className = 'dh-calendar-button';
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

	function setup(root) {
		var texts = calendarCore.parseCalendarTexts(root.getAttribute('data-dh-calendar'));
		var t = function (key, vars) {
			return core.translate(texts, key, vars);
		};

		var row = document.createElement('div');
		row.className = 'dh-calendar-row';
		var input = document.createElement('input');
		input.type = 'text';
		input.readOnly = true;
		input.className = 'dh-calendar-url';
		input.setAttribute('aria-label', t('label'));
		input.spellcheck = false;
		var copyButton = button(t('copy'));
		var open = document.createElement('a');
		open.className = 'dh-calendar-button';
		open.textContent = t('open');
		var resetButton = button(t('reset'));
		var status = document.createElement('p');
		status.className = 'dh-calendar-status';
		status.setAttribute('role', 'status');
		status.setAttribute('aria-live', 'polite');

		function show(res) {
			var url = res.ok ? calendarCore.calendarUrl(res.data, location) : null;
			if (!url) {
				status.textContent = core.archive.archiveError(texts, res);
				return false;
			}
			input.value = url;
			open.href = calendarCore.webcalUrl(url);
			row.hidden = false;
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
			if (!window.confirm(t('resetConfirm'))) {
				return;
			}
			resetButton.disabled = true;
			status.textContent = t('resetting');
			request('POST').then(function (res) {
				if (show(res)) {
					status.textContent = t('resetDone');
				}
				resetButton.disabled = false;
			}, function () {
				status.textContent = t('unreachable');
				resetButton.disabled = false;
			});
		});

		row.appendChild(input);
		row.appendChild(copyButton);
		row.appendChild(open);
		row.appendChild(resetButton);
		row.hidden = true;
		root.textContent = '';
		root.appendChild(row);
		root.appendChild(status);

		status.textContent = t('loading');
		request('GET').then(function (res) {
			if (show(res)) {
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
		var root = document.querySelector('main [data-dh-calendar]');
		if (root) {
			setup(root);
		}
	});
})();
