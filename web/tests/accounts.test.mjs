// Tests für die Regeln der Seite "Registrars" (core.js)
import { test, describe } from 'node:test';
import assert from 'node:assert/strict';
import core from '../assets/js/core.js';

const accounts = core.accounts;

const texts = {
	noApi: 'no API',
	detected: 'detected',
	addTitle: 'Add an account',
	editTitle: 'Change {id}',
	adoptTitle: 'Take over {id}',
	optional: 'optional',
	requestFailed: 'Request failed (HTTP {status}).',
	syncStarted: 'Sync started.',
	syncRunning: 'A sync is running.',
	syncOff: 'Sync is off.',
	syncFailed: 'Sync failed.',
	secretLabels: { user: 'User name' },
};

describe('defaultRef', () => {
	test('uses only the adapter when the ID equals it', () => {
		assert.equal(accounts.defaultRef('inwx', 'inwx', 'user'), 'DOMAINHAVEN_INWX_USER');
	});

	test('drops the adapter prefix of the ID and turns dashes into underscores', () => {
		assert.equal(accounts.defaultRef('inwx', 'inwx-shop-2', 'password'), 'DOMAINHAVEN_INWX_SHOP_2_PASSWORD');
	});

	test('keeps an ID without the adapter prefix', () => {
		assert.equal(accounts.defaultRef('ionos', 'work', 'api_key'), 'DOMAINHAVEN_IONOS_WORK_API_KEY');
	});

	test('uses main for an ID that is only the prefix or empty', () => {
		// Act
		const prefixOnly = accounts.defaultRef('ovhcloud', 'ovhcloud-', 'app_key');
		const empty = accounts.defaultRef('ovhcloud', '', 'app_key');

		// Assert
		assert.deepEqual([prefixOnly, empty], ['DOMAINHAVEN_OVHCLOUD_MAIN_APP_KEY', 'DOMAINHAVEN_OVHCLOUD_MAIN_APP_KEY']);
	});
});

describe('freeId', () => {
	test('suggests adapter-main when it is free', () => {
		assert.equal(accounts.freeId({ accounts: [{ id: 'ionos-main' }] }, 'inwx'), 'inwx-main');
	});

	test('counts up from 2 past taken IDs', () => {
		// Arrange
		const data = { accounts: [{ id: 'inwx-main' }, { id: 'inwx-2' }, { id: 'inwx-4' }] };

		// Act
		const id = accounts.freeId(data, 'inwx');

		// Assert
		assert.equal(id, 'inwx-3');
	});
});

describe('findSpec', () => {
	const data = { adapters: [{ adapter: 'inwx' }, { adapter: 'manual' }] };

	test('returns the spec of the adapter', () => {
		assert.equal(accounts.findSpec(data, 'manual'), data.adapters[1]);
	});

	test('returns null for an unknown adapter', () => {
		assert.equal(accounts.findSpec(data, 'netcup'), null);
	});
});

describe('secretLabel', () => {
	test('uses the label text and falls back to the name', () => {
		// Act
		const got = [accounts.secretLabel(texts, 'user'), accounts.secretLabel(texts, 'password'), accounts.secretLabel({}, 'user')];

		// Assert
		assert.deepEqual(got, ['User name', 'password', 'user']);
	});
});

describe('secretFieldLabel', () => {
	test('marks required secrets with a star and others as optional', () => {
		// Act
		const required = accounts.secretFieldLabel(texts, { name: 'user', required: true });
		const optional = accounts.secretFieldLabel(texts, { name: 'totp', required: false });

		// Assert
		assert.deepEqual([required, optional], ['User name*', 'totp (optional)']);
	});
});

describe('syncText', () => {
	test('names each sync result', () => {
		// Act
		const got = ['started', 'running', 'off', 'failed'].map((sync) => accounts.syncText(texts, sync));

		// Assert
		assert.deepEqual(got, ['Sync started.', 'A sync is running.', 'Sync is off.', 'Sync failed.']);
	});

	test('says nothing for an unknown or missing result', () => {
		assert.deepEqual([accounts.syncText(texts, 'queued'), accounts.syncText(texts, undefined)], ['', '']);
	});
});

describe('errorText', () => {
	test('uses the error of the response', () => {
		assert.equal(accounts.errorText(texts, { status: 400, data: { error: 'id is taken' } }), 'id is taken');
	});

	test('names the HTTP status when the response has no error', () => {
		// Act
		const noError = accounts.errorText(texts, { status: 502, data: {} });
		const noData = accounts.errorText(texts, { status: 500 });

		// Assert
		assert.deepEqual([noError, noData], ['Request failed (HTTP 502).', 'Request failed (HTTP 500).']);
	});
});

describe('hasMissingSecret', () => {
	test('is true when any secret is not set', () => {
		assert.equal(accounts.hasMissingSecret({ secrets: [{ set: true }, { set: false }] }), true);
	});

	test('is false when all secrets are set or there are none', () => {
		assert.deepEqual([accounts.hasMissingSecret({ secrets: [{ set: true }] }), accounts.hasMissingSecret({ secrets: [] })], [false, false]);
	});
});

describe('accountMeta', () => {
	test('lists ID, adapter, endpoint and notes', () => {
		// Arrange
		const account = { id: 'inwx-main', adapter: 'inwx', endpoint: 'ote', api: false, origin: 'detected' };

		// Act
		const meta = accounts.accountMeta(texts, account);

		// Assert
		assert.equal(meta, 'inwx-main · inwx · ote · no API · detected');
	});

	test('lists only ID and adapter for a configured API account', () => {
		assert.equal(accounts.accountMeta(texts, { id: 'ionos-main', adapter: 'ionos', api: true, origin: 'config' }), 'ionos-main · ionos');
	});
});

describe('formTitle', () => {
	test('names the form for a new, a changed and a taken-over account', () => {
		// Act
		const got = [
			accounts.formTitle(texts, null),
			accounts.formTitle(texts, { id: 'inwx-main' }, 'edit'),
			accounts.formTitle(texts, { id: 'inwx-main' }, 'adopt'),
		];

		// Assert
		assert.deepEqual(got, ['Add an account', 'Change inwx-main', 'Take over inwx-main']);
	});
});

describe('existingRef', () => {
	const account = { adapter: 'inwx', secrets: [{ name: 'user', ref: 'MY_USER' }, { name: 'password', ref: 'MY_PASSWORD' }] };

	test('returns the stored reference of the secret', () => {
		assert.equal(accounts.existingRef(account, 'inwx', 'password'), 'MY_PASSWORD');
	});

	test('returns null without an account, for another adapter or an unknown secret', () => {
		// Act
		const got = [
			accounts.existingRef(null, 'inwx', 'user'),
			accounts.existingRef(account, 'ionos', 'user'),
			accounts.existingRef(account, 'inwx', 'totp'),
		];

		// Assert
		assert.deepEqual(got, [null, null, null]);
	});
});

describe('fieldErrors', () => {
	test('returns the list of field errors', () => {
		// Arrange
		const fields = [{ field: 'id', error: 'taken' }];

		// Act
		const got = accounts.fieldErrors({ fields });

		// Assert
		assert.equal(got, fields);
	});

	test('turns a single field error into a list', () => {
		assert.deepEqual(accounts.fieldErrors({ field: 'secrets.user', error: 'missing' }), [{ field: 'secrets.user', error: 'missing' }]);
	});

	test('returns an empty list without field errors or data', () => {
		assert.deepEqual([accounts.fieldErrors({ error: 'x' }), accounts.fieldErrors(undefined)], [[], []]);
	});
});
