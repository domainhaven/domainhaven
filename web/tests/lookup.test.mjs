// Tests für Abfrage und Anlegen auf der Seite "Add domain" (core-forms.js)
import { test, describe } from 'node:test';
import assert from 'node:assert/strict';
import core from '../assets/js/core-forms.js';

const lookup = core.lookup;

// Wie addScriptUI in render/strings.go
const texts = {
	factExisting: 'Already in DomainHaven',
	fromManual: 'entered by hand',
	fromApi: 'from the registrar API',
	withAccount: ', account {account}',
	factAccount: 'Account {label}',
	managed: 'manages this domain; it is added by the sync',
	notManaged: 'does not manage this domain',
	syncFailed: 'not synced yet; the last sync failed: {error}',
	notSynced: 'not synced yet; the next sync fetches its domains',
	factAccounts: 'Registrar accounts',
	noAccounts: 'none with an API configured',
	factRdap: 'RDAP',
	rdapOff: 'switched off',
	rdapOk: 'ok, server {server}',
	factRegistrar: 'Registrar (RDAP)',
	factExpires: 'Expires (RDAP)',
	notPublished: 'not published',
	factRegistered: 'Registered (RDAP)',
	factStatus: 'Status (RDAP)',
	factNameservers: 'Name servers (RDAP)',
};

describe('formValue', () => {
	test('trims text values and treats other values as empty', () => {
		// Arrange
		const data = new Map([
			['domain', '  example-com.test '],
			['file', { name: 'x' }],
		]);

		// Act
		const got = [lookup.formValue(data, 'domain'), lookup.formValue(data, 'file'), lookup.formValue(data, 'notes')];

		// Assert
		assert.deepEqual(got, ['example-com.test', '', '']);
	});
});

describe('saveBody', () => {
	test('maps the form fields to the API fields', () => {
		// Arrange
		const data = new Map([
			['domain', ' example-com.test '],
			['account', 'manual'],
			['expires', '2027-01-31'],
			['renewal_cost', '12.50'],
			['currency', 'EUR'],
			['notes', ' Shop '],
		]);

		// Act
		const body = lookup.saveBody(data);

		// Assert
		assert.deepEqual(body, {
			domain: 'example-com.test',
			account: 'manual',
			expires: '2027-01-31',
			renewal: '12.50',
			currency: 'EUR',
			notes: 'Shop',
		});
	});
});

describe('day', () => {
	test('keeps the date of a timestamp and is empty without one', () => {
		assert.deepEqual([lookup.day('2027-01-31T12:00:00Z'), lookup.day(''), lookup.day(null)], ['2027-01-31', '', '']);
	});
});

describe('lookupTitle', () => {
	test('shows an ASCII name once', () => {
		assert.equal(lookup.lookupTitle({ domain: 'example-com.test', unicode: 'example-com.test' }), 'example-com.test');
	});

	test('shows the Unicode name with the ASCII name', () => {
		assert.equal(lookup.lookupTitle({ domain: 'xn--bcher-kva.test', unicode: 'bücher.test' }), 'bücher.test (xn--bcher-kva.test)');
	});
});

describe('lookupFacts', () => {
	test('lists existing entries, accounts and RDAP data', () => {
		// Arrange
		const data = {
			existing: [{ source: 'manual' }, { source: 'api', account: 'inwx-main' }],
			accounts: [
				{ label: 'INWX', managed: true, synced_at: '2026-12-01T09:00:00Z' },
				{ label: 'IONOS', managed: false, synced_at: '2026-12-01T09:00:00Z' },
				{ label: 'OVHcloud', error: 'timeout' },
				{ label: 'Netcup' },
			],
			rdap: {
				last_success: '2026-12-01T10:00:00Z',
				registrar: 'Example Registrar',
				expires: '2027-01-31T00:00:00Z',
				registered: '2020-01-31T00:00:00Z',
				status: ['client transfer prohibited', 'active'],
				nameservers: ['ns1.example-net.test', 'ns2.example-net.test'],
				server: 'rdap.example-net.test',
			},
		};

		// Act
		const facts = lookup.lookupFacts(texts, data);

		// Assert
		assert.deepEqual(facts, [
			['Already in DomainHaven', 'entered by hand'],
			['Already in DomainHaven', 'from the registrar API, account inwx-main'],
			['Account INWX', 'manages this domain; it is added by the sync'],
			['Account IONOS', 'does not manage this domain'],
			['Account OVHcloud', 'not synced yet; the last sync failed: timeout'],
			['Account Netcup', 'not synced yet; the next sync fetches its domains'],
			['Registrar (RDAP)', 'Example Registrar'],
			['Expires (RDAP)', '2027-01-31'],
			['Registered (RDAP)', '2020-01-31'],
			['Status (RDAP)', 'client transfer prohibited, active'],
			['Name servers (RDAP)', 'ns1.example-net.test, ns2.example-net.test'],
			['RDAP', 'ok, server rdap.example-net.test'],
		]);
	});

	test('notes missing accounts and RDAP switched off', () => {
		// Act
		const withoutLists = lookup.lookupFacts(texts, {});
		const emptyAccounts = lookup.lookupFacts(texts, { accounts: [], rdap: null });

		// Assert
		const expected = [
			['Registrar accounts', 'none with an API configured'],
			['RDAP', 'switched off'],
		];
		assert.deepEqual([withoutLists, emptyAccounts], [expected, expected]);
	});

	test('shows only the RDAP error after a failed lookup', () => {
		// Arrange
		const data = { accounts: [{ label: 'INWX', managed: false, synced_at: '2026-12-01T09:00:00Z' }], rdap: { error: 'no RDAP server for .example' } };

		// Act
		const facts = lookup.lookupFacts(texts, data);

		// Assert
		assert.deepEqual(facts, [
			['Account INWX', 'does not manage this domain'],
			['RDAP', 'no RDAP server for .example'],
		]);
	});

	test('leaves out empty RDAP values and says when no expiry is published', () => {
		// Arrange
		const data = {
			accounts: [{ label: 'INWX', managed: false, synced_at: '2026-12-01T09:00:00Z' }],
			rdap: { last_success: '2026-12-01', server: 'rdap.example' },
		};

		// Act
		const facts = lookup.lookupFacts(texts, data);

		// Assert
		assert.deepEqual(facts, [
			['Account INWX', 'does not manage this domain'],
			['Expires (RDAP)', 'not published'],
			['RDAP', 'ok, server rdap.example'],
		]);
	});
});

describe('lookupPrefill', () => {
	test('offers the Unicode name, or the ASCII name, for a new domain', () => {
		// Act
		const got = [
			lookup.lookupPrefill({ domain: 'xn--bcher-kva.test', unicode: 'bücher.test' }),
			lookup.lookupPrefill({ domain: 'example-com.test', existing: [] }),
		];

		// Assert
		assert.deepEqual(got, ['bücher.test', 'example-com.test']);
	});

	test('offers nothing for a domain that is already there', () => {
		assert.equal(lookup.lookupPrefill({ domain: 'example-com.test', existing: [{ source: 'manual' }] }), null);
	});
});
