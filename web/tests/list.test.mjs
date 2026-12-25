// Tests für Suche, Filter, Sortierung und URL-Zustand der Domainliste (core-list.js)
import { test, describe } from 'node:test';
import assert from 'node:assert/strict';
import core from '../assets/js/core-list.js';

const list = core.list;

// Zeile wie aus data-dh-* einer generierten Seite
function row(index, data) {
	return list.rowData(data, index);
}

const options = {
	account: ['inwx-main', 'ionos-main'],
	tld: ['de', 'com'],
	source: ['api', 'manual'],
	price: ['yes', 'no'],
	show: ['archived'],
	sort: ['name', 'expiry', 'price'],
};

function state(changes) {
	return Object.assign(list.emptyState(), changes);
}

function names(rows) {
	return rows.map((r) => r.name);
}

describe('number', () => {
	test('reads a finite number', () => {
		assert.equal(list.number('-3.5'), -3.5);
	});

	test('returns null for a missing, empty or non-numeric value', () => {
		assert.deepEqual([list.number(undefined), list.number(''), list.number('soon'), list.number('Infinity')], [null, null, null, null]);
	});
});

describe('fold', () => {
	test('lowers case and treats a missing value as empty', () => {
		assert.deepEqual([list.fold('Bücher.TEST'), list.fold(undefined)], ['bücher.test', '']);
	});
});

describe('readState', () => {
	test('reads every known value from the address', () => {
		// Arrange
		const search = '?page=domains&q=shop&account=inwx-main&tld=de&source=api&price=no&show=archived&status=soon,expired&sort=expiry&order=desc&view=compact';

		// Act
		const got = list.readState(search, options);

		// Assert
		assert.deepEqual(got, {
			q: 'shop',
			account: 'inwx-main',
			tld: 'de',
			source: 'api',
			price: 'no',
			show: 'archived',
			status: ['soon', 'expired'],
			sort: 'expiry',
			order: 'desc',
			view: 'compact',
		});
	});

	test('ignores values the table does not offer', () => {
		// Arrange
		const search = '?account=other&tld=xyz&source=csv&price=maybe&show=all&status=bogus&sort=registrar&order=desc&view=tiles';

		// Act
		const got = list.readState(search, options);

		// Assert
		assert.deepEqual(got, list.emptyState());
	});

	test('drops repeated status values and keeps the first order', () => {
		// Act
		const got = list.readState('?status=expired,soon,expired', options);

		// Assert
		assert.deepEqual(got.status, ['expired', 'soon']);
	});

	test('sorts ascending unless the order is desc', () => {
		// Act
		const got = list.readState('?sort=name&order=up', options);

		// Assert
		assert.deepEqual([got.sort, got.order], ['name', 'asc']);
	});

	test('cuts a long search to the maximum length', () => {
		// Arrange
		const search = '?q=' + 'a'.repeat(list.MAX_QUERY + 50);

		// Act
		const got = list.readState(search, options);

		// Assert
		assert.equal(got.q.length, list.MAX_QUERY);
	});
});

describe('stateUrl', () => {
	test('keeps page first, writes set values and keeps commas readable', () => {
		// Arrange
		const s = state({ q: '  shop  ', tld: 'de', status: ['soon', 'expired'], sort: 'expiry', order: 'desc' });

		// Act
		const url = list.stateUrl(s, '?tld=com&page=deadlines&x=1', '#list');

		// Assert
		assert.equal(url, '?page=deadlines&q=shop&tld=de&status=soon,expired&sort=expiry&order=desc#list');
	});

	test('writes only the page for an empty state and leaves out ascending order', () => {
		// Act
		const empty = list.stateUrl(list.emptyState(), '', '');
		const ascending = list.stateUrl(state({ q: '   ', sort: 'name' }), '?page=domains', '');

		// Assert
		assert.deepEqual([empty, ascending], ['?page=', '?page=domains&sort=name']);
	});

	test('round-trips through readState', () => {
		// Arrange
		const s = state({
			q: 'a b',
			account: 'ionos-main',
			source: 'manual',
			price: 'yes',
			show: 'archived',
			status: ['unlocked'],
			sort: 'price',
			order: 'desc',
			view: 'compact',
		});

		// Act
		const got = list.readState(list.stateUrl(s, '?page=domains', ''), options);

		// Assert
		assert.deepEqual(got, s);
	});
});

