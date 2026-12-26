// Barrierefreiheit (#136): billige Prüfungen je Seite, die eine Durchsicht mit
// Tastatur, Screenreader und 200 % Zoom nicht ersetzen, aber Rückschritte
// melden: Struktur, Namen, Verweise, sichtbarer Fokus, Umbruch bei 320 px.
import { test, expect, expectAccessible } from './test.mjs';

const pages = ['overview', 'domains', 'deadlines', 'manual', 'stats', 'registrars', 'add-domain', 'account-inwx-demo', 'domain-portfolio.example'];

for (const name of pages) {
	test('page ' + name + ' has structure, names and a visible focus', async ({ page }) => {
		await page.goto('/?page=' + name);
		await expect(page.locator('main h1')).toHaveCount(1);

		const found = await page.evaluate(() => {
			const shown = (el) => el.getClientRects().length > 0;
			const label = (el) =>
				(
					el.getAttribute('aria-label') ||
					(el.labels && [...el.labels].map((l) => l.textContent).join('')) ||
					el.textContent ||
					el.getAttribute('title') ||
					''
				).trim();
			const ids = {};
			document.querySelectorAll('[id]').forEach((el) => {
				ids[el.id] = (ids[el.id] || 0) + 1;
			});
			const levels = [...document.querySelectorAll('main h1, main h2, main h3, main h4')].filter(shown).map((h) => Number(h.tagName[1]));
			return {
				lang: document.documentElement.lang,
				title: document.title,
				unnamed: [...document.querySelectorAll('a[href], button, input, select, textarea, summary')]
					.filter(shown)
					.filter((el) => !label(el))
					.map((el) => el.outerHTML.slice(0, 80)),
				duplicateIds: Object.keys(ids).filter((id) => ids[id] > 1),
				brokenRefs: [...document.querySelectorAll('[aria-labelledby], [aria-describedby], [aria-controls]')].flatMap((el) =>
					['aria-labelledby', 'aria-describedby', 'aria-controls'].flatMap((a) =>
						(el.getAttribute(a) || '').split(' ').filter((id) => id && !document.getElementById(id)),
					),
				),
				skippedLevels: levels.filter((level, i) => i > 0 && level > levels[i - 1] + 1),
			};
		});
		expect(found).toEqual({
			lang: 'en-GB',
			title: expect.stringMatching(/ \| DomainHaven$/),
			unnamed: [],
			duplicateIds: [],
			brokenRefs: [],
			skippedLevels: [],
		});

		// Der erste Tab-Halt ist der Sprunglink; jeder Halt zeigt einen Rahmen
		await page.keyboard.press('Tab');
		await expect(page.getByRole('link', { name: 'Skip to content' })).toBeFocused();
		for (let i = 0; i < 12; i++) {
			const outline = await page.evaluate(() => {
				const el = document.activeElement;
				return el === document.body ? 'body' : getComputedStyle(el).outlineStyle;
			});
			expect(outline).not.toBe('none');
			await page.keyboard.press('Tab');
		}

		// 320 px breit ohne waagerechtes Scrollen der Seite (SC 1.4.10)
		await page.setViewportSize({ width: 320, height: 640 });
		await expect.poll(() => page.evaluate(() => document.scrollingElement.scrollWidth)).toBeLessThanOrEqual(320);
		// Ohne Fokus: der gezeigte Sprunglink liegt sonst über dem Logo, und
		// axe meldet das Logo als verdeckt; das gilt nur, solange er den Fokus hat
		await page.evaluate(() => document.activeElement.blur());
		await expectAccessible(page, name + ' at 320 px');
	});
}

test('the enlarged table is a dialog that Escape closes, with focus back on its button', async ({ page }) => {
	await page.setViewportSize({ width: 320, height: 700 });
	await page.goto('/?page=registrars');
	const enlarge = page.getByRole('button', { name: 'Enlarge table' });
	await enlarge.focus();

	await page.keyboard.press('Enter');

	const dialog = page.getByRole('dialog');
	await expect(dialog).toBeVisible();
	await expect(dialog.getByRole('button', { name: 'Close' })).toBeFocused();
	await expectAccessible(page, 'enlarged table');
	await page.keyboard.press('Escape');
	await expect(dialog).toBeHidden();
	await expect(enlarge).toBeFocused();
});

test('the add-domain result region is there before the first message', async ({ page }) => {
	await page.goto('/?page=add-domain');
	const region = page.locator('main .dh-result[role="status"]').first();
	await expect(region).toBeAttached();
	await expect(region).toBeEmpty();

	await page.getByRole('textbox').first().fill('not a domain');
	await page.getByRole('button', { name: 'Look up' }).click();

	await expect(region).not.toBeEmpty();
});
