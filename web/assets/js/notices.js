// Hinweise: Zähler in der Kopfzeile auf jeder Seite und der Abschnitt
// "// notices" in der Übersicht. Beide holt das Skript über GET
// /api/notices; welche Hinweise eine Anfrage sehen darf, entscheidet der
// Server. Wegklicken schickt POST /api/notices/dismiss, die Antwort ist die
// neue Liste. Prüfungen und Texte kommen aus core.js; Inhalte nur über
// textContent in die Seite.
(function () {
	'use strict';

	var core = window.DomainHavenCore;
	var noticesCore = core.notices;
	var pending = null;

	function request(method, body) {
		var path = method === 'POST' ? 'api/notices/dismiss' : 'api/notices';
		var init = { method: method, credentials: 'same-origin', headers: { Accept: 'application/json' } };
		if (body) {
			init.headers['Content-Type'] = 'application/json';
			init.body = body;
		}
		return fetch(core.apiUrl(path, location), init).then(function (response) {
			return response.json().catch(function () {
				return {};
			}).then(function (data) {
				return { ok: response.ok, status: response.status, data: data };
			});
		});
	}

	// Ein Abruf je Seite für Kopfzeile und Übersicht; ohne Hinweise (etwa
	// ohne die Route) bleibt beides versteckt
	function load() {
		if (!pending) {
			pending = request('GET').then(function (res) {
				return res.ok ? noticesCore.parseNotices(res.data) : null;
			}, function () {
				return null;
			});
		}
		return pending;
	}

	function showCount(state) {
		var el = document.querySelector('header [data-dh-notice-count]');
		if (!el) {
			return;
		}
		var text = noticesCore.noticeCount(state.texts, state.notices.length);
		el.textContent = text;
		el.title = core.translate(state.texts, 'countTitle');
		el.classList.toggle('dh-header-notices-alarm', noticesCore.noticesNeedAction(state.notices));
		el.hidden = !text;
	}

	function row(n, texts, onDismiss) {
		var li = document.createElement('li');
		li.className = noticesCore.noticeRowClass(n.level);
		var line = document.createElement('div');
		line.className = 'dh-row-line';

		var title;
		if (n.link) {
			title = document.createElement('a');
			title.href = n.link;
			if (noticesCore.isExternalLink(n.link)) {
				title.target = '_blank';
				title.rel = 'noopener noreferrer';
			}
		} else {
			title = document.createElement('span');
		}
		title.className = 'dh-notice-title';
		title.textContent = n.title;
		line.appendChild(title);

		var m = noticesCore.noticeMark(texts, n.level);
		var mark = document.createElement('span');
		mark.className = 'dh-mark dh-mark-' + m.role;
		var glyph = document.createElement('span');
		glyph.setAttribute('aria-hidden', 'true');
		glyph.textContent = m.glyph;
		mark.appendChild(glyph);
		mark.appendChild(document.createTextNode(' ' + m.text));
		line.appendChild(mark);

		var dismiss = document.createElement('button');
		dismiss.type = 'button';
		dismiss.className = 'dh-notice-dismiss';
		dismiss.textContent = core.translate(texts, 'dismiss');
		dismiss.setAttribute('aria-label', core.translate(texts, 'dismiss') + ': ' + n.title);
		dismiss.addEventListener('click', function () {
			onDismiss([n.id], dismiss);
		});
		line.appendChild(dismiss);
		li.appendChild(line);

		if (n.body) {
			var body = document.createElement('p');
			body.className = 'dh-hint';
			body.textContent = n.body;
			li.appendChild(body);
		}
		return li;
	}

	function showList(section, state) {
		var list = section.querySelector('.dh-notice-list');
		var texts = state.texts;
		list.textContent = '';
		section.hidden = !state.notices.length;
		if (!state.notices.length) {
			return;
		}
		var status = document.createElement('p');
		status.className = 'dh-notice-status';
		status.setAttribute('role', 'status');
		status.setAttribute('aria-live', 'polite');

		function dismiss(ids, button) {
			button.disabled = true;
			status.textContent = core.translate(texts, 'saving');
			request('POST', noticesCore.dismissBody(ids)).then(function (res) {
				var next = res.ok ? noticesCore.parseNotices(res.data) : null;
				if (next) {
					update(next);
					return;
				}
				status.textContent = noticesCore.noticeError(texts, res);
				button.disabled = false;
			}, function () {
				status.textContent = core.translate(texts, 'unreachable');
				button.disabled = false;
			});
		}

		var ul = document.createElement('ul');
		ul.className = 'dh-rows';
		state.notices.forEach(function (n) {
			ul.appendChild(row(n, texts, dismiss));
		});
		list.appendChild(ul);

		var actions = document.createElement('p');
		actions.className = 'dh-notice-actions';
		if (state.notices.length > 1) {
			var all = document.createElement('button');
			all.type = 'button';
			all.className = 'dh-notice-dismiss';
			all.textContent = core.translate(texts, 'dismissAll');
			all.addEventListener('click', function () {
				dismiss(state.notices.map(function (n) {
					return n.id;
				}), all);
			});
			actions.appendChild(all);
		}
		var hint = document.createElement('span');
		hint.className = 'dh-notice-hint';
		hint.textContent = core.translate(texts, 'dismissHint');
		actions.appendChild(hint);
		list.appendChild(actions);
		list.appendChild(status);
	}

	function update(state) {
		pending = Promise.resolve(state);
		showCount(state);
		var section = document.querySelector('main [data-dh-notices]');
		if (section) {
			showList(section, state);
		}
	}

	document.addEventListener('mdp:rendered', function (event) {
		var region = event.detail && event.detail.region;
		if (region !== 'header' && region !== 'main') {
			return;
		}
		load().then(function (state) {
			if (!state) {
				return;
			}
			if (region === 'header') {
				showCount(state);
				return;
			}
			var section = document.querySelector('main [data-dh-notices]');
			if (!section) {
				return;
			}
			showList(section, state);
			// Der Zähler in der Kopfzeile führt hierher; beim Laden war der
			// Abschnitt noch versteckt
			var heading = section.querySelector('h2');
			if (heading && heading.id && location.hash === '#' + heading.id && state.notices.length) {
				section.scrollIntoView();
			}
		});
	});
})();
