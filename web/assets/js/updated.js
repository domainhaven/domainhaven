// "updated …" in der Befehlszeile jeder erzeugten Seite. Die Zeit steht in
// einer eigenen Datei, pages/updated.md (render.Renderer.Publish), damit sich
// die Seiten nur ändern, wenn sich ihr Inhalt ändert. Der Text kommt fertig vom
// Server und nur über textContent in die Seite; ohne ihn bleibt die Stelle leer.
(function () {
	'use strict';

	var core = window.DomainHavenCore;

	function load() {
		return fetch(core.apiUrl('pages/updated.md', location), { credentials: 'same-origin' })
			.then(function (response) {
				// Eine Anmeldeseite eines Proxys antwortet mit HTML
				var type = response.headers.get('Content-Type') || '';
				return response.ok && type.indexOf('text/markdown') === 0 ? response.text() : '';
			})
			.catch(function () {
				return '';
			});
	}

	document.addEventListener('mdp:rendered', function (event) {
		if (!event.detail || event.detail.region !== 'main') {
			return;
		}
		var el = document.querySelector('main [data-dh-updated]');
		if (!el) {
			return;
		}
		load().then(function (text) {
			el.textContent = text.trim();
		});
	});
})();
