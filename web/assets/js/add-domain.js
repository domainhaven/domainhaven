// Seite "Add domain": Abfrage und Speichern über die JSON-API.
// Die Formulare kommen aus :::form-Blöcken in pages/add-domain.md; showdown-forms
// meldet das Absenden als Ereignis "mdp:form-submit". Antworten werden nur über
// textContent eingefügt, nie als HTML. Texte und Anfragedaten baut core.js.
(function () {
	'use strict';

	var core = window.DomainHavenCore;
	var lookupCore = core.lookup;

	function post(path, body) {
		return fetch(core.apiUrl(path, location), {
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

	function showError(box, res) {
		box.classList.add('dh-result-error');
		box.appendChild(el('p', lookupCore.requestError(res)));
	}

	function showLookup(box, data) {
		box.appendChild(el('h3', lookupCore.lookupTitle(data)));
		var facts = el('dl');
		lookupCore.lookupFacts(data).forEach(function (fact) {
			facts.appendChild(el('dt', fact[0]));
			facts.appendChild(el('dd', fact[1]));
		});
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
		return post('api/domains/lookup', { domain: lookupCore.formValue(data, 'domain') }).then(function (res) {
			box.textContent = '';
			if (!res.ok) {
				showError(box, res);
				return;
			}
			showLookup(box, res.data);
			var target = saveForm();
			var field = target && target.elements.namedItem('domain');
			var prefill = lookupCore.lookupPrefill(res.data);
			if (field && prefill !== null) {
				field.value = prefill;
			}
		});
	}

	function save(form, data) {
		var box = resultBox(form);
		box.classList.remove('dh-result-error');
		box.appendChild(el('p', 'Saving …'));
		return post('api/domains', lookupCore.saveBody(data)).then(function (res) {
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
