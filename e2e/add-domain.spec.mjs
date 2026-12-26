// add-domain.js: Domain abfragen und anlegen. Die Abfrage beantwortet der
// Test selbst, weil sie sonst RDAP fragt.
import { test, expect, expectAccessible } from './test.mjs';

test('looks a domain up and saves it', async ({ page }) => {
	await page.route('**/api/domains/lookup', (route) =>
		route.fulfill({ json: { domain: 'neu-beispiel.de', unicode: 'neu-beispiel.de', existing: [], accounts: [] } }),
	);
	await page.goto('/?page=add-domain');
	const account = page.getByRole('textbox', { name: /^Account/ });
	await expect(page.getByRole('button', { name: 'Look up' })).toBeVisible();
	await expect(account).toBeHidden();

	await page.getByRole('textbox', { name: /^Domain/ }).fill('neu-beispiel.de');
	await page.getByRole('button', { name: 'Look up' }).click();
	await expect(page.getByRole('heading', { name: 'neu-beispiel.de' })).toBeVisible();
	await expect(account).toBeFocused();
	await expectAccessible(page, 'look-up result and save step');

	await account.fill('Hetzner');
	await page.getByRole('button', { name: 'Save domain' }).click();
	await expect(page.getByRole('status').filter({ hasText: 'Saved neu-beispiel.de.' })).toBeVisible();

	await page.getByRole('link', { name: 'Show the manual domains' }).click();
	await expect(page.getByRole('listitem').filter({ hasText: 'neu-beispiel.de' })).toBeVisible();
});

test('shows the error of the server', async ({ page }) => {
	await page.route('**/api/domains/lookup', (route) => route.fulfill({ status: 400, json: { error: 'This is not a domain name.' } }));
	await page.goto('/?page=add-domain');

	await page.getByRole('textbox', { name: /^Domain/ }).fill('nonsense');
	await page.getByRole('button', { name: 'Look up' }).click();

	await expect(page.getByRole('status').filter({ hasText: 'This is not a domain name.' })).toBeVisible();
	await expectAccessible(page, 'look-up error');
});
