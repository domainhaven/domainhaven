// Nur für die Typprüfung (scripts/check.sh types): was die Skripte der
// Oberfläche außerhalb ihrer Dateien vorfinden. web.go bettet die Datei nicht
// ein.

// core.js und die Teile core-*.js hängen sich an diesen Namensraum
interface Window {
	DomainHavenCore: typeof import('./assets/js/core.js') &
		typeof import('./assets/js/core-list.js') &
		typeof import('./assets/js/core-forms.js') &
		typeof import('./assets/js/core-widgets.js');
}

// Aus lib/markdown-pages/
declare const MarkdownPages: { homeUrl: string; autoLinks: boolean };

// Ereignisse von markdown-pages.js und showdown-forms
interface DocumentEventMap {
	'mdp:rendered': CustomEvent<{ region: string }>;
	'mdp:form-submit': CustomEvent<{ data: FormData }>;
}
