// Gemeinsames für die Specs: jeder Test scheitert bei einem Fehler im
// Skript der Seite. expectAccessible prüft den gezeigten Zustand mit axe-core.
import { readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { test as base, expect } from '@playwright/test';

export const test = base.extend({
	page: async ({ page }, use) => {
		const errors = [];
		page.on('pageerror', (error) => errors.push(error.message));
		await use(page);
		expect(errors).toEqual([]);
	},
});

export { expect };

// axe-core kommt nur in den Test, nie in die ausgelieferte Oberfläche.
// Die Seite selbst lädt es nicht; der Test wertet es in ihr aus.
const axeSource = readFileSync(createRequire(import.meta.url).resolve('axe-core/axe.min.js'), 'utf8');

// Regeln von WCAG 2.0 bis 2.2, Stufen A und AA
const AXE_TAGS = ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'];

// Abgeschaltete Regeln, je mit Grund; derzeit keine
const AXE_DISABLED = [];

// Prüft den gerade gezeigten Zustand der Seite; jede Verletzung lässt den
// Test scheitern und steht mit Regel, Ziel und Hinweis in der Meldung.
export async function expectAccessible(page, state) {
	// Als String ausgewertet: so läuft es auch unter dem CSP der Seite
	if (!(await page.evaluate(() => 'axe' in window))) {
		await page.evaluate(axeSource);
	}
	const found = await page.evaluate(
		async ({ tags, disabled }) => {
			const rules = Object.fromEntries(disabled.map((id) => [id, { enabled: false }]));
			const result = await window.axe.run(document, { runOnly: { type: 'tag', values: tags }, rules, resultTypes: ['violations'] });
			return result.violations.map(
				(v) => v.id + ' (' + v.impact + '): ' + v.nodes.map((n) => n.target.join(' ') + ' – ' + n.failureSummary.replace(/\s+/g, ' ')).join(' | '),
			);
		},
		{ tags: AXE_TAGS, disabled: AXE_DISABLED },
	);
	expect(found, 'axe-core: ' + state).toEqual([]);
}