describe('rowData', () => {
	test('reads all values and builds a folded search text', () => {
		// Arrange
		const data = {
			dhName: 'xn--bcher-kva.test',
			dhDisplay: 'Bücher.test',
			dhAccount: 'inwx-main',
			dhAccountName: 'INWX (shop)',
			dhRegistrar: 'INWX',
			dhTld: 'de',
			dhSource: 'api',
			dhStatus: 'soon  unlocked',
			dhDays: '12',
			dhPrice: '9.5',
			dhCurrency: 'EUR',
			dhNotes: 'Shop',
			dhArchived: 'yes',
		};

		// Act
		const got = row(3, data);

		// Assert
		assert.deepEqual(got, {
			index: 3,
			name: 'xn--bcher-kva.test',
			display: 'Bücher.test',
			account: 'inwx-main',
			accountName: 'INWX (shop)',
			registrar: 'INWX',
			accountLabel: 'INWX (shop)',
			tld: 'de',
			source: 'api',
			status: ['soon', 'unlocked'],
			days: 12,
			price: 9.5,
			currency: 'EUR',
			notes: 'Shop',
			archived: true,
			haystack: 'xn--bcher-kva.test\nbücher.test\ninwx-main\ninwx (shop)\ninwx\nshop',
		});
	});

	test('falls back to the name and account id and empty values', () => {
		// Act
		const got = row(0, { dhName: 'example-com.test', dhAccount: 'manual' });

		// Assert
		assert.deepEqual(got, {
			index: 0,
			name: 'example-com.test',
			display: 'example-com.test',
			account: 'manual',
			accountName: 'manual',
			registrar: '',
			accountLabel: 'manual',
			tld: '',
			source: '',
			status: [],
			days: null,
			price: null,
			currency: '',
			notes: '',
			archived: false,
			haystack: 'example-com.test\nexample-com.test\nmanual\nmanual\n\n',
		});
	});

	test('reads a row without data attributes as empty', () => {
		// Act
		const got = row(1, {});

		// Assert
		assert.deepEqual([got.name, got.display, got.accountName], ['', '', '']);
	});
});

describe('searchWords', () => {
	test('splits on white space, lowers case and drops empty words', () => {
		assert.deepEqual(list.searchWords('  Shop   DE '), ['shop', 'de']);
	});
});

describe('matches', () => {
	const shop = row(0, {
		dhName: 'shop.test',
		dhAccount: 'inwx-main',
		dhAccountName: 'INWX',
		dhTld: 'de',
		dhSource: 'api',
		dhStatus: 'soon unlocked',
		dhPrice: '10',
		dhNotes: 'Online shop',
	});
	const blog = row(1, { dhName: 'blog.example', dhAccount: 'manual', dhTld: 'com', dhSource: 'manual' });

	test('shows every row without search or filter', () => {
		assert.equal(list.matches(blog, list.emptyState(), []), true);
	});

	test('needs every search word somewhere in the row', () => {
		// Act
		const both = list.matches(shop, list.emptyState(), ['online', 'inwx']);
		const oneMissing = list.matches(shop, list.emptyState(), ['online', 'blog']);

		// Assert
		assert.deepEqual([both, oneMissing], [true, false]);
	});

	test('filters by account, TLD and source', () => {
		// Act
		const got = [
			list.matches(shop, state({ account: 'inwx-main' }), []),
			list.matches(blog, state({ account: 'inwx-main' }), []),
			list.matches(shop, state({ tld: 'com' }), []),
			list.matches(shop, state({ source: 'manual' }), []),
			list.matches(blog, state({ account: 'manual', tld: 'com', source: 'manual' }), []),
		];

		// Assert
		assert.deepEqual(got, [true, false, false, false, true]);
	});

	test('filters by known and unknown price', () => {
		// Act
		const got = [
			list.matches(shop, state({ price: 'yes' }), []),
			list.matches(blog, state({ price: 'yes' }), []),
			list.matches(shop, state({ price: 'no' }), []),
			list.matches(blog, state({ price: 'no' }), []),
		];

		// Assert
		assert.deepEqual(got, [true, false, false, true]);
	});

	test('shows a row with at least one of the chosen findings', () => {
		// Act
		const got = [
			list.matches(shop, state({ status: ['expired', 'unlocked'] }), []),
			list.matches(shop, state({ status: ['expired'] }), []),
			list.matches(blog, state({ status: ['soon'] }), []),
		];

		// Assert
		assert.deepEqual(got, [true, false, false]);
	});
});

