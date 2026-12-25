// Knopf zum Vergrößern einer Tabelle (markdown-pages.js): nur dort, wo die
// Tabelle breiter ist als ihr Platz. Die Klasse dh-overflows zeigt ihn.
(function () {
	'use strict';

	function check(scroll) {
		scroll.parentNode.classList.toggle('dh-overflows', scroll.scrollWidth > scroll.clientWidth + 1);
	}

	// Beobachtet Hülle und Tabelle: Fensterbreite, Filter, Ansicht und das
	// Aufklappen eines Abschnitts ändern ihre Größe
	var observer = new ResizeObserver(function (entries) {
		entries.forEach(function (entry) {
			var scroll = entry.target.closest('.mdp-table-scroll');
			if (scroll) {
				check(scroll);
			}
		});
	});

	document.addEventListener('mdp:rendered', function () {
		observer.disconnect();
		Array.prototype.forEach.call(document.querySelectorAll('main .mdp-table-scroll'), function (scroll) {
			observer.observe(scroll);
			Array.prototype.forEach.call(scroll.children, function (table) {
				observer.observe(table);
			});
		});
	});
})();
