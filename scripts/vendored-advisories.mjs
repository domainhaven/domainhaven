// Fragt die Sicherheitsmeldungen zu den eingebetteten Bibliotheken ab, wie
// sie in web/vendored.txt stehen, und scheitert bei jeder Meldung, die dort
// nicht als "known" steht. Schreibt nichts außer ins Log.
//
//   node scripts/vendored-advisories.mjs web/vendored.txt
//
// npm:<Paket>        OSV (https://osv.dev), enthält die GitHub-Advisories zu npm
// github:<Besitzer>/<Repository>
//                    die veröffentlichten Advisories dieses Repositorys bei
//                    GitHub; GH_TOKEN ist optional und hebt nur das Limit
//
// Nur Node selbst, keine Pakete; läuft lokal über scripts/check.sh im
// Node-Image aus scripts/tools.Dockerfile.
import { readFileSync } from 'node:fs';
import { pathToFileURL } from 'node:url';

const listFile = process.argv[2] ?? 'web/vendored.txt';

export function parseList(text) {
	const sources = new Map();
	const known = new Set();
	for (const raw of text.split(/\r?\n/)) {
		const line = raw.trim();
		if (line === '' || line.startsWith('#')) continue;
		const fields = line.split(/\s+/);
		if (fields[0] === 'known') {
			known.add(fields[1]);
			continue;
		}
		const [, , source, version] = fields;
		if (!source || !version) throw new Error(`incomplete line: ${line}`);
		sources.set(`${source}@${version}`, { source, version });
	}
	return { sources: [...sources.values()], known };
}

function parseVersion(v) {
	const m = /^v?(\d+)(?:\.(\d+))?(?:\.(\d+))?/.exec(v.trim());
	if (!m) return null;
	return [Number(m[1]), Number(m[2] ?? 0), Number(m[3] ?? 0)];
}

function compare(a, b) {
	for (let i = 0; i < 3; i++) if (a[i] !== b[i]) return a[i] - b[i];
	return 0;
}

// GitHub-Bereiche wie "< 2.1.1", ">= 1.0.0, < 1.4.2" oder "= 3.0.0". Was sich
// nicht lesen lässt, gilt als betroffen: lieber ein roter Lauf zu viel.
export function inRange(version, range) {
	if (!range) return true;
	const v = parseVersion(version);
	if (!v) return true;
	for (const part of range.split(',')) {
		const m = /^\s*(<=|>=|<|>|=)?\s*(\S+)\s*$/.exec(part);
		const bound = m && parseVersion(m[2]);
		if (!bound) return true;
		const c = compare(v, bound);
		const ok = { '<': c < 0, '<=': c <= 0, '>': c > 0, '>=': c >= 0, '=': c === 0 }[m[1] ?? '='];
		if (!ok) return false;
	}
	return true;
}

async function fetchJSON(url, init = {}) {
	const res = await fetch(url, { ...init, signal: AbortSignal.timeout(30000) });
	if (!res.ok) throw new Error(`${url}: HTTP ${res.status}`);
	return res.json();
}

async function npmAdvisories(name, version) {
	const out = [];
	let pageToken;
	do {
		const body = { package: { ecosystem: 'npm', name }, version };
		if (pageToken) body.page_token = pageToken;
		const data = await fetchJSON('https://api.osv.dev/v1/query', {
			method: 'POST',
			headers: { 'content-type': 'application/json' },
			body: JSON.stringify(body),
		});
		for (const vuln of data.vulns ?? []) {
			if (vuln.withdrawn) continue;
			out.push({ id: vuln.id, aliases: vuln.aliases ?? [], summary: vuln.summary ?? '' });
		}
		pageToken = data.next_page_token;
	} while (pageToken);
	return out;
}

async function githubAdvisories(repo, version) {
	const headers = { accept: 'application/vnd.github+json', 'x-github-api-version': '2022-11-28' };
	if (process.env.GH_TOKEN) headers.authorization = `Bearer ${process.env.GH_TOKEN}`;
	const out = [];
	for (let page = 1; ; page++) {
		const data = await fetchJSON(
			`https://api.github.com/repos/${repo}/security-advisories?state=published&per_page=100&page=${page}`,
			{ headers },
		);
		for (const adv of data) {
			const vulns = adv.vulnerabilities ?? [];
			const affected = vulns.length === 0 || vulns.some((x) => inRange(version, x.vulnerable_version_range));
			if (!affected) continue;
			out.push({ id: adv.ghsa_id, aliases: adv.cve_id ? [adv.cve_id] : [], summary: adv.summary ?? '' });
		}
		if (data.length < 100) break;
	}
	return out;
}

async function main() {
	const { sources, known } = parseList(readFileSync(listFile, 'utf8'));
	const seen = new Set();
	let unknown = 0;
	for (const { source, version } of sources) {
		const [kind, name] = source.split(/:(.*)/s);
		let advisories;
		if (kind === 'npm') advisories = await npmAdvisories(name, version);
		else if (kind === 'github') advisories = await githubAdvisories(name, version);
		else throw new Error(`unknown source: ${source}`);

		if (advisories.length === 0) console.log(`${source} ${version}: no advisories`);
		for (const adv of advisories) {
			const ids = [adv.id, ...adv.aliases];
			const match = ids.find((id) => known.has(id));
			if (match) {
				seen.add(match);
				console.log(`${source} ${version}: ${adv.id} (known)`);
				continue;
			}
			unknown++;
			console.log(`::error::${source} ${version}: ${adv.id} ${adv.summary}`);
		}
	}
	for (const id of known) {
		if (!seen.has(id)) console.log(`::notice::${id} is listed as known but no longer reported; remove it from ${listFile}.`);
	}
	if (unknown > 0) {
		console.log(`${unknown} new advisory/advisories: check them and update the library or list them as known (docs/checks.md#embedded-libraries).`);
		process.exit(1);
	}
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
	main().catch((err) => {
		console.error(`::error::${err.message}`);
		process.exit(2);
	});
}