describe('isFiltered', () => {
	test('is false for an empty state, blank search and sorting alone', () => {
		assert.equal(list.isFiltered(state({ q: '  ', sort: 'name', order: 'desc' })), false);
	});

	test('is true for any search, filter or finding', () => {
		// Act
		const got = [
			state({ q: 'x' }),
			state({ account: 'a' }),
			state({ tld: 'de' }),
			state({ source: 'api' }),
			state({ price: 'no' }),
			state({ status: ['soon'] }),
			state({ show: 'archived' }),
		].map(list.isFiltered);

		// Assert
		assert.deepEqual(got, [true, true, true, true, true, true, true]);
	});
});

describe('compareText', () => {
	test('ignores case and accents and compares numbers by value', () => {
		assert.deepEqual([list.compareText('Shop', 'shop'), list.compareText('é', 'e'), Math.sign(list.compareText('a2', 'a10'))], [0, 0, -1]);
	});
});

describe('sorting', () => {
	const rows = [
		row(0, { dhName: 'b.test', dhAccount: 'inwx-main', dhAccountName: 'INWX', dhDays: '30', dhPrice: '12', dhCurrency: 'EUR' }),
		row(1, { dhName: 'a.test', dhAccount: 'ionos-main', dhAccountName: 'IONOS', dhDays: '-2', dhPrice: '8', dhCurrency: 'EUR' }),
		row(2, { dhName: 'c.example', dhDays: '5', dhPrice: '20', dhCurrency: 'CHF' }),
		row(3, { dhName: 'd.invalid', dhAccount: 'inwx-main', dhAccountName: 'INWX' }),
		row(4, { dhName: 'e.invalid' }),
	];

	test('keeps the page order without a sort key', () => {
		// Act
		const got = list.orderRows(rows, list.emptyState());

		// Assert
		assert.deepEqual(names(got), ['b.test', 'a.test', 'c.example', 'd.invalid', 'e.invalid']);
		assert.notEqual(got, rows);
	});

	test('sorts by name both ways', () => {
		// Act
		const asc = list.orderRows(rows, state({ sort: 'name' }));
		const desc = list.orderRows(rows, state({ sort: 'name', order: 'desc' }));

		// Assert
		assert.deepEqual(
			[names(asc), names(desc)],
			[
				['a.test', 'b.test', 'c.example', 'd.invalid', 'e.invalid'],
				['e.invalid', 'd.invalid', 'c.example', 'b.test', 'a.test'],
			],
		);
	});

	test('sorts by days with missing values last in both directions', () => {
		// Act
		const asc = list.orderRows(rows, state({ sort: 'days' }));
		const desc = list.orderRows(rows, state({ sort: 'expiry', order: 'desc' }));

		// Assert
		assert.deepEqual(
			[names(asc), names(desc)],
			[
				['a.test', 'c.example', 'b.test', 'd.invalid', 'e.invalid'],
				['b.test', 'c.example', 'a.test', 'd.invalid', 'e.invalid'],
			],
		);
	});

	test('puts missing values last whichever row comes first', () => {
		// Arrange: jede Kombination fehlender Werte, damit kein Zweig von der
		// Vergleichsreihenfolge des Sortieralgorithmus der Engine abhängt
		const present = row(0, { dhName: 'p.test', dhDays: '1' });
		const missing = row(1, { dhName: 'm.test' });
		const alsoMissing = row(2, { dhName: 'n.test' });

		// Act
		const got = [
			[present, missing],
			[missing, present],
			[alsoMissing, missing],
		].map((pair) => names(list.orderRows(pair, state({ sort: 'days' }))));

		// Assert
		assert.deepEqual(got, [
			['p.test', 'm.test'],
			['p.test', 'm.test'],
			['m.test', 'n.test'],
		]);
	});

	test('sorts by account name, then by domain, without account last', () => {
		// Act
		const got = list.orderRows(rows, state({ sort: 'account' }));

		// Assert
		assert.deepEqual(names(got), ['b.test', 'd.invalid', 'a.test', 'c.example', 'e.invalid']);
	});

	test('sorts prices by currency first, then by amount', () => {
		// Act
		const got = list.orderRows(rows, state({ sort: 'price' }));

		// Assert
		assert.deepEqual(names(got), ['c.example', 'a.test', 'b.test', 'd.invalid', 'e.invalid']);
	});

	test('keeps the page order for equal values', () => {
		// Arrange
		const same = [row(0, { dhName: 'x.test', dhDays: '1' }), row(1, { dhName: 'y.test', dhDays: '1' })];

		// Act
		const got = list.orderRows(same, state({ sort: 'days', order: 'desc' }));

		// Assert
		assert.deepEqual(names(got), ['x.test', 'y.test']);
	});
});

