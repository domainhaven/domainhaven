// tables.js: Der Knopf zum Vergrößern steht nur bei Tabellen, die breiter
// sind als ihr Platz. Die Domainliste hat ihn nie (app.css), deshalb die
// Tabelle der Registrare.
import { test, expect } from './test.mjs';

test('offers to enlarge a table only while it does not fit', async ({ page }) => {
	await page.setViewportSize({ width: 320, height: 700 });
	await page.goto('/?page=registrars');
	const enlarge = page.getByRole('button', { name: 'Enlarge table' });
	await expect(enlarge).toBeVisible();

	await page.setViewportSize({ width: 1600, height: 900 });

	await expect(enlarge).toBeHidden();
});
