// Browser-Tests der DOM-Skripte (scripts/check.sh e2e). Die App läuft mit den
// Beispieldaten aus examples/preview/ (server.sh). Die Specs ändern diese
// Daten, deshalb startet check.sh je Browser eine eigene Instanz, und die
// Tests laufen nacheinander.
import { defineConfig, devices } from '@playwright/test';

export default defineConfig({
	testDir: '.',
	outputDir: '../.checkwork/e2e/results',
	workers: 1,
	forbidOnly: !!process.env.CI,
	reporter: 'line',
	use: { baseURL: 'http://127.0.0.1:8080', locale: 'en-GB', trace: 'retain-on-failure' },
	webServer: { command: 'sh e2e/server.sh', cwd: '..', url: 'http://127.0.0.1:8080/healthz' },
	projects: [
		{ name: 'chromium', use: devices['Desktop Chrome'] },
		{ name: 'firefox', use: devices['Desktop Firefox'] },
		{ name: 'webkit', use: devices['Desktop Safari'] },
	],
});