describe('orderKey', () => {
	test('changes with the sort column and direction only', () => {
		// Act
		const got = [
			list.orderKey(list.emptyState()),
			list.orderKey(state({ sort: 'name' })),
			list.orderKey(state({ sort: 'name', order: 'desc' })),
			list.orderKey(state({ sort: 'name', q: 'shop', tld: 'de', status: ['soon'], view: 'compact' })),
		];

		// Assert
		assert.deepEqual(got, ['', 'name asc', 'name desc', 'name asc']);
	});

	test('the order does not depend on search and filters', () => {
		// Arrange
		const rows = [row(0, { dhName: 'b.test', dhDays: '2' }), row(1, { dhName: 'a.test', dhDays: '1' })];

		// Act
		const got = [{ sort: 'name' }, { sort: 'name', q: 'b', tld: 'test', status: ['soon'] }].map((changes) => names(list.orderRows(rows, state(changes))));

		// Assert
		assert.deepEqual(got, [
			['a.test', 'b.test'],
			['a.test', 'b.test'],
		]);
	});
});

describe('filterDelay', () => {
	test('filters short lists at once and long lists after a pause', () => {
		assert.deepEqual([list.filterDelay(0), list.filterDelay(200), list.filterDelay(201)], [0, 0, 150]);
	});
});

describe('revealer', () => {
	// Zeitplan von Hand: jeder Aufruf von flush führt ein Bild aus
	function frames() {
		const queue = new Map();
		let next = 0;
		return {
			schedule(fn) {
				next++;
				queue.set(next, fn);
				return next;
			},
			unschedule(id) {
				queue.delete(id);
			},
			flush() {
				const [id, fn] = queue.entries().next().value;
				queue.delete(id);
				fn();
			},
			get size() {
				return queue.size;
			},
		};
	}

	test('shows the first chunk at once and the rest one chunk per frame, in order', () => {
		// Arrange
		const f = frames();
		const shown = [];
		const reveal = list.revealer(f.schedule, f.unschedule, 2);

		// Act
		reveal.run([1, 2, 3, 4, 5], (n) => shown.push(n));
		const first = shown.slice();
		f.flush();
		const second = shown.slice();
		f.flush();

		// Assert
		assert.deepEqual(first, [1, 2]);
		assert.deepEqual(second, [1, 2, 3, 4]);
		assert.deepEqual(shown, [1, 2, 3, 4, 5]);
		assert.equal(f.size, 0);
		assert.equal(reveal.pending(), 0);
	});

	test('schedules nothing when everything fits in the first chunk', () => {
		const f = frames();
		const shown = [];
		list.revealer(f.schedule, f.unschedule, 100).run([1, 2], (n) => shown.push(n));
		assert.deepEqual([shown, f.size], [[1, 2], 0]);
	});

	test('a new run drops the chunks of the previous one', () => {
		// Arrange
		const f = frames();
		const shown = [];
		const reveal = list.revealer(f.schedule, f.unschedule, 1);
		reveal.run(['a', 'b', 'c'], (n) => shown.push(n));

		// Act
		reveal.run(['x', 'y'], (n) => shown.push(n));
		f.flush();

		// Assert
		assert.deepEqual(shown, ['a', 'x', 'y']);
		assert.equal(f.size, 0);
	});

	test('cancel drops pending chunks, and a second cancel does nothing', () => {
		// Arrange
		const f = frames();
		const shown = [];
		const reveal = list.revealer(f.schedule, f.unschedule, 1);
		reveal.run([1, 2, 3], (n) => shown.push(n));

		// Act
		reveal.cancel();
		reveal.cancel();

		// Assert
		assert.deepEqual([shown, f.size, reveal.pending()], [[1], 0, 0]);
	});

	test('does not change the list it is given', () => {
		const items = [1, 2, 3];
		list.revealer(frames().schedule, () => {}, 1).run(items, () => {});
		assert.deepEqual(items, [1, 2, 3]);
	});

	test('the default chunk keeps a frame short', () => {
		assert.equal(list.REVEAL_CHUNK, 100);
	});
});

