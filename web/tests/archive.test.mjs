// Tests für den Knopf zum Archivieren auf der Detailseite (core.js)
import { test, describe } from 'node:test';
import assert from 'node:assert/strict';
import core from '../assets/js/core.js';

const archive = core.archive;

const texts = { archive: 'Archive domain', restore: 'Restore domain', failed: 'Request failed (HTTP {status}).' };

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

describe('archiveError', () => {
	test('prefers the error from the server', () => {
		assert.equal(archive.archiveError(texts, { status: 404, data: { error: 'this domain is not in DomainHaven' } }), 'this domain is not in DomainHaven');
	});

	test('falls back to the status code', () => {
		assert.deepEqual(
			[archive.archiveError(texts, { status: 500, data: {} }), archive.archiveError(texts, { status: 502 })],
			['Request failed (HTTP 500).', 'Request failed (HTTP 502).'],
		);
	});
});
