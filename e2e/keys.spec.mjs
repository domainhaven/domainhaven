// keys.js: Kalender-Link und Dashboard-Schlüssel
import { test, expect, expectAccessible } from './test.mjs';

const KINDS = [
	{ name: 'calendar link', page: 'deadlines', field: 'Calendar link', create: 'Create link', reset: 'Create new link', copy: 'Copy link' },
	{ name: 'dashboard key', page: 'registrars', field: 'Dashboard key', create: 'Create key', reset: 'Create new key', copy: 'Copy key' },
];

for (const kind of KINDS) {
	test('creates, copies and replaces the ' + kind.name, async ({ page }) => {
		await page.goto('/?page=' + kind.page);
		const field = page.getByRole('textbox', { name: kind.field });
		await page.getByRole('button', { name: kind.create }).click();
		await expect(field).toHaveValue(/.{40,}/);
		const first = await field.inputValue();

		// Ob das Kopieren gelingt, entscheidet der Browser; beides wird gemeldet
		await page.getByRole('button', { name: kind.copy }).click();
		await expect(page.getByRole('status').filter({ hasText: /copied\.|Copying did not work/ })).toBeVisible();
		await expectAccessible(page, kind.name + ' created and copied');

		page.once('dialog', (dialog) => dialog.dismiss());
		await page.getByRole('button', { name: kind.reset }).click();
		await expect(field).toHaveValue(first);

		page.once('dialog', (dialog) => dialog.accept());
		await page.getByRole('button', { name: kind.reset }).click();
		await expect(field).not.toHaveValue(first);
		await expect(field).toHaveValue(/.{40,}/);
	});
}
