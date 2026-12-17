// Liste der eingebetteten Bibliotheken (web/vendored.txt) und die Bereichs-
// prüfung der wöchentlichen Abfrage (scripts/vendored-advisories.mjs).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { inRange, parseList } from '../../scripts/vendored-advisories.mjs';

const web = join(dirname(fileURLToPath(import.meta.url)), '..');

test('parseList reads sources once per version and the known advisories', () => {
	// Arrange
	const text = [
		'# comment',
		'lib/a/LICENSE  abc  npm:a  1.0.0',
		'lib/a/a.js     def  npm:a  1.0.0\r',
		'lib/b/b.js     123  github:o/b  2.0.0',
		'',
		'known GHSA-xxxx-yyyy-zzzz',
	].join('\n');

	// Act
	const { sources, known } = parseList(text);

	// Assert
	assert.deepEqual(sources, [
		{ source: 'npm:a', version: '1.0.0' },
		{ source: 'github:o/b', version: '2.0.0' },
	]);
	assert.deepEqual([...known], ['GHSA-xxxx-yyyy-zzzz']);
});

test('parseList rejects a line without source and version', () => {
	assert.throws(() => parseList('lib/a/a.js abc'), /incomplete line/);
});

test('web/vendored.txt names a source and version for every library', () => {
	// Act
	const { sources } = parseList(readFileSync(join(web, 'vendored.txt'), 'utf8'));

	// Assert
	assert.ok(sources.length >= 4, JSON.stringify(sources));
	for (const { source, version } of sources) {
		assert.match(source, /^(npm:[a-z0-9.-]+|github:[\w.-]+\/[\w.-]+)$/);
		assert.match(version, /^\d+\.\d+\.\d+$/);
	}
});

test('inRange reads GitHub version ranges', () => {
	assert.equal(inRange('2.1.0', '< 2.1.1'), true);
	assert.equal(inRange('2.1.1', '< 2.1.1'), false);
	assert.equal(inRange('2.1.0', '>= 2.0.0, < 2.2'), true);
	assert.equal(inRange('1.9.9', '>= 2.0.0, < 2.2'), false);
	assert.equal(inRange('3.0.0', '= 3.0.0'), true);
	assert.equal(inRange('3.0.0', '3.0.1'), false);
	assert.equal(inRange('3.0.0', '<= 3.0.0'), true);
	assert.equal(inRange('3.0.0', '> 3.0.0'), false);
});

test('inRange treats a missing or unreadable range as affected', () => {
	assert.equal(inRange('1.0.0', null), true);
	assert.equal(inRange('1.0.0', '~> foo'), true);
	assert.equal(inRange('main', '< 1.0.0'), true);
});
