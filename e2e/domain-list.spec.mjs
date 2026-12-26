// domain-list.js: Suche, Filter, Sortierung, Ansicht und URL-Zustand
import { test, expect, expectAccessible } from './test.mjs';

const row = (page, name) => page.getByRole('row').filter({ hasText: name });

test.beforeEach(async ({ page }) => {
	await page.goto('/?page=domains');
});

test('search narrows the table, is kept in the address and can be cleared', async ({ page }) => {
	const search = page.getByRole('searchbox', { name: 'Search' });
	const count = page.getByRole('status').filter({ hasText: 'domains' });
	await expect(count).toHaveText(/^\d+ of \d+ domains$/);
	// Andere Specs legen Domains an; die Zahl steht nicht fest
	const total = (await count.textContent()).split(' ')[0];

	await search.fill('portfolio');

	await expect(count).toHaveText('1 of ' + total + ' domains');
	await expect(row(page, 'portfolio.example')).toBeVisible();
	await expect(row(page, 'media.example')).toBeHidden();
	await expect(page).toHaveURL(/q=portfolio/);

	await page.getByRole('button', { name: 'Clear search and filters' }).click();

	await expect(count).toHaveText(total + ' of ' + total + ' domains');
	await expect(search).toBeFocused();
});

test('filters by registrar account and by lock state', async ({ page }) => {
	await page.getByRole('button', { name: /^Filters/ }).click();
	await page.getByRole('combobox', { name: 'Registrar' }).selectOption('inwx-demo');

	await expect(row(page, 'portfolio.example')).toBeVisible();
	await expect(row(page, 'demo-shop.example')).toBeHidden();

	await page.getByRole('checkbox', { name: 'unlocked' }).check();

	await expect(row(page, 'media.example')).toBeVisible();
	await expect(row(page, 'portfolio.example')).toBeHidden();
	await expect(page).toHaveURL(/account=inwx-demo.*status=unlocked/);
	await expectAccessible(page, 'filters open and set');
});

test('sorts by a column in both directions', async ({ page }) => {
	const header = page.getByRole('columnheader', { name: 'Domain' });
	const first = page.locator('main tbody tr').first();
	const button = header.getByRole('button');

	await button.click();
	const direction = await header.getAttribute('aria-sort');
	const before = await first.innerText();
	await button.click();

	await expect(header).not.toHaveAttribute('aria-sort', direction);
	await expect(first).not.toHaveText(before, { useInnerText: true });
	await expect(page).toHaveURL(/sort=|order=/);
});

test('remembers the compact view', async ({ page }) => {
	const compact = page.getByRole('button', { name: 'compact', exact: true });
	await compact.click();
	await expect(compact).toHaveAttribute('aria-pressed', 'true');
	await expectAccessible(page, 'compact view');

	await page.goto('/?page=domains');

	await expect(compact).toHaveAttribute('aria-pressed', 'true');
	await expectAccessible(page, 'compact view');
});

test('the slash key jumps to the search field', async ({ page }) => {
	await expect(page.getByRole('searchbox', { name: 'Search' })).toBeVisible();

	await page.keyboard.press('/');

	await expect(page.getByRole('searchbox', { name: 'Search' })).toBeFocused();
});

test('a search without matches hides the table with its frame and brings it back', async ({ page }) => {
	const search = page.getByRole('searchbox', { name: 'Search' });
	const frame = page.locator('main .mdp-table');
	await expect(frame).toBeVisible();

	await search.fill('no-such-domain-anywhere');

	await expect(page.locator('.dh-list-none')).toBeVisible();
	await expect(frame).toBeHidden();
	await expectAccessible(page, 'no match');

	await search.fill('');

	await expect(frame).toBeVisible();
	await expect(row(page, 'portfolio.example')).toBeVisible();
	await expect(page.locator('.dh-list-none')).toBeHidden();
});
