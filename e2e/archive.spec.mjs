// archive.js: Domain archivieren und wiederherstellen
import { test, expect } from './test.mjs';

test('archives a domain and restores it', async ({ page }) => {
	await page.goto('/?page=domain-demo-shop.example');

	await page.getByRole('button', { name: 'Archive domain' }).click();
	const restore = page.getByRole('button', { name: 'Restore domain' });
	await expect(restore).toBeVisible();

	await restore.click();
	await expect(page.getByRole('button', { name: 'Archive domain' })).toBeVisible();
});
