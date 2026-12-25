// Tests für den Knopf zum Archivieren auf der Detailseite (core-widgets.js)
import { test, describe } from 'node:test';
import assert from 'node:assert/strict';
import core from '../assets/js/core-widgets.js';

const archive = core.archive;

const texts = { archive: 'Archive domain', restore: 'Restore domain' };

describe('parseArchive', () => {
	test('reads domain, state and texts', () => {
		// Act
		const got = archive.parseArchive(JSON.stringify({ domain: 'old.example', archived: true, texts }));

		// Assert
		assert.deepEqual(got, { domain: 'old.example', archived: true, texts });
	});

	test('treats anything but true as not archived and missing texts as empty', () => {
		// Act
		const got = archive.parseArchive('{"domain":"a.example","archived":"yes"}');

		// Assert
		assert.deepEqual(got, { domain: 'a.example', archived: false, texts: {} });
	});

	test('rejects invalid JSON and data without a domain', () => {
		// Act
		const got = ['{', 'null', '{"domain":""}', '{"domain":1}', '{}'].map(archive.parseArchive);

		// Assert
		assert.deepEqual(got, [null, null, null, null, null]);
	});
});

describe('archivePath', () => {
	test('archives an active domain and restores an archived one', () => {
		assert.deepEqual(
			[archive.archivePath('old.example', false), archive.archivePath('old.example', true)],
			['api/domains/old.example/archive', 'api/domains/old.example/restore'],
		);
	});

	test('encodes the name as one path segment', () => {
		assert.equal(archive.archivePath('a/../b', false), 'api/domains/a%2F..%2Fb/archive');
	});
});

describe('archiveLabel', () => {
	test('names the action the button takes', () => {
		assert.deepEqual([archive.archiveLabel(texts, false), archive.archiveLabel(texts, true)], ['Archive domain', 'Restore domain']);
	});
});

describe('account archive button', () => {
	const json = JSON.stringify({ account: 'inwx-main', texts: { button: 'Archive 2 domains' } });

	test('reads the data of the page', () => {
		// Act and assert
		assert.deepEqual(core.archive.parseArchiveAccount(json), { account: 'inwx-main', texts: { button: 'Archive 2 domains' } });
	});

	test('rejects anything else', () => {
		// Act and assert
		for (const bad of [null, '', 'x', '{}', '{"account":""}', '{"account":"a"}', '{"account":"a","texts":{}}']) {
			assert.equal(core.archive.parseArchiveAccount(bad), null, String(bad));
		}
	});

	test('builds the path of the API', () => {
		// Act and assert
		assert.equal(core.archive.archiveAccountPath('a b/c'), 'api/accounts/a%20b%2Fc/archive');
	});
});
