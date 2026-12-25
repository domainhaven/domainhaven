// Reine Funktionen der Formulare: Konten auf der Seite "Registrars"
// (registrars.js, window.DomainHavenCore.accounts) und Domain abfragen und
// anlegen auf der Seite "Add domain" (add-domain.js,
// window.DomainHavenCore.lookup). core.js muss vorher geladen sein.
(function (root, factory) {
	'use strict';
	if (typeof module === 'object' && module.exports) {
		module.exports = factory(require('./core.js'));
	} else {
		Object.assign(root.DomainHavenCore, factory(root.DomainHavenCore));
	}
})(this, function (core) {
	'use strict';

	var translate = core.translate;

	// --- Konten (Seite "Registrars") ---

	// Gleiche Regel wie registrar.DefaultRef in Go
	function defaultRef(adapter, id, name) {
		var prefix = 'DOMAINHAVEN_' + adapter + '_';
		if (id !== adapter) {
			var rest = id.indexOf(adapter + '-') === 0 ? id.slice(adapter.length + 1) : id;
			prefix += (rest || 'main').replace(/-/g, '_') + '_';
		}
		return (prefix + name).toUpperCase();
	}

	// Erste freie ID: inwx-main, dann inwx-2, inwx-3 …
	function freeId(data, adapter) {
		var taken = {};
		data.accounts.forEach(function (a) {
			taken[a.id] = true;
		});
		var candidate = adapter + '-main';
		for (var n = 2; taken[candidate]; n++) {
			candidate = adapter + '-' + n;
		}
		return candidate;
	}

	function findSpec(data, adapter) {
		for (var i = 0; i < data.adapters.length; i++) {
			if (data.adapters[i].adapter === adapter) {
				return data.adapters[i];
			}
		}
		return null;
	}

	function secretLabel(texts, name) {
		var labels = texts.secretLabels || {};
		return labels[name] || name;
	}

	function syncText(texts, sync) {
		switch (sync) {
			case 'started':
				return translate(texts, 'syncStarted');
			case 'running':
				return translate(texts, 'syncRunning');
			case 'off':
				return translate(texts, 'syncOff');
			case 'failed':
				return translate(texts, 'syncFailed');
		}
		return '';
	}

	function hasMissingSecret(account) {
		return account.secrets.some(function (s) {
			return !s.set;
		});
	}

	function accountMeta(texts, account) {
		var meta = [account.id, account.adapter];
		if (account.endpoint) {
			meta.push(account.endpoint);
		}
		if (!account.api) {
			meta.push(translate(texts, 'noApi'));
		}
		if (account.origin === 'detected') {
			meta.push(translate(texts, 'detected'));
		}
		return meta.join(' · ');
	}

	// mode ist 'edit' (Konto aus config.json), 'adopt' (erkanntes Konto in
	// config.json übernehmen) oder leer (neues Konto)
	function formTitle(texts, account, mode) {
		if (mode === 'edit') {
			return translate(texts, 'editTitle', { id: account.id });
		}
		if (account !== null) {
			return translate(texts, 'adoptTitle', { id: account.id });
		}
		return translate(texts, 'addTitle');
	}

	function secretFieldLabel(texts, secret) {
		return secretLabel(texts, secret.name) + (secret.required ? '*' : ' (' + translate(texts, 'optional') + ')');
	}

	// Gespeicherter Verweis eines Kontos für ein Secret, sonst null
	function existingRef(account, adapter, name) {
		var ref = null;
		if (account && account.adapter === adapter) {
			account.secrets.forEach(function (x) {
				if (x.name === name) {
					ref = x.ref;
				}
			});
		}
		return ref;
	}

	// Fehler je Feld aus einer Antwort mit fields oder einem einzelnen field
	function fieldErrors(data) {
		return (data && data.fields) || (data && data.field ? [{ field: data.field, error: data.error }] : []);
	}

	// --- Domain abfragen und anlegen (Seite "Add domain") ---

	function formValue(data, name) {
		var v = data.get(name);
		return typeof v === 'string' ? v.trim() : '';
	}

	function day(iso) {
		return iso ? String(iso).slice(0, 10) : '';
	}

	function lookupTitle(data) {
		return data.unicode === data.domain ? data.domain : data.unicode + ' (' + data.domain + ')';
	}

	// Antwort eines Kontos: aus seinen Domains des letzten erfolgreichen
	// Syncs (synced_at); ohne erfolgreichen Sync gibt es keine Antwort
	function accountText(a) {
		if (a.synced_at) {
			return a.managed ? 'manages this domain; it is added by the sync' : 'does not manage this domain';
		}
		return a.error ? 'not synced yet; the last sync failed: ' + a.error : 'not synced yet; the next sync fetches its domains';
	}

	// Zeilen [Bezeichnung, Text] des Abfrageergebnisses; leere Texte zeigt
	// die Seite nicht
	function lookupFacts(data) {
		var facts = [];
		(data.existing || []).forEach(function (e) {
			facts.push(['Already in DomainHaven', (e.source === 'manual' ? 'entered by hand' : 'from the registrar API') + (e.account ? ', account ' + e.account : '')]);
		});
		(data.accounts || []).forEach(function (a) {
			facts.push(['Account ' + a.label, accountText(a)]);
		});
		if (!data.accounts || data.accounts.length === 0) {
			facts.push(['Registrar accounts', 'none with an API configured']);
		}
		var rdap = data.rdap;
		if (!rdap) {
			facts.push(['RDAP', 'switched off']);
		} else {
			if (rdap.last_success) {
				facts.push(['Registrar (RDAP)', rdap.registrar]);
				facts.push(['Expires (RDAP)', day(rdap.expires) || 'not published']);
				facts.push(['Registered (RDAP)', day(rdap.registered)]);
				facts.push(['Status (RDAP)', (rdap.status || []).join(', ')]);
				facts.push(['Name servers (RDAP)', (rdap.nameservers || []).join(', ')]);
			}
			facts.push(['RDAP', rdap.error || 'ok, server ' + rdap.server]);
		}
		return facts.filter(function (fact) {
			return fact[1] !== undefined && fact[1] !== null && fact[1] !== '';
		});
	}

	// Domain ins Speicherformular übernehmen, wenn es sie noch nicht gibt
	function lookupPrefill(data) {
		if (data.existing && data.existing.length > 0) {
			return null;
		}
		return data.unicode || data.domain;
	}

	function saveBody(data) {
		return {
			domain: formValue(data, 'domain'),
			account: formValue(data, 'account'),
			expires: formValue(data, 'expires'),
			renewal: formValue(data, 'renewal_cost'),
			currency: formValue(data, 'currency'),
			notes: formValue(data, 'notes'),
		};
	}

	return {
		accounts: {
			defaultRef: defaultRef,
			freeId: freeId,
			findSpec: findSpec,
			secretLabel: secretLabel,
			syncText: syncText,
			hasMissingSecret: hasMissingSecret,
			accountMeta: accountMeta,
			formTitle: formTitle,
			secretFieldLabel: secretFieldLabel,
			existingRef: existingRef,
			fieldErrors: fieldErrors,
		},
		lookup: {
			formValue: formValue,
			day: day,
			lookupTitle: lookupTitle,
			lookupFacts: lookupFacts,
			lookupPrefill: lookupPrefill,
			saveBody: saveBody,
		},
	};
});
