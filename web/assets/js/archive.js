// Detailseite: Knopf zum Archivieren und Wiederherstellen einer Domain.
// Die generierte Seite enthält ein leeres Element mit data-dh-archive (Name,
// Zustand und Texte aus render/strings.go als JSON). Das Skript setzt den
// Knopf ein, schickt POST /api/domains/{name}/archive oder /restore und lädt
// die Seite danach neu, weil der Server sie dabei neu erzeugt. Ebenso setzt
// es auf der Seite eines nicht mehr konfigurierten Kontos den Knopf ein, der
// nach einer Rückfrage POST /api/accounts/{id}/domains/remove schickt
// (data-dh-remove-domains). Pfade und Texte baut core-widgets.js; Antworten
// kommen nur über textContent in die Seite.
(function () {
	'use strict';

	var core = window.DomainHavenCore;
	var archiveCore = core.archive;

	function setup(root) {
		var data = archiveCore.parseArchive(root.getAttribute('data-dh-archive'));
		if (!data) {
			return;
		}
		var texts = data.texts;
		var button = document.createElement('button');
		button.type = 'button';
		button.className = 'dh-archive-button';
		button.textContent = archiveCore.archiveLabel(texts, data.archived);
		var status = document.createElement('p');
		status.className = 'dh-archive-status';
		status.setAttribute('role', 'status');
		status.setAttribute('aria-live', 'polite');

		button.addEventListener('click', function () {
			button.disabled = true;
			status.textContent = core.translate(texts, 'saving');
			core.request('POST', archiveCore.archivePath(data.domain, data.archived), {}).then(function (res) {
				if (res.ok) {
					location.reload();
					return;
				}
				status.textContent = core.responseError(texts, res);
				button.disabled = false;
			}, function () {
				status.textContent = core.translate(texts, 'unreachable');
				button.disabled = false;
			});
		});

		root.textContent = '';
		root.appendChild(button);
		root.appendChild(status);
	}

	function setupRemoveDomains(root) {
		var data = archiveCore.parseRemoveDomains(root.getAttribute('data-dh-remove-domains'));
		if (!data) {
			return;
		}
		var texts = data.texts;
		var button = document.createElement('button');
		button.type = 'button';
		button.className = 'dh-archive-button';
		button.textContent = core.translate(texts, 'remove');
		var status = document.createElement('p');
		status.className = 'dh-archive-status';
		status.setAttribute('role', 'status');
		status.setAttribute('aria-live', 'polite');

		button.addEventListener('click', function () {
			if (!window.confirm(core.translate(texts, 'confirm', { count: data.count, account: data.account }))) {
				return;
			}
			button.disabled = true;
			status.textContent = core.translate(texts, 'removing');
			core.request('POST', archiveCore.removeDomainsPath(data.account), {}).then(function (res) {
				if (res.ok) {
					location.reload();
					return;
				}
				status.textContent = core.responseError(texts, res);
				button.disabled = false;
			}, function () {
				status.textContent = core.translate(texts, 'unreachable');
				button.disabled = false;
			});
		});

		root.textContent = '';
		root.appendChild(button);
		root.appendChild(status);
	}

	document.addEventListener('mdp:rendered', function (event) {
		if (!event.detail || event.detail.region !== 'main') {
			return;
		}
		var root = document.querySelector('main [data-dh-archive]');
		if (root) {
			setup(root);
		}
		var remove = document.querySelector('main [data-dh-remove-domains]');
		if (remove) {
			setupRemoveDomains(remove);
		}
	});
})();
