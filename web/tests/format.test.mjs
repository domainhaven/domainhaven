// Tests für Texte und URLs aus core.js
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import vm from 'node:vm';
import core from '../assets/js/core.js';
import list from '../assets/js/core-list.js';
import forms from '../assets/js/core-forms.js';
import widgets from '../assets/js/core-widgets.js';

test('the core files fill window.DomainHavenCore when loaded as classic scripts', () => {
	// Arrange: Reihenfolge wie in index.html; addEventListener für watchErrors
	const names = ['core.js', 'core-list.js', 'core-forms.js', 'core-widgets.js'];
	const listeners = [];
	const window = vm.createContext({
		addEventListener: (type) => listeners.push(type),
	});

	// Act
	for (const name of names) {
		const file = fileURLToPath(new URL('../assets/js/' + name, import.meta.url));
		vm.runInContext(readFileSync(file, 'utf8'), window, { filename: file });
	}

	// Assert
	assert.deepEqual(Object.keys(window.DomainHavenCore), [
		...Object.keys(core), ...Object.keys(list), ...Object.keys(forms), ...Object.keys(widgets),
	]);
	assert.equal(window.DomainHavenCore.list.fold('A'), 'a');
	assert.deepEqual(listeners, ['error', 'unhandledrejection']);
});

test('fill replaces every occurrence of each placeholder', () => {
	// Arrange
	const template = '{n} of {total} ({n})';

	// Act
	const text = core.fill(template, { n: 2, total: 5 });

	// Assert
	assert.equal(text, '2 of 5 (2)');
});

test('fill turns a missing template into an empty string', () => {
	// Act
	const text = core.fill(undefined, { n: 1 });

	// Assert
	assert.equal(text, '');
});

test('fill keeps the template when no values are given', () => {
	// Act
	const text = core.fill('{id} saved');

	// Assert
	assert.equal(text, '{id} saved');
});

test('translate fills the text stored under the key', () => {
	// Arrange
	const texts = { saved: 'Saved {id}.' };

	// Act
	const text = core.translate(texts, 'saved', { id: 'inwx-main' });

	// Assert
	assert.equal(text, 'Saved inwx-main.');
});

test('translate falls back to the key when the text is missing or not a string', () => {
	// Arrange
	const texts = { secretLabels: { user: 'User name' } };

	// Act
	const missing = core.translate(texts, 'loading');
	const notText = core.translate(texts, 'secretLabels');

	// Assert
	assert.deepEqual([missing, notText], ['loading', 'secretLabels']);
});

test('apiUrl resolves against the page without user info from the address', () => {
	// Arrange
	const loc = new URL('https://user:secret@dh.example:8443/ui/index.html?page=registrars#top');

	// Act
	const url = core.apiUrl('api/accounts', loc);

	// Assert
	assert.equal(url, 'https://dh.example:8443/ui/api/accounts');
});
