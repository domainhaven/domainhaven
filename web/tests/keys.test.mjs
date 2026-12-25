// Tests für die Felder mit Schlüssel (core-widgets.js): Link zum Kalender-Abo auf
// der Fristen-Seite und Schlüssel für Dashboards auf der Statistik-Seite
import { test, describe } from 'node:test';
import assert from 'node:assert/strict';
import core from '../assets/js/core-widgets.js';

const calendar = core.calendar;
const token = 'AbC-123_xyzAbC-123_xyzAbC-123_xyzAbC-123_x';

describe('parseCalendarTexts', () => {
	test('reads the texts', () => {
		assert.deepEqual(calendar.parseCalendarTexts('{"copy":"Copy link"}'), { copy: 'Copy link' });
	});

	test('falls back to no texts for invalid or non-object JSON', () => {
		assert.deepEqual(['{', 'null', '"text"', '42'].map(calendar.parseCalendarTexts), [{}, {}, {}, {}]);
	});
});

describe('calendarUrl', () => {
	test('resolves the path against the page, also below a sub-path', () => {
		// Arrange
		const data = { path: 'calendar.ics?token=' + token };

		// Act
		const root = calendar.calendarUrl(data, { origin: 'https://dh.portfolio.test', pathname: '/' });
		const sub = calendar.calendarUrl(data, { origin: 'https://example-net.test', pathname: '/domainhaven/' });

		// Assert
		assert.equal(root, 'https://dh.portfolio.test/calendar.ics?token=' + token);
		assert.equal(sub, 'https://example-net.test/domainhaven/calendar.ics?token=' + token);
	});

	test('rejects anything but the calendar path with a token', () => {
		const loc = { origin: 'https://dh.portfolio.test', pathname: '/' };
		const bad = [
			null,
			{},
			{ path: 1 },
			{ path: 'javascript:alert(1)' },
			{ path: '//evil.example/calendar.ics?token=' + token },
			{ path: 'https://evil.example/calendar.ics?token=' + token },
			{ path: 'calendar.ics?token=' },
			{ path: 'calendar.ics?token=a b' },
			{ path: 'calendar.ics?token=' + token + '&x=1' },
		];
		assert.deepEqual(
			bad.map((d) => calendar.calendarUrl(d, loc)),
			bad.map(() => null),
		);
	});
});

describe('webcalUrl', () => {
	test('swaps http and https for webcal', () => {
		assert.deepEqual(
			[calendar.webcalUrl('https://dh.portfolio.test/calendar.ics?token=x'), calendar.webcalUrl('http://localhost:8080/calendar.ics?token=x')],
			['webcal://dh.portfolio.test/calendar.ics?token=x', 'webcal://localhost:8080/calendar.ics?token=x'],
		);
	});
});

describe('summaryKey', () => {
	test('returns the key from GET /api/summary/key', () => {
		assert.equal(core.summary.summaryKey({ key: token }), token);
	});

	test('rejects anything but a base64url key', () => {
		const bad = [null, {}, { key: 1 }, { key: '' }, { key: 'a b' }, { key: token + '=' }, { key: '<img src=x>' }, { key: 'x'.repeat(129) }];
		assert.deepEqual(
			bad.map(core.summary.summaryKey),
			bad.map(() => null),
		);
	});
});

describe('noKeyYet', () => {
	test('is true only for the empty object of a GET without a key', () => {
		assert.equal(calendar.noKeyYet({}), true);
		const others = [null, undefined, [], 'x', 0, { path: 'calendar.ics?token=' + token }, { key: 'abc' }, { error: 'x' }];
		assert.deepEqual(
			others.map(calendar.noKeyYet),
			others.map(() => false),
		);
	});
});
