// Seite "Add domain": Abfrage und Speichern über die JSON-API.
// Die Formulare kommen aus :::form-Blöcken in pages/add-domain.md; showdown-forms
// meldet das Absenden als Ereignis "mdp:form-submit". Antworten werden nur über
// textContent eingefügt, nie als HTML.
(function () {
	'use strict';

	// Ohne Zugangsdaten in der URL: Wurde die Seite als http://user:pass@host/
	// geöffnet, lehnt fetch relative URLs sonst ab
	function apiUrl(path) {
		return new URL(path, location.origin + location.pathname).href;
	}

	function post(path, body) {
		return fetch(apiUrl(path), {
			method: 'POST',
			credentials: 'same-origin',
			headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
			body: JSON.stringify(body),
		}).then(function (response) {
			return response.json().catch(function () {
				return {};
			}).then(function (data) {
				return { ok: response.ok, status: response.status, data: data };
			});
		});
	}

	function value(data, name) {
		var v = data.get(name);
		return typeof v === 'string' ? v.trim() : '';
	}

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

	// Ergebnisbereich direkt nach dem Formular, mit aria-live für Screenreader
	function resultBox(form) {
		var next = form.nextElementSibling;
		if (next && next.classList.contains('dh-result')) {
			next.textContent = '';
			return next;
		}
		var box = el('div', null, 'dh-result');
		box.setAttribute('role', 'status');
		box.setAttribute('aria-live', 'polite');
		form.parentNode.insertBefore(box, form.nextSibling);
		return box;
	}

	function addRow(list, label, text) {
		if (text === undefined || text === null || text === '') {
			return;
		}
		list.appendChild(el('dt', label));
		list.appendChild(el('dd', text));
	}

	function day(iso) {
		return iso ? String(iso).slice(0, 10) : '';
	}

	function showError(box, res) {
		box.classList.add('dh-result-error');
		var message = res.data && res.data.error ? res.data.error : 'Request failed (HTTP ' + res.status + ').';
		box.appendChild(el('p', message));
	}

	function showLookup(box, data) {
		box.appendChild(el('h3', data.unicode === data.domain ? data.domain : data.unicode + ' (' + data.domain + ')'));
		var facts = el('dl');
		(data.existing || []).forEach(function (e) {
			addRow(facts, 'Already in DomainHaven', (e.source === 'manual' ? 'entered by hand' : 'from the registrar API') + (e.account ? ', account ' + e.account : ''));
		});
		(data.accounts || []).forEach(function (a) {
			var text = a.error ? 'check failed: ' + a.error : (a.managed ? 'manages this domain; it is added by the sync' : 'does not manage this domain');
			addRow(facts, 'Account ' + a.label, text);
		});
		if (!data.accounts || data.accounts.length === 0) {
			addRow(facts, 'Registrar accounts', 'none with an API configured');
		}
		var rdap = data.rdap;
		if (!rdap) {
			addRow(facts, 'RDAP', 'switched off');
		} else {
			if (rdap.last_success) {
				addRow(facts, 'Registrar (RDAP)', rdap.registrar);
				addRow(facts, 'Expires (RDAP)', day(rdap.expires) || 'not published');
				addRow(facts, 'Registered (RDAP)', day(rdap.registered));
				addRow(facts, 'Status (RDAP)', (rdap.status || []).join(', '));
				addRow(facts, 'Name servers (RDAP)', (rdap.nameservers || []).join(', '));
			}
			addRow(facts, 'RDAP', rdap.error || 'ok, server ' + rdap.server);
		}
		box.appendChild(facts);
	}

	function saveForm() {
		var forms = document.querySelectorAll('main form');
		for (var i = 0; i < forms.length; i++) {
			if (forms[i].elements.namedItem('account')) {
				return forms[i];
			}
		}
		return null;
	}

	function lookup(form, data) {
		var box = resultBox(form);
		box.classList.remove('dh-result-error');
		box.appendChild(el('p', 'Looking up …'));
		return post('api/domains/lookup', { domain: value(data, 'domain') }).then(function (res) {
			box.textContent = '';
			if (!res.ok) {
				showError(box, res);
				return;
			}
			showLookup(box, res.data);
			var target = saveForm();
			var field = target && target.elements.namedItem('domain');
			if (field && (!res.data.existing || res.data.existing.length === 0)) {
				field.value = res.data.unicode || res.data.domain;
			}
		});
	}

	function save(form, data) {
		var box = resultBox(form);
		box.classList.remove('dh-result-error');
		box.appendChild(el('p', 'Saving …'));
		return post('api/domains', {
			domain: value(data, 'domain'),
			account: value(data, 'account'),
			expires: value(data, 'expires'),
			renewal: value(data, 'renewal_cost'),
			currency: value(data, 'currency'),
			notes: value(data, 'notes'),
		}).then(function (res) {
			box.textContent = '';
			if (!res.ok) {
				showError(box, res);
				return;
			}
			box.appendChild(el('p', 'Saved ' + res.data.name + '. The pages are updated.'));
			var link = el('a', 'Show the manual domains');
			link.href = '?page=manual';
			box.appendChild(link);
			form.reset();
		});
	}

	document.addEventListener('mdp:form-submit', function (event) {
		var form = event.target;
		var data = event.detail && event.detail.data;
		if (!form || !data || !form.closest('main') || !data.has('domain')) {
			return;
		}
		var button = form.querySelector('button[type="submit"]');
		if (button) {
			button.disabled = true;
		}
		var action = data.has('account') ? save(form, data) : lookup(form, data);
		action.catch(function () {
			var box = resultBox(form);
			box.classList.add('dh-result-error');
			box.appendChild(el('p', 'The server could not be reached.'));
		}).then(function () {
			if (button) {
				button.disabled = false;
			}
		});
	});
})();
