// Wie die Oberflaeche Schritte zu Diensten ordnet. Konfiguration, Vorschau,
// Ausfuehrung und Diagnose zeigen dieselbe Ordnung - sie entsteht hier und
// nur hier, aus manifest.steps[].kind (E7: ein neuer Dienst braucht keine
// Aenderung an der Oberflaeche).
(function () {
  'use strict';

  // Schritt 60 installiert das Dashboard-Binary; die MQTT-Bruecke laeuft darin.
  var CORE_STEP = '60';
  var DASHBOARD_UNIT = 'energy-node-dashboard.service';
  // Optionale Systemschritte, die in der Ausfuehrung keine eigene Station
  // bekommen, sondern unter der eines anderen laufen: 35 (Opt-in-Freigabe
  // des Shelly-Wake-Webhooks) ist eine weitere Firewall-Regel. In der
  // Konfiguration bleibt er ein eigener Schalter.
  var RUN_GROUP_OF = { '35': '30' };

  // Gruppe je optionalem Systemschritt fuer die Konfiguration (Module). Die
  // Dienste mit service_id sind immer "services". Ein unbekannter Schritt
  // landet in "tuning", damit er nicht verschwindet.
  var GROUP_OF = { '15': 'tuning', '17': 'tuning', '35': 'tuning', '41': 'tuning', '40': 'services', '70': 'services', '87': 'ports', '89': 'example' };
  // Der Hinweis, der bei "Aus" oder bei der Vorgabe als Erstes steht.
  var DEFAULT_HINT = { services: '88', tuning: '17' };
  // Icon je Modul, aus dem Dashboard-Icon-Pool (Sprite oder energy-node:*).
  // Das Beispiel (89 ohne service_id) hat sein Symbol "play" fuer sich, siehe modules().
  var ICON_OF = { '88': 'automation', '81': 'solar-panel', '82': 'battery', '83': 'plug-smart', '84': 'lightning-bolt-circle',
    '85': 'tuya', '40': 'tailscale', '70': 'lock', '15': 'refresh', '17': 'drive', '35': 'network', '41': 'history' };
  var EXAMPLE_ICON = 'play';

  function optionalText(shell, key) {
    var text = shell.t(key);
    return text === key ? '' : text;
  }

  var Services = {
    CORE_STEP: CORE_STEP,
    DASHBOARD_UNIT: DASHBOARD_UNIT,
    GROUP_OF: GROUP_OF,
    DEFAULT_HINT: DEFAULT_HINT,
    ICON_OF: ICON_OF,
    // Die Bibliotheken, die scripts/build/lib/wheels.sh als eigene Wheels
    // baut (Vorschau und Diagnose). Ein Test haelt die Liste gegen das Skript.
    WHEEL_COMPONENTS: ['energy_node_common', 'battery_soc_core'],

    // isSelected: fuer Dienste ist ein fehlender Schluessel "aus", nie
    // "default" - sonst braechte ein Update einen neuen Dienst ungefragt
    // mit. Ein Systemschritt ohne Schluessel folgt dagegen der
    // Manifest-Vorgabe, wie step_selected und plan.sh (15 kam per Update).
    isSelected: function (step, selection) {
      if (!step.optional) {
        return true;
      }
      var steps = (selection && selection.steps) || null;
      if (steps && Object.prototype.hasOwnProperty.call(steps, step.id)) {
        return steps[step.id] === true;
      }
      return !step.service_id && !!steps && step.default === true;
    },

    // requiresMet: ein Schritt mit "requires" (manifest.json) zaehlt nur,
    // solange der benoetigte Schritt gewaehlt ist - 35 (Webhook-Port) nur
    // mit dem Shelly-Dienst 83. "requires" darf eine kommagetrennte Liste
    // sein ("81,83,88"): dann muessen alle gewaehlt sein. Fehlt ein
    // benoetigter Schritt im Manifest, ist die Bedingung nicht erfuellt.
    requiresMet: function (manifest, step, selection) {
      if (!step.requires) {
        return true;
      }
      var steps = (manifest && manifest.steps) || [];
      return String(step.requires).split(',').every(function (part) {
        var id = part.trim();
        var needed = steps.filter(function (s) { return s.id === id; })[0];
        return !!needed && Services.isSelected(needed, selection);
      });
    },

    // dropUnmet schaltet in der Auswahl jeden Schritt ab, dessen benoetigter
    // Schritt aus ist - sonst bliebe nach dem Abwaehlen von Shelly ein
    // unsichtbares Opt-in fuer den Webhook-Port gespeichert.
    dropUnmet: function (manifest, steps) {
      ((manifest && manifest.steps) || []).forEach(function (step) {
        if (step.requires && steps[step.id] === true && !Services.requiresMet(manifest, step, { steps: steps })) {
          steps[step.id] = false;
        }
      });
    },

    isKnown: function (step, selection) {
      return !!(selection && selection.steps && Object.prototype.hasOwnProperty.call(selection.steps, step.id));
    },

    serviceName: function (step, shell) {
      return optionalText(shell, 'service.' + step.service_id) || step.service_id;
    },

    stepName: function (id, shell) {
      return shell.t('step.' + id);
    },

    stepLabel: function (manifest, id, shell) {
      var step = ((manifest && manifest.steps) || []).filter(function (s) { return s.id === id; })[0];
      return step && step.service_id ? Services.serviceName(step, shell) : Services.stepName(id, shell);
    },

    // split: Dienste mit eigener Zeile, Geraete-Dienste, optionale
    // Systemschritte - jeweils in Manifest-Reihenfolge.
    split: function (manifest) {
      var out = { services: [], devices: [], system: [] };
      ((manifest && manifest.steps) || []).forEach(function (step) {
        if (step.service_id) {
          (step.kind === 'device' ? out.devices : out.services).push(step);
        } else if (step.optional && !step.ha_ports) {
          out.system.push(step);
        }
      });
      return out;
    },

    // runGroups: die Stationen der Ausfuehrung, eine je Schritt in
    // Manifest-Reihenfolge - so laufen sie auch, und die Leiste springt nie
    // zurueck. Dienste stehen wie Systemschritte in der Liste.
    runGroups: function (manifest, shell) {
      var steps = (manifest && manifest.steps) || [];
      var present = {};
      steps.forEach(function (step) { present[step.id] = true; });
      var groups = [];
      steps.forEach(function (step) {
        if (present[RUN_GROUP_OF[step.id]]) {
          return;
        }
        var ids = [step.id].concat(steps.filter(function (other) {
          return RUN_GROUP_OF[other.id] === step.id;
        }).map(function (other) { return other.id; }));
        groups.push({ key: 'step-' + step.id, label: Services.stepLabel(manifest, step.id, shell), ids: ids });
      });
      return groups;
    },

    // serviceUnits: die Dienste des Node mit ihrer Unit - MQTT-Bruecke und
    // Dashboard (Schritt 60) laufen immer, die uebrigen nach Auswahl.
    serviceUnits: function (manifest, selection, shell) {
      var parts = Services.split(manifest);
      return [{ key: 'bridge', name: shell.t('service.bridge'), on: true, unit: DASHBOARD_UNIT }]
        .concat(parts.services.concat(parts.devices).map(function (step) {
          return { key: step.id, name: Services.serviceName(step, shell), on: Services.isSelected(step, selection), unit: step.unit || '' };
        }))
        .concat([{ key: 'dashboard', name: shell.t('service.dashboard'), on: true, unit: DASHBOARD_UNIT }]);
    },

    // systemUpdatesText: die ausstehenden Systempakete (Schritt 15) mit dem
    // Stand der Paketlisten, "12 Updates · Stand 04.10.". Ohne Bericht
    // (apt-get fehlte oder scheiterte) leer, nie ein falsches "aktuell".
    systemUpdatesText: function (updates, shell) {
      if (!updates) {
        return '';
      }
      var text = updates.count ? shell.tn('system_updates.count', updates.count) : shell.t('system_updates.none');
      var day = window.Format.day(updates.checked_at, shell.lang);
      return day ? text + ' · ' + shell.t('system_updates.as_of', { day: day }) : text;
    },

    // systemPackagesText: "libssl3 3.0.11 → 3.0.13, openssl …" fuer die
    // Diagnose. Ein Paket ohne alte Version kaeme neu dazu.
    systemPackagesText: function (updates) {
      return ((updates && updates.packages) || []).map(function (pkg) {
        return pkg.name + ' ' + (pkg.from ? pkg.from + ' → ' : '') + pkg.to;
      }).join(', ');
    },

    // groupOfStep: in welcher Modul-Gruppe ein Schritt der Konfiguration
    // steht. Ein Dienst (service_id) ist "services", die Home-Assistant-Ports
    // (ha_ports, Schritt 87) "ports" - die Port-Gruppe hat ihre eigene Karte
    // und taucht in modules() nicht auf. Sonst GROUP_OF, sonst "tuning".
    // Der Name ist von groupOf (Diagnose, Stationen) verschieden.
    groupOfStep: function (step) {
      if (step.service_id) {
        return 'services';
      }
      if (step.ha_ports) {
        return 'ports';
      }
      return Object.prototype.hasOwnProperty.call(GROUP_OF, step.id) ? GROUP_OF[step.id] : 'tuning';
    },

    // labelOf: der Name eines Moduls, sonst die Bezeichnung des Schritts
    // (ein neuer Dienst ohne Katalogtext zeigt seine service_id).
    moduleName: function (manifest, id, shell) {
      return optionalText(shell, 'configure.module.' + id + '.name') || Services.stepLabel(manifest, id, shell);
    },

    // module: eine Kachel der Konfiguration. state ist die on/off-Variante
    // des Katalogs, hint der Langtext. available sagt, ob die Voraussetzung
    // (requires) erfuellt ist.
    module: function (manifest, step, selection, shell) {
      var id = step.id;
      var on = Services.isSelected(step, selection);
      var name = Services.moduleName(manifest, id, shell);
      var stateKey = 'configure.module.' + id + (on ? '.on' : '.off');
      var state = optionalText(shell, stateKey) || shell.t('configure.module.default.' + (on ? 'on' : 'off'));
      var hint = step.service_id
        ? optionalText(shell, 'configure.hint.service.' + step.service_id)
        : optionalText(shell, 'configure.hint.step.' + id);
      return {
        id: id,
        group: Services.groupOfStep(step),
        name: name,
        short: optionalText(shell, 'configure.module.' + id + '.short') || name,
        state: state,
        hint: hint,
        icon: ICON_OF[id] || 'device',
        on: on,
        known: Services.isKnown(step, selection),
        available: Services.requiresMet(manifest, step, selection),
      };
    },

    // modules: die Module der Konfiguration in drei Gruppen. services: Automation
    // zuerst, dann die Geraete in Manifest-Reihenfolge, dann Tailscale und
    // HTTPS. tuning: die optionalen Systemschritte, auch die nicht verfuegbaren
    // (die Oberflaeche blendet sie aus). example: das Beispiel, null bei
    // einem Update. count zaehlt nur die Dienste, die das Manifest hat.
    // unavailable: "Nicht verfuegbar: ..." fuer die Feinabstimmung.
    // Die Port-Gruppe (ha_ports) fehlt hier mit Absicht: sie hat eine eigene Karte.
    modules: function (manifest, selection, shell) {
      var steps = (manifest && manifest.steps) || [];
      var firstInstall = !!(shell.shared && shell.shared.firstInstall === true);
      var services = [];
      var tuning = [];
      var tuningSteps = [];
      var example = null;
      steps.forEach(function (step) {
        if (!step.service_id && !step.optional) {
          return;
        }
        var group = Services.groupOfStep(step);
        if (group === 'services') {
          services.push({ step: step, index: services.length, module: Services.module(manifest, step, selection, shell) });
        } else if (group === 'tuning') {
          tuning.push(Services.module(manifest, step, selection, shell));
          tuningSteps.push({ step: step, module: tuning[tuning.length - 1] });
        }
      });
      // Reihenfolge der Dienste: 88 (Automation) zuerst, dann Geraete, dann
      // die uebrigen (40, 70). Innerhalb einer Stufe bleibt die Manifest-Reihenfolge.
      var rank = function (entry) {
        if (entry.step.id === '88') {
          return 0;
        }
        return entry.step.kind === 'device' ? 1 : 2;
      };
      services.sort(function (a, b) { return rank(a) - rank(b) || a.index - b.index; });
      services = services.map(function (entry) { return entry.module; });

      // Das Beispiel ist der Schritt 89 OHNE service_id. Der Dienst 89 (modbus)
      // aus dem Update ist ein normaler Dienst in "services".
      var exampleStep = steps.filter(function (step) { return step.id === '89' && !step.service_id; })[0];
      if (exampleStep && (!exampleStep.first_install_only || firstInstall)) {
        example = Services.module(manifest, exampleStep, selection, shell);
        example.icon = EXAMPLE_ICON;
      }

      var unavailableItems = tuningSteps.filter(function (entry) {
        return !entry.module.available;
      }).map(function (entry) {
        var needs = String(entry.step.requires).split(',').map(function (part) {
          return Services.moduleName(manifest, part.trim(), shell);
        }).join(', ');
        return shell.t('configure.unavailable.item', { name: entry.module.name, needs: needs });
      });
      return {
        services: services,
        tuning: tuning,
        example: example,
        count: {
          on: services.filter(function (mod) { return mod.on; }).length,
          total: services.length,
        },
        unavailable: unavailableItems.length
          ? shell.t('configure.unavailable.list', { items: unavailableItems.join(', ') })
          : '',
      };
    },

    // Expertenmodus: die Vorlage der Geraetedatei, die Pruefung der Domain
    // (Kleinbuchstaben, Ziffern, Unterstrich) und der Geraeteliste (eine
    // JSON-Liste, sonst null) sowie die Vorschlaege aus den Komponenten.
    expertTemplate: '[{"id": "1", "name": "<Titel>", "data": {}, "options": {}}]',
    // Vorlage aus dem Hinweis der Komponente: jeder Schluessel landet in
    // data oder options, eine Vorgabe nur wenn sie einfach und nicht geheim ist.
    expertTemplateFor: function (domain, hint, title) {
      if (!hint || !hint.keys || !hint.keys.length) {
        return Services.expertTemplate;
      }
      var data = {};
      var options = {};
      hint.keys.forEach(function (item) {
        var value = null;
        var def = item.default;
        if (def !== null && def !== undefined && !item.secret) {
          value = JSON.parse(JSON.stringify(def));
        }
        if (item.where === 'options') {
          options[item.key] = value;
        } else {
          data[item.key] = value;
        }
      });
      return JSON.stringify([{ id: '1', name: title || domain, data: data, options: options }], null, 2);
    },
    // Zaehlt die leeren Felder (null oder leerer Text) in data und options
    // des ersten Eintrags, auch in verschachtelten Objekten und Listen.
    // Ungueltige Eingaben zaehlen als 0.
    expertEmptyFields: function (text) {
      var list;
      try {
        list = JSON.parse(text);
      } catch (err) {
        return 0;
      }
      if (!Array.isArray(list) || !list.length || !list[0]) {
        return 0;
      }
      var countEmpty = function (value) {
        if (value === null || value === '') {
          return 1;
        }
        if (!value || typeof value !== 'object') {
          return 0;
        }
        return Object.keys(value).reduce(function (sum, key) {
          return sum + countEmpty(value[key]);
        }, 0);
      };
      var count = 0;
      ['data', 'options'].forEach(function (part) {
        var values = list[0][part];
        if (!values || typeof values !== 'object') {
          return;
        }
        count += countEmpty(values);
      });
      return count;
    },
    // Die Eingabefelder zu den Hinweisen: je Schluessel eine Gruppe, ein
    // Abschnitt (Objekt) bekommt ein Feld je Unterschluessel. Die Werte kommen
    // aus dem ersten Eintrag des JSON, das die einzige Quelle bleibt.
    expertFields: function (hint, text) {
      if (!hint || !hint.keys) {
        return [];
      }
      var list = Services.parseExpertDevices(text);
      var first = (list && list[0]) || {};
      var isObject = function (value) {
        return !!value && typeof value === 'object' && !Array.isArray(value) && Object.keys(value).length > 0;
      };
      var shown = function (value) {
        if (value === null || value === undefined) {
          return '';
        }
        return typeof value === 'object' ? JSON.stringify(value) : String(value);
      };
      return hint.keys.slice(0, 40).map(function (item) {
        var part = first[item.where] || {};
        var value = part[item.key];
        // Unterfelder nur fuer Abschnitte, die die Integration selbst so
        // vorgibt. Ein getipptes Objekt bleibt ein Feld mit JSON.
        var nested = null;
        if (isObject(item.default) && (value === undefined || isObject(value))) {
          nested = Object.assign({}, item.default, value || {});
        }
        var paths = nested ? Object.keys(nested).map(function (name) { return [item.key, name]; }) : [[item.key]];
        return {
          id: item.where + '.' + item.key,
          key: item.key,
          title: item.label || item.key,
          showKey: !!item.label,
          description: item.description || '',
          required: !!item.required,
          secret: !!item.secret,
          nested: !!nested,
          inputs: paths.map(function (path) {
            var current = path.length > 1 ? (value || {})[path[1]] : value;
            return { id: item.where + '.' + path.join('.'), where: item.where, path: path, name: path[path.length - 1], value: shown(current), secret: !!item.secret };
          }),
        };
      });
    },
    // Setzt einen Feldwert in das JSON. Leer wird null. Text bleibt Text, wenn
    // das Feld geheim ist oder bisher Text enthielt, sonst gilt gueltiges JSON
    // (Zahl, true, Liste, Objekt) als solches. Ungueltiges JSON bleibt wie es ist.
    expertSetField: function (text, domain, input, raw) {
      var list = Services.parseExpertDevices(text);
      if (list === null) {
        return text;
      }
      if (!list.length || !list[0] || typeof list[0] !== 'object') {
        list = [{ id: '1', name: domain, data: {}, options: {} }];
      }
      var node = list[0][input.where] = list[0][input.where] || {};
      var path = input.path;
      for (var i = 0; i < path.length - 1; i++) {
        if (!node[path[i]] || typeof node[path[i]] !== 'object') {
          node[path[i]] = {};
        }
        node = node[path[i]];
      }
      var last = path[path.length - 1];
      var value = raw === '' ? null : raw;
      if (value !== null && !input.secret && typeof node[last] !== 'string') {
        try {
          value = JSON.parse(raw);
        } catch (err) {
          value = raw;
        }
      }
      node[last] = value;
      return JSON.stringify(list, null, 2);
    },
    // Die Angaben fuer den Prompt an einen Coding-Agenten. Nur die Hinweise und
    // die leere Vorlage, nie die eingetragenen Werte.
    expertPromptParams: function (domain, hint) {
      var keys = ((hint && hint.keys) || []).map(function (item) {
        var line = '- ' + item.where + '.' + item.key + (item.required ? ' (required)' : ' (optional)') + (item.secret ? ' (secret)' : '');
        var text = [item.label, item.description].filter(Boolean).join(': ');
        return text ? line + ' ' + text : line;
      });
      var template = hint && hint.keys && hint.keys.length
        ? Services.expertTemplateFor(domain, hint, domain)
        : Services.expertTemplate;
      return { domain: domain, keys: keys.join('\n') || '-', template: template };
    },
    expertDomainValid: function (domain) {
      return /^[a-z0-9_]+$/.test(domain);
    },
    parseExpertDevices: function (text) {
      try {
        var value = JSON.parse(text);
        return Array.isArray(value) ? value : null;
      } catch (err) {
        return null;
      }
    },
    expertSuggestions: function (components, query) {
      var q = String(query || '').toLowerCase();
      return (components || []).filter(function (item) {
        return !q || item.domain.indexOf(q) !== -1;
      });
    },

    // HACS-Ports (Projekt F). Ein HACS-Port ist ein Expertenport mit einer
    // Quelle je Domain: {kind, repo, commit, confirmed_commit}. Bestaetigt ist
    // nur der Commit, den das Kontrollkaestchen gesehen hat.
    hacsSources: function (ports, sources) {
      var out = {};
      (ports || []).forEach(function (domain) {
        var src = sources && sources[domain];
        if (src && src.kind === 'hacs') {
          out[domain] = { kind: 'hacs', repo: src.repo, commit: src.commit, confirmed_commit: src.confirmed_commit || '' };
        }
      });
      return out;
    },
    hacsIsSource: function (sources, domain) {
      return !!sources && !!sources[domain] && sources[domain].kind === 'hacs';
    },
    hacsConfirmed: function (sources, domain) {
      var src = sources && sources[domain];
      return !!src && !!src.commit && src.confirmed_commit === src.commit;
    },
    // hacsApplyReport: ein neuer Probebau. Ein anderer Commit als bisher nimmt
    // den Port aus der Auswahl und loescht die Bestaetigung. Ein Fehlschlag
    // und ein Core-Expertenport gleichen Namens lassen alles, wie es ist.
    hacsApplyReport: function (ports, sources, report) {
      var nextPorts = (ports || []).slice();
      var nextSources = Object.assign({}, sources || {});
      if (!report || report.status !== 'ok' || !report.source || !report.domain) {
        return { ports: nextPorts, sources: nextSources };
      }
      var domain = report.domain;
      var prev = nextSources[domain];
      var isHacs = !!prev && prev.kind === 'hacs';
      if (nextPorts.indexOf(domain) !== -1 && !isHacs) {
        return { ports: nextPorts, sources: nextSources };
      }
      var same = isHacs && prev.commit === report.source.commit;
      nextSources[domain] = {
        kind: 'hacs',
        repo: report.source.repo,
        commit: report.source.commit,
        confirmed_commit: same ? prev.confirmed_commit : '',
      };
      if (!same) {
        nextPorts = nextPorts.filter(function (item) { return item !== domain; });
      }
      return { ports: nextPorts, sources: nextSources };
    },
    // hacsWarning: "CODE: Text". Ein bekannter Code zeigt den Katalogtext,
    // sonst bleibt der Text, wie er kam.
    hacsWarning: function (text, t) {
      var at = String(text || '').indexOf(':');
      var code = (at === -1 ? String(text || '') : String(text).slice(0, at)).trim();
      if (/^[A-Z_]+$/.test(code)) {
        var key = 'configure.hacs.warning.' + code;
        var out = t(key);
        if (out !== key) {
          return out;
        }
      }
      return text;
    },
    // hacsReason: der Grund eines HACS-Berichts. Zuerst configure.hacs.reason,
    // dann die Gruende des Expertenbereichs, sonst der Bericht selbst.
    hacsReason: function (report, t) {
      var code = String(report.reason || '').split(' ')[0];
      if (code) {
        var keys = ['configure.hacs.reason.' + code, 'configure.expert.reason.' + code];
        for (var i = 0; i < keys.length; i++) {
          var out = t(keys[i]);
          if (out !== keys[i]) {
            return out;
          }
        }
      }
      return report.detail || report.reason || '';
    },
    // hacsRepoFrom: das Suchfeld als Repository, owner/name oder die GitHub-Adresse
    // (der Server nimmt beide). Sonst ''.
    hacsRepoFrom: function (text) {
      var value = String(text || '').trim();
      var short = /^[A-Za-z0-9_.-]+\/[A-Za-z0-9_.-]+$/;
      var url = /^https:\/\/github\.com\/[A-Za-z0-9_.-]+\/[A-Za-z0-9_.-]+$/;
      return short.test(value) || url.test(value) ? value : '';
    },
    // defaultExpertSource: der Schalter startet bei HACS, wenn die Auswahl einen HACS-Port traegt.
    defaultExpertSource: function (ports, sources) {
      return (ports || []).some(function (domain) {
        return Services.hacsIsSource(sources, domain);
      }) ? 'hacs' : 'core';
    },
    // reportDetail: das Detail eines Fehlschlags, nur bei DEPENDENCIES, UNSUPPORTED_TYPE,
    // HARDWARE_DISCOVERY und REQUIREMENTS, und nur wenn es nicht schon der Grundtext ist.
    reportDetail: function (report, text) {
      var code = String((report && report.reason) || '').split(' ')[0];
      var detail = String((report && report.detail) || '');
      var shown = ['DEPENDENCIES', 'UNSUPPORTED_TYPE', 'HARDWARE_DISCOVERY', 'REQUIREMENTS'].indexOf(code) !== -1;
      return shown && detail && detail !== text ? detail : '';
    },
    needsStates: function (names) {
      return (names || []).indexOf('helpers.event.async_track_state_change_event') !== -1;
    },
    // Links aus Berichten gehen nur an https-Adressen auf github.com.
    isGithubUrl: function (url) {
      return typeof url === 'string' && /^https:\/\/github\.com\/[^\s]+$/.test(url);
    },

    groupOf: function (groups, stepId) {
      for (var i = 0; i < groups.length; i++) {
        if (groups[i].ids.indexOf(stepId) >= 0) {
          return { number: i + 1, group: groups[i] };
        }
      }
      return null;
    },
  };

  window.Services = Services;
})();
