// Jede JavaScript-Datei der Oberfläche muss sich parsen lassen (node --check),
// auch die Seitenskripte, deren DOM-Teil nur der Browser prüft.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { readdirSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const web = join(dirname(fileURLToPath(import.meta.url)), '..');
const files = readdirSync(web, { recursive: true })
	.filter((name) => name.endsWith('.js'))
	.sort();

test('finds the JavaScript files of the UI', () => {
	assert.ok(files.length >= 5, 'found: ' + files.join(', '));
});

// Coverage für node --check ausschalten: mit --experimental-test-coverage
// bricht es sonst an Dateien mit sourceMappingURL ab (WeakRef: invalid
// target). Leer statt weggelassen, weil Node die Variable sonst wieder an
// Kindprozesse weitergibt.
const env = { ...process.env, NODE_V8_COVERAGE: '' };

for (const name of files) {
	test('node --check ' + name.replaceAll('\\', '/'), () => {
		// Act und Assert: execFileSync wirft bei einem Syntaxfehler
		execFileSync(process.execPath, ['--check', join(web, name)], { stdio: 'pipe', env });
	});
}
