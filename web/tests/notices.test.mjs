// Tests für die Hinweise in Kopfzeile und Übersicht (core-widgets.js)
import { test, describe } from 'node:test';
import assert from 'node:assert/strict';
import core from '../assets/js/core-widgets.js';

const notices = core.notices;

const texts = {
	count: '{n} notices',
	countOne: '1 notice',
	levelAlarm: 'needs a look',
	levelSoon: 'due soon',
	levelInfo: 'for your information',
};

describe('noticeLink', () => {
	test('keeps pages of the UI and https addresses', () => {
		// Act
		const got = ['?page=domain-example-com.test', '?page=account-inwx-main', 'https://github.com/domainhaven/domainhaven/releases/tag/v0.2.0'].map(
			notices.noticeLink,
		);

		// Assert
		assert.deepEqual(got, ['?page=domain-example-com.test', '?page=account-inwx-main', 'https://github.com/domainhaven/domainhaven/releases/tag/v0.2.0']);
	});

	test('drops everything else', () => {
		// Act
		const got = [undefined, 42, '', 'javascript:alert(1)', 'http://example-com.test/', '?page=../x', '?page=a b', '//evil.example/', 'not a url'].map(
			notices.noticeLink,
		);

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
				{
					id: 'sync:inwx-main:never',
					kind: 'sync',
					level: 'alarm',
					title: 'Sync failed: inwx-main',
					body: 'Could not fetch.',
					link: '?page=account-inwx-main',
				},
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
		assert.deepEqual(
			[0, 1, 3].map((n) => notices.noticeCount(texts, n)),
			['', '1 notice', '3 notices'],
		);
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

describe('dismissBody', () => {
	test('puts the ids into the request body', () => {
		assert.deepEqual(notices.dismissBody(['a', 'b']), { ids: ['a', 'b'] });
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

describe('leaveOutReminded', () => {
	test('leaves a domain with a reminder above 30 days out of All good', () => {
		// Arrange
		const reminder = { id: 'expiry:later.example:2027-02-24:60', level: 'soon' };
		const placed = notices.placeNotices([reminder], ['expiry:gone.example:']);

		// Act
		const good = notices.leaveOutReminded(['later.example', 'fine.example'], placed.before.concat(placed.after));

		// Assert
		assert.deepEqual(placed.after, [reminder]);
		assert.deepEqual(good, { hidden: [true, false], count: 1, next: 1, others: [] });
	});

	test('keeps domains for other notices and reports an empty line', () => {
		// Act
		const kept = notices.leaveOutReminded(['a.example'], [{ id: 'update:0.2.0' }]);
		const none = notices.leaveOutReminded(['a.example'], [{ id: 'expiry:a.example:2027-01-01:60' }]);

		// Assert
		assert.deepEqual(kept, { hidden: [false], count: 1, next: 0, others: [{ id: 'update:0.2.0' }] });
		assert.deepEqual(none, { hidden: [true], count: 0, next: -1, others: [] });
	});

	test('writes the count with its singular and plural text', () => {
		// Act and assert
		assert.equal(notices.countText('1 domain', '{n} domains', 1), '1 domain');
		assert.equal(notices.countText('1 domain', '{n} domains', 5), '5 domains');
	});
});

describe('summaryLine', () => {
	const summary = {
		domains: 0,
		fine: 3,
		accounts: 0,
		texts: {
			domains: { one: '1 domain needs a look.', other: '{n} domains need a look.' },
			fine: { one: '1 is fine.', other: '{n} are fine.' },
			accounts: { one: '1 account failed to sync.', other: '{n} accounts failed to sync.' },
			notices: { one: '1 notice needs a look.', other: '{n} notices need a look.' },
			allFine: 'All domains are fine.',
		},
	};

	test('says all is fine only for an empty list', () => {
		// Act and assert
		assert.deepEqual(notices.summaryLine(summary, 0, []), { alarm: '', rest: 'All domains are fine.' });
	});

	test('counts a domain with a reminder row and takes it from the fine ones', () => {
		// Act and assert
		assert.deepEqual(notices.summaryLine(summary, 1, []), { alarm: '1 domain needs a look.', rest: '2 are fine.' });
		assert.deepEqual(notices.summaryLine({ ...summary, domains: 2 }, 2, []), { alarm: '4 domains need a look.', rest: '1 is fine.' });
	});

	test('names failed accounts instead of saying all is fine', () => {
		// Act and assert
		assert.deepEqual(notices.summaryLine({ ...summary, accounts: 1 }, 0, []), { alarm: '1 account failed to sync.', rest: '' });
	});

	test('names other rows, in alarm colour only if one needs action', () => {
		// Act and assert
		assert.deepEqual(notices.summaryLine(summary, 0, [{ level: 'info' }]), { alarm: '', rest: '1 notice needs a look.' });
		assert.deepEqual(notices.summaryLine(summary, 0, [{ level: 'info' }, { level: 'alarm' }]), { alarm: '2 notices need a look.', rest: '' });
	});

	test('reads the data of the page and rejects anything else', () => {
		// Act and assert
		assert.deepEqual(notices.parseSummary(JSON.stringify(summary)), summary);
		for (const bad of [null, '', 'x', '1', '{}']) {
			assert.equal(notices.parseSummary(bad), null, String(bad));
		}
	});
});
