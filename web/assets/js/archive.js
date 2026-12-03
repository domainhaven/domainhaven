// Detailseite: Knopf zum Archivieren und Wiederherstellen einer Domain.
// Die generierte Seite enthält ein leeres Element mit data-dh-archive (Name,
// Zustand und Texte aus render/strings.go als JSON). Das Skript setzt den
// Knopf ein, schickt POST /api/domains/{name}/archive oder /restore und lädt
// die Seite danach neu, weil der Server sie dabei neu erzeugt. Pfad und
// Texte baut core.js; Antworten kommen nur über textContent in die Seite.
(function () {
	'use strict';

	var core = window.DomainHavenCore;
	var archiveCore = core.archive;

	function post(path) {
		return fetch(core.apiUrl(path, location), {
			method: 'POST',
			credentials: 'same-origin',
			headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
			body: '{}',
		}).then(function (response) {
			return response.json().catch(function () {
				return {};
			}).then(function (data) {
				return { ok: response.ok, status: response.status, data: data };
			});
		});
	}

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
			post(archiveCore.archivePath(data.domain, data.archived)).then(function (res) {
				if (res.ok) {
					location.reload();
					return;
				}
				status.textContent = archiveCore.archiveError(texts, res);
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
	});
})();
