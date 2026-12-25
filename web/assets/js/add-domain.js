// Seite "Add domain": Abfrage und Speichern über die JSON-API.
// Die Formulare kommen aus :::form-Blöcken der Seite (render/static.go); showdown-forms
// meldet das Absenden als Ereignis "mdp:form-submit". Antworten werden nur über
// textContent eingefügt, nie als HTML. Die Texte stehen als JSON im Attribut
// data-dh-add der Seite (render/strings.go); Anfragedaten und Ergebniszeilen
// baut core-forms.js.
(function () {
	'use strict';

	var core = window.DomainHavenCore;
	var lookupCore = core.lookup;

	var el = core.el;

	// Ohne lesbare Texte zeigt translate den Schlüssel
	function pageTexts() {
		var root = document.querySelector('main [data-dh-add]');
		try {
			return JSON.parse(root.getAttribute('data-dh-add')) || {};
		} catch (e) {
			return {};
		}
	}

	function t(key, vars) {
		return core.translate(pageTexts(), key, vars);
	}

	function post(path, body) {
		return core.request('POST', path, body);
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
		box.appendChild(el('p', core.responseError(pageTexts(), res)));
	}

	function showLookup(box, data) {
		box.appendChild(el('h3', lookupCore.lookupTitle(data)));
		var facts = el('dl');
		lookupCore.lookupFacts(pageTexts(), data).forEach(function (fact) {
			facts.appendChild(el('dt', fact[0]));
			facts.appendChild(el('dd', fact[1]));
		});
		box.appendChild(facts);
	}

	/** @returns {HTMLFormElement | null} */
	function saveForm() {
		var forms = /** @type {NodeListOf<HTMLFormElement>} */ (document.querySelectorAll('main form'));
		for (var i = 0; i < forms.length; i++) {
			if (forms[i].elements.namedItem('account')) {
				return forms[i];
			}
		}
		return null;
	}

	// Speichern ist der zweite Schritt: Formular und Überschrift erscheinen
	// erst nach der Abfrage. Die Domain steht dann schon darin und wird nicht
	// noch einmal gefragt; ihr Feld bleibt verborgen.
	function showSaveStep(domain) {
		var form = saveForm();
		if (!form) {
			return;
		}
		var field = /** @type {HTMLInputElement} */ (form.elements.namedItem('domain'));
		field.value = domain === null ? '' : domain;
		[field, /** @type {HTMLElement | null} */ (form.querySelector('label[for="' + field.id + '"]'))].forEach(function (node) {
			if (node) {
				node.hidden = true;
			}
		});
		var heading = /** @type {HTMLElement | null} */ (form.previousElementSibling);
		while (heading && heading.tagName !== 'H2') {
			heading = /** @type {HTMLElement | null} */ (heading.previousElementSibling);
		}
		var open = domain !== null;
		form.hidden = !open;
		if (heading) {
			heading.hidden = !open;
		}
		if (open) {
			/** @type {HTMLElement} */ (form.elements.namedItem('account')).focus();
		}
	}

	function lookup(form, data) {
		var box = resultBox(form);
		box.classList.remove('dh-result-error');
		box.appendChild(el('p', t('lookingUp')));
		return post('api/domains/lookup', { domain: lookupCore.formValue(data, 'domain') }).then(function (res) {
			box.textContent = '';
			if (!res.ok) {
				showError(box, res);
				return;
			}
			showLookup(box, res.data);
			showSaveStep(lookupCore.lookupPrefill(res.data));
		});
	}

	function save(form, data) {
		var box = resultBox(form);
		box.classList.remove('dh-result-error');
		box.appendChild(el('p', t('saving')));
		return post('api/domains', lookupCore.saveBody(data)).then(function (res) {
			box.textContent = '';
			if (!res.ok) {
				showError(box, res);
				return;
			}
			box.appendChild(el('p', t('saved', { name: res.data.name })));
			var link = el('a', t('showManual'));
			link.href = '?page=manual';
			box.appendChild(link);
			form.reset();
			form.hidden = true;
		});
	}

	document.addEventListener('mdp:rendered', function (event) {
		if (event.detail && event.detail.region === 'main' && document.querySelector('main [data-dh-add]')) {
			// Ergebnisbereiche gleich anlegen: Screenreader melden eine
			// Statuszeile nur, wenn sie vor ihrem Text da war (#136)
			document.querySelectorAll('main form').forEach(resultBox);
			showSaveStep(null);
		}
	});

	// Eine geänderte Eingabe macht die Abfrage hinfällig
	document.addEventListener('input', function (event) {
		var form = /** @type {HTMLInputElement} */ (event.target).form;
		if (form && document.querySelector('main [data-dh-add]') && !form.elements.namedItem('account')) {
			showSaveStep(null);
		}
	});

	document.addEventListener('mdp:form-submit', function (event) {
		var form = /** @type {HTMLFormElement} */ (event.target);
		var data = event.detail && event.detail.data;
		if (!form || !data || !form.closest('main') || !data.has('domain')) {
			return;
		}
		var button = /** @type {HTMLButtonElement | null} */ (form.querySelector('button[type="submit"]'));
		if (button) {
			button.disabled = true;
		}
		var action = data.has('account') ? save(form, data) : lookup(form, data);
		action
			.catch(function () {
				var box = resultBox(form);
				box.classList.add('dh-result-error');
				box.appendChild(el('p', t('unreachable')));
			})
			.then(function () {
				if (button) {
					button.disabled = false;
				}
			});
	});
})();
