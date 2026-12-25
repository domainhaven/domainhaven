// days.js: Die Seiten nennen nur den Zeitpunkt des Ablaufs; Tage, Marke,
// Filter und nächsten Schritt rechnet der Browser mit seiner Uhr. Die Uhr
// steht fest, damit die Beispieldaten dieselben Tage ergeben.
import { test, expect } from './test.mjs';

const row = (page, name) => page.getByRole('row').filter({ hasText: name });

test('shows the days left in the list and filters by them', async ({ page }) => {
	await page.clock.setFixedTime(new Date('2026-12-01T12:00:00Z'));

	await page.goto('/?page=deadlines');

	// Angebrochene Tage zählen ganz: 12 Dec 05:00 ist in 10 Tagen und 17 Stunden
	await expect(row(page, 'media.example').locator('.dh-days')).toHaveText('▲ 11 days');
	await expect(row(page, 'media.example').locator('.dh-days')).toHaveClass(/dh-mark-soon/);
	await expect(row(page, 'portfolio.example').locator('.dh-days')).toHaveText('255 days');

	await page.goto('/?page=deadlines&status=soon');

	await expect(row(page, 'media.example')).toBeVisible();
	await expect(row(page, 'portfolio.example')).toBeHidden();
});

test('sorts the list by days left', async ({ page }) => {
	await page.clock.setFixedTime(new Date('2026-12-01T12:00:00Z'));

	await page.goto('/?page=domains&sort=days&order=desc');

	await expect(page.getByRole('row').nth(1)).toContainText('portfolio.example');
});

test('a domain page follows the date without being written again', async ({ page }) => {
	const state = page.locator('.dh-state');
	await page.clock.setFixedTime(new Date('2026-10-01T12:00:00Z'));
	await page.goto('/?page=domain-media.example');
	await expect(state).toContainText('12 Dec 2026 · 72 days left');
	await expect(state).not.toHaveClass(/dh-row-soon/);

	await page.clock.setFixedTime(new Date('2026-12-01T12:00:00Z'));
	await page.reload();
	await expect(state).toContainText('12 Dec 2026 · ▲ 11 days');
	await expect(state).toHaveClass(/dh-row-soon/);
	await expect(state.locator('.dh-next:visible')).toHaveCount(1);

	await page.clock.setFixedTime(new Date('2026-12-20T12:00:00Z'));
	await page.reload();
	await expect(state).toContainText('expired 8 days ago');
	await expect(state).toHaveClass(/dh-row-problem/);
	await expect(state.getByText('Expired on 12 Dec 2026.')).toBeVisible();
});
