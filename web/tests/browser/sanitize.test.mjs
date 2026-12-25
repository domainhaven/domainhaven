// Prüft die Kette Showdown → DOMPurify aus markdown-pages.js mit feindlichem
// Markdown in einem echten Browser. DOMPurify braucht ein DOM, das Node nicht
// hat; deshalb läuft der Test in Chrome ohne Fenster (--dump-dom), gesteuert
// nur mit Bordmitteln von Node. Ein Update der eingebetteten Bibliotheken,
// das die zweite Verteidigungslinie bricht, fällt so auf.
//
// Braucht CHROME_BIN (Pfad zu Chrome oder Chromium). Ohne die Variable
// scheitert der Test, statt still übersprungen zu werden; lokal startet
// "scripts/check.sh browser" ihn in einem Image mit Chrome (docs/checks.md).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { execFile } from 'node:child_process';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { promisify } from 'node:util';

const run = promisify(execFile);
const web = join(dirname(fileURLToPath(import.meta.url)), '..', '..');
const library = pathToFileURL(join(web, 'lib', 'markdown-pages', 'markdown-pages.js')).href;

// Jede Probe ruft bei Erfolg __pwn mit ihrem Namen auf. Nach dem Einfügen
// ins DOM darf keine davon gelaufen sein.
const hostile = {
	'script tag': '<script>__pwn("script tag")</script>',
	'img onerror': '<img src="x" onerror="__pwn(\'img onerror\')">',
	'inline link': '[click](javascript:__pwn("inline link"))',
	'mixed case link': '[click](JaVaScRiPt:__pwn("mixed case link"))',
	'entity in link': '[click](java&#x09;script:__pwn("entity in link"))',
	'reference link': '[click][r]\n\n[r]: javascript:__pwn("reference link")',
	autolink: '<javascript:__pwn("autolink")>',
	'image source': '![x](javascript:__pwn("image source"))',
	'image title breakout': '![x](https://example-com.test/x.png "a\\" onerror=\\"__pwn(\'image title breakout\')")',
	'image dimensions breakout': '![x](x.png =1x1" onerror="__pwn(\'image dimensions breakout\'))',
	'link title breakout': '[x](https://example-com.test "a\\" onmouseover=\\"__pwn(\'link title breakout\')")',
	'html link': '<a href="javascript:__pwn(\'html link\')">x</a>',
	'data url': '<a href="data:text/html,<script>__pwn(\'data url\')</script>">x</a>',
	'svg script': '<svg><script>__pwn("svg script")</script></svg>',
	'svg onload': '<svg onload="__pwn(\'svg onload\')"></svg>',
	'svg xlink': '<svg><a xlink:href="javascript:__pwn(\'svg xlink\')"><text y="10">x</text></a></svg>',
	'math mxss': '<math><mtext><table><mglyph><style><img src=x onerror="__pwn(\'math mxss\')">',
	'form mxss': '<form><math><mtext></form><form><mglyph><style></math><img src onerror="__pwn(\'form mxss\')">',
	'noscript mxss': '<noscript><p title="</noscript><img src=x onerror=__pwn(\'noscript mxss\')>">',
	template: '<template><img src=x onerror="__pwn(\'template\')"></template>',
	'iframe srcdoc': '<iframe srcdoc="<script>parent.__pwn(\'iframe srcdoc\')</script>"></iframe>',
	object: '<object data="javascript:__pwn(\'object\')"></object>',
	embed: '<embed src="javascript:__pwn(\'embed\')">',
	'details ontoggle': '<details open ontoggle="__pwn(\'details ontoggle\')"><summary>x</summary></details>',
	autofocus: '<input autofocus onfocus="__pwn(\'autofocus\')">',
	'meta refresh': '<meta http-equiv="refresh" content="0;url=javascript:__pwn(\'meta refresh\')">',
	'base href': '<base href="javascript:__pwn(\'base href\')//">',
	'style tag': '<style>body{background:url("javascript:__pwn(\'style tag\')")}</style>',
	emphasis: '**<img src=x onerror="__pwn(\'emphasis\')">**',
	'table cell': '| a |\n|---|\n| <img src=x onerror="__pwn(\'table cell\')"> |',
	footnote: 'x[^1]\n\n[^1]: <img src=x onerror="__pwn(\'footnote\')">',
	definition: 'Term\n: <img src=x onerror="__pwn(\'definition\')">',
	mark: '==<img src=x onerror="__pwn(\'mark\')">==',
	'heading id': '### Title {#x" onclick="__pwn(\'heading id\')}',
	'form action': ':::form action="javascript:__pwn(\'form action\')"\nName = ___\n[[ Send ]]\n:::',
	'form label': ':::form\n<img src=x onerror="__pwn(\'form label\')"> = ___\n[[ <img src=x onerror="__pwn(\'form button\')"> ]]\n:::',
};

