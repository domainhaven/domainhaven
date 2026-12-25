// Die Oberfläche hat vier Schriftstufen (tokens.css). Eine andere Größe in
// einem Stylesheet lässt diesen Test scheitern.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const allowed = /^(var\(--dh-text-(xs|s|m|l)\)|inherit)$/;

for (const file of ['app.css', 'fonts.css']) {
	test(`${file} takes font sizes only from the type tokens`, () => {
		// Arrange
		const css = readFileSync(new URL('../assets/css/' + file, import.meta.url), 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');

		// Act
		const raw = [...css.matchAll(/(?<![-\w])(font-size|font)\s*:\s*([^;}]+)/g)]
			.map(([declaration, , value]) => [declaration.trim(), value.trim()])
			.filter(([, value]) => !allowed.test(value))
			.map(([declaration]) => declaration)
			// @font-face kennt keine Kurzschreibweise "font"
			.filter((declaration) => !declaration.startsWith('font-family'));

		// Assert
		assert.deepEqual(raw, []);
	});
}