describe('nextSort', () => {
	test('starts ascending on a new column', () => {
		assert.deepEqual(list.nextSort(state({ sort: 'name', order: 'desc' }), 'price'), { sort: 'price', order: 'asc' });
	});

	test('flips the order on the active column', () => {
		// Act
		const toDesc = list.nextSort(state({ sort: 'name', order: 'asc' }), 'name');
		const toAsc = list.nextSort(state({ sort: 'name', order: 'desc' }), 'name');

		// Assert
		assert.deepEqual([toDesc.order, toAsc.order], ['desc', 'asc']);
	});
});

describe('clearedState', () => {
	test('drops search and filters but keeps the sorting', () => {
		// Arrange
		const s = state({ q: 'x', account: 'a', tld: 'de', source: 'api', price: 'yes', status: ['soon'], sort: 'price', order: 'desc' });

		// Act
		const got = list.clearedState(s);

		// Assert
		assert.deepEqual(got, state({ sort: 'price', order: 'desc' }));
	});
});

describe('sortMark', () => {
	test('marks only the active column with its direction', () => {
		// Act
		const got = [
			list.sortMark(state({ sort: 'name' }), 'price'),
			list.sortMark(state({ sort: 'name' }), 'name'),
			list.sortMark(state({ sort: 'name', order: 'desc' }), 'name'),
		];

		// Assert
		assert.deepEqual(got, [
			{ ariaSort: null, arrow: '↕' },
			{ ariaSort: 'ascending', arrow: '↑' },
			{ ariaSort: 'descending', arrow: '↓' },
		]);
	});
});

describe('countText', () => {
	const texts = { count: '{n} of {total} domains', countOne: '{n} of {total} domain' };

	test('uses the singular text for a table with one domain', () => {
		assert.equal(list.countText(texts, 0, 1), '0 of 1 domain');
	});

	test('uses the plural text otherwise', () => {
		assert.equal(list.countText(texts, 1, 3), '1 of 3 domains');
	});
});

describe('filterOptions', () => {
	test('offers each value once, sorted by label, and only sources that occur', () => {
		// Arrange
		const rows = [
			row(0, { dhAccount: 'ionos-main', dhAccountName: 'IONOS', dhTld: 'de', dhSource: 'manual-rdap' }),
			row(1, { dhAccount: 'inwx-main', dhAccountName: 'INWX', dhTld: 'com', dhSource: 'api' }),
			row(2, { dhAccount: 'inwx-main', dhAccountName: 'INWX', dhTld: 'de', dhSource: 'api' }),
			row(3, {}),
		];
		const texts = { sources: { api: 'Registrar API' }, priceKnown: 'Known', priceUnknown: 'Unknown' };

		// Act
		const got = list.filterOptions(rows, texts);

		// Assert
		assert.deepEqual(got, {
			account: [
				{ value: 'inwx-main', label: 'INWX' },
				{ value: 'ionos-main', label: 'IONOS' },
			],
			tld: [
				{ value: 'com', label: '.com' },
				{ value: 'de', label: '.de' },
			],
			source: [
				{ value: 'api', label: 'Registrar API' },
				{ value: 'manual-rdap', label: 'manual-rdap' },
			],
			price: [
				{ value: 'yes', label: 'Known' },
				{ value: 'no', label: 'Unknown' },
			],
			show: [],
		});
	});

	test('works without source texts', () => {
		// Act
		const got = list.filterOptions([row(0, { dhSource: 'manual' })], {});

		// Assert
		assert.deepEqual(got.source, [{ value: 'manual', label: 'manual' }]);
	});
});

describe('uniqueOptions', () => {
	test('uses the value as label when the label is empty', () => {
		// Arrange
		const rows = [{ id: 'x', name: '' }];

		// Act
		const got = list.uniqueOptions(rows, 'id', 'name');

		// Assert
		assert.deepEqual(got, [{ value: 'x', label: 'x' }]);
	});
});