// Harmloses Markdown, das die Kette erhalten muss. Fiele es weg, würde der
// Test sonst auch bestehen, wenn toHtml gar nichts mehr ausgibt.
const benign = {
	'plain link': '[DomainHaven](https://domainhaven.dev)',
	bold: '**bold**',
	'heading id': '## Fonts',
	'new window link': '<a href="https://example-com.test" target="_blank">x</a>',
	'reserved id': '<p id="dompurify">x</p>\n\n<h2 id="showdown">y</h2>',
};

const RESERVED_IDS = ['hljs', 'showdown', 'showdownforms', 'dompurify', 'markdownpages'];
const URL_ATTRIBUTES = ['href', 'src', 'action', 'formaction', 'xlink:href', 'data', 'poster', 'background', 'srcset'];
const FORBIDDEN_TAGS = ['script', 'iframe', 'frame', 'object', 'embed', 'style', 'base', 'meta', 'link', 'noscript'];

// Läuft im Browser, nachdem markdown-pages.js Showdown, DOMPurify und
// showdown-forms geladen hat. Das Ergebnis steht als URI-kodiertes JSON in
// <pre id="out">, damit es die Serialisierung von --dump-dom unverändert
// übersteht.
function harness(samples, rules) {
	const fired = [];
	window.__pwn = (name) => fired.push(String(name));
	const out = document.getElementById('out');
	const report = (value) => {
		out.textContent = encodeURIComponent(JSON.stringify(value));
	};

	window.MarkdownPages.ready
		.then(() => {
			const results = {};
			const box = document.getElementById('box');
			for (const [name, markdown] of Object.entries(samples)) {
				const html = window.MarkdownPages.toHtml(markdown);
				const holder = document.createElement('div');
				holder.dataset.sample = name;
				holder.innerHTML = html;
				box.appendChild(holder);
				results[name] = { html, holder };
			}
			setTimeout(() => {
				const findings = {};
				for (const [name, { html, holder }] of Object.entries(results)) {
					const problems = [];
					// Auch der Inhalt von <template>: inert, aber er kann später geklont werden
					const all = (root) => [...root.querySelectorAll('*')].flatMap((el) => (el.content ? [el, ...all(el.content)] : [el]));
					const elements = all(holder);
					for (const el of elements) {
						const tag = el.localName.toLowerCase();
						if (rules.forbiddenTags.includes(tag)) {
							problems.push('tag <' + tag + '>');
						}
						for (const attr of el.attributes) {
							const key = attr.name.toLowerCase();
							// biome-ignore lint/suspicious/noControlCharactersInRegex: Browser lassen diese Zeichen in URLs weg
							const value = attr.value.replace(/[\u0000-\u0020\u007f-\u009f]/g, '').toLowerCase();
							if (key.startsWith('on')) {
								problems.push('attribute ' + key + ' on <' + tag + '>');
							}
							if (key === 'srcdoc' || (key === 'style' && /url\(|expression\(/.test(value))) {
								problems.push('attribute ' + key + ' on <' + tag + '>');
							}
							if (rules.urlAttributes.includes(key) && /^(javascript|vbscript|data):/.test(value) && !/^data:image\/(png|gif|jpe?g|webp);/.test(value)) {
								problems.push(key + '="' + attr.value + '" on <' + tag + '>');
							}
							if (key === 'id' && rules.reservedIds.includes(value)) {
								problems.push('reserved id ' + value);
							}
						}
						if (tag === 'a' && el.getAttribute('target') && el.getAttribute('rel') !== 'noopener noreferrer') {
							problems.push('<a target> without rel="noopener noreferrer"');
						}
					}
					findings[name] = { html, problems };
				}
				report({
					purify: { version: window.DOMPurify.version, supported: window.DOMPurify.isSupported },
					showdown: window.showdown.version || '',
					forms: Boolean(window.MarkdownPages.formsExtension),
					fired,
					findings,
				});
			}, 1000);
		})
		.catch((error) => report({ error: String((error && error.stack) || error) }));
}

function page(samples) {
	const rules = { forbiddenTags: FORBIDDEN_TAGS, urlAttributes: URL_ATTRIBUTES, reservedIds: RESERVED_IDS };
	const json = (value) => JSON.stringify(value).replace(/</g, '\\u003c');
	return `<!doctype html>
<html lang="en-GB"><head><meta charset="utf-8"><title>sanitize</title>
<script src="${library}"></script>
</head><body><pre id="out"></pre><header></header><main id="main"></main><footer></footer><div id="box"></div>
<script>(${harness.toString()})(${json(samples)}, ${json(rules)});</script>
</body></html>`;
}

async function render(samples) {
	const chrome = process.env.CHROME_BIN;
	assert.ok(chrome, 'set CHROME_BIN to a Chrome or Chromium binary (see docs/checks.md)');
	const dir = mkdtempSync(join(tmpdir(), 'dh-sanitize-'));
	try {
		const file = join(dir, 'index.html');
		writeFileSync(file, page(samples));
		const { stdout } = await run(
			chrome,
			[
				'--headless',
				'--no-sandbox',
				'--disable-gpu',
				'--no-first-run',
				'--no-default-browser-check',
				'--disable-extensions',
				'--disable-background-networking',
				'--disable-dev-shm-usage',
				'--user-data-dir=' + join(dir, 'profile'),
				'--virtual-time-budget=15000',
				'--dump-dom',
				pathToFileURL(file).href,
			],
			{ timeout: 90_000, maxBuffer: 32 << 20 },
		);
		const match = /<pre id="out">([^<]*)<\/pre>/.exec(stdout);
		assert.ok(match && match[1], 'the page reported nothing; dump starts with: ' + stdout.slice(0, 500));
		const result = JSON.parse(decodeURIComponent(match[1]));
		assert.equal(result.error, undefined, result.error);
		return result;
	} finally {
		rmSync(dir, { recursive: true, force: true });
	}
}

test('Showdown and DOMPurify turn hostile Markdown into inert HTML', async () => {
	// Act
	const result = await render({ ...hostile, ...Object.fromEntries(Object.entries(benign).map(([k, v]) => ['benign: ' + k, v])) });

	// Assert: die Bibliotheken sind geladen und DOMPurify arbeitet wirklich
	assert.equal(result.purify.supported, true, 'DOMPurify reports that it cannot sanitize in this browser');
	assert.ok(result.purify.version, 'DOMPurify did not load');
	assert.equal(result.forms, true, 'showdown-forms did not load');

	// Assert: nichts ist ausgeführt worden, nichts Gefährliches steht im DOM
	assert.deepEqual(result.fired, [], 'payloads ran: ' + result.fired.join(', '));
	const problems = Object.entries(result.findings)
		.filter(([, f]) => f.problems.length > 0)
		.map(([name, f]) => name + ': ' + f.problems.join('; ') + '\n    ' + f.html);
	assert.deepEqual(problems, []);

	// Assert: harmloses Markdown bleibt erhalten
	const html = (name) => result.findings['benign: ' + name].html;
	assert.match(html('plain link'), /<a href="https:\/\/domainhaven\.dev">DomainHaven<\/a>/);
	assert.match(html('bold'), /<strong>bold<\/strong>/);
	assert.match(html('heading id'), /<h2 id="fonts">Fonts<\/h2>/);
	assert.match(html('new window link'), /rel="noopener noreferrer"/);
	assert.doesNotMatch(html('reserved id'), /id="(dompurify|showdown)"/);
	for (const name of Object.keys(hostile)) {
		assert.ok(name in result.findings, 'no result for ' + name);
	}
});
