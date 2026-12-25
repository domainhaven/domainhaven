// Gemeinsame Grundlage der Oberfläche: Texte, URLs, Anfragen an die API, das
// Element-Hilfsmittel und die Meldung für unerwartete Fehler. Die übrigen
// reinen Funktionen stehen nach Zweck getrennt in core-list.js (Domainliste),
// core-forms.js (Konten, Domain abfragen und anlegen) und core-widgets.js
// (Hinweise, Archivieren, Kalender-Abo, Dashboard-Schlüssel); sie hängen sich
// an window.DomainHavenCore. Node lädt dieselben Dateien für die Tests in
// web/tests/; klassische Skripte statt ES-Module, damit dieselbe Datei ohne
// Build-Schritt im Browser und unter Node läuft.
(function (root, factory) {
	'use strict';
	var core = factory();
	if (typeof module === 'object' && module.exports) {
		module.exports = core;
	} else {
		root.DomainHavenCore = core;
		core.watchErrors(root);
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

	// --- Anfragen an die API ---

	// Etwas länger als WriteTimeout des Servers (httpapi/server.go): eine
	// Antwort des Servers kommt immer zuerst, eine hängende Anfrage endet hier
	var REQUEST_TIMEOUT = 35000;

	// JSON-Anfrage an die API mit Zeitlimit. Liefert { ok, status, data };
	// data ist {}, wenn die Antwort kein JSON ist. Ohne Antwort in der Zeit
	// oder ohne Verbindung wird das Promise abgelehnt; die Seiten zeigen dann
	// ihren Text "unreachable" und geben den Knopf wieder frei. env ersetzt in
	// den Tests fetch, location und das Zeitlimit.
	function request(method, path, body, env) {
		var e = env || {};
		var init = {
			method: method,
			credentials: 'same-origin',
			headers: { Accept: 'application/json' },
			signal: AbortSignal.timeout(e.timeout || REQUEST_TIMEOUT),
		};
		if (body !== undefined) {
			init.headers['Content-Type'] = 'application/json';
			init.body = JSON.stringify(body);
		}
		var send = e.fetch || fetch;
		return send(apiUrl(path, e.location || location), init).then(function (response) {
			return response
				.json()
				.catch(function () {
					return {};
				})
				.then(function (data) {
					return { ok: response.ok, status: response.status, data: data };
				});
		});
	}

	// Fehlertext zu einer Antwort von request: der Text des Servers, sonst
	// "failed" aus den Texten der Seite mit dem HTTP-Status
	function responseError(texts, res) {
		return res.data && res.data.error ? res.data.error : translate(texts, 'failed', { status: res.status });
	}

	// --- DOM ---

	// Element mit Text (nur über textContent) und Klasse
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

	// Letzte Rettung: Ein Fehler, den kein Skript abfängt, zeigt die Meldung
	// aus index.html (data-dh-fatal), statt die Seite still stehen zu lassen
	function watchErrors(win) {
		function show() {
			var box = win.document.querySelector('[data-dh-fatal]');
			if (box) {
				box.hidden = false;
			}
		}
		win.addEventListener('error', show);
		win.addEventListener('unhandledrejection', show);
	}

	return {
		fill: fill,
		translate: translate,
		apiUrl: apiUrl,
		REQUEST_TIMEOUT: REQUEST_TIMEOUT,
		request: request,
		responseError: responseError,
		el: el,
		watchErrors: watchErrors,
	};
});
