// Tests für die Knöpfe zum Archivieren und zum Entfernen der Domains eines Kontos (core-widgets.js)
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

describe('parseRemoveDomains', () => {
	test('reads account, count and texts', () => {
		// Arrange
		const texts = { remove: 'Remove domains' };

		// Act
		const got = archive.parseRemoveDomains(JSON.stringify({ account: 'ionos-old', count: '54 domains', texts }));

		// Assert
		assert.deepEqual(got, { account: 'ionos-old', count: '54 domains', texts });
	});

	test('fills in an empty count and empty texts', () => {
		// Act
		const got = archive.parseRemoveDomains('{"account":"a","count":3}');

		// Assert
		assert.deepEqual(got, { account: 'a', count: '', texts: {} });
	});

	test('rejects data without an account', () => {
		// Act
		const got = ['{', 'null', '{"account":""}', '{"account":1}', '{}'].map(archive.parseRemoveDomains);

		// Assert
		assert.deepEqual(got, [null, null, null, null, null]);
	});
});

describe('removeDomainsPath', () => {
	test('encodes the account id', () => {
		// Act
		const got = [archive.removeDomainsPath('ionos-old'), archive.removeDomainsPath('a/../b')];

		// Assert
		assert.deepEqual(got, ['api/accounts/ionos-old/domains/remove', 'api/accounts/a%2F..%2Fb/domains/remove']);
	});
});
