// Hinweise: Zähler in der Kopfzeile auf jeder Seite und die Liste
// "// needs a look" in der Übersicht. Beide holt das Skript über GET
// /api/notices; welche Hinweise eine Anfrage sehen darf, entscheidet der
// Server. Wegklicken schickt POST /api/notices/dismiss, die Antwort ist die
// neue Liste. Prüfungen und Texte kommen aus core-widgets.js; Inhalte nur über
// textContent in die Seite.
(function () {
	'use strict';

	var core = window.DomainHavenCore;
	var noticesCore = core.notices;
	var pending = null;

	// Ein Abruf je Seite für Kopfzeile und Übersicht; ohne Hinweise (etwa
	// ohne die Route) bleibt beides versteckt
	function load() {
		if (!pending) {
			pending = core.request('GET', 'api/notices').then(
				function (res) {
					return res.ok ? noticesCore.parseNotices(res.data) : null;
				},
				function () {
					return null;
				},
			);
		}
		return pending;
	}

	function showCount(state) {
		var el = /** @type {HTMLElement | null} */ (document.querySelector('header [data-dh-notice-count]'));
		if (!el) {
			return;
		}
		var text = noticesCore.noticeCount(state.texts, state.notices.length);
		// Auf schmalen Bildschirmen bleibt nur die Zahl zu sehen
		var space = text.indexOf(' ');
		var words = document.createElement('span');
		words.className = 'dh-wide';
		words.textContent = space < 0 ? '' : text.slice(space);
		el.textContent = space < 0 ? text : text.slice(0, space);
		el.appendChild(words);
		el.title = core.translate(state.texts, 'countTitle');
		el.classList.toggle('dh-header-notices-alarm', noticesCore.noticesNeedAction(state.notices));
		el.hidden = !text;
	}

	function dismissButton(n, texts, onDismiss) {
		var button = document.createElement('button');
		button.type = 'button';
		button.className = 'dh-notice-dismiss';
		button.setAttribute('data-dh-notice-added', '');
		button.textContent = core.translate(texts, 'dismiss');
		button.setAttribute('aria-label', core.translate(texts, 'dismiss') + ': ' + n.title);
		button.addEventListener('click', function () {
			onDismiss([n.id], button);
		});
		return button;
	}

	// Ein Hinweis ohne eigene Zeile in der Liste, etwa ein Update
	function row(n, texts, onDismiss) {
		var li = document.createElement('li');
		li.className = noticesCore.noticeRowClass(n.level);
		li.setAttribute('data-dh-notice-added', '');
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
		line.appendChild(dismissButton(n, texts, onDismiss));
		li.appendChild(line);

		if (n.body) {
			var body = document.createElement('p');
			body.className = 'dh-hint';
			body.textContent = n.body;
			li.appendChild(body);
		}
		return li;
	}

	function setCount(el, n) {
		if (el) {
			el.textContent = noticesCore.countText(el.getAttribute('data-dh-one'), el.getAttribute('data-dh-other'), n);
		}
	}

	// Der Satz über der Liste folgt ihren Zeilen
	function showSummary(reminded, others) {
		var el = document.querySelector('main [data-dh-summary]');
		var summary = el ? noticesCore.parseSummary(el.getAttribute('data-dh-summary')) : null;
		if (!summary) {
			return;
		}
		var line = noticesCore.summaryLine(summary, reminded, others);
		el.textContent = '';
		if (line.alarm) {
			var alarm = document.createElement('strong');
			alarm.className = 'dh-alarm';
			alarm.textContent = line.alarm;
			el.appendChild(alarm);
		}
		el.appendChild(document.createTextNode((line.alarm && line.rest ? ' ' : '') + line.rest));
	}

	// Domains mit eigener Erinnerungszeile stehen nicht auch unter "All good";
	// nach dem Wegklicken kommen sie zurück. Der Satz darüber folgt.
	function showGood(rowless) {
		var good = /** @type {HTMLElement | null} */ (document.querySelector('main .dh-good'));
		if (!good) {
			showSummary(0, rowless);
			return;
		}
		var items = /** @type {HTMLElement[]} */ (Array.prototype.slice.call(good.querySelectorAll('[data-dh-good]')));
		var result = noticesCore.leaveOutReminded(
			items.map(function (li) {
				return li.getAttribute('data-dh-good');
			}),
			rowless,
		);
		items.forEach(function (li, i) {
			li.hidden = result.hidden[i];
		});
		good.hidden = !result.count;
		setCount(good.querySelector('[data-dh-good-count]'), result.count);
		showSummary(items.length - result.count, result.others);
		if (result.next >= 0) {
			good.querySelector('[data-dh-good-name]').textContent = items[result.next].getAttribute('data-dh-name');
			good.querySelector('[data-dh-good-date]').textContent = items[result.next].getAttribute('data-dh-date');
		}
	}

	// Eine Liste für alles, was einen Blick braucht: Hinweise zu einer Domain
	// oder einem Konto bekommen an deren Zeile den Knopf zum Wegklicken, die
	// übrigen eine eigene Zeile. Ohne Zeilen bleibt der Abschnitt versteckt.
	function showList(section, state) {
		var list = section.querySelector('[data-dh-attention]');
		var texts = state.texts;
		section.querySelectorAll('[data-dh-notice-added]').forEach(function (el) {
			el.remove();
		});
		var rows = Array.prototype.slice.call(list.children);
		var keys = rows.map(function (li) {
			return li.getAttribute('data-dh-notice') || '';
		});
		var placed = noticesCore.placeNotices(state.notices, keys);

		var status = document.createElement('p');
		status.className = 'dh-notice-status';
		status.setAttribute('data-dh-notice-added', '');
		status.setAttribute('role', 'status');
		status.setAttribute('aria-live', 'polite');

		function dismiss(ids, button) {
			button.disabled = true;
			status.textContent = core.translate(texts, 'saving');
			core.request('POST', 'api/notices/dismiss', noticesCore.dismissBody(ids)).then(
				function (res) {
					var next = res.ok ? noticesCore.parseNotices(res.data) : null;
					if (next) {
						update(next);
						return;
					}
					status.textContent = core.responseError(texts, res);
					button.disabled = false;
				},
				function () {
					status.textContent = core.translate(texts, 'unreachable');
					button.disabled = false;
				},
			);
		}

		placed.matched.forEach(function (n, i) {
			if (n) {
				rows[i].querySelector('.dh-row-line').appendChild(dismissButton(n, texts, dismiss));
			}
		});
		var first = list.firstChild;
		placed.before.forEach(function (n) {
			list.insertBefore(row(n, texts, dismiss), first);
		});
		placed.after.forEach(function (n) {
			list.appendChild(row(n, texts, dismiss));
		});
		section.hidden = !list.children.length;
		showGood(placed.before.concat(placed.after));
		if (!state.notices.length) {
			return;
		}

		var actions = document.createElement('p');
		actions.className = 'dh-notice-actions';
		actions.setAttribute('data-dh-notice-added', '');
		if (state.notices.length > 1) {
			var all = document.createElement('button');
			all.type = 'button';
			all.className = 'dh-notice-dismiss';
			all.textContent = core.translate(texts, 'dismissAll');
			all.addEventListener('click', function () {
				dismiss(
					state.notices.map(function (n) {
						return n.id;
					}),
					all,
				);
			});
			actions.appendChild(all);
		}
		var hint = document.createElement('span');
		hint.className = 'dh-notice-hint';
		hint.textContent = core.translate(texts, 'dismissHint');
		actions.appendChild(hint);
		section.appendChild(actions);
		section.appendChild(status);
	}

	function update(state) {
		pending = Promise.resolve(state);
		showCount(state);
		var section = /** @type {HTMLElement | null} */ (document.querySelector('main [data-dh-notices]'));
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
			var section = /** @type {HTMLElement | null} */ (document.querySelector('main [data-dh-notices]'));
			if (!section) {
				return;
			}
			showList(section, state);
			// Der Zähler in der Kopfzeile führt hierher; beim Laden stand die
			// Liste noch nicht fertig da
			var heading = section.querySelector('h2');
			if (heading && heading.id && location.hash === '#' + heading.id && !section.hidden) {
				section.scrollIntoView();
			}
		});
	});
})();