describe('isSearchShortcut', () => {
	const page = { tagName: 'BODY', isContentEditable: false };

	test('reacts to a plain slash outside of fields', () => {
		// Act
		const onPage = list.isSearchShortcut({ key: '/', target: page });
		const noTarget = list.isSearchShortcut({ key: '/', target: null });

		// Assert
		assert.deepEqual([onPage, noTarget], [true, true]);
	});

	test('ignores other keys, modifiers and handled events', () => {
		// Act
		const got = [
			{ key: 'a', target: page },
			{ key: '/', ctrlKey: true, target: page },
			{ key: '/', metaKey: true, target: page },
			{ key: '/', altKey: true, target: page },
			{ key: '/', defaultPrevented: true, target: page },
		].map(list.isSearchShortcut);

		// Assert
		assert.deepEqual(got, [false, false, false, false, false]);
	});

	test('leaves typing in fields and editable content alone', () => {
		// Act
		const got = [{ tagName: 'INPUT' }, { tagName: 'TEXTAREA' }, { tagName: 'SELECT' }, { tagName: 'DIV', isContentEditable: true }].map((target) =>
			list.isSearchShortcut({ key: '/', target }),
		);

		// Assert
		assert.deepEqual(got, [false, false, false, false]);
	});
});

describe('archived domains', () => {
	const active = row(0, { dhName: 'shop.test', dhSource: 'api' });
	const archived = row(1, { dhName: 'old.test', dhSource: 'api', dhArchived: 'yes' });

	test('shows archived rows only in the archived view and the others only in the default view', () => {
		// Act
		const got = [
			list.matches(active, list.emptyState(), []),
			list.matches(archived, list.emptyState(), []),
			list.matches(active, state({ show: 'archived' }), []),
			list.matches(archived, state({ show: 'archived' }), []),
		];

		// Assert
		assert.deepEqual(got, [true, false, false, true]);
	});

	test('combines the archived view with search and filters', () => {
		// Act
		const got = [list.matches(archived, state({ show: 'archived', source: 'api' }), ['old']), list.matches(archived, state({ show: 'archived' }), ['shop'])];

		// Assert
		assert.deepEqual(got, [true, false]);
	});

	test('counts the rows of the current view as the total', () => {
		// Arrange
		const rows = [active, archived, row(2, { dhName: 'blog.test' })];

		// Act
		const got = [list.viewTotal(rows, list.emptyState()), list.viewTotal(rows, state({ show: 'archived' }))];

		// Assert
		assert.deepEqual(got, [2, 1]);
	});

	test('offers the archived view only when a row is archived', () => {
		// Arrange
		const texts = { showArchived: 'archived domains' };

		// Act
		const withArchived = list.filterOptions([active, archived], texts).show;
		const without = list.filterOptions([active], texts).show;

		// Assert
		assert.deepEqual([withArchived, without], [[{ value: 'archived', label: 'archived domains' }], []]);
	});

	test('reads the archived view from the address only when the table offers it', () => {
		// Act
		const offered = list.readState('?show=archived', options).show;
		const notOffered = list.readState('?show=archived', Object.assign({}, options, { show: [] })).show;

		// Assert
		assert.deepEqual([offered, notOffered], ['archived', '']);
	});

	test('clearing search and filters returns to the default view', () => {
		assert.equal(list.clearedState(state({ show: 'archived', sort: 'name' })).show, '');
	});
});

