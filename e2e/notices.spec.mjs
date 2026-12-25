// notices.js und updated.js: Hinweise in Kopfzeile und Übersicht. Die
// Beispieldaten enthalten mehrere abgelaufene Domains.
import { test, expect } from './test.mjs';

test('counts, dismisses one and dismisses all notices', async ({ page }) => {
	await page.goto('/');
	await expect(page.getByText(/^updated .* UTC$/)).toBeVisible();
	const dismiss = page.getByRole('button', { name: /^Dismiss: / });
	const header = page.getByRole('banner').getByRole('link', { name: /notice/ });
	await expect(dismiss.first()).toBeVisible();
	const total = await dismiss.count();
	expect(total).toBeGreaterThan(1);
	await expect(header).toContainText(total + ' notices');

	await dismiss.first().click();
	await expect(dismiss).toHaveCount(total - 1);

	await page.getByRole('button', { name: 'Dismiss all' }).click();
	await expect(dismiss).toHaveCount(0);
	await expect(header).toBeHidden();

	await page.reload();
	await expect(page.getByText(/^updated .* UTC$/)).toBeVisible();
	await expect(dismiss).toHaveCount(0);
});
