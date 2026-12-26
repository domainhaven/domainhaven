// registrars.js: Konto anlegen, ändern und entfernen
import { test, expect, expectAccessible } from './test.mjs';

test('adds, edits and removes an account', async ({ page }) => {
	await page.goto('/?page=registrars');
	const result = page.getByRole('status').filter({ hasText: 'config.json' });
	await page.getByText('// add account').click();
	await page.getByRole('combobox', { name: 'Registrar' }).selectOption('inwx');
	const id = page.getByRole('textbox', { name: 'Account id' });

	await id.fill('Not Valid');
	await page.getByRole('button', { name: 'Save account' }).click();
	await expect(id).toHaveAttribute('aria-invalid', 'true');
	await expectAccessible(page, 'add account with an error');

	await id.fill('inwx-test');
	await page.getByRole('button', { name: 'Save account' }).click();
	await expect(result).toContainText('Saved inwx-test to config.json.');
	await expectAccessible(page, 'account saved');

	await page.getByRole('button', { name: 'edit inwx-test' }).click();
	await page.getByRole('textbox', { name: 'Label' }).fill('Second account');
	await page.getByRole('button', { name: 'Save changes' }).click();
	await expect(page.getByRole('listitem').filter({ hasText: 'Second account' })).toBeVisible();

	const remove = page.getByRole('button', { name: 'remove inwx-test' });
	page.once('dialog', (dialog) => dialog.dismiss());
	await remove.click();
	await expect(remove).toBeVisible();

	page.once('dialog', (dialog) => dialog.accept());
	await remove.click();
	await expect(result).toContainText('Removed inwx-test from config.json.');
	await expect(remove).toHaveCount(0);
});
