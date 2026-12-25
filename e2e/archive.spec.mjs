// archive.js: Domain archivieren und wiederherstellen
import { test, expect } from './test.mjs';

test('archives a domain and restores it', async ({ page }) => {
	await page.goto('/?page=domain-demo-shop.example');

	const section = page.getByRole('heading', { name: '// archive' });
	await section.click();
	await page.getByRole('button', { name: 'Archive domain' }).click();
	const restore = page.getByRole('button', { name: 'Restore domain' });
	await expect(restore).toBeVisible();

	await restore.click();
	// Nach dem Wiederherstellen ist der Abschnitt wieder zugeklappt
	await expect(restore).toHaveCount(0);
	await section.click();
	await expect(page.getByRole('button', { name: 'Archive domain' })).toBeVisible();
});
