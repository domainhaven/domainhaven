// Seite "Registrars": Konten in config.json anlegen, ändern und entfernen.
// Die generierte Seite enthält ein leeres Element mit data-dh-accounts; darin
// stehen die Texte aus render/strings.go als JSON. Liste und Formular baut
// dieses Skript über GET /api/accounts. Werte von außen kommen nur über
// textContent und value in die Seite, nie als HTML. Das Formular nimmt nur
// Namen von Umgebungsvariablen an, keine Secrets.
(function () {
	'use strict';

	var texts = {};

	// Ohne Zugangsdaten in der URL: Wurde die Seite als http://user:pass@host/
	// geöffnet, lehnt fetch relative URLs sonst ab
	function apiUrl(path) {
		return new URL(path, location.origin + location.pathname).href;
	}

	function request(method, path, body) {
		var options = {
			method: method,
			credentials: 'same-origin',
			headers: { Accept: 'application/json' },
		};
		if (body !== undefined) {
			options.headers['Content-Type'] = 'application/json';
			options.body = JSON.stringify(body);
		}
		return fetch(apiUrl(path), options).then(function (response) {
			return response.json().catch(function () {
				return {};
			}).then(function (data) {
				return { ok: response.ok, status: response.status, data: data };
			});
		});
	}

	function t(key, vars) {
		var s = typeof texts[key] === 'string' ? texts[key] : key;
		Object.keys(vars || {}).forEach(function (name) {
			s = s.split('{' + name + '}').join(String(vars[name]));
		});
		return s;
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

	// Gleiche Regel wie registrar.DefaultRef in Go
	function defaultRef(adapter, id, name) {
		var prefix = 'DOMAINHAVEN_' + adapter + '_';
		if (id !== adapter) {
			var rest = id.indexOf(adapter + '-') === 0 ? id.slice(adapter.length + 1) : id;
			prefix += (rest || 'main').replace(/-/g, '_') + '_';
		}
		return (prefix + name).toUpperCase();
	}

	// Erste freie ID: inwx-main, dann inwx-2, inwx-3 …
	function freeId(data, adapter) {
		var taken = {};
		data.accounts.forEach(function (a) {
			taken[a.id] = true;
		});
		var candidate = adapter + '-main';
		for (var n = 2; taken[candidate]; n++) {
			candidate = adapter + '-' + n;
		}
		return candidate;
	}

	function secretLabel(name) {
		var labels = texts.secretLabels || {};
		return labels[name] || name;
	}

	function findSpec(data, adapter) {
		for (var i = 0; i < data.adapters.length; i++) {
			if (data.adapters[i].adapter === adapter) {
				return data.adapters[i];
			}
		}
		return null;
	}

	function syncText(sync) {
		switch (sync) {
			case 'started':
				return t('syncStarted');
			case 'running':
				return t('syncRunning');
			case 'off':
				return t('syncOff');
			case 'failed':
				return t('syncFailed');
		}
		return '';
	}

	function errorText(res) {
		return res.data && res.data.error ? res.data.error : t('requestFailed', { status: res.status });
	}

	// --- Liste der Konten ---

	function accountRow(account, root, data) {
		var missing = account.secrets.some(function (s) {
			return !s.set;
		});
		var row = el('li', null, 'dh-row' + (missing ? ' dh-row-problem' : ''));
		var line = el('div', null, 'dh-row-line');
		line.appendChild(el('span', account.label || account.id, 'dh-domain'));
		var meta = [account.id, account.adapter];
		if (account.endpoint) {
			meta.push(account.endpoint);
		}
		if (!account.api) {
			meta.push(t('noApi'));
		}
		if (account.origin === 'detected') {
			meta.push(t('detected'));
		}
		line.appendChild(el('span', meta.join(' · '), 'dh-row-meta dh-mono'));
		row.appendChild(line);

		if (account.secrets.length > 0) {
			var list = el('dl', null, 'dh-secrets');
			account.secrets.forEach(function (s) {
				list.appendChild(el('dt', secretLabel(s.name)));
				var dd = el('dd');
				dd.appendChild(el('code', s.ref));
				dd.appendChild(document.createTextNode(' '));
				if (s.set) {
					dd.appendChild(el('span', t('set'), 'dh-secret-set'));
				} else {
					var markNode = el('span', null, 'dh-mark dh-mark-problem');
					var glyph = el('span', '✕');
					glyph.setAttribute('aria-hidden', 'true');
					markNode.appendChild(glyph);
					markNode.appendChild(document.createTextNode(' ' + t('notSet')));
					dd.appendChild(markNode);
					dd.appendChild(el('span', ' ' + t('notSetHint', { ref: s.ref }), 'dh-field-hint'));
				}
				list.appendChild(dd);
			});
			row.appendChild(list);
		}

		var actions = el('div', null, 'dh-account-actions');
		// Erkannte Konten stehen nicht in config.json: übernehmen statt ändern
		if (account.origin === 'detected') {
			actions.appendChild(actionButton(t('adopt'), account.id, function () {
				showForm(root, data, account, 'adopt');
			}));
		} else {
			actions.appendChild(actionButton(t('edit'), account.id, function () {
				showForm(root, data, account, 'edit');
			}));
			var remove = actionButton(t('remove'), account.id, function () {
				removeAccount(root, account.id, remove);
			});
			actions.appendChild(remove);
		}
		row.appendChild(actions);
		return row;
	}

	function actionButton(text, id, onClick) {
		var button = el('button', text, 'dh-link-button');
		button.type = 'button';
		button.setAttribute('aria-label', text + ' ' + id);
		button.addEventListener('click', onClick);
		return button;
	}

	function render(root, data, notice) {
		root.textContent = '';
		var status = el('div', null, 'dh-result');
		status.setAttribute('role', 'status');
		status.setAttribute('aria-live', 'polite');
		status.setAttribute('data-dh-status', '');
		if (notice) {
			if (notice.error) {
				status.classList.add('dh-result-error');
			}
			notice.lines.forEach(function (line) {
				if (line) {
					status.appendChild(el('p', line));
				}
			});
		}

		if (data.accounts.length === 0) {
			root.appendChild(el('p', t('none'), 'dh-empty'));
		} else {
			var list = el('ul', null, 'dh-rows');
			data.accounts.forEach(function (account) {
				list.appendChild(accountRow(account, root, data));
			});
			root.appendChild(list);
		}
		root.appendChild(status);
		root.appendChild(el('div', null, 'dh-account-form'));
		showForm(root, data, null);
	}

	function load(root, notice) {
		root.textContent = '';
		root.appendChild(el('p', t('loading'), 'dh-empty'));
		return request('GET', 'api/accounts').then(function (res) {
			if (!res.ok || !res.data || !Array.isArray(res.data.accounts)) {
				root.textContent = '';
				var box = el('div', null, 'dh-result dh-result-error');
				box.appendChild(el('p', t('loadFailed') + ' ' + errorText(res)));
				root.appendChild(box);
				return;
			}
			render(root, res.data, notice);
		}).catch(function () {
			root.textContent = '';
			var box = el('div', null, 'dh-result dh-result-error');
			box.appendChild(el('p', t('unreachable')));
			root.appendChild(box);
		});
	}

	function statusBox(root) {
		var box = root.querySelector('[data-dh-status]');
		box.textContent = '';
		box.classList.remove('dh-result-error');
		return box;
	}

	function removeAccount(root, id, button) {
		if (!window.confirm(t('confirmRemove', { id: id }))) {
			return;
		}
		button.disabled = true;
		var box = statusBox(root);
		box.appendChild(el('p', t('removing')));
		request('POST', 'api/accounts/' + encodeURIComponent(id) + '/delete', {}).then(function (res) {
			if (!res.ok) {
				box.textContent = '';
				box.classList.add('dh-result-error');
				box.appendChild(el('p', errorText(res)));
				button.disabled = false;
				return;
			}
			load(root, { lines: [t('removed', { id: id }), syncText(res.data.sync)] });
		}).catch(function () {
			box.textContent = '';
			box.classList.add('dh-result-error');
			box.appendChild(el('p', t('unreachable')));
			button.disabled = false;
		});
	}

	// --- Formular ---

	var fieldCounter = 0;

	function field(form, labelText, input, hint, name) {
		var id = 'dh-account-field-' + (++fieldCounter);
		input.id = id;
		input.setAttribute('data-dh-field', name);
		var label = el('label', labelText);
		label.htmlFor = id;
		form.appendChild(label);
		form.appendChild(input);
		var error = el('p', null, 'dh-field-error');
		error.id = id + '-error';
		error.setAttribute('data-dh-error', name);
		form.appendChild(error);
		var describedBy = [error.id];
		if (hint) {
			var hintNode = el('p', hint, 'dh-field-hint');
			hintNode.id = id + '-hint';
			form.appendChild(hintNode);
			describedBy.push(hintNode.id);
		}
		input.setAttribute('aria-describedby', describedBy.join(' '));
		return input;
	}

	// mode ist 'edit' (Konto aus config.json), 'adopt' (erkanntes Konto in
	// config.json übernehmen) oder leer (neues Konto)
	function showForm(root, data, account, mode) {
		var container = root.querySelector('.dh-account-form');
		container.textContent = '';
		var prefilled = account !== null;
		var editing = mode === 'edit';
		var title = t('addTitle');
		if (editing) {
			title = t('editTitle', { id: account.id });
		} else if (prefilled) {
			title = t('adoptTitle', { id: account.id });
		}
		container.appendChild(el('h3', title, 'dh-label'));
		if (prefilled && !editing) {
			container.appendChild(el('p', t('adoptHint'), 'dh-field-hint'));
		}

		var form = el('form');
		form.noValidate = true;
		container.appendChild(form);

		var adapter = el('select');
		data.adapters.forEach(function (spec) {
			var option = el('option', spec.label);
			option.value = spec.adapter;
			adapter.appendChild(option);
		});
		field(form, t('adapter'), adapter, null, 'adapter');

		var id = el('input');
		id.type = 'text';
		id.autocomplete = 'off';
		id.spellcheck = false;
		id.maxLength = 63;
		field(form, t('id'), id, t('idHint'), 'id');

		var label = el('input');
		label.type = 'text';
		label.autocomplete = 'off';
		label.maxLength = 64;
		field(form, t('label'), label, t('labelHint'), 'label');

		var endpointLabelIndex = form.children.length;
		var endpoint = el('select');
		field(form, t('endpoint'), endpoint, t('endpointHint'), 'endpoint');
		var endpointNodes = Array.prototype.slice.call(form.children, endpointLabelIndex);

		var secretsBox = el('div', null, 'dh-account-secrets');
		form.appendChild(secretsBox);

		var buttons = el('div', null, 'dh-form-buttons');
		var submit = el('button', editing ? t('saveChanges') : t('save'));
		submit.type = 'submit';
		buttons.appendChild(submit);
		if (prefilled) {
			var cancel = el('button', t('cancel'), 'dh-button-secondary');
			cancel.type = 'button';
			cancel.addEventListener('click', function () {
				showForm(root, data, null);
			});
			buttons.appendChild(cancel);
		}
		form.appendChild(buttons);

		// Vorschläge folgen ID und Adapter, bis jemand das Feld selbst ändert
		var auto = { id: !prefilled, label: !prefilled };
		id.addEventListener('input', function () {
			auto.id = false;
			refreshSecrets();
		});
		label.addEventListener('input', function () {
			auto.label = false;
		});

		function refreshSecrets() {
			var spec = findSpec(data, adapter.value);
			secretsBox.querySelectorAll('input').forEach(function (input) {
				if (input.getAttribute('data-dh-auto') !== '1') {
					return;
				}
				var suggestion = defaultRef(spec.adapter, id.value.trim(), input.getAttribute('data-dh-secret'));
				if (input.getAttribute('data-dh-required') === '1') {
					input.value = suggestion;
				} else {
					input.placeholder = suggestion;
				}
			});
		}

		function buildAdapterFields(current) {
			var spec = findSpec(data, adapter.value);
			if (auto.id) {
				id.value = spec.adapter === 'manual' ? '' : freeId(data, spec.adapter);
			}
			if (auto.label) {
				label.value = spec.adapter === 'manual' ? '' : spec.label;
			}

			endpoint.textContent = '';
			spec.endpoints.forEach(function (name, i) {
				var option = el('option', i === 0 ? t('default', { name: name }) : name);
				option.value = name;
				endpoint.appendChild(option);
			});
			endpoint.value = current && current.endpoint ? current.endpoint : spec.endpoints[0];
			endpointNodes.forEach(function (node) {
				node.hidden = spec.endpoints.length < 2;
			});

			secretsBox.textContent = '';
			if (spec.secrets.length === 0) {
				var note = el('p', t('manualNote') + ' ', 'dh-field-hint');
				var link = el('a', t('manualLink'));
				link.href = '?page=add-domain';
				note.appendChild(link);
				secretsBox.appendChild(note);
				return;
			}
			secretsBox.appendChild(el('p', t('secretsHint'), 'dh-field-hint'));
			spec.secrets.forEach(function (s) {
				var input = el('input');
				input.type = 'text';
				input.autocomplete = 'off';
				input.spellcheck = false;
				input.maxLength = 128;
				input.setAttribute('data-dh-secret', s.name);
				input.setAttribute('data-dh-required', s.required ? '1' : '0');
				var existing = null;
				if (current && current.adapter === spec.adapter) {
					current.secrets.forEach(function (x) {
						if (x.name === s.name) {
							existing = x.ref;
						}
					});
				}
				if (existing !== null) {
					input.value = existing;
					input.setAttribute('data-dh-auto', '0');
				} else {
					input.setAttribute('data-dh-auto', '1');
				}
				input.addEventListener('input', function () {
					input.setAttribute('data-dh-auto', '0');
				});
				var text = secretLabel(s.name) + (s.required ? '*' : ' (' + t('optional') + ')');
				field(secretsBox, text, input, null, 'secrets.' + s.name);
			});
			refreshSecrets();
		}

		if (prefilled) {
			adapter.value = account.adapter;
			id.value = account.id;
			id.readOnly = true;
			label.value = account.label || '';
		}
		adapter.addEventListener('change', function () {
			buildAdapterFields(account);
		});
		buildAdapterFields(account);

		form.addEventListener('submit', function (event) {
			event.preventDefault();
			form.querySelectorAll('[data-dh-error]').forEach(function (node) {
				node.textContent = '';
			});
			form.querySelectorAll('[aria-invalid]').forEach(function (node) {
				node.removeAttribute('aria-invalid');
			});
			var secrets = {};
			secretsBox.querySelectorAll('input').forEach(function (input) {
				var v = input.value.trim();
				if (v) {
					secrets[input.getAttribute('data-dh-secret')] = v;
				}
			});
			var body = {
				id: id.value.trim(),
				adapter: adapter.value,
				label: label.value.trim(),
				endpoint: endpoint.value,
				secrets: secrets,
			};
			var path = editing ? 'api/accounts/' + encodeURIComponent(account.id) : 'api/accounts';
			var box = statusBox(root);
			box.appendChild(el('p', t('saving')));
			submit.disabled = true;
			request('POST', path, body).then(function (res) {
				submit.disabled = false;
				if (!res.ok) {
					box.textContent = '';
					box.classList.add('dh-result-error');
					box.appendChild(el('p', errorText(res)));
					showFieldErrors(form, res.data);
					return;
				}
				load(root, { lines: [t('saved', { id: body.id }), syncText(res.data.sync)] });
			}).catch(function () {
				submit.disabled = false;
				box.textContent = '';
				box.classList.add('dh-result-error');
				box.appendChild(el('p', t('unreachable')));
			});
		});
	}

	function showFieldErrors(form, data) {
		var fields = (data && data.fields) || (data && data.field ? [{ field: data.field, error: data.error }] : []);
		var first = null;
		fields.forEach(function (f) {
			var input = form.querySelector('[data-dh-field="' + CSS.escape(f.field) + '"]');
			var error = form.querySelector('[data-dh-error="' + CSS.escape(f.field) + '"]');
			if (input) {
				input.setAttribute('aria-invalid', 'true');
				first = first || input;
			}
			if (error) {
				error.textContent = f.error;
			}
		});
		if (first) {
			first.focus();
		}
	}

	document.addEventListener('mdp:rendered', function (event) {
		if (!event.detail || event.detail.region !== 'main') {
			return;
		}
		var root = document.querySelector('main [data-dh-accounts]');
		if (!root) {
			return;
		}
		try {
			texts = JSON.parse(root.getAttribute('data-dh-accounts')) || {};
		} catch (e) {
			texts = {};
		}
		load(root);
	});
})();
