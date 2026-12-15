/*!
 * markdown-pages.js - simple Markdown-based static sites, without the generator
 *
 * Loads README.md (or the page selected by the query string), header.md and
 * footer.md, converts them with Showdown and sanitizes the result with
 * DOMPurify before it is inserted into <main>, <header> and <footer>.
 *
 * After each region is rendered a "mdp:rendered" event is dispatched on
 * document (detail: { region: "main" | "header" | "footer", page: "..." },
 * plus lang, requestedLang and fallback when MarkdownPages.languages is set).
 */
(function (global) {
	'use strict';

	var MarkdownPages = {};

	// ---------------------------------------------------------------------
	// Page resolution (pure, unit tested)
	// ---------------------------------------------------------------------

	// relative path of "/"-separated segments of letters, digits, "_", "-"
	// and "." - no leading dot per segment, so "..", ".git", "//host",
	// "https:", "\", "%" etc. are rejected. One anchored regular expression,
	// so static analysis (CodeQL) recognises the test as a sanitiser.
	var SAFE_PATH = /^[A-Za-z0-9_-][A-Za-z0-9_.-]*(?:\/[A-Za-z0-9_-][A-Za-z0-9_.-]*)*$/;
	var MAX_PATH_LENGTH = 200;

	function isSafePath(path) {
		return typeof path === 'string' && path.length <= MAX_PATH_LENGTH && SAFE_PATH.test(path);
	}

	/**
	 * Maps the query string to a Markdown file relative to index.html.
	 *   (none)            -> README.md
	 *   ?page=foo         -> pages/foo.md
	 *   ?foo              -> foo.md
	 *   ?docs=foo         -> docs/foo.md
	 * Returns null when the requested path is not allowed. Only relative,
	 * same-directory paths are produced: no "//host", "https:", "..", etc.
	 * When languages are configured (MarkdownPages.languages, or the second
	 * argument), a "lang" parameter selects the language and never the page:
	 * "?lang=de" is the home page, "?lang=de&page=foo" is pages/foo.md.
	 */
	function resolvePage(search, languages) {
		var params = new URLSearchParams(search || '');
		if (languageList(languages === undefined ? MarkdownPages.languages : languages).length) {
			params.delete('lang');
		}
		var first = params.entries().next().value;
		if (!first) {
			return 'README.md';
		}
		var key = first[0];
		var value = first[1];
		if (value && value.slice(-3) === '.md') {
			value = value.slice(0, -3);
		}
		if (key.slice(-3) === '.md') {
			key = key.slice(0, -3);
		}

		var path;
		if (key && !value) {
			path = key;
		} else if (key === 'page' && value) {
			path = 'pages/' + value;
		} else if (key && value) {
			path = key + '/' + value;
		} else {
			return 'README.md';
		}
		// checked inline (not via isSafePath) so the guard is visible to CodeQL
		if (path.length > MAX_PATH_LENGTH || !SAFE_PATH.test(path)) {
			return null;
		}
		return path + '.md';
	}

	/**
	 * File that is fetched for a resolved page. The home page is addressed
	 * as "README.md" everywhere (events, menus); only the fetch uses
	 * MarkdownPages.homeUrl, e.g. "profile/README.md" from a git submodule.
	 * An unsafe homeUrl falls back to README.md.
	 */
	function pageSource(page, homeUrl) {
		if (page !== 'README.md' || homeUrl === undefined || homeUrl === 'README.md') {
			return page;
		}
		return isSafePath(homeUrl) && homeUrl.slice(-3) === '.md' ? homeUrl : 'README.md';
	}

	MarkdownPages.isSafePath = isSafePath;
	MarkdownPages.resolvePage = resolvePage;
	MarkdownPages.pageSource = pageSource;

	/** Markdown file of the home page, relative to index.html */
	MarkdownPages.homeUrl = 'README.md';

	// ---------------------------------------------------------------------
	// Languages (pure, unit tested)
	// ---------------------------------------------------------------------
	//
	// MarkdownPages.languages = ['en-GB', 'de'];  first entry = default language
	//
	// A translation is a file next to the original with the tag before the
	// extension: pages/about-de.md, README-de.md, header-de.md, menu-de.json.
	// The files without suffix are the default language and the fallback.
	// The language is chosen by "?lang=de" in the URL, then (opt-in) a choice
	// stored by an earlier visit with ?lang (rememberLanguage), then (opt-in)
	// navigator.languages (detectLanguage), then the default language.
	// Only tags from MarkdownPages.languages are used, so "lang" can never be
	// used to request other files.

	/** configured languages; empty = no language support (default) */
	MarkdownPages.languages = [];
	/** use navigator.languages when the URL names no language */
	MarkdownPages.detectLanguage = false;
	/** store a language chosen by ?lang=… in localStorage and use it on later visits */
	MarkdownPages.rememberLanguage = false;
	/** labels of the language switch, e.g. { de: 'Deutsch' }; default: the name of the language in that language */
	MarkdownPages.languageNames = {};
	/** selected language (set on start when languages are configured) */
	MarkdownPages.language = null;

	var LANGUAGE_TAG = /^[A-Za-z]{2,8}(?:-[A-Za-z0-9]{1,8}){0,4}$/;
	var LANGUAGE_STORAGE_KEY = 'markdown-pages.language';

	function sameTag(a, b) {
		return String(a).toLowerCase() === String(b).toLowerCase();
	}

	function primarySubtag(tag) {
		return String(tag).split('-')[0].toLowerCase();
	}

	/** valid, distinct language tags of a languages option (anything else is dropped) */
	function languageList(languages) {
		if (!Array.isArray(languages)) {
			return [];
		}
		return languages.reduce(function (result, tag) {
			if (typeof tag === 'string' && LANGUAGE_TAG.test(tag) && !result.some(function (known) { return sameTag(known, tag); })) {
				result.push(tag);
			}
			return result;
		}, []);
	}

	/** the configured tag (as written in languages) equal to tag, ignoring case, or null */
	function configuredLanguage(tag, languages) {
		var list = languageList(languages);
		for (var i = 0; i < list.length; i++) {
			if (sameTag(list[i], tag)) {
				return list[i];
			}
		}
		return null;
	}

	/**
	 * First configured language that matches the preferred tags (e.g.
	 * navigator.languages), in order of preference. A preferred tag matches
	 * exactly, or else by its primary subtag: "de-AT" -> "de", "en-US" -> "en-GB".
	 */
	function matchLanguage(preferred, languages) {
		var list = languageList(languages);
		var wanted = Array.isArray(preferred) || (preferred && typeof preferred.length === 'number')
			? Array.prototype.slice.call(preferred)
			: [];
		for (var i = 0; i < wanted.length; i++) {
			if (typeof wanted[i] !== 'string' || !LANGUAGE_TAG.test(wanted[i])) {
				continue;
			}
			var exact = configuredLanguage(wanted[i], list);
			if (exact) {
				return exact;
			}
			for (var j = 0; j < list.length; j++) {
				if (primarySubtag(list[j]) === primarySubtag(wanted[i])) {
					return list[j];
				}
			}
		}
		return null;
	}

	/**
	 * Chooses the language of the page:
	 *   options = { languages, search, stored, preferred, detect, remember }
	 * Returns { lang, source } with source 'url', 'stored', 'browser' or
	 * 'default', or null when no languages are configured.
	 */
	function chooseLanguage(options) {
		var list = languageList(options && options.languages);
		if (!list.length) {
			return null;
		}
		var fromUrl = new URLSearchParams(options.search || '').get('lang');
		var lang = fromUrl !== null ? configuredLanguage(fromUrl, list) : null;
		if (lang) {
			return { lang: lang, source: 'url' };
		}
		lang = options.remember && typeof options.stored === 'string' ? configuredLanguage(options.stored, list) : null;
		if (lang) {
			return { lang: lang, source: 'stored' };
		}
		lang = options.detect ? matchLanguage(options.preferred, list) : null;
		if (lang) {
			return { lang: lang, source: 'browser' };
		}
		return { lang: list[0], source: 'default' };
	}

	/**
	 * File name of a translation: the tag before the extension
	 * ("pages/about.md", "de" -> "pages/about-de.md"; "menu.json" -> "menu-de.json").
	 * The default language (first entry) and unknown tags give the file itself.
	 */
	function localizedFile(file, lang, languages) {
		var list = languageList(languages);
		var tag = configuredLanguage(lang, list);
		if (!tag || tag === list[0] || typeof file !== 'string') {
			return file;
		}
		var dot = file.lastIndexOf('.');
		if (dot <= file.lastIndexOf('/') + 1) {
			return file + '-' + tag;
		}
		return file.slice(0, dot) + '-' + tag + file.slice(dot);
	}

	/**
	 * Adds lang to a link of this site ("?page=x", "?page=x#a", ".", "./",
	 * "index.html"), so navigation stays in the chosen language. Other links
	 * (external, other files) are returned unchanged.
	 */
	function localizeHref(href, lang) {
		if (typeof href !== 'string' || !lang) {
			return href;
		}
		var hash = href.indexOf('#') >= 0 ? href.slice(href.indexOf('#')) : '';
		var rest = href.slice(0, href.length - hash.length);
		var base = rest.indexOf('?') >= 0 ? rest.slice(0, rest.indexOf('?')) : rest;
		if (['', '.', './', 'index.html', './index.html'].indexOf(base) < 0) {
			return href;
		}
		if (base === '' && rest === '' && hash) {
			return href; // "#section" stays on the page
		}
		var params = new URLSearchParams(rest.slice(base.length));
		params.set('lang', lang);
		return (base === '.' ? './' : base) + '?' + params.toString() + hash;
	}

	MarkdownPages.languageList = languageList;
	MarkdownPages.matchLanguage = matchLanguage;
	MarkdownPages.chooseLanguage = chooseLanguage;
	MarkdownPages.localizedFile = localizedFile;
	MarkdownPages.localizeHref = localizeHref;

	// ---------------------------------------------------------------------
	// Conversion + sanitizing
	// ---------------------------------------------------------------------

	MarkdownPages.showdownOptions = {
		tables: true,
		emoji: true,
		ghCompatibleHeaderId: true,
		// "### Title {#id}" sets the id
		customizedHeaderId: true,
		simpleLineBreaks: true,
		strikethrough: true,
		tasklists: true,
		parseImgDimensions: true,
		// keep "..." as typed - Showdown would also turn it into "…" inside link URLs
		ellipsis: false,
	};

	// Showdown extensions (by name) registered by add-ons, e.g. forms
	MarkdownPages.extensions = [];

	// extra DOMPurify settings, add-ons may extend these
	MarkdownPages.sanitizeConfig = {
		ADD_ATTR: ['target'],
		FORBID_TAGS: ['style'],
	};

	var purifyConfigured = false;

	function configurePurify(DOMPurify) {
		if (purifyConfigured) {
			return;
		}
		purifyConfigured = true;
		// links opening a new window must not get access to window.opener
		DOMPurify.addHook('afterSanitizeAttributes', function (node) {
			if (node.tagName === 'A' && node.getAttribute('target')) {
				node.setAttribute('rel', 'noopener noreferrer');
			}
		});
		// DOMPurify drops ids that equal a document property (DOM clobbering
		// protection), e.g. "## Fonts" -> id="fonts". Anchor links to such
		// headings would break, so heading ids are kept when they are safe.
		DOMPurify.addHook('uponSanitizeAttribute', function (node, data) {
			if (data.attrName !== 'id') {
				return;
			}
			if (RESERVED_IDS.indexOf(String(data.attrValue).toLowerCase()) >= 0) {
				// never let content shadow the library globals (any element)
				data.keepAttr = false;
			} else if (/^H[1-6]$/.test(node.nodeName) && isSafeHeadingId(data.attrValue)) {
				data.forceKeepAttr = true;
			}
		});
	}

	// globals of markdown-pages.js and the example scripts that are checked
	// with "if (window.x)" before their script has loaded - an element with
	// such an id would be found via window named access instead
	var RESERVED_IDS = ['hljs', 'showdown', 'showdownforms', 'dompurify', 'markdownpages'];

	/**
	 * A heading id may be kept if it looks like a generated header id and is
	 * not reserved. Headings are not form/img/embed/object elements, so they
	 * cannot clobber document properties, and window named access never
	 * shadows existing window properties (e.g. "location", "name", "top").
	 */
	function isSafeHeadingId(id) {
		return typeof id === 'string'
			&& /^[a-z0-9][a-z0-9_-]{0,99}$/i.test(id)
			&& RESERVED_IDS.indexOf(id.toLowerCase()) < 0;
	}

	MarkdownPages.isSafeHeadingId = isSafeHeadingId;

	// ---------------------------------------------------------------------
	// Extended syntax (pure Showdown extensions, unit tested)
	// ---------------------------------------------------------------------
	//
	// Markdown Guide "extended syntax" that Showdown does not support itself:
	//   ==highlight==  H~2~O  x^2^
	//   footnote[^1]   [^1]: The note.
	//   Term
	//   : Definition
	// Custom heading ids ("### Title {#id}") use Showdown's customizedHeaderId.

	var FENCE = /^ {0,3}(`{3,}|~{3,})/;
	var DL_MARK = '\u0002mdpdl:';

	/** calls fn(line, index) for every line outside fenced code blocks; fn returns the new line or null to drop it */
	function mapLines(markdown, fn) {
		var fence = null;
		var out = [];
		var lines = markdown.split('\n');
		for (var i = 0; i < lines.length; i++) {
			var line = lines[i];
			var marker = FENCE.exec(line);
			if (fence) {
				if (marker && marker[1].charAt(0) === fence.charAt(0) && marker[1].length >= fence.length && !line.slice(marker[0].length).trim()) {
					fence = null;
				}
				out.push(line);
				continue;
			}
			if (marker) {
				fence = marker[1];
				out.push(line);
				continue;
			}
			var result = fn(line, i, lines);
			if (result !== null) {
				out.push(result);
			}
		}
		return out.join('\n');
	}

	/** replaces matches in a line, but not inside `code spans` */
	function replaceOutsideCode(line, pattern, replace) {
		return line.split(/(`+[^`]*`+)/).map(function (part, index) {
			return index % 2 ? part : part.replace(pattern, replace);
		}).join('');
	}

	/** like trimEnd(), without a /\s+$/ regex that is slow on long runs of spaces */
	function trimEnd(text) {
		var end = text.length;
		while (end > 0 && /\s/.test(text.charAt(end - 1))) {
			end--;
		}
		return text.slice(0, end);
	}

	function escapeAttribute(text) {
		return String(text).replace(/[^A-Za-z0-9_-]/g, '-');
	}

	/** footnotes: collects "[^id]: note" (with indented continuation lines), numbers the references in order of appearance */
	function footnotes(markdown) {
		var notes = {};
		var current = null;
		var DEFINITION = /^ {0,3}\[\^([^\]\s]+)\]:[ \t]?(.*)$/;
		var text = mapLines(markdown, function (line) {
			var match = DEFINITION.exec(line);
			if (match) {
				current = match[1];
				notes[current] = [match[2]];
				return null;
			}
			if (current && (/^( {2,}|\t)/.test(line) || (!line.trim() && notes[current].length))) {
				notes[current].push(line.replace(/^( {1,4}|\t)/, ''));
				return null;
			}
			current = null;
			return line;
		});
		var order = [];
		var count = {};
		text = mapLines(text, function (line) {
			// ids cannot contain "[" or "^", so "[^[^[^…" fails fast
			return replaceOutsideCode(line, /\[\^([^\]\s[^]+)\](?!:)/g, function (all, id) {
				if (!notes.hasOwnProperty(id)) {
					return all;
				}
				if (order.indexOf(id) < 0) {
					order.push(id);
				}
				count[id] = (count[id] || 0) + 1;
				var key = escapeAttribute(id);
				var refId = 'fnref-' + key + (count[id] > 1 ? '-' + count[id] : '');
				return '<sup class="footnote-ref"><a href="#fn-' + key + '" id="' + refId + '">' + (order.indexOf(id) + 1) + '</a></sup>';
			});
		});
		if (!order.length) {
			return text;
		}
		var list = order.map(function (id, index) {
			var key = escapeAttribute(id);
			var body = trimEnd(notes[id].join('\n')).split('\n').join('\n    ');
			return (index + 1) + '. <span id="fn-' + key + '"></span>' + body + ' <a href="#fnref-' + key + '" class="footnote-backref" aria-label="Back to text">↩︎</a>';
		}).join('\n');
		return trimEnd(text) + '\n\n<section class="footnotes" markdown="1">\n\n<hr>\n\n' + list + '\n\n</section>\n';
	}

	/** definition lists: term lines followed by ": definition" lines become marked paragraphs, turned into <dl> by finishDefinitions */
	function definitions(markdown) {
		return mapLines(markdown, function (line, index, lines) {
			var definition = /^ {0,3}:[ \t]+(\S.*)$/.exec(line);
			if (definition) {
				var previous = lines[index - 1] || '';
				// only after a term or another definition
				return previous.trim() ? DL_MARK + 'dd ' + definition[1] : line;
			}
			var next = lines[index + 1] || '';
			if (line.trim() && !/^ {0,3}([#>|*+-]|\d+\.|:)/.test(line) && /^ {0,3}:[ \t]+\S/.test(next)) {
				return DL_MARK + 'dt ' + line.trim();
			}
			return line;
		});
	}

	/** turns the marked paragraphs of definitions() into <dl> */
	function finishDefinitions(html) {
		var mark = DL_MARK.replace(/[\u0002]/g, '\\u0002');
		var paragraph = new RegExp('<p>\\s*(' + mark + 'd[td] [\\s\\S]*?)</p>', 'g');
		return html.replace(paragraph, function (all, body) {
			var items = body.split(new RegExp('(?:<br\\s*/?>)?\\s*' + mark)).filter(function (item) {
				return item.trim();
			}).map(function (item) {
				item = item.replace(new RegExp('^' + mark), '');
				var tag = item.slice(0, 2);
				return '<' + tag + '>' + item.slice(3).trim() + '</' + tag + '>';
			});
			return '<dl>\n' + items.join('\n') + '\n</dl>';
		}).split(DL_MARK).join('');
	}

	/** ==highlight==, ~sub~ and ^sup^ in text, not inside code, pre or tags */
	function inlineMarks(html) {
		var depth = 0;
		return html.split(/(<[^<>]*>)/).map(function (part, index) {
			if (index % 2) {
				var tag = /^<(\/?)(code|pre|script|style|textarea)\b/i.exec(part);
				if (tag) {
					depth += tag[1] ? -1 : 1;
				}
				return part;
			}
			if (depth > 0) {
				return part;
			}
			return part
				.replace(/==(?=\S)([^=<]*?\S)==/g, '<mark>$1</mark>')
				// no spaces or "/" inside, so paths like /~user/~x stay as they are
				.replace(/(^|[^~\\/])~([^~\s<\/]+)~(?!~)/g, '$1<sub>$2</sub>')
				.replace(/(^|[^\\])\^([^\^\s<\/]+)\^/g, '$1<sup>$2</sup>');
		}).join('');
	}

	MarkdownPages.extendedSyntax = [
		{ type: 'lang', filter: function (text) { return definitions(footnotes(text)); } },
		{ type: 'output', filter: function (html) { return inlineMarks(finishDefinitions(html)); } },
	];

	function toHtml(markdown) {
		var extensions = (MarkdownPages.extendedSyntax || []).concat(MarkdownPages.extensions);
		var converter = new global.showdown.Converter({ extensions: extensions });
		Object.keys(MarkdownPages.showdownOptions).forEach(function (key) {
			converter.setOption(key, MarkdownPages.showdownOptions[key]);
		});
		var html = converter.makeHtml(markdown);
		configurePurify(global.DOMPurify);
		return global.DOMPurify.sanitize(html, MarkdownPages.sanitizeConfig);
	}

	MarkdownPages.toHtml = toHtml;

	// ---------------------------------------------------------------------
	// Forms - provided by @schreibtischhelden/showdown-forms (vendored)
	// ---------------------------------------------------------------------
	//
	// :::form action="https://example.com/submit" method="post"
	// Name* = ___
	// [[ Send ]]
	// :::
	//
	// The options keep the attributes markdown-pages.js used before:
	// data-mdp-form="local", data-mdp-name, ids "mdp-form-<n>" and the
	// "mdp:form-submit" event for forms without action.

	MarkdownPages.formsOptions = { idPrefix: 'mdp-form', dataPrefix: 'mdp' };
	MarkdownPages.formsExtension = null;

	/** registers the forms extension once showdown-forms is loaded */
	function setupForms(showdownForms) {
		if (MarkdownPages.formsExtension || !showdownForms) {
			return;
		}
		// one instance for the page, so form ids keep counting across regions
		MarkdownPages.formsExtension = showdownForms(MarkdownPages.formsOptions);
		Array.prototype.push.apply(MarkdownPages.extensions, MarkdownPages.formsExtension);
		if (typeof document !== 'undefined') {
			showdownForms.listen(document, MarkdownPages.formsOptions);
		}
	}

	function restoreFormNames(root) {
		if (global.showdownForms) {
			global.showdownForms.restoreNames(root, MarkdownPages.formsOptions);
		}
	}

	MarkdownPages.setupForms = setupForms;

	// ---------------------------------------------------------------------
	// Editor - optional, provided by @schreibtischhelden/markdown-pages-editor
	// (vendored, but only loaded when the page includes it)
	// ---------------------------------------------------------------------

	// defaults for every MarkdownPages.editor(), e.g. { toolbar: [...], labels: {...} }
	MarkdownPages.editorOptions = {};

	/**
	 * Creates a markdown-pages-editor whose preview is rendered like the site:
	 * toHtml (Showdown + DOMPurify + forms) and menu placeholders.
	 * Needs assets/vendor/markdown-pages-editor/markdown-pages-editor.js.
	 */
	function createEditor(target, options) {
		if (typeof global.markdownPagesEditor !== 'function') {
			throw new Error('markdown-pages.js: load assets/vendor/markdown-pages-editor/markdown-pages-editor.js to use MarkdownPages.editor()');
		}
		var merged = {};
		[MarkdownPages.editorOptions, options || {}].forEach(function (source) {
			Object.keys(source).forEach(function (key) {
				merged[key] = source[key];
			});
		});
		if (!merged.render) {
			merged.render = function (markdown) {
				return Promise.resolve(MarkdownPages.ready).then(function () {
					return toHtml(markdown);
				});
			};
		}
		var afterRender = merged.afterRender;
		merged.afterRender = function (element, editor) {
			restoreFormNames(element);
			enhanceMedia(element);
			return Promise.resolve(element).then(applyMenus).catch(function () {
				// a missing menu.json only leaves the placeholder empty
			}).then(function () {
				return typeof afterRender === 'function' ? afterRender(element, editor) : null;
			});
		};
		return global.markdownPagesEditor(target, merged);
	}

	MarkdownPages.editor = createEditor;

	// ---------------------------------------------------------------------
	// Menu (menu.json) - pure part, unit tested
	// ---------------------------------------------------------------------
	//
	// menu.json:
	// { "main": [
	//     { "title": "Home", "href": "." },
	//     { "title": "Docs", "id": "docs", "page": "docs", "children": [
	//         { "title": "Install", "page": "install" } ] },
	//     { "title": "GitHub", "href": "https://github.com/..." } ] }
	//
	// Placeholders (in any Markdown file, also header.md / footer.md):
	//   {{menu:main}}       top-level items of the main menu
	//   {{menu:tree}}       the whole menu with all levels (e.g. grouped docs navigation)
	//   {{menu:sub:<id>}}   children of the main menu item with that id
	//   {{menu:current}}    children of the main menu item that contains the current page
	//   {{toc}}             table of contents (h2/h3) of the current page
	//
	// Elements outside the rendered regions (e.g. a sidebar in index.html)
	// can use <nav data-mdp-menu="tree"></nav> and <nav data-mdp-toc></nav>.
	// data-mdp-menu-toc on a menu adds the sections of the current page below
	// its current item, see "Table of contents" below.

	MarkdownPages.menuUrl = 'menu.json';

	var PLACEHOLDER = /\{\{\s*(?:menu:(main|tree|current|sub:([A-Za-z0-9_-]+))|(toc))\s*\}\}/g;
	// with languages configured, {{languages}} (the language switch) is a placeholder too
	var PLACEHOLDER_LANGUAGES = /\{\{\s*(?:menu:(main|tree|current|sub:([A-Za-z0-9_-]+))|(toc)|(languages))\s*\}\}/g;
	var SAFE_HREF = /^(https?:|mailto:|[^:]*$)/i; // absolute http(s)/mailto, or no scheme at all
	var MAX_DEPTH = 5;

	function slug(text) {
		var result = String(text).toLowerCase().trim().replace(/[^a-z0-9]+/g, '-');
		// trim dashes without a regex (avoids polynomial backtracking on "----...")
		var start = 0;
		var end = result.length;
		while (start < end && result.charAt(start) === '-') {
			start++;
		}
		while (end > start && result.charAt(end - 1) === '-') {
			end--;
		}
		return result.slice(start, end);
	}

	/** href of a menu item, or null if it has no valid target */
	function menuItemHref(item) {
		if (typeof item.page === 'string') {
			var page = item.page.replace(/\.md$/, '');
			return isSafePath(page) ? '?page=' + page : null;
		}
		if (typeof item.href === 'string') {
			var href = item.href.trim();
			// "//host" would be protocol-relative, control characters are never valid
			if (/^\/\//.test(href) || /[\u0000-\u001f\u007f]/.test(href)) {
				return null;
			}
			return SAFE_HREF.test(href) ? href : null;
		}
		return null;
	}

	/** Markdown file a menu item points to (for "current page"), or null */
	function menuItemFile(item) {
		var href = menuItemHref(item);
		if (href === null) {
			return null;
		}
		if (href === '.' || href === './' || href === '' || href === 'index.html' || href === './index.html') {
			return 'README.md';
		}
		if (href.charAt(0) === '?') {
			return resolvePage(href);
		}
		return null;
	}

	/**
	 * Validates and normalises the parsed menu.json. Invalid entries are
	 * dropped instead of breaking the whole menu.
	 */
	function normalizeMenu(data) {
		function items(list, depth) {
			if (!Array.isArray(list) || depth > MAX_DEPTH) {
				return [];
			}
			return list.reduce(function (result, raw) {
				if (!raw || typeof raw !== 'object' || typeof raw.title !== 'string' || !raw.title.trim()) {
					return result;
				}
				var item = {
					title: raw.title.trim(),
					id: typeof raw.id === 'string' && /^[A-Za-z0-9_-]+$/.test(raw.id)
						? raw.id
						: slug(typeof raw.page === 'string' ? raw.page : raw.title),
					href: menuItemHref(raw),
					file: menuItemFile(raw),
					children: items(raw.children, depth + 1),
				};
				if (item.href !== null || item.children.length) {
					result.push(item);
				}
				return result;
			}, []);
		}
		return { main: items(data && data.main, 0) };
	}

	function containsFile(item, file) {
		return item.file === file || item.children.some(function (child) {
			return containsFile(child, file);
		});
	}

	/**
	 * Returns the list of items to show for a placeholder:
	 *   "main", "tree", "current" or "sub:<id>"
	 */
	function menuItemsFor(menu, kind, currentFile) {
		if (kind === 'main' || kind === 'tree') {
			return menu.main;
		}
		var parent = null;
		if (kind === 'current') {
			parent = menu.main.filter(function (item) {
				return containsFile(item, currentFile);
			})[0];
		} else if (kind.indexOf('sub:') === 0) {
			var id = kind.slice(4);
			parent = menu.main.filter(function (item) {
				return item.id === id;
			})[0];
		}
		return parent ? parent.children : [];
	}

	/**
	 * Parses the text of menu.json. Throws if it is not valid JSON or has no
	 * "main" array, so the caller can fall back to the hand-written navigation.
	 */
	function parseMenu(text) {
		var data = JSON.parse(text);
		if (!data || typeof data !== 'object' || !Array.isArray(data.main)) {
			throw new Error('"main" must be an array');
		}
		return normalizeMenu(data);
	}

	MarkdownPages.normalizeMenu = normalizeMenu;
	MarkdownPages.parseMenu = parseMenu;
	MarkdownPages.menuItemsFor = menuItemsFor;

	/**
	 * All items with a link in menu order (depth first) - used for
	 * previous/next navigation and search. "section" is the title of the
	 * top-level item an entry belongs to (null for top-level items).
	 */
	function flattenMenu(menu) {
		var result = [];
		(function walk(items, section) {
			items.forEach(function (item) {
				if (item.href !== null) {
					result.push({ title: item.title, href: item.href, file: item.file, section: section });
				}
				walk(item.children, section === null ? item.title : section);
			});
		})(menu && menu.main ? menu.main : [], null);
		return result;
	}

	MarkdownPages.flattenMenu = flattenMenu;

	/** copy of a normalised menu whose links to this site carry lang (see localizeHref) */
	function localizeMenu(menu, lang) {
		function items(list) {
			return list.map(function (item) {
				return {
					title: item.title,
					id: item.id,
					href: localizeHref(item.href, lang),
					file: item.file,
					children: items(item.children),
				};
			});
		}
		return menu && lang ? { main: items(menu.main) } : menu;
	}

	MarkdownPages.localizeMenu = localizeMenu;

	// ---------------------------------------------------------------------
	// Menu - DOM part
	// ---------------------------------------------------------------------

	var menuPromise = null;

	function loadMenu() {
		if (!menuPromise) {
			// menu.json is optional: any failure (missing file, network error,
			// invalid JSON or structure) resolves to null -> fallback navigation
			menuPromise = Promise.resolve().then(function () {
				// menu-<lang>.json first, menu.json as fallback
				return fetchLocalized(MarkdownPages.menuUrl);
			}).then(function (result) {
				if (result.text === null) {
					throw new Error(MarkdownPages.menuUrl + ' not found');
				}
				return localizeMenu(parseMenu(result.text), linkLanguage());
			}).catch(function (error) {
				console.info('markdown-pages.js: no menu, using fallback navigation (' + error.message + ')');
				return null;
			});
		}
		return menuPromise;
	}

	/** builds <ul> with DOM APIs only - titles are never parsed as HTML */
	function buildList(items, currentFile, nested) {
		var ul = document.createElement('ul');
		items.forEach(function (item) {
			var li = document.createElement('li');
			var label;
			if (item.href !== null) {
				label = document.createElement('a');
				label.setAttribute('href', item.href);
				if (/^https?:/i.test(item.href)) {
					label.setAttribute('rel', 'noopener noreferrer');
				}
			} else {
				label = document.createElement('span');
			}
			label.textContent = item.title;
			if (item.file !== null && item.file === currentFile) {
				label.setAttribute('aria-current', 'page');
				li.className = 'mdp-menu-item-current';
			} else if (containsFile(item, currentFile)) {
				li.className = 'mdp-menu-item-active';
			}
			li.appendChild(label);
			if (nested && item.children.length) {
				li.appendChild(buildList(item.children, currentFile, nested));
			}
			ul.appendChild(li);
		});
		return ul;
	}

	/**
	 * Replaces {{menu:...}} placeholders in text nodes (outside of code) with
	 * <nav data-mdp-menu="..."> elements, then fills all such elements.
	 */
	function applyMenus(root) {
		var pattern = languageState ? PLACEHOLDER_LANGUAGES : PLACEHOLDER;
		var walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT, {
			acceptNode: function (node) {
				return node.parentNode.closest('code, pre, script, style, textarea')
					? NodeFilter.FILTER_REJECT
					: NodeFilter.FILTER_ACCEPT;
			},
		});
		var textNodes = [];
		while (walker.nextNode()) {
			pattern.lastIndex = 0;
			if (pattern.test(walker.currentNode.nodeValue)) {
				textNodes.push(walker.currentNode);
			}
		}

		textNodes.forEach(function (node) {
			var fragment = document.createDocumentFragment();
			var text = node.nodeValue;
			var last = 0;
			pattern.lastIndex = 0;
			var match;
			while ((match = pattern.exec(text)) !== null) {
				fragment.appendChild(document.createTextNode(text.slice(last, match.index)));
				var nav = document.createElement('nav');
				if (match[3]) {
					nav.setAttribute('data-mdp-toc', '');
				} else if (match[4]) {
					nav.setAttribute('data-mdp-languages', '');
				} else {
					nav.setAttribute('data-mdp-menu', match[1]);
				}
				fragment.appendChild(nav);
				last = match.index + match[0].length;
			}
			fragment.appendChild(document.createTextNode(text.slice(last)));
			var parent = node.parentNode;
			// a paragraph that only holds the placeholder is replaced entirely
			if (parent.tagName === 'P' && parent.childNodes.length === 1 && !text.replace(pattern, '').trim()) {
				parent.replaceWith(fragment);
			} else {
				parent.replaceChild(fragment, node);
			}
		});

		fillLanguages(root.querySelectorAll('[data-mdp-languages]'));
		return fillMenus(root.querySelectorAll('[data-mdp-menu]'), root);
	}

	/** fills the given <nav data-mdp-menu> elements from menu.json */
	function fillMenus(navs, root) {
		if (!navs.length) {
			return Promise.resolve();
		}
		return loadMenu().then(function (menu) {
			if (menu === null) {
				// no usable menu.json: drop the placeholders, keep the hand-written navigation
				navs.forEach(function (nav) {
					nav.remove();
				});
				return;
			}
			// menu.json loaded: hand-written navigation marked as fallback is replaced
			root.querySelectorAll('[data-mdp-menu-fallback]').forEach(function (element) {
				element.remove();
			});
			var currentFile = resolvePage(global.location.search);
			navs.forEach(function (nav) {
				var kind = nav.getAttribute('data-mdp-menu');
				var items = menuItemsFor(menu, kind, currentFile);
				nav.className = 'mdp-menu mdp-menu-' + kind.split(':')[0];
				if (!nav.hasAttribute('aria-label')) {
					nav.setAttribute('aria-label', kind === 'main' || kind === 'tree' ? 'Main menu' : 'Submenu');
				}
				nav.textContent = '';
				if (items.length) {
					nav.appendChild(buildList(items, currentFile, kind !== 'main'));
					if (nav.hasAttribute('data-mdp-menu-toc')) {
						fillMenuToc(nav, mainTocEntries());
					}
				} else {
					nav.hidden = true;
				}
			});
			watchToc();
		});
	}

	MarkdownPages.applyMenus = applyMenus;
	MarkdownPages.loadMenu = loadMenu;

	/** menus placed directly in index.html, outside header/main/footer */
	function applyStaticMenus() {
		var navs = Array.prototype.filter.call(document.querySelectorAll('[data-mdp-menu]'), function (nav) {
			return !nav.closest('header, main, footer');
		});
		var sidebar = document.createDocumentFragment(); // no fallback elements to remove here
		fillLanguages(Array.prototype.filter.call(document.querySelectorAll('[data-mdp-languages]'), function (nav) {
			return !nav.closest('header, main, footer');
		}));
		return fillMenus(navs, sidebar).catch(function (error) {
			console.error('markdown-pages.js: menu', error);
		});
	}

	// ---------------------------------------------------------------------
	// Languages - DOM part
	// ---------------------------------------------------------------------
	//
	//   {{languages}} in a Markdown file, or <nav data-mdp-languages></nav>
	//   in index.html: links to the current page in every configured language

	// { lang, source, languages } once chosen on start, null without languages
	var languageState = null;

	/** lang to keep in generated links: none while the default language was not chosen explicitly */
	function linkLanguage() {
		return languageState && languageState.source !== 'default' ? languageState.lang : null;
	}

	function languageName(tag) {
		var names = MarkdownPages.languageNames || {};
		if (typeof names[tag] === 'string' && names[tag]) {
			return names[tag];
		}
		try {
			var name = new Intl.DisplayNames([tag], { type: 'language' }).of(tag);
			return name.charAt(0).toLocaleUpperCase(tag) + name.slice(1);
		} catch (e) {
			return tag;
		}
	}

	/** fills <nav data-mdp-languages> elements with DOM APIs only; hidden without languages */
	function fillLanguages(navs) {
		Array.prototype.forEach.call(navs, function (nav) {
			nav.textContent = '';
			if (!languageState) {
				nav.hidden = true;
				return;
			}
			nav.className = 'mdp-languages';
			if (!nav.hasAttribute('aria-label')) {
				nav.setAttribute('aria-label', 'Language');
			}
			var ul = document.createElement('ul');
			languageState.languages.forEach(function (tag) {
				var params = new URLSearchParams(global.location.search);
				params.set('lang', tag);
				var li = document.createElement('li');
				var a = document.createElement('a');
				a.setAttribute('href', '?' + params.toString());
				a.setAttribute('hreflang', tag);
				a.setAttribute('lang', tag);
				a.textContent = languageName(tag);
				if (tag === languageState.lang) {
					a.setAttribute('aria-current', 'true');
					li.className = 'mdp-languages-current';
				}
				li.appendChild(a);
				ul.appendChild(li);
			});
			nav.appendChild(ul);
		});
	}

	MarkdownPages.fillLanguages = fillLanguages;

	function readStoredLanguage() {
		try {
			return global.localStorage.getItem(LANGUAGE_STORAGE_KEY);
		} catch (e) {
			return null;
		}
	}

	function storeLanguage(lang) {
		try {
			global.localStorage.setItem(LANGUAGE_STORAGE_KEY, lang);
		} catch (e) {
			// storage unavailable (private mode, blocked): the URL still works
		}
	}

	/** chooses the language from the options, URL, storage and browser; sets MarkdownPages.language */
	function selectLanguage() {
		var remember = !!MarkdownPages.rememberLanguage;
		var choice = chooseLanguage({
			languages: MarkdownPages.languages,
			search: global.location.search,
			stored: remember ? readStoredLanguage() : null,
			preferred: global.navigator && (global.navigator.languages || [global.navigator.language]),
			detect: !!MarkdownPages.detectLanguage,
			remember: remember,
		});
		if (!choice) {
			languageState = null;
			return null;
		}
		languageState = { lang: choice.lang, source: choice.source, languages: languageList(MarkdownPages.languages) };
		MarkdownPages.language = choice.lang;
		if (remember && choice.source === 'url') {
			storeLanguage(choice.lang);
		}
		return choice;
	}

	MarkdownPages.selectLanguage = selectLanguage;

	/**
	 * Fetches the translation of a file and falls back to the file itself.
	 * Resolves to { text, lang } - text null if neither exists, lang the
	 * language of the text (null without languages).
	 */
	function fetchLocalized(file, confine) {
		if (!languageState) {
			return fetchText(file, confine).then(function (text) {
				return { text: text, lang: null };
			});
		}
		var state = languageState;
		var fallback = function () {
			return fetchText(file, confine).then(function (text) {
				return { text: text, lang: state.languages[0] };
			});
		};
		var translated = localizedFile(file, state.lang, state.languages);
		if (translated === file) {
			return fallback();
		}
		return fetchText(translated, confine).then(function (text) {
			return text !== null ? { text: text, lang: state.lang } : fallback();
		});
	}

	// ---------------------------------------------------------------------
	// Table of contents
	// ---------------------------------------------------------------------
	//
	//   <nav data-mdp-toc></nav>                        h2/h3 of <main>
	//   <nav data-mdp-toc data-mdp-toc-live></nav>      ... rebuilt when <main> changes
	//   <nav data-mdp-menu="tree" data-mdp-menu-toc>    h2/h3 below the current menu item
	//
	// Hidden headings (hidden attribute, or inside a [hidden] element) are
	// left out, so pages that show or hide sections at runtime stay in sync.

	/** whether an element or one of its ancestors up to (excluding) root is hidden */
	function isHidden(element, root) {
		for (var node = element; node && node !== root; node = node.parentNode) {
			if (node.hasAttribute && node.hasAttribute('hidden')) {
				return true;
			}
		}
		return false;
	}

	/**
	 * Turns h2/h3 elements (in document order) into a nested list of
	 * { id, title, children }. Hidden headings and headings without id are
	 * skipped; an h3 whose h2 is skipped moves up to the top level.
	 */
	function tocEntries(headings, root) {
		var result = [];
		var current = null;
		Array.prototype.forEach.call(headings, function (heading) {
			var isH3 = heading.tagName === 'H3';
			if (!heading.id || isHidden(heading, root)) {
				if (!isH3) {
					current = null;
				}
				return;
			}
			var entry = { id: heading.id, title: heading.textContent, children: [] };
			if (isH3 && current) {
				current.children.push(entry);
			} else {
				result.push(entry);
				current = isH3 ? null : entry;
			}
		});
		return result;
	}

	MarkdownPages.isHidden = isHidden;
	MarkdownPages.tocEntries = tocEntries;

	/** builds the <ul> of a table of contents with DOM APIs only */
	function buildTocList(entries) {
		var ul = document.createElement('ul');
		entries.forEach(function (entry) {
			var li = document.createElement('li');
			var a = document.createElement('a');
			a.setAttribute('href', '#' + encodeURIComponent(entry.id));
			a.textContent = entry.title;
			li.appendChild(a);
			if (entry.children.length) {
				li.appendChild(buildTocList(entry.children));
			}
			ul.appendChild(li);
		});
		return ul;
	}

	function mainTocEntries() {
		var main = document.querySelector('main');
		return main ? tocEntries(main.querySelectorAll('h2, h3'), main) : [];
	}

	/** puts the entries below the current item of a <nav data-mdp-menu-toc> */
	function fillMenuToc(nav, entries) {
		var item = nav.querySelector('li.mdp-menu-item-current');
		var old = nav.querySelector('ul.mdp-menu-toc');
		if (old) {
			old.remove();
		}
		if (!item || !entries.length) {
			return;
		}
		var list = buildTocList(entries);
		list.className = 'mdp-menu-toc';
		// after the link, before the list of subpages (if any)
		item.insertBefore(list, item.firstChild ? item.firstChild.nextSibling : null);
	}

	/**
	 * Fills <nav data-mdp-toc> elements and the page sections of
	 * <nav data-mdp-menu-toc> menus with the visible h2/h3 headings of <main>.
	 * Built with DOM APIs only; headings without id are skipped.
	 */
	function buildToc() {
		var entries = mainTocEntries();
		lastTocKey = JSON.stringify(entries);
		document.querySelectorAll('[data-mdp-toc]').forEach(function (nav) {
			nav.textContent = '';
			nav.className = 'mdp-toc';
			if (!nav.hasAttribute('aria-label')) {
				nav.setAttribute('aria-label', 'Table of contents');
			}
			nav.hidden = !entries.length;
			nav.appendChild(buildTocList(entries));
		});
		document.querySelectorAll('[data-mdp-menu-toc]').forEach(function (nav) {
			fillMenuToc(nav, entries);
		});
	}

	MarkdownPages.buildToc = buildToc;

	// live mode: rebuild when headings are shown, hidden, added or removed

	var LIVE_SELECTOR = '[data-mdp-toc][data-mdp-toc-live], [data-mdp-menu-toc][data-mdp-toc-live]';
	var tocObserver = null;
	var lastTocKey = null;

	/** mutations of the generated navigation itself must not trigger a rebuild */
	function isOwnMutation(record) {
		var target = record.target;
		return !!(target && target.closest && target.closest('[data-mdp-toc], [data-mdp-menu]'));
	}

	/**
	 * Starts a debounced MutationObserver on <main> if a live table of
	 * contents exists. Runs once; later calls do nothing. Returns whether
	 * the observer is active.
	 */
	function watchToc() {
		if (tocObserver) {
			return true;
		}
		var main = document.querySelector('main');
		if (!main || typeof global.MutationObserver !== 'function' || !document.querySelector(LIVE_SELECTOR)) {
			return false;
		}
		var timer = null;
		tocObserver = new global.MutationObserver(function (records) {
			if (records.every(isOwnMutation)) {
				return;
			}
			global.clearTimeout(timer);
			timer = global.setTimeout(function () {
				// skip the DOM work if the visible headings did not change
				if (JSON.stringify(mainTocEntries()) !== lastTocKey) {
					buildToc();
				}
			}, MarkdownPages.tocDelay);
		});
		tocObserver.observe(main, { subtree: true, childList: true, attributes: true, attributeFilter: ['hidden'] });
		return true;
	}

	/** delay (ms) before a live table of contents is rebuilt */
	MarkdownPages.tocDelay = 50;
	MarkdownPages.watchToc = watchToc;

	// ---------------------------------------------------------------------
	// Enlarge tables and images
	// ---------------------------------------------------------------------
	//
	// Every rendered table is wrapped:
	//   <div class="mdp-table">
	//     <div class="mdp-table-scroll"><table>…</table></div>  scrolls sideways
	//     <button class="mdp-enlarge mdp-table-expand">          top right
	//   </div>
	// Every image (not data-mdp-no-enlarge) gets a button right after it
	// (after its link, if the link holds only the image):
	//   <img class="mdp-image"><button class="mdp-enlarge mdp-image-expand">
	// The button is absolutely positioned on the image's top right corner
	// when it is shown, so the layout of the page does not change. It is
	// hidden for small images (icons, badges). A click on an image that is
	// not a link enlarges it too. A linked image shows a link symbol
	// (<span class="mdp-image-link">) beside the button; a link to an image
	// file opens in a new tab. The caption of a <figure> is enlarged too.
	//
	// Enlarged, a copy of the table or image is shown in a modal <dialog
	// class="mdp-enlarge-dialog">, centred over the whole window (close
	// with the button, Escape or a click beside it).

	/** accessible names of the buttons */
	MarkdownPages.enlargeLabels = { table: 'Enlarge table', image: 'Enlarge image', close: 'Close' };
	/** images smaller than this (rendered px) get no enlarge button */
	MarkdownPages.enlargeMinSize = { width: 96, height: 64 };

	var SVG_NS = 'http://www.w3.org/2000/svg';

	/** a 24x24 line icon from SVG path data, built with DOM APIs */
	function icon(paths) {
		var svg = document.createElementNS(SVG_NS, 'svg');
		svg.setAttribute('viewBox', '0 0 24 24');
		svg.setAttribute('width', '16');
		svg.setAttribute('height', '16');
		svg.setAttribute('fill', 'none');
		svg.setAttribute('stroke', 'currentColor');
		svg.setAttribute('stroke-width', '2');
		svg.setAttribute('stroke-linecap', 'round');
		svg.setAttribute('stroke-linejoin', 'round');
		svg.setAttribute('aria-hidden', 'true');
		paths.forEach(function (d) {
			var path = document.createElementNS(SVG_NS, 'path');
			path.setAttribute('d', d);
			svg.appendChild(path);
		});
		return svg;
	}

	var ICON_EXPAND = ['M15 3h6v6', 'M9 21H3v-6', 'M21 3l-7 7', 'M3 21l7-7'];
	var ICON_CLOSE = ['M18 6L6 18', 'M6 6l12 12'];
	var ICON_LINK = ['M15 3h6v6', 'M10 14L21 3', 'M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6'];

	function iconButton(className, label, paths) {
		var button = document.createElement('button');
		button.type = 'button';
		button.className = className;
		button.setAttribute('aria-label', label);
		button.setAttribute('title', label);
		button.appendChild(icon(paths));
		return button;
	}

	function hasClass(node, name) {
		return !!(node && node.classList && node.classList.contains(name));
	}

	/** wraps the tables of root (once) and adds the enlarge button */
	function wrapTables(root) {
		Array.prototype.forEach.call(root.querySelectorAll('table'), function (table) {
			var parent = table.parentNode;
			if (!parent || hasClass(parent, 'mdp-table-scroll')) {
				return;
			}
			var wrapper = document.createElement('div');
			wrapper.className = 'mdp-table';
			var scroll = document.createElement('div');
			scroll.className = 'mdp-table-scroll';
			var button = iconButton('mdp-enlarge mdp-table-expand', MarkdownPages.enlargeLabels.table, ICON_EXPAND);
			button.addEventListener('click', function () {
				enlarge(table);
			});
			parent.insertBefore(wrapper, table);
			scroll.appendChild(table);
			wrapper.appendChild(scroll);
			wrapper.appendChild(button);
		});
	}

	MarkdownPages.wrapTables = wrapTables;

	/** the closest ancestor of node with the tag name (upper case), or null */
	function ancestor(node, tagName) {
		for (var current = node.parentNode; current; current = current.parentNode) {
			if (current.tagName === tagName) {
				return current;
			}
		}
		return null;
	}

	var IMAGE_FILE = /\.(avif|bmp|gif|jpe?g|png|svg|webp)$/i;

	/** whether a link leads to an image file */
	function isImageLink(link) {
		return IMAGE_FILE.test((link.getAttribute('href') || '').split(/[?#]/)[0]);
	}

	/** the link around img if it holds nothing else (but whitespace), otherwise img */
	function imageHost(img) {
		var parent = img.parentNode;
		if (parent && parent.tagName === 'A' && parent.children.length === 1 && !parent.textContent.trim()) {
			return parent;
		}
		return img;
	}

	/** whether img is shown large enough for an enlarge button */
	function isLargeImage(img) {
		var min = MarkdownPages.enlargeMinSize;
		return img.offsetWidth >= min.width && img.offsetHeight >= min.height;
	}

	/** puts button on the top right corner of img (relative to its offsetParent) */
	function placeButton(button, img) {
		var parent = button.offsetParent;
		if (!parent) {
			return;
		}
		var box = img.getBoundingClientRect();
		var origin = parent.getBoundingClientRect();
		var inset = 6;
		button.style.top = (box.top - origin.top + parent.scrollTop - parent.clientTop + inset) + 'px';
		button.style.left = (box.right - origin.left + parent.scrollLeft - parent.clientLeft - button.offsetWidth - inset) + 'px';
	}

	/** adds the enlarge button to the images of root (once) */
	function enhanceImages(root) {
		Array.prototype.forEach.call(root.querySelectorAll('img'), function (img) {
			if (hasClass(img, 'mdp-image') || img.hasAttribute('data-mdp-no-enlarge')) {
				return;
			}
			var host = imageHost(img);
			if (!host.parentNode) {
				return;
			}
			img.classList.add('mdp-image');
			var button = iconButton('mdp-enlarge mdp-image-expand', MarkdownPages.enlargeLabels.image, ICON_EXPAND);
			// a linked image shows a link symbol beside the button; a link to
			// an image file opens in a new tab unless it sets its own target
			var link = ancestor(img, 'A');
			var badge = null;
			if (link) {
				img.classList.add('mdp-image-linked');
				badge = document.createElement('span');
				badge.className = 'mdp-image-link';
				badge.setAttribute('aria-hidden', 'true');
				badge.appendChild(icon(ICON_LINK));
				if (isImageLink(link) && !link.hasAttribute('target')) {
					link.setAttribute('target', '_blank');
					link.setAttribute('rel', 'noopener noreferrer');
				}
			}
			var check = function () {
				button.hidden = !isLargeImage(img);
				img.classList.toggle('mdp-image-large', !button.hidden);
			};
			var show = function () {
				check();
				if (!button.hidden) {
					placeButton(button, img);
					button.classList.add('mdp-enlarge-visible');
					if (badge) {
						badge.style.top = button.style.top;
						badge.style.left = (parseFloat(button.style.left) - badge.offsetWidth - 6) + 'px';
						badge.classList.add('mdp-enlarge-visible');
					}
				}
			};
			var hide = function (event) {
				var next = event && event.relatedTarget;
				// moving between the image and the button (or its icon) keeps it
				if (!next || !(button.contains(next) || host.contains(next))) {
					button.classList.remove('mdp-enlarge-visible');
					if (badge) {
						badge.classList.remove('mdp-enlarge-visible');
					}
				}
			};
			button.addEventListener('click', function (event) {
				// never follow a link around the button
				event.preventDefault();
				enlarge(img);
			});
			button.addEventListener('focus', show);
			button.addEventListener('blur', hide);
			button.addEventListener('mouseleave', hide);
			host.addEventListener('mouseenter', show);
			host.addEventListener('mouseleave', hide);
			if (host === img) {
				img.addEventListener('click', function () {
					if (!button.hidden) {
						enlarge(img);
					}
				});
			}
			// decide after loading whether the image is large enough
			if (!img.complete) {
				img.addEventListener('load', check);
			}
			host.parentNode.insertBefore(button, host.nextSibling);
			if (badge) {
				host.parentNode.insertBefore(badge, button);
			}
			check();
		});
	}

	MarkdownPages.enhanceImages = enhanceImages;

	var enlargeDialog = null;

	/** the dialog for enlarged tables and images, created on first use */
	function getEnlargeDialog() {
		if (enlargeDialog && enlargeDialog.dialog.isConnected) {
			return enlargeDialog;
		}
		var dialog = document.createElement('dialog');
		dialog.className = 'mdp-enlarge-dialog';
		var box = document.createElement('div');
		box.className = 'mdp-enlarge-box';
		var close = iconButton('mdp-enlarge-close', MarkdownPages.enlargeLabels.close, ICON_CLOSE);
		close.addEventListener('click', function () {
			dialog.close();
		});
		var content = document.createElement('div');
		content.className = 'mdp-enlarge-content';
		box.appendChild(close);
		box.appendChild(content);
		dialog.appendChild(box);
		// a click beside the table or image (on the backdrop) closes the dialog
		dialog.addEventListener('click', function (event) {
			if (event.target === dialog) {
				dialog.close();
			}
		});
		dialog.addEventListener('close', function () {
			content.textContent = '';
		});
		document.body.appendChild(dialog);
		enlargeDialog = { dialog: dialog, content: content };
		return enlargeDialog;
	}

	/** ids must stay unique in the document: removes them from a copy */
	function withoutIds(copy) {
		if (copy.removeAttribute) {
			copy.removeAttribute('id');
			Array.prototype.forEach.call(copy.querySelectorAll('[id]'), function (node) {
				node.removeAttribute('id');
			});
		}
		return copy;
	}

	/** the <figcaption> of the <figure> around img, or null */
	function captionOf(img) {
		var figure = ancestor(img, 'FIGURE');
		return figure ? figure.querySelector('figcaption') : null;
	}

	/** copies of a table, or of an image and its caption, for the dialog */
	function enlargedCopy(element) {
		if (element.tagName !== 'IMG') {
			return [withoutIds(element.cloneNode(true))];
		}
		var img = document.createElement('img');
		img.src = element.currentSrc || element.src;
		img.alt = element.alt || '';
		var result = [img];
		var figcaption = captionOf(element);
		if (figcaption) {
			var caption = document.createElement('p');
			caption.className = 'mdp-enlarge-caption';
			Array.prototype.forEach.call(figcaption.childNodes, function (node) {
				caption.appendChild(withoutIds(node.cloneNode(true)));
			});
			result.push(caption);
		}
		return result;
	}

	/** shows a copy of a <table> or <img> centred over the window */
	function enlarge(element) {
		var target = getEnlargeDialog();
		if (typeof target.dialog.showModal !== 'function') {
			return;
		}
		target.content.textContent = '';
		target.content.className = 'mdp-enlarge-content mdp-enlarge-' + (element.tagName === 'IMG' ? 'image' : 'table');
		enlargedCopy(element).forEach(function (node) {
			target.content.appendChild(node);
		});
		target.dialog.showModal();
		target.dialog.querySelector('.mdp-enlarge-close').focus();
	}

	MarkdownPages.enlarge = enlarge;

	/** tables and images of root get their enlarge buttons */
	function enhanceMedia(root) {
		wrapTables(root);
		enhanceImages(root);
	}

	// ---------------------------------------------------------------------
	// Browser runtime
	// ---------------------------------------------------------------------

	function loadScript(src) {
		return new Promise(function (resolve, reject) {
			var script = document.createElement('script');
			script.src = src;
			script.onload = resolve;
			script.onerror = function () {
				reject(new Error('could not load ' + src));
			};
			document.head.appendChild(script);
		});
	}

	/**
	 * Resolves path against base (the page URL). Returns the URL string, or
	 * null if it leaves the origin or - with confine - the directory of the
	 * page (e.g. "/site/" for "https://example.org/site/index.html").
	 */
	function sameOriginUrl(path, base, confine) {
		var dir = new URL('.', base);
		var url = new URL(path, dir);
		if (url.origin !== dir.origin) {
			return null;
		}
		if (confine && url.pathname.indexOf(dir.pathname) !== 0) {
			return null;
		}
		return url.href;
	}

	MarkdownPages.sameOriginUrl = sameOriginUrl;

	function fetchText(path, confine) {
		// refuse anything that leaves the origin (or, for pages, the site directory)
		var href = sameOriginUrl(path, global.location.href, confine);
		if (href === null) {
			return Promise.resolve(null);
		}
		return fetch(href, { credentials: 'same-origin' }).then(function (response) {
			return response.ok ? response.text() : null;
		});
	}

	/**
	 * Sets lang on the region (and <html lang> for main) to the language of
	 * the shown file; returns the extra mdp:rendered detail, null without languages.
	 */
	function applyLanguage(element, selector, lang) {
		if (!languageState) {
			return null;
		}
		var shown = lang || languageState.languages[0];
		var fallback = shown !== languageState.lang;
		element.setAttribute('lang', shown);
		if (selector === 'main') {
			document.documentElement.setAttribute('lang', shown);
			if (fallback) {
				element.setAttribute('data-mdp-lang-fallback', languageState.lang);
			} else {
				element.removeAttribute('data-mdp-lang-fallback');
			}
		}
		return { lang: shown, requestedLang: languageState.lang, fallback: fallback };
	}

	function render(selector, markdown, page, lang) {
		var element = document.querySelector(selector);
		if (!element) {
			return;
		}
		element.innerHTML = toHtml(markdown);
		restoreFormNames(element);
		enhanceMedia(element);
		var languageDetail = applyLanguage(element, selector, lang);
		return applyMenus(element).catch(function (error) {
			console.error('markdown-pages.js: menu', error);
		}).then(function () {
			if (selector === 'main') {
				buildToc();
			}
			watchToc();
			var detail = { region: selector, page: page };
			if (languageDetail) {
				detail.lang = languageDetail.lang;
				detail.requestedLang = languageDetail.requestedLang;
				detail.fallback = languageDetail.fallback;
			}
			document.dispatchEvent(new CustomEvent('mdp:rendered', {
				detail: detail,
			}));
		});
	}

	function renderMain(page) {
		var lang = null;
		var request = page
			? fetchLocalized(pageSource(page, MarkdownPages.homeUrl), true)
			: Promise.resolve({ text: null, lang: null });
		return request.then(function (result) {
			if (result.text !== null) {
				lang = result.lang;
				return result.text;
			}
			page = '404.md';
			return fetchLocalized('404.md', true).then(function (notFound) {
				lang = notFound.lang;
				return notFound.text !== null ? notFound.text : '# Page not found\n\nThe requested page does not exist.';
			});
		}).then(function (markdown) {
			var rendered = render('main', markdown, page, lang);
			var h1 = document.querySelector('main h1');
			if (h1) {
				document.title = h1.textContent + ' | ' + document.title;
			}
			var hash = global.location.hash.substring(1);
			try {
				hash = decodeURIComponent(hash);
			} catch (e) {
				// keep the raw hash if it is not valid percent-encoding
			}
			var target = hash && document.getElementById(hash);
			if (target) {
				target.scrollIntoView();
			}
			return rendered;
		});
	}

	function renderRegion(file, selector) {
		return fetchLocalized(file, true).then(function (result) {
			if (result.text) {
				render(selector, result.text, file, result.lang);
			}
		});
	}

	function start() {
		// resolve vendored libraries relative to this file, so it also works
		// when markdown-pages.js is loaded from another directory or a CDN
		var base = new URL('.', document.currentScript.src);
		var vendor = function (path) {
			return new URL('assets/vendor/' + path, base).href;
		};
		MarkdownPages.baseUrl = base.href;

		MarkdownPages.ready = Promise.all([
			loadScript(vendor('showdown/showdown.min.js')),
			loadScript(vendor('dompurify/purify.min.js')),
			loadScript(vendor('showdown-forms/showdown-forms.js')),
		]).then(function () {
			setupForms(global.showdownForms);
			var onDom = document.readyState === 'loading'
				? new Promise(function (resolve) { document.addEventListener('DOMContentLoaded', resolve); })
				: Promise.resolve();
			return onDom;
		}).then(function () {
			// options are read now, so they can be set by any script before DOMContentLoaded
			selectLanguage();
			return Promise.all([
				renderMain(resolvePage(global.location.search)),
				renderRegion('header.md', 'header'),
				renderRegion('footer.md', 'footer'),
				applyStaticMenus(),
			]);
		}).catch(function (error) {
			console.error('markdown-pages.js:', error);
		});
	}

	global.MarkdownPages = MarkdownPages;

	if (typeof document !== 'undefined' && document.currentScript) {
		start();
	}
})(typeof window !== 'undefined' ? window : globalThis);