describe('views', () => {
	test('takes the chosen view from the address before the stored one', () => {
		// Act
		const got = [
			list.pickView('compact', 'table'),
			list.pickView('table', 'compact'),
			list.pickView('', 'compact'),
			list.pickView('', 'tiles'),
			list.pickView('', ''),
		];

		// Assert
		assert.deepEqual(got, ['compact', 'table', 'compact', '', '']);
	});

	test('shows the chosen view, otherwise compact on narrow screens and the table elsewhere', () => {
		// Act
		const got = [list.shownView('table', true), list.shownView('compact', false), list.shownView('', true), list.shownView('', false)];

		// Assert
		assert.deepEqual(got, ['table', 'compact', 'compact', 'table']);
		assert.equal(list.NARROW_QUERY, '(max-width: 40rem)');
	});

	test('keeps the narrow default out of the address', () => {
		// Arrange: Telefon ohne gewählte Ansicht
		const chosen = list.pickView('', '');

		// Act
		const url = list.stateUrl(state({ view: chosen }), '?page=domains', '');

		// Assert
		assert.deepEqual([list.shownView(chosen, true), url], ['compact', '?page=domains']);
	});

	test('leaves the default table view out of the address', () => {
		// Act
		const table = list.stateUrl(state({ view: 'table' }), '?page=domains', '');
		const compact = list.stateUrl(state({ view: 'compact' }), '?page=domains', '');

		// Assert
		assert.deepEqual([table, compact], ['?page=domains', '?page=domains&view=compact']);
	});

	test('is no filter and survives clearing the filters', () => {
		// Arrange
		const s = state({ q: 'shop', view: 'compact', sort: 'name' });

		// Act
		const cleared = list.clearedState(s);

		// Assert
		assert.deepEqual([list.isFiltered(state({ view: 'compact' })), cleared.view, cleared.q], [false, 'compact', '']);
	});

	test('reads and stores the view in the given storage', () => {
		// Arrange
		const saved = {};
		const storage = {
			getItem: (key) => (key in saved ? saved[key] : null),
			setItem: (key, value) => {
				saved[key] = value;
			},
		};

		// Act
		const before = list.readStoredView(storage);
		const stored = list.storeView(storage, 'compact');
		const after = list.readStoredView(storage);

		// Assert
		assert.deepEqual([before, stored, after, saved[list.VIEW_STORAGE_KEY]], ['', true, 'compact', 'compact']);
	});

	test('carries on without storage', () => {
		// Arrange
		const blocked = {
			getItem: () => {
				throw new Error('SecurityError');
			},
			setItem: () => {
				throw new Error('QuotaExceededError');
			},
		};

		// Act
		const got = [list.readStoredView(null), list.readStoredView(blocked), list.storeView(null, 'compact'), list.storeView(blocked, 'compact')];

		// Assert
		assert.deepEqual(got, ['', '', false, false]);
	});
});

describe('registrarLabel', () => {
	test('names registrar and account, only the account when it contains the registrar', () => {
		// Act
		const got = [
			list.registrarLabel('INWX', 'INWX (demo)'),
			list.registrarLabel('INWX', 'inwx'),
			list.registrarLabel('', 'Hetzner'),
			list.registrarLabel('IONOS', ''),
			list.registrarLabel('IONOS', 'ionos-shop'),
		];

		// Assert
		assert.deepEqual(got, ['INWX (demo)', 'inwx', 'Hetzner', 'IONOS', 'IONOS · ionos-shop']);
	});

	test('sorts and filters by registrar, then account', () => {
		// Arrange
		const rows = [
			row(0, { dhName: 'a.test', dhAccount: 'ionos-main', dhAccountName: 'Shop', dhRegistrar: 'IONOS' }),
			row(1, { dhName: 'b.test', dhAccount: 'inwx-demo', dhAccountName: 'INWX (demo)', dhRegistrar: 'INWX' }),
			row(2, { dhName: 'c.test', dhAccount: 'Hetzner', dhAccountName: 'Hetzner', dhRegistrar: 'Hetzner' }),
		];

		// Act
		const sorted = list.orderRows(rows, state({ sort: 'account' })).map((r) => r.name);
		const options = list.filterOptions(rows, {}).account.map((o) => o.label);
		const found = list.matches(rows[0], list.emptyState(), list.searchWords('ionos'));

		// Assert
		assert.deepEqual([sorted, options, found], [['c.test', 'b.test', 'a.test'], ['Hetzner', 'INWX (demo)', 'IONOS · Shop'], true]);
	});
});

describe('activeFilters', () => {
	test('counts the chosen filters but not the search, sort or view', () => {
		// Act
		const got = [
			list.activeFilters(state({ q: 'shop', sort: 'name', view: 'compact' })),
			list.activeFilters(state({ account: 'inwx-main', tld: 'de' })),
			list.activeFilters(state({ source: 'manual', price: 'no', show: 'archived', status: ['soon', 'expired'] })),
		];

		// Assert
		assert.deepEqual(got, [0, 2, 5]);
	});
});
