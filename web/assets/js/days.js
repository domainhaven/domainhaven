// Tage bis zum Ablauf: Die erzeugten Seiten nennen nur den Zeitpunkt
// (data-dh-until), damit sie sich nicht täglich ändern. Dieses Skript setzt
// daraus Marke, Zeilenkante, die Werte für domain-list.js (deshalb steht es in
// index.html davor) und den nächsten Schritt der Detailseite ein; gerechnet
// wird in core-widgets.js. Mehr in docs/architecture.md, "Days left".
(function () {
	'use strict';

	var core = window.DomainHavenCore;
	var daysCore = core.days;
	var ROLE_CLASSES = ['dh-row-problem', 'dh-row-soon', 'dh-row-tip'];

	function fill(node, view) {
		node.className = view.className;
		node.textContent = view.glyph ? ' ' + view.text : view.text;
		if (view.glyph) {
			var glyph = core.el('span', view.glyph);
			glyph.setAttribute('aria-hidden', 'true');
			node.insertBefore(glyph, node.firstChild);
		}
	}

	// Zeigt den vorbereiteten nächsten Schritt zum Zustand
	function showState(box, state) {
		box.classList.remove.apply(box.classList, ROLE_CLASSES);
		Array.prototype.forEach.call(box.querySelectorAll('[data-dh-when]'), function (step) {
			step.hidden = step.getAttribute('data-dh-when') !== state;
			if (!step.hidden) {
				box.classList.add('dh-row-' + step.getAttribute('data-dh-role'));
			}
		});
	}

	function apply(node, texts, now) {
		var days = daysCore.daysUntil(node.getAttribute('data-dh-until'), now);
		if (days === null) {
			return;
		}
		var left = node.hasAttribute('data-dh-left');
		var view = daysCore.daysView(texts, days, { plain: node.hasAttribute('data-dh-plain'), left: left });
		if (node.hasAttribute('data-dh-row')) {
			node.setAttribute('data-dh-days', String(days));
			var status = daysCore.daysStatus(node.getAttribute('data-dh-status'), view.state);
			if (status) {
				node.setAttribute('data-dh-status', status);
			}
			return;
		}
		if (left) {
			var inner = core.el('span');
			fill(inner, view);
			node.textContent = ' · ';
			node.appendChild(inner);
			var box = node.closest('[data-dh-state]');
			if (box) {
				showState(box, view.state);
			}
			return;
		}
		fill(node, view);
		var row = node.closest('[data-dh-days-row]');
		if (row && view.role) {
			row.classList.add('dh-row-' + view.role);
		}
	}

	document.addEventListener('mdp:rendered', function (event) {
		if (!event.detail || event.detail.region !== 'main') {
			return;
		}
		var source = document.querySelector('main [data-dh-days-ui]');
		var texts = source ? daysCore.parseDaysTexts(source.getAttribute('data-dh-days-ui')) : null;
		if (!texts) {
			return;
		}
		var now = Date.now();
		Array.prototype.forEach.call(document.querySelectorAll('main [data-dh-until]'), function (node) {
			apply(node, texts, now);
		});
	});
})();
