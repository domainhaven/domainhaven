// Gemeinsames für die Specs: jeder Test scheitert bei einem Fehler im
// Skript der Seite.
import { test as base, expect } from '@playwright/test';

export const test = base.extend({
	page: async ({ page }, use) => {
		const errors = [];
		page.on('pageerror', (error) => errors.push(error.message));
		await use(page);
		expect(errors).toEqual([]);
	},
});

export { expect };
