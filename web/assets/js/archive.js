// Knöpfe zum Archivieren: auf der Detailseite eine Domain archivieren und
// wiederherstellen, auf Übersicht und Registrars-Seite alle Domains eines
// nicht mehr konfigurierten Kontos archivieren. Die generierte Seite enthält
// leere Elemente mit data-dh-archive oder data-dh-archive-account (Daten und
// Texte aus render/strings.go als JSON). Das Skript setzt die Knöpfe ein,
// schickt den POST und lädt die Seite danach neu, weil der Server sie dabei
// neu erzeugt. Pfade und Texte baut core-widgets.js; Antworten kommen nur über
// textContent in die Seite.
(function () {
	'use strict';

	var core = window.DomainHavenCore;
	var archiveCore = core.archive;

	// Knopf mit Statuszeile; ohne confirm schickt er gleich, sonst erst nach
	// der Bestätigung
	function addButton(root, texts, label, path, confirmText, accessibleName) {
		var button = document.createElement('button');
		button.type = 'button';
		button.className = 'dh-archive-button';
		button.textContent = label;
		if (accessibleName) {
			button.setAttribute('aria-label', accessibleName);
		}
		var status = document.createElement('p');
		status.className = 'dh-archive-status';
		status.setAttribute('role', 'status');
		status.setAttribute('aria-live', 'polite');

		button.addEventListener('click', function () {
			if (confirmText && !window.confirm(confirmText)) {
				return;
			}
			button.disabled = true;
			status.textContent = core.translate(texts, 'saving');
			core.request('POST', path, {}).then(
				function (res) {
					if (res.ok) {
						archiveCore.keepDone(window, texts.done);
						location.reload();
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
		});

		root.textContent = '';
		root.appendChild(button);
		root.appendChild(status);
		return status;
	}

	// Text erst nach der leeren Zeile, damit Screenreader ihn melden
	function announce(status, text) {
		status.tabIndex = -1;
		setTimeout(function () {
			status.textContent = text;
			status.focus();
		}, 100);
	}

	function setupDomain(root, done) {
		var data = archiveCore.parseArchive(root.getAttribute('data-dh-archive'));
		if (!data) {
			return;
		}
		var status = addButton(root, data.texts, archiveCore.archiveLabel(data.texts, data.archived), archiveCore.archivePath(data.domain, data.archived));
		if (done) {
			root.closest('details').open = true;
			announce(status, done);
		}
	}

	function setupAccount(root) {
		var data = archiveCore.parseArchiveAccount(root.getAttribute('data-dh-archive-account'));
		if (!data) {
			return;
		}
		var texts = data.texts;
		addButton(root, texts, texts.button, archiveCore.archiveAccountPath(data.account), texts.confirm, texts.label);
	}

	document.addEventListener('mdp:rendered', function (event) {
		if (!event.detail || event.detail.region !== 'main') {
			return;
		}
		var done = archiveCore.takeDone(window);
		var domain = document.querySelector('main [data-dh-archive]');
		if (domain) {
			setupDomain(domain, done);
		} else if (done) {
			// Der Knopf des Kontos ist weg: Meldung oben
			var status = core.el('p', '', 'dh-archive-status');
			status.setAttribute('role', 'status');
			document.querySelector('main').prepend(status);
			announce(status, done);
		}
		document.querySelectorAll('main [data-dh-archive-account]').forEach(setupAccount);
	});
})();
