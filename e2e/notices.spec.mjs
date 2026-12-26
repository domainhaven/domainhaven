// notices.js und updated.js: Hinweise in Kopfzeile und Übersicht. Die
// Beispieldaten enthalten mehrere abgelaufene Domains.
import { test, expect, expectAccessible } from './test.mjs';

test('counts, dismisses one and dismisses all notices', async ({ page }) => {
	await page.goto('/');
	await expect(page.getByText(/^updated .* UTC$/)).toBeVisible();
	const dismiss = page.getByRole('button', { name: /^Dismiss: / });
	const header = page.getByRole('banner').getByRole('link', { name: /notice/ });
	await expect(dismiss.first()).toBeVisible();
	const total = await dismiss.count();
	expect(total).toBeGreaterThan(1);
	await expect(header).toContainText(total + ' notices');
	await expectAccessible(page, 'notices shown');

	await dismiss.first().click();
	await expect(dismiss).toHaveCount(total - 1);

	await page.getByRole('button', { name: 'Dismiss all' }).click();
	await expect(dismiss).toHaveCount(0);
	await expect(header).toBeHidden();

	await page.reload();
	await expect(page.getByText(/^updated .* UTC$/)).toBeVisible();
	await expect(dismiss).toHaveCount(0);
});

test('counts a reminder row in the summary sentence', async ({ page }) => {
	await page.goto('/');
	const summary = page.locator('main [data-dh-summary]');
	await expect(summary).toContainText(/need a look/);
	const before = Number((await summary.textContent()).match(/^\d+/)[0]);
	const name = await page.locator('main [data-dh-good]').first().getAttribute('data-dh-good');

	await page.route('**/api/notices', (route) =>
		route.fulfill({ json: { notices: [{ id: `expiry:${name}:2099-01-01:60`, level: 'soon', title: `${name} expires soon` }], texts: {} } }),
	);
	await page.reload();

	await expect(summary).toContainText(`${before + 1} domains need a look.`);
});
