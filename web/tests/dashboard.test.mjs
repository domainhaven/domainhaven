// Tests für die Links des Dashboards auf der Übersicht: Die Gruppen
// "expired" und "within 30 days" führen auf die Fristen-Seite mit
// vorgewähltem Filter. render/dashboard.go schreibt die Links, core-list.js
// liest sie; dieser Test hält beide Seiten zusammen.
import { test, describe } from 'node:test';
import assert from 'node:assert/strict';
import core from '../assets/js/core-list.js';

const list = core.list;

const options = {
	account: ['inwx-main'],
	tld: ['de'],
	source: ['api'],
	price: ['yes', 'no'],
	show: [],
	sort: ['expiry'],
};

// So steht der Link im HTML; der Browser macht aus &amp; ein &.
function linkSearch(href) {
	return href.replace(/&amp;/g, '&');
}

// Zeile wie aus data-dh-* der Fristen-Seite
function row(index, name, status) {
	return list.rowData({ dhName: name, dhStatus: status, dhDays: '3' }, index);
}

describe('dashboard links', () => {
	const rows = [row(0, 'gone.example', 'expired'), row(1, 'soon.example', 'soon renew-off'), row(2, 'late.example', '')];

	test('the expired bucket filters the deadlines to expired domains', () => {
		// Arrange
		const search = linkSearch('?page=deadlines&amp;status=expired');

		// Act
		const state = list.readState(search, options);
		const shown = rows.filter((r) => list.matches(r, state, []));

		// Assert
		assert.deepEqual(state.status, ['expired']);
		assert.deepEqual(
			shown.map((r) => r.name),
			['gone.example'],
		);
	});

	test('the within-30-days bucket filters the deadlines to domains due soon', () => {
		// Arrange
		const search = linkSearch('?page=deadlines&amp;status=soon');

		// Act
		const state = list.readState(search, options);
		const shown = rows.filter((r) => list.matches(r, state, []));

		// Assert
		assert.deepEqual(state.status, ['soon']);
		assert.deepEqual(
			shown.map((r) => r.name),
			['soon.example'],
		);
	});

	test('the link keeps the page as the first parameter when the state is written back', () => {
		// Arrange
		const search = linkSearch('?page=deadlines&amp;status=soon');
		const state = list.readState(search, options);

		// Act
		const url = list.stateUrl(state, search, '');

		// Assert
		assert.equal(url, '?page=deadlines&status=soon');
	});
});
