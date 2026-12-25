// Tests für die Hinweise in Kopfzeile und Übersicht (core.js)
import { test, describe } from 'node:test';
import assert from 'node:assert/strict';
import core from '../assets/js/core.js';

const notices = core.notices;

const texts = {
	count: '{n} notices',
	countOne: '1 notice',
	levelAlarm: 'needs a look',
	levelSoon: 'due soon',
	levelInfo: 'for your information',
	failed: 'Not dismissed (status {status}).',
};

describe('noticeLink', () => {
	test('keeps pages of the UI and https addresses', () => {
		// Act
		const got = ['?page=domain-example-com.test', '?page=account-inwx-main', 'https://github.com/domainhaven/domainhaven/releases/tag/v0.2.0'].map(notices.noticeLink);

		// Assert
		assert.deepEqual(got, ['?page=domain-example-com.test', '?page=account-inwx-main', 'https://github.com/domainhaven/domainhaven/releases/tag/v0.2.0']);
	});

	test('drops everything else', () => {
		// Act
		const got = [undefined, 42, '', 'javascript:alert(1)', 'http://example-com.test/', '?page=../x', '?page=a b', '//evil.example/', 'not a url'].map(notices.noticeLink);

		// Assert
		assert.deepEqual(got, ['', '', '', '', '', '', '', '', '']);
	});
});

describe('isExternalLink', () => {
	test('is true only for https addresses', () => {
		assert.deepEqual([notices.isExternalLink('https://github.com/'), notices.isExternalLink('?page=stats')], [true, false]);
	});
});

describe('parseNotices', () => {
	test('reads notices and texts and cleans links and levels', () => {
		// Arrange
		const data = {
			notices: [
				{ id: 'sync:inwx-main:never', kind: 'sync', level: 'alarm', title: 'Sync failed: inwx-main', body: 'Could not fetch.', link: '?page=account-inwx-main' },
				{ id: 'update:0.2.0', level: 'odd', title: 'DomainHaven 0.2.0 is available', link: 'javascript:alert(1)' },
				{ id: 'x', level: 'constructor', title: 'Proto level', body: 7 },
			],
			texts,
		};

		// Act
		const got = notices.parseNotices(data);

		// Assert
		assert.deepEqual(got, {
			notices: [
				{ id: 'sync:inwx-main:never', level: 'alarm', title: 'Sync failed: inwx-main', body: 'Could not fetch.', link: '?page=account-inwx-main' },
				{ id: 'update:0.2.0', level: 'info', title: 'DomainHaven 0.2.0 is available', body: '', link: '' },
				{ id: 'x', level: 'info', title: 'Proto level', body: '', link: '' },
			],
			texts,
		});
	});

	test('skips entries without id or title and tolerates missing texts', () => {
		// Act
		const got = notices.parseNotices({ notices: [null, { id: '', title: 'a' }, { id: 'a', title: '' }, { id: 1, title: 'b' }, { id: 'c' }], texts: 'x' });

		// Assert
		assert.deepEqual(got, { notices: [], texts: {} });
	});

	test('rejects answers of the wrong shape', () => {
		// Act
		const got = [null, 'x', {}, { notices: 'no' }].map(notices.parseNotices);

		// Assert
		assert.deepEqual(got, [null, null, null, null]);
	});
});

describe('noticeMark and noticeRowClass', () => {
	test('give each level a glyph and a word, colour only where action is needed', () => {
		// Act
		const marks = ['alarm', 'soon', 'info', 'toString'].map((l) => notices.noticeMark(texts, l));
		const classes = ['alarm', 'soon', 'info', 'toString'].map(notices.noticeRowClass);

		// Assert
		assert.deepEqual(marks, [
			{ role: 'problem', glyph: '✕', text: 'needs a look' },
			{ role: 'soon', glyph: '▲', text: 'due soon' },
			{ role: 'info', glyph: 'i', text: 'for your information' },
			{ role: 'info', glyph: 'i', text: 'for your information' },
		]);
		assert.deepEqual(classes, ['dh-row dh-row-problem dh-notice', 'dh-row dh-row-soon dh-notice', 'dh-row dh-notice', 'dh-row dh-notice']);
	});
});

describe('noticeCount', () => {
	test('is empty without notices and counts one or more', () => {
		assert.deepEqual([0, 1, 3].map((n) => notices.noticeCount(texts, n)), ['', '1 notice', '3 notices']);
	});
});

describe('noticesNeedAction', () => {
	test('is true when any notice is not just information', () => {
		// Act
		const got = [[], [{ level: 'info' }], [{ level: 'info' }, { level: 'soon' }]].map(notices.noticesNeedAction);

		// Assert
		assert.deepEqual(got, [false, false, true]);
	});
});

describe('dismissBody and noticeError', () => {
	test('send the ids as JSON', () => {
		assert.equal(notices.dismissBody(['a', 'b']), '{"ids":["a","b"]}');
	});

	test('show the error of the server, or the status', () => {
		// Act
		const got = [
			notices.noticeError(texts, { status: 404, data: { error: 'no such notice; reload the page' } }),
			notices.noticeError(texts, { status: 500, data: {} }),
			notices.noticeError(texts, { status: 502 }),
		];

		// Assert
		assert.deepEqual(got, ['no such notice; reload the page', 'Not dismissed (status 500).', 'Not dismissed (status 502).']);
	});
});

describe('placeNotices', () => {
	test('puts each notice on the first free row its id starts with', () => {
		// Arrange
		const keys = ['sync:inwx-main:', 'expiry:gone.example:', 'expiry:gone.example:', 'expiry:soon.example:', ''];
		const list = [
			{ id: 'expiry:gone.example:2026-11-20:expired', level: 'alarm' },
			{ id: 'sync:inwx-main:never', level: 'alarm' },
			{ id: 'expiry:gone.example:2026-11-21:expired', level: 'alarm' },
		];

		// Act
		const placed = notices.placeNotices(list, keys);

		// Assert
		assert.deepEqual(placed.matched, [list[1], list[0], list[2], null, null]);
		assert.deepEqual(placed.before, []);
		assert.deepEqual(placed.after, []);
	});

	test('lists notices without a row first when they need action, else last', () => {
		// Arrange
		const list = [
			{ id: 'update:0.2.0', level: 'info' },
			{ id: 'security:GHSA-aaaa-bbbb-cccc', level: 'alarm' },
			{ id: 'expiry:later.example:2027-02-24:60', level: 'soon' },
			{ id: 'sync:inwx-mainly:never', level: 'alarm' },
		];

		// Act
		const placed = notices.placeNotices(list, ['sync:inwx-main:']);

		// Assert
		assert.deepEqual(placed.matched, [null]);
		assert.deepEqual(placed.before, [list[1], list[3]]);
		assert.deepEqual(placed.after, [list[0], list[2]]);
	});
});
