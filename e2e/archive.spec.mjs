// archive.js: Domain archivieren und wiederherstellen
import { test, expect, expectAccessible } from './test.mjs';

// Die Statuszeile mit der Meldung; sie bekommt den Fokus
const announced = (page, text) => page.getByRole('status').filter({ hasText: text });

test('archives a domain and restores it', async ({ page }) => {
	await page.goto('/?page=domain-demo-shop.example');

	const section = page.getByRole('heading', { name: '// archive' });
	await section.click();
	await page.getByRole('button', { name: 'Archive domain' }).click();
	const restore = page.getByRole('button', { name: 'Restore domain' });
	await expect(restore).toBeVisible();
	await expect(announced(page, 'Domain archived.')).toBeFocused();
	await expectAccessible(page, 'domain archived');

	await restore.click();
	// Der Abschnitt bleibt offen, damit die Meldung zu sehen ist
	await expect(announced(page, 'Domain restored.')).toBeFocused();
	const archive = page.getByRole('button', { name: 'Archive domain' });
	await expect(archive).toBeVisible();

	// Die Meldung kommt nur einmal
	await page.reload();
	await section.click();
	await expect(archive).toBeVisible();
	await expect(announced(page, 'Domain restored.')).toHaveCount(0);
});

test('archives all domains of an account that is no longer configured', async ({ page }) => {
	await page.goto('/');
	const button = page.getByRole('button', { name: 'Archive 2 domains of the account Old (demo)' });
	page.once('dialog', (dialog) => dialog.accept());

	await button.click();

	await expect(announced(page, '2 domains archived.')).toBeFocused();
	await expectAccessible(page, 'account archived');
	await expect(button).toHaveCount(0);
});
