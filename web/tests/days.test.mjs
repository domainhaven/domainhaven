// Tests für die Tage bis zum Ablauf in Listen und Detailseite (core-widgets.js)
import { test, describe } from 'node:test';
import assert from 'node:assert/strict';
import core from '../assets/js/core-widgets.js';

const days = core.days;

const texts = { one: '1 day', other: '{n} days', expired: 'expired {days} ago', soon: '{days}', left: '{days} left', soonDays: 30, comingDays: 90 };
const now = Date.parse('2026-11-28T09:00:00Z');

describe('parseDaysTexts', () => {
	test('reads texts and limits', () => {
		assert.deepEqual(days.parseDaysTexts(JSON.stringify(texts)), texts);
	});

	test('rejects invalid JSON and data without both limits', () => {
		// Act
		const got = ['{', 'null', '{}', '{"soonDays":30}', '{"soonDays":"30","comingDays":90}'].map(days.parseDaysTexts);

		// Assert
		assert.deepEqual(got, [null, null, null, null, null]);
	});
});

describe('daysUntil', () => {
	test('counts a started day as a whole one, like the server', () => {
		// Act
		const got = [
			'2026-11-28T09:00:00Z',
			'2026-11-28T09:00:01Z',
			'2026-11-29T09:00:00Z',
			'2026-11-29T09:00:01Z',
			'2027-11-28T09:00:00Z',
			'2026-11-28T08:59:59Z',
			'2026-11-27T09:00:00Z',
			'2026-11-27T08:59:59Z',
		].map((until) => days.daysUntil(until, now));

		// Assert
		assert.deepEqual(got, [0, 1, 1, 2, 365, 0, -1, -1]);
	});

	test('reads a time with an offset as the same instant', () => {
		assert.equal(days.daysUntil('2026-11-30T11:00:00+02:00', now), 2);
	});

	test('is null without a valid time', () => {
		assert.deepEqual([days.daysUntil('', now), days.daysUntil('soon', now), days.daysUntil(null, now)], [null, null, null]);
	});
});

describe('daysView in a list', () => {
	test('marks what needs action and keeps the calm groups plain', () => {
		// Act
		const got = [-3, -1, 0, 1, 30, 31, 90, 91].map((n) => days.daysView(texts, n));

		// Assert
		const expired = { state: 'expired', role: 'problem', glyph: '✕', className: 'dh-days dh-days-expired dh-mark dh-mark-problem' };
		const imminent = { state: 'soon', role: 'soon', glyph: '▲', className: 'dh-days dh-days-imminent dh-mark dh-mark-soon' };
		const coming = { state: 'later', role: '', glyph: '', className: 'dh-days dh-days-coming' };
		const later = { state: 'later', role: '', glyph: '', className: 'dh-days dh-days-later' };
		assert.deepEqual(got, [
			{ ...expired, text: 'expired 3 days ago' },
			{ ...expired, text: 'expired 1 day ago' },
			{ ...imminent, text: '0 days' },
			{ ...imminent, text: '1 day' },
			{ ...imminent, text: '30 days' },
			{ ...coming, text: '31 days' },
			{ ...coming, text: '90 days' },
			{ ...later, text: '91 days' },
		]);
	});

	test('shows an archived domain without mark, colour or group but keeps its state', () => {
		// Act
		const got = [-3, 5, 200].map((n) => days.daysView(texts, n, { plain: true }));

		// Assert
		assert.deepEqual(got, [
			{ state: 'expired', role: '', glyph: '', className: 'dh-days', text: 'expired 3 days ago' },
			{ state: 'soon', role: '', glyph: '', className: 'dh-days', text: '5 days' },
			{ state: 'later', role: '', glyph: '', className: 'dh-days', text: '200 days' },
		]);
	});
});

describe('daysView on a detail page', () => {
	test('keeps the marks for expired and due soon and writes calm values out', () => {
		// Act
		const got = [-3, 10, 31, 365].map((n) => days.daysView(texts, n, { left: true }));

		// Assert
		assert.deepEqual(got, [
			{ state: 'expired', role: 'problem', glyph: '✕', className: 'dh-days dh-days-expired dh-mark dh-mark-problem', text: 'expired 3 days ago' },
			{ state: 'soon', role: 'soon', glyph: '▲', className: 'dh-days dh-days-imminent dh-mark dh-mark-soon', text: '10 days' },
			{ state: 'later', role: '', glyph: '', className: 'dh-mono', text: '31 days left' },
			{ state: 'later', role: '', glyph: '', className: 'dh-mono', text: '365 days left' },
		]);
	});

	test('shows an archived domain as plain text', () => {
		// Act
		const got = [-3, 10].map((n) => days.daysView(texts, n, { left: true, plain: true }));

		// Assert
		assert.deepEqual(got, [
			{ state: 'expired', role: '', glyph: '', className: '', text: 'expired 3 days ago' },
			{ state: 'soon', role: '', glyph: '', className: 'dh-mono', text: '10 days left' },
		]);
	});
});

describe('daysStatus', () => {
	test('puts expired and due soon before the other findings of a row', () => {
		// Act
		const got = [
			days.daysStatus('unlocked renew-off', 'soon'),
			days.daysStatus('', 'expired'),
			days.daysStatus(null, 'soon'),
			days.daysStatus('unlocked', 'later'),
			days.daysStatus(null, 'later'),
		];

		// Assert
		assert.deepEqual(got, ['soon unlocked renew-off', 'expired', 'soon', 'unlocked', '']);
	});

	test('replaces a state that is already there', () => {
		assert.deepEqual([days.daysStatus('soon unlocked', 'expired'), days.daysStatus('expired', 'later')], ['expired unlocked', '']);
	});
});
