// Bildschirm Vorschau (Vorlage Aktualisieren) - der Bildschirm, den Plan D
// unveraendert ins Dashboard einbaut. Er spricht nur /api/* und veraendert
// bis "Aktualisieren" nichts.
(function () {
  'use strict';

  var WHEEL_COMPONENTS = window.Services.WHEEL_COMPONENTS;
  // dashboard traegt die Bundle-Version (make_bundle.sh) - sie steht in der
  // Versionsleiste, nicht in der Liste.
  var PACKAGE = 'dashboard';
  var PLAIN = ['bootstrap', 'services', 'energy_node_common', 'battery_soc_core'];

  function plain(version) {
    return window.Format.plainVersion(version);
  }

  var PreviewModel = {
    WHEEL_COMPONENTS: WHEEL_COMPONENTS,

    // serviceVersions: je gewaehltem Dienst seine eigene Version aus dem
    // Plan (von/nach) - sie ersetzt die Sammelzeile "services". Ein fehlendes
    // "von" ist neu, ausser der Plan nennt die Version unbekannt (ein
    // installiertes Manifest von vor den Dienstversionen).
    serviceVersions: function (plan, manifest, shell) {
      var byId = {};
      ((manifest && manifest.steps) || []).forEach(function (step) { byId[step.id] = step; });
      var rows = [];
      ((plan && plan.steps) || []).forEach(function (step) {
        var entry = byId[step.id];
        if (!entry || !entry.service_id || step.state === 'deselected' || !step.to) {
          return;
        }
        var from = step.from ? plain(step.from) : null;
        var to = plain(step.to);
        rows.push({
          key: 'service-' + step.id, changed: from !== to,
          label: window.Services.serviceName(entry, shell), em: '',
          from: from !== null ? from : shell.t(step.restart === 'unknown' ? 'component.unknown' : 'component.new'),
          to: to,
        });
      });
      return rows;
    },

    components: function (plan, shell, manifest) {
      var all = (plan && plan.components) || {};
      var services = PreviewModel.serviceVersions(plan, manifest, shell);
      var rank = function (name) {
        if (PLAIN.indexOf(name) >= 0) {
          return PLAIN.indexOf(name);
        }
        return WHEEL_COMPONENTS.indexOf(name) >= 0 ? 10 + WHEEL_COMPONENTS.indexOf(name) : 100;
      };
      var names = Object.keys(all).filter(function (name) { return name !== PACKAGE; }).sort(function (a, b) {
        return rank(a) - rank(b) || (a < b ? -1 : a > b ? 1 : 0);
      });
      var rows = [];
      var unchangedDependencies = 0;
      names.forEach(function (name) {
        if (name === 'services' && services.length) {
          rows.push.apply(rows, services);
          return;
        }
        var delta = all[name];
        var from = delta.from === null || delta.from === undefined ? null : plain(delta.from);
        var to = plain(delta.to);
        var changed = from !== to;
        var kind = PLAIN.indexOf(name) >= 0 ? 'plain' : WHEEL_COMPONENTS.indexOf(name) >= 0 ? 'wheel' : 'dependency';
        if (kind === 'dependency' && !changed) {
          unchangedDependencies += 1;
          return;
        }
        rows.push({
          key: name, changed: changed,
          label: shell.t(kind === 'plain' ? 'component.' + name : 'component.' + kind),
          em: kind === 'plain' ? '' : name,
          from: from === null ? shell.t('component.new') : from,
          to: to,
        });
      });
      if (unchangedDependencies) {
        rows.push({ key: 'rest', changed: false, label: shell.t('component.rest'), em: '', from: '', to: shell.t('component.unchanged') });
      }
      return rows;
    },

    // restart: die Units, die neu starten, je mit ihrem Grund. Ein Dienst
    // startet nur neu, wenn der Plan ihm einen Grund gibt (step.restart,
    // restart_rule.py) oder "Alle neu starten" an ist. Schritt 60 hat keine
    // Unit im Manifest - er ist das Dashboard und laeuft wie bisher immer mit.
    restart: function (plan, manifest, shell, restartAll) {
      var core = window.Services.CORE_STEP;
      var rows = [];
      var seen = {};
      ((plan && plan.steps) || []).forEach(function (step) {
        if (step.state !== 'pending') {
          return;
        }
        var unit = step.unit || (step.id === core ? window.Services.DASHBOARD_UNIT : '');
        var isService = !!step.unit;
        if (!unit || seen[unit] || (isService && !restartAll && !step.restart)) {
          return;
        }
        seen[unit] = true;
        var reason = isService ? step.restart || 'all' : 'package';
        rows.push({ unit: unit, reason: shell.t('preview.restart.reason.' + reason) });
      });
      return rows;
    },

    // applyRestart: die Neustarte von "Auswahl anwenden" (apply_steps des
    // Plans). Schritt 65 laedt das Dashboard neu, damit es die Auswahl
    // uebernimmt. Jeder andere Schritt startet, wenn er in der Auswahl an ist,
    // sonst stoppt er.
    applyRestart: function (plan, manifest, selection, shell) {
      var CONFIG_STEP = '65';
      var byId = {};
      ((manifest && manifest.steps) || []).forEach(function (step) { byId[step.id] = step; });
      var on = (selection && selection.steps) || {};
      var rows = [];
      ((plan && plan.apply_steps) || []).forEach(function (id) {
        if (id === CONFIG_STEP) {
          rows.push({ unit: window.Services.DASHBOARD_UNIT, reason: shell.t('preview.restart.reason.config') });
          return;
        }
        var entry = byId[id];
        if (!entry || !entry.unit) {
          return;
        }
        rows.push({ unit: entry.unit, reason: shell.t(on[id] === true ? 'preview.restart.reason.start' : 'preview.restart.reason.stop') });
      });
      return rows;
    },

    kept: function (plan, manifest, shell) {
      var serviceIds = ((manifest && manifest.steps) || []).filter(function (s) { return s.service_id; }).map(function (s) { return s.id; });
      return ((plan && plan.steps) || [])
        .filter(function (step) { return step.state === 'done' && serviceIds.indexOf(step.id) < 0; })
        .map(function (step) { return window.Services.stepName(step.id, shell); })
        .join(' · ');
    },
  };

  window.PreviewModel = PreviewModel;
  window.Screens = window.Screens || {};
  window.Screens.screenPreview = function screenPreview() {
    return {
      plan: null,
      // Systempakete (Schritt 15) auf Abfrage: '' = nicht gefragt, 'busy',
      // 'done'. updatesView null heisst nicht ermittelbar.
      updatesState: '',
      updatesView: null,
      manifest: null,
      busy: false,
      // Zaehlzeile "Was ist neu" (aus /api/changelog); null, solange sie fehlt.
      changelog: null,
      restartAll: false,

      get shell() {
        return window.Installer.shell;
      },

      get selection() {
        return this.shell.shared.selection;
      },

      init() {
        return this.load();
      },

      async load() {
        this.busy = true;
        this.shell.error = null;
        this.shell.progress = 'preview.progress.loading';
        var shared = this.shell.shared;
        try {
          var results = await Promise.all([
            shared.manifest ? Promise.resolve(shared.manifest) : window.Api.get('/api/manifest'),
            window.Api.get('/api/selection'),
            window.Api.get('/api/plan'),
          ]);
          this.manifest = shared.manifest = results[0];
          shared.selection = results[1];
          this.plan = shared.plan = results[2];
          if (!shared.selectionAtEntry) {
            shared.selectionAtEntry = JSON.parse(JSON.stringify(results[1]));
          }
        } catch (err) {
          this.shell.fail(err);
        } finally {
          this.busy = false;
          this.shell.progress = null;
        }
        await this.loadChangelog();
      },

      // Best effort: ein Paket ohne Changelog, ein Wirt ohne die Faehigkeit oder
      // ein Lesefehler nehmen der Vorschau nur die Zusammenfassung, nie mehr.
      async loadChangelog() {
        this.changelog = null;
        try {
          var view = await window.Api.get('/api/changelog');
          // Gezaehlt werden die Highlights, sofern der Changelog welche markiert
          // (die Seite oeffnet auch auf ihnen), sonst alle Eintraege.
          var model = window.ChangelogModel;
          this.changelog = model.summarize(model.focus(model.slice(view)));
        } catch (err) {
          this.changelog = null;
        }
      },

      get whatsNew() {
        return !!this.changelog && this.changelog.total > 0;
      },

      // "3 Neuerungen · 2 Korrekturen · 1 Breaking Change"
      get whatsNewLine() {
        if (!this.changelog) {
          return '';
        }
        var shell = this.shell;
        var summary = this.changelog;
        var out = [];
        [['feat', 'changelog.count.feat'], ['fix', 'changelog.count.fix'], ['other', 'changelog.count.other'], ['breaking', 'changelog.count.breaking']].forEach(function (pair) {
          if (summary[pair[0]] > 0) {
            out.push(shell.tn(pair[1], summary[pair[0]]));
          }
        });
        return out.join(' · ');
      },

      openChangelog() {
        this.shell.shared.changelogFrom = 'preview';
        this.shell.go('changelog');
      },

      get fromVersion() {
        var delta = this.plan && this.plan.components && this.plan.components.dashboard;
        return delta && delta.from ? plain(delta.from) : '';
      },

      get toVersion() {
        return this.plan ? plain(this.plan.bundle_version) : '';
      },

      get selectionChanged() {
        var before = this.shell.shared.selectionAtEntry;
        if (!before || !this.selection) {
          return false;
        }
        var on = function (steps) {
          return Object.keys(steps || {}).filter(function (id) { return steps[id] === true; }).sort().join(',');
        };
        var ports = function (sel) { return ((sel && sel.ha_ports) || []).slice().sort().join(','); };
        // Expertenports: die Liste und die Geraetedateien (Inhalt, nicht Schreibweise).
        var expert = function (sel) { return ((sel && sel.ha_ports_expert) || []).slice().sort().join(','); };
        var devices = function (sel) {
          var map = (sel && sel.ha_ports_expert_devices) || {};
          return Object.keys(map).sort().map(function (domain) { return domain + '=' + JSON.stringify(map[domain]); }).join('|');
        };
        return on(before.steps) !== on(this.selection.steps) || ports(before) !== ports(this.selection) ||
          expert(before) !== expert(this.selection) || devices(before) !== devices(this.selection);
      },

      // Die gewaehlten Expertenports, in der Zusammenfassung mit Kennzeichnung.
      get expertPortList() {
        return ((this.selection && this.selection.ha_ports_expert) || []).slice();
      },

      // HACS-Ports tragen ihre eigene Kennzeichnung, wie im Expertenbereich.
      expertTagText(domain) {
        var sources = this.selection && this.selection.ha_ports_expert_sources;
        return window.I18n.t(window.Services.hacsIsSource(sources, domain) ? 'configure.hacs.tag' : 'configure.expert.tag');
      },

      get note() {
        if (!this.manifest) {
          return '';
        }
        return this.manifest.arch + ' · ' + this.shell.t(this.selectionChanged ? 'preview.selection.changed' : 'preview.selection.unchanged');
      },

      get components() {
        return this.plan ? PreviewModel.components(this.plan, this.shell, this.manifest) : [];
      },

      get restart() {
        if (!this.plan || !this.manifest) {
          return [];
        }
        return this.applyOffered
          ? PreviewModel.applyRestart(this.plan, this.manifest, this.selection, this.shell)
          : PreviewModel.restart(this.plan, this.manifest, this.shell, this.restartAll);
      },

      // "Auswahl anwenden" ersetzt "Aktualisieren", sobald der Plan Schritte
      // dafuer nennt (apply_steps): die Auswahl weicht von der installierten ab.
      // applyOffered bleibt auch waehrend des Laufs an, damit der Knopf und die
      // Neustartliste nicht zurueckspringen. canApplySelection ist nur der Schutz.
      get applyOffered() {
        return !!(this.plan && this.plan.apply_steps && this.plan.apply_steps.length);
      },

      get canApplySelection() {
        return this.applyOffered && !this.busy;
      },

      get keepNames() {
        return this.plan && this.manifest ? PreviewModel.kept(this.plan, this.manifest, this.shell) : '';
      },

      // Die Module der Vorschau (Vorlage Aktualisieren): services wie in der
      // Konfiguration, tuning nur die verfuegbaren. isNew: nicht in der Auswahl
      // des Knotens (ein neuer Dienst im Paket). Null ohne Manifest oder Auswahl.
      get mods() {
        if (!this.manifest || !this.selection) {
          return null;
        }
        var mods = window.Services.modules(this.manifest, this.selection, this.shell);
        var mark = function (mod) {
          mod.isNew = mod.known === false;
          return mod;
        };
        return {
          services: mods.services.map(mark),
          tuning: mods.tuning.filter(function (mod) { return mod.available === true; }).map(mark),
        };
      },

      // Die Zeile unter der Feinabstimmung: nur, wenn Systempakete (Schritt 15)
      // dort steht. Sie nennt die ausstehenden Pakete erst auf Abfrage.
      get updatesLine() {
        var mods = this.mods;
        if (!mods || !mods.tuning.some(function (mod) { return mod.id === '15'; })) {
          return null;
        }
        var updates = this.updatesPart();
        return updates.detail || updates.check ? updates : null;
      },

      updatesPart() {
        var shell = this.shell;
        if (this.updatesState === 'busy') {
          return { detail: shell.t('system_updates.checking'), check: false };
        }
        if (this.updatesState === 'done' && this.updatesView) {
          return { detail: window.Services.systemUpdatesText(this.updatesView, shell), check: false };
        }
        if (this.updatesState === 'done') {
          return { detail: shell.t('system_updates.unknown'), check: true };
        }
        return { detail: '', check: true };
      },

      // checkUpdates zaehlt auf dem letzten Stand der Paketlisten. Ein Fehler
      // ist nur "nicht ermittelbar", kein Banner: die Vorschau stimmt sonst.
      async checkUpdates() {
        this.updatesState = 'busy';
        try {
          this.updatesView = await window.Api.get('/api/system-updates');
        } catch (err) {
          this.updatesView = null;
        } finally {
          this.updatesState = 'done';
        }
      },

      get canStart() {
        return !!this.plan && !this.busy;
      },

      get showReuse() {
        return !!this.shell.bootstrap && this.shell.bootstrap.host === 'installer';
      },

      editServices() {
        this.shell.shared.servicesOnly = true;
        this.shell.go('configure');
      },

      async start() {
        if (!this.canStart) {
          return;
        }
        this.busy = true;
        this.shell.error = null;
        try {
          var body = { mode: 'redeploy' };
          if (this.restartAll) {
            body.restart_all = true;
          }
          var response = await window.Api.post('/api/run', body);
          this.shell.shared.selectionAtEntry = null;
          this.shell.startRun(response, { mode: 'redeploy' });
        } catch (err) {
          this.shell.fail(err);
        } finally {
          this.busy = false;
        }
      },

      async applySelection() {
        if (!this.canApplySelection) {
          return;
        }
        this.busy = true;
        this.shell.error = null;
        try {
          var response = await window.Api.post('/api/run', { mode: 'apply-selection' });
          this.shell.shared.selectionAtEntry = null;
          this.shell.startRun(response, { mode: 'apply-selection', steps: this.plan.apply_steps });
        } catch (err) {
          this.shell.fail(err);
        } finally {
          this.busy = false;
        }
      },

      async cancel() {
        var shared = this.shell.shared;
        if (this.selectionChanged) {
          try {
            // Die gemerkten Werte gehen vollstaendig zurueck, auch leere: eine
            // leere Liste oder Map leert den Expertenteil, ein fehlendes Feld
            // liesse ihn stehen.
            var entry = shared.selectionAtEntry;
            shared.selection = await window.Api.put('/api/selection', {
              steps: entry.steps,
              ha_ports: entry.ha_ports || [],
              ha_ports_expert: entry.ha_ports_expert || [],
              ha_ports_expert_devices: entry.ha_ports_expert_devices || {},
              ha_ports_expert_sources: entry.ha_ports_expert_sources || {},
              ha_ports_expert_polling: entry.ha_ports_expert_polling || {},
            });
          } catch (err) {
            this.shell.fail(err);
            return;
          }
        }
        shared.selectionAtEntry = null;
        if (this.shell.bootstrap && this.shell.bootstrap.needs_connection) {
          this.shell.back('connect');
          return;
        }
        // Im Dashboard (Plan D) gibt es keinen "Verbindung"-Bildschirm, zu
        // dem needs_connection sonst zurueckfuehrt - ohne diesen Zweig
        // laedt Abbrechen hier nur die Vorschau neu. Faellt die Vorschau
        // selbst schon (z.B. MANIFEST_UNREADABLE, weil noch kein Bundle
        // bereitliegt), wiederholte das denselben Fehler statt den Nutzer
        // je wieder herauszulassen.
        if (this.shell.bootstrap && this.shell.bootstrap.host === 'dashboard') {
          this.shell.backToDashboard();
          return;
        }
        await this.load();
      },
    };
  };
})();
