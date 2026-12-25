// Tests für die gemeinsamen Helfer aus core.js: Anfragen an die API mit
// Zeitlimit, Fehlertext, Element-Hilfsmittel und die Meldung für unerwartete
// Fehler
import { test, describe, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import core from '../assets/js/core.js';

const loc = { origin: 'http://127.0.0.1:8080', pathname: '/ui/' };

function response(status, body) {
	return {
		ok: status >= 200 && status < 300,
		status,
		json: () => (body === undefined ? Promise.reject(new SyntaxError('no JSON')) : Promise.resolve(body)),
	};
}

// fetch, das die Anfrage festhält und mit answer antwortet
function recorder(answer) {
	const calls = [];
	const fetch = (url, init) => {
		calls.push({ url, init });
		return Promise.resolve(answer);
	};
	return { calls, fetch };
}

describe('request', () => {
	afterEach(() => {
		delete globalThis.fetch;
		delete globalThis.location;
	});

	test('sends a GET without body and returns status and data', async () => {
		// Arrange
		const { calls, fetch } = recorder(response(200, { accounts: [] }));

		// Act
		const res = await core.request('GET', 'api/accounts', undefined, { fetch, location: loc });

		// Assert
		assert.deepEqual(res, { ok: true, status: 200, data: { accounts: [] } });
		assert.equal(calls[0].url, 'http://127.0.0.1:8080/ui/api/accounts');
		assert.equal(calls[0].init.method, 'GET');
		assert.equal(calls[0].init.credentials, 'same-origin');
		assert.deepEqual(calls[0].init.headers, { Accept: 'application/json' });
		assert.equal('body' in calls[0].init, false);
		assert.ok(calls[0].init.signal instanceof AbortSignal);
	});

	test('sends a body as JSON', async () => {
		// Arrange
		const { calls, fetch } = recorder(response(200, {}));

		// Act
		await core.request('POST', 'api/notices/dismiss', { ids: ['a'] }, { fetch, location: loc });

		// Assert
		assert.equal(calls[0].init.body, '{"ids":["a"]}');
		assert.equal(calls[0].init.headers['Content-Type'], 'application/json');
	});

	test('turns an answer that is not JSON into empty data', async () => {
		// Arrange
		const { fetch } = recorder(response(502));

		// Act
		const res = await core.request('POST', 'api/accounts', {}, { fetch, location: loc });

		// Assert
		assert.deepEqual(res, { ok: false, status: 502, data: {} });
	});

	test('rejects when the server does not answer in time', async () => {
		// Arrange: fetch antwortet nie, bricht aber wie der Browser beim Signal ab
		let signal = null;
		const fetch = (_url, init) => {
			signal = init.signal;
			return new Promise((_resolve, reject) => {
				init.signal.addEventListener('abort', () => reject(init.signal.reason));
			});
		};

		// Act und Assert
		await assert.rejects(core.request('POST', 'api/accounts', {}, { fetch, location: loc, timeout: 20 }), { name: 'TimeoutError' });
		assert.equal(signal.aborted, true);
	});

	test('rejects when the connection fails', async () => {
		// Arrange
		const fetch = () => Promise.reject(new TypeError('Failed to fetch'));

		// Act und Assert
		await assert.rejects(core.request('GET', 'api/notices', undefined, { fetch, location: loc }), TypeError);
	});

	test('uses the page location, the global fetch and the default time limit without env', async () => {
		// Arrange
		const { calls, fetch } = recorder(response(200, {}));
		globalThis.fetch = fetch;
		globalThis.location = loc;

		// Act
		await core.request('GET', 'api/calendar');

		// Assert
		assert.equal(calls[0].url, 'http://127.0.0.1:8080/ui/api/calendar');
		assert.equal(calls[0].init.signal.aborted, false);
		assert.ok(core.REQUEST_TIMEOUT > 30000, 'longer than the WriteTimeout of the server');
	});
});

describe('responseError', () => {
	const texts = { failed: 'Request failed (HTTP {status}).' };

	test('prefers the error from the server', () => {
		assert.equal(core.responseError(texts, { status: 400, data: { error: 'id is taken' } }), 'id is taken');
	});

	test('falls back to the text "failed" with the status', () => {
		// Act
		const got = [core.responseError(texts, { status: 500, data: {} }), core.responseError(texts, { status: 502 })];

		// Assert
		assert.deepEqual(got, ['Request failed (HTTP 500).', 'Request failed (HTTP 502).']);
	});
});

describe('el', () => {
	afterEach(() => {
		delete globalThis.document;
	});

	function fakeDocument() {
		return { createElement: (tag) => ({ tag, textContent: '', className: '' }) };
	}

	test('sets text and class', () => {
		// Arrange
		globalThis.document = fakeDocument();

		// Act
		const node = core.el('p', 42, 'dh-hint');

		// Assert
		assert.deepEqual(node, { tag: 'p', textContent: '42', className: 'dh-hint' });
	});

	test('leaves text and class alone without values', () => {
		// Arrange
		globalThis.document = fakeDocument();

		// Act
		const nodes = [core.el('li'), core.el('li', null)];

		// Assert
		assert.deepEqual(nodes, [
			{ tag: 'li', textContent: '', className: '' },
			{ tag: 'li', textContent: '', className: '' },
		]);
	});
});

describe('watchErrors', () => {
	function fakeWindow(box) {
		const handlers = {};
		return {
			handlers,
			addEventListener: (type, fn) => {
				handlers[type] = fn;
			},
			document: { querySelector: (selector) => (selector === '[data-dh-fatal]' ? box : null) },
		};
	}

	test('shows the message on an uncaught error and on an unhandled rejection', () => {
		// Arrange
		const box = { hidden: true };
		const win = fakeWindow(box);
		core.watchErrors(win);

		// Act und Assert
		win.handlers.error();
		assert.equal(box.hidden, false);
		box.hidden = true;
		win.handlers.unhandledrejection();
		assert.equal(box.hidden, false);
	});

	test('does nothing when the page has no message element', () => {
		// Arrange
		const win = fakeWindow(null);
		core.watchErrors(win);

		// Act und Assert
		assert.doesNotThrow(() => win.handlers.error());
	});
});
