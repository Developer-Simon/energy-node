// Bildschirm Konfiguration (Vorlage Konfiguration). Der Knopf "Weiter" fuehrt
// zum Dashboard, dort beginnt mit "Installation starten" der Lauf. Im
// Nur-Dienste-Modus ("Dienste aendern" aus der Vorschau) nur die Auswahl.
(function () {
  'use strict';

  function clonePlain(value) {
    return JSON.parse(JSON.stringify(value));
  }

  // Das Ziel einer Zeile wie im gespeicherten Block: mit Einheit, wenn der Schluessel sie hat.
  function pollingTargetOf(line) {
    if (line.target.indexOf('coordinator:') === 0 || !line.unit) {
      return line.target;
    }
    return line.target + ':' + line.unit;
  }

  window.Screens = window.Screens || {};
  window.Screens.screenConfigure = function screenConfigure() {
    return {
      manifest: null,
      steps: {},
      haPorts: [],
      portsView: null,
      portFallbackIcon: 'M6 6h12v12H6zM9 3v3M15 3v3M9 18v3M15 18v3M3 9h3M3 15h3M18 9h3M18 15h3',
      portOrder: [],
      portsReturnFocus: null,
      portsAll: false,
      portsQuery: '',
      mqttUser: '',
      mqttPassword: '',
      adminPassword: '',
      showMqtt: false,
      showAdmin: false,
      hotspotPassword: '',
      showHotspot: false,
      targetUser: '',
      targetBase: '',
      busy: false,
      // Expertenmodus: Einklappen, Angebot und Probebau-Berichte je Domain,
      // die gewaehlten Expertenports und ihre Geraetedateien als Text.
      expertOpen: false,
      expertView: null,
      expertQuery: '',
      expertDomain: '',
      expertReports: {},
      expertBusy: false,
      expertLoading: false,
      expertConfirm: false,
      expertPorts: [],
      expertDeviceText: {},
      // HACS (Projekt F): die Quelle je HACS-Port, die Suche im Verzeichnis und
      // der letzte Probebau aus einem HACS-Repository.
      expertSources: {},
      // Der Schalter zwischen Home Assistant und HACS, und je Quelle ihr eigener Suchtext.
      expertSource: 'core',
      hacsView: null,
      hacsQuery: '',
      hacsReport: null,
      hacsBuildRepo: '',
      hacsBusy: false,
      hacsLoading: false,
      // Der Prompt fuer den Coding-Agenten: kurz "Kopiert", ohne Zwischenablage
      // der Text zum Markieren.
      expertPromptCopied: false,
      expertPromptText: '',
      // Die Karte "Abfragen": je Domain ein Formular (PollingForm), und der
      // gespeicherte Block aus der Auswahl, aus dem es beim Laden entsteht.
      pollingForms: {},
      pollingSaved: {},

      get shell() {
        return window.Installer.shell;
      },

      get servicesOnly() {
        return this.shell.shared.servicesOnly;
      },

      async init() {
        this.busy = true;
        try {
          var shared = this.shell.shared;
          var results = await Promise.all([
            shared.manifest ? Promise.resolve(shared.manifest) : window.Api.get('/api/manifest'),
            shared.selection ? Promise.resolve(shared.selection) : window.Api.get('/api/selection'),
          ]);
          shared.manifest = results[0];
          shared.selection = results[1];
          // Erstinstallation: die allererste Auswahl stammt aus der Vorgabe des
          // Manifests. Spaetere Ladevorgaenge aendern das nicht mehr.
          if (shared.firstInstall === undefined) {
            shared.firstInstall = results[1].source === 'manifest-default';
          }
          this.manifest = results[0];
          this.steps = Object.assign({}, results[1].steps);
          this.haPorts = (results[1].ha_ports || []).slice();
          this.expertPorts = (results[1].ha_ports_expert || []).slice();
          this.expertSources = Object.assign({}, results[1].ha_ports_expert_sources || {});
          var savedDevices = results[1].ha_ports_expert_devices || {};
          var deviceText = {};
          Object.keys(savedDevices).forEach(function (domain) {
            deviceText[domain] = JSON.stringify(savedDevices[domain], null, 2);
          });
          this.expertDeviceText = deviceText;
          this.pollingSaved = clonePlain(results[1].ha_ports_expert_polling || {});
          window.Services.dropUnmet(this.manifest, this.steps);
          // Ein allgemeines Bundle traegt kein Ziel: dann gilt der Benutzer,
          // mit dem die Verbindung besteht, und sein Heimatverzeichnis.
          var loginUser = (shared.target && shared.target.user) || '';
          this.targetUser = this.manifest.target_user || loginUser;
          this.targetBase = this.manifest.target_base || (this.targetUser ? '/home/' + this.targetUser : '');
          this.mqttUser = this.manifest.target_user || loginUser;
          // Zurueck vom Dashboard: die Eingaben von vorhin bleiben stehen.
          var kept = this.shell.installInput;
          if (kept) {
            this.steps = Object.assign({}, kept.steps);
            this.haPorts = (kept.haPorts || []).slice();
            this.expertPorts = (kept.expertPorts || []).slice();
            this.expertSources = Object.assign({}, kept.expertSources || {});
            this.expertDeviceText = Object.assign({}, kept.expertDeviceText || {});
            this.pollingForms = clonePlain(kept.pollingForms || {});
            this.mqttPassword = kept.mqttPassword;
            this.adminPassword = kept.adminPassword;
            this.hotspotPassword = kept.hotspotPassword || '';
          }
          this.expertSource = (kept && kept.expertSource) || window.Services.defaultExpertSource(this.expertPorts, this.expertSources);
        } catch (err) {
          this.shell.fail(err);
        } finally {
          this.busy = false;
        }
        this.loadPorts();
        if (this.hasPorts) {
          this.loadExpert();
        }
      },

      // Die Home-Assistant-Ports haben eine eigene Karte (Schritt 87 mit
      // ha_ports). Die Liste kommt getrennt und darf scheitern: ohne sie bleibt
      // die Karte mit dem Hinweis "offline", die Installation selbst laeuft.
      get hasPorts() {
        var steps = (this.manifest && this.manifest.steps) || [];
        return steps.some(function (step) { return !!step.ha_ports; });
      },

      async loadPorts() {
        if (!this.hasPorts) {
          return;
        }
        try {
          this.portsView = await window.Api.get('/api/ha-ports');
          this.sortPorts();
        } catch (err) {
          this.portsView = { status: 'offline', ports: [] };
        }
      },

      // Die gewaehlten Ports, Expertenports eingeschlossen (sie stehen im Pool mit).
      get portsSelectedCount() {
        return this.haPorts.length + this.expertPorts.length;
      },

      get portsStatusText() {
        var view = this.portsView;
        return view && view.status !== 'ok' ? window.I18n.t('configure.haports.status.' + view.status) : '';
      },

      // Titel und Beschreibung in der Oberflaechensprache, Rueckfall en, dann
      // die Domain.
      portText(map, fallback) {
        var lang = window.I18n.lang;
        return (map && (map[lang] || map.en)) || fallback;
      },

      portOn(port) {
        return this.haPorts.indexOf(port.domain) !== -1;
      },

      portNote(port) {
        if (!port.available) {
          return window.I18n.t('configure.haports.reason.' + port.reason);
        }
        return port.update_available ? window.I18n.t('configure.haports.update', { version: port.version }) : '';
      },

      // Reihenfolge der Ports: gewaehlte zuerst, der Rest nach Titel. Sie wird
      // nur beim Laden und beim Schliessen des Dialogs neu berechnet, nicht bei
      // jedem Schalter: eine Kachel, die unter dem Finger wegspringt, ist
      // schlimmer als eine, die erst spaeter nach vorn rutscht.
      sortPorts() {
        var self = this;
        var list = this.portsView ? this.portsView.ports.slice() : [];
        list.sort(function (a, b) {
          var on = Number(self.portOn(b)) - Number(self.portOn(a));
          return on || self.portText(a.title, a.domain).localeCompare(self.portText(b.title, b.domain));
        });
        this.portOrder = list.map(function (port) { return port.domain; });
      },

      get portsSorted() {
        var rank = {};
        this.portOrder.forEach(function (domain, at) { rank[domain] = at; });
        var list = this.portsView ? this.portsView.ports.slice() : [];
        return list.sort(function (a, b) {
          return (rank[a.domain] === undefined ? 1e9 : rank[a.domain]) - (rank[b.domain] === undefined ? 1e9 : rank[b.domain]);
        });
      },

      get portTiles() {
        // Dienste und Ports teilen sich das Raster: 4 Spalten, 5 Reihen.
        var room = Math.max(0, 20 - (this.mods ? this.mods.services.length : 0));
        return this.portsSorted.slice(0, room);
      },

      get portsFiltered() {
        var self = this;
        var q = this.portsQuery.toLowerCase();
        return this.portsSorted.filter(function (port) {
          return !q || (port.domain + ' ' + self.portText(port.title, '') + ' ' + self.portText(port.description, '')).toLowerCase().indexOf(q) !== -1;
        });
      },

      // flipPorts: mutate() aendert die Reihenfolge, die Kacheln gleiten von
      // ihrem alten an den neuen Platz (FLIP, nur transform). Bei reduzierter
      // Bewegung springen sie wie bisher.
      flipPorts(mutate) {
        var first = this.$root.querySelector('[data-port-tile]');
        var grid = first && first.parentElement;
        var reduce = window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
        if (!grid || reduce) {
          mutate();
          return;
        }
        var before = {};
        grid.querySelectorAll('[data-port]').forEach(function (el) {
          before[el.dataset.port] = el.getBoundingClientRect();
        });
        mutate();
        this.$nextTick(function () {
          grid.querySelectorAll('[data-port]').forEach(function (el) {
            var from = before[el.dataset.port];
            if (!from) {
              return;
            }
            var to = el.getBoundingClientRect();
            var dx = from.left - to.left;
            var dy = from.top - to.top;
            if (dx || dy) {
              el.animate(
                [{ transform: 'translate(' + dx + 'px,' + dy + 'px)' }, { transform: 'none' }],
                { duration: 280, easing: 'cubic-bezier(0.77, 0, 0.175, 1)' }
              );
            }
          });
        });
      },

      openAllPorts() {
        this.portsReturnFocus = window.document.activeElement;
        this.portsQuery = '';
        this.portsAll = true;
        var self = this;
        this.$nextTick(function () {
          if (self.$refs.portsSearch) {
            self.$refs.portsSearch.focus();
          }
        });
      },

      closeAllPorts() {
        if (!this.portsAll) {
          return;
        }
        var self = this;
        this.portsAll = false;
        this.flipPorts(function () { self.sortPorts(); });
        if (this.portsReturnFocus && this.portsReturnFocus.focus) {
          this.portsReturnFocus.focus();
        }
      },

      togglePort(port) {
        if (!port.available) {
          return;
        }
        var at = this.haPorts.indexOf(port.domain);
        if (at === -1) {
          this.haPorts = this.haPorts.concat([port.domain]).sort();
        } else {
          this.haPorts = this.haPorts.filter(function (domain) { return domain !== port.domain; });
        }
      },

      // Der Zustand auf einen Blick in der Karte (eingeklappt sichtbar).
      get expertPythonOk() {
        return !!this.expertView && this.expertView.status === 'ok';
      },

      get expertStateText() {
        var view = this.expertView;
        if (!view) {
          return window.I18n.t('configure.expert.state.loading');
        }
        if (view.status === 'ok') {
          return window.I18n.t('configure.expert.state.python', { version: view.python });
        }
        if (view.status === 'no_python') {
          return window.I18n.t('configure.expert.state.missing');
        }
        return window.I18n.t('configure.expert.state.' + view.status);
      },

      // Das Banner im Expertenbereich: Titel und Text je Grund, bei einer zu
      // alten Python-Version zusaetzlich deren Version.
      get expertBanner() {
        var view = this.expertView;
        if (!view || view.status === 'ok') {
          return null;
        }
        var text = view.status === 'no_python'
          ? window.I18n.t('configure.expert.status.no_python')
          : window.I18n.t('configure.haports.status.' + view.status);
        var found = view.status === 'no_python' && view.python ? ' ' + window.I18n.t('configure.expert.python.found', { version: view.python }) : '';
        return { title: window.I18n.t('configure.expert.banner.' + view.status), text: text + found };
      },

      // Der Grund, warum der Probebau gerade nicht startet (leer, wenn er startet
      // oder laeuft). Eine ungueltige Domain nennt schon expertDomainError.
      get expertBuildReason() {
        var view = this.expertView;
        if (!view || this.expertBusy) {
          return '';
        }
        if (view.status === 'no_python') {
          return window.I18n.t('configure.expert.build.no_python');
        }
        if (view.status !== 'ok') {
          return window.I18n.t('configure.expert.build.unavailable');
        }
        return this.expertDomain ? '' : window.I18n.t('configure.expert.build.need_domain');
      },

      // Die Expertenports im Pool: die gewaehlten und die gebauten, mit der Suche gefiltert.
      get expertPoolRows() {
        var self = this;
        var q = this.portsQuery.toLowerCase();
        var built = Object.keys(this.expertReports).filter(function (domain) {
          return self.expertReports[domain].status === 'ok';
        });
        var all = this.expertPorts.concat(built.filter(function (domain) {
          return self.expertPorts.indexOf(domain) === -1;
        })).sort();
        return all.filter(function (domain) {
          return !q || domain.indexOf(q) !== -1;
        });
      },

      // Abwaehlen im Pool geht direkt. Ein gebauter, aber nicht gewaehlter
      // Expertenport wird nur im Expertenbereich bestaetigt, dort oeffnet der
      // Schalter ihn.
      expertPoolToggle(domain) {
        if (this.expertOn(domain)) {
          this.toggleExpertPort(domain);
          return;
        }
        this.closeAllPorts();
        this.expertOpen = true;
        this.expertPick(domain);
        this.ensureHacs();
        var self = this;
        this.$nextTick(function () {
          var panel = self.$root.querySelector('#expert-panel');
          if (panel && panel.scrollIntoView) {
            panel.scrollIntoView({ block: 'nearest' });
          }
        });
      },

      // Der Expertenbereich laedt das Angebot beim Oeffnen der Seite, damit der
      // Zustand schon eingeklappt in der Karte steht. Scheitert es, zeigt die
      // Karte "Katalog nicht erreichbar".
      // Ein zweiter Aufruf waehrend des Ladens startet keine zweite Anfrage.
      // Berichte, die diese Seite schon hat (etwa aus einem Bau), gewinnen
      // gegen das geladene Angebot.
      async loadExpert() {
        if (this.expertLoading) {
          return;
        }
        this.expertLoading = true;
        try {
          this.expertView = await window.Api.get('/api/ha-ports/expert');
        } catch (err) {
          this.expertView = { status: 'offline', python: '', pretest: false, components: [], builds: {} };
        } finally {
          this.expertLoading = false;
        }
        var builds = this.expertView.builds || {};
        var reports = {};
        Object.keys(builds).forEach(function (domain) {
          reports[domain] = this.normalizeReport(builds[domain]);
        }, this);
        this.expertReports = Object.assign(reports, this.expertReports);
      },

      toggleExpert() {
        this.expertOpen = !this.expertOpen;
        if (this.expertOpen && !this.expertView) {
          this.loadExpert();
        }
        if (this.expertOpen) {
          this.ensureHacs();
        }
      },

      get expertSuggestions() {
        if (!this.expertPythonOk) {
          return [];
        }
        return window.Services.expertSuggestions(this.expertView ? this.expertView.components : [], this.expertQuery);
      },

      get expertDomainError() {
        return this.expertDomain && !window.Services.expertDomainValid(this.expertDomain) ? window.I18n.t('configure.expert.domain.invalid') : '';
      },

      get expertCanBuild() {
        return !this.expertBusy && !this.busy && this.expertPythonOk && !!this.expertDomain && window.Services.expertDomainValid(this.expertDomain);
      },

      // Das eine Suchfeld gehoert zur gewaehlten Quelle: Home Assistant oder HACS.
      get searchText() {
        return this.expertSource === 'hacs' ? this.hacsQuery : this.expertQuery;
      },

      setSearchText(value) {
        if (this.expertSource === 'hacs') {
          this.hacsQuery = value;
          this.hacsSearch();
          return;
        }
        this.expertQuery = value;
        this.syncExpertDomain();
      },

      get searchCanBuild() {
        return this.expertSource === 'hacs' ? this.hacsCanBuild : this.expertCanBuild;
      },

      searchBuild() {
        if (this.expertSource === 'hacs') {
          this.hacsBuild(this.hacsRepoText, null);
          return;
        }
        this.expertBuild();
      },

      // Der Schalter aendert nur die Ansicht. Auswahl und laufender Bau bleiben.
      setExpertSource(source) {
        this.expertSource = source;
        if (source === 'hacs') {
          this.ensureHacs();
        }
      },

      // syncExpertDomain: die Eingabe ist zugleich die Domain des Probebaus. Eine
      // andere Domain verlangt die Bestaetigung neu.
      syncExpertDomain() {
        this.expertDomain = String(this.expertQuery || '').trim();
        this.expertPromptText = '';
        this.expertPromptCopied = false;
        this.expertConfirm = false;
      },

      expertPick(domain) {
        this.expertQuery = domain;
        this.syncExpertDomain();
      },

      // normalizeReport: fehlende Listen kommen als null, die Oberflaeche rechnet mit leeren.
      normalizeReport(report) {
        report.warnings = report.warnings || [];
        report.missing_names = report.missing_names || [];
        report.devices_hint = report.devices_hint || null;
        report.domains = report.domains || [];
        if (report.devices_hint) {
          report.devices_hint.keys = report.devices_hint.keys || [];
          report.devices_hint.warnings = report.devices_hint.warnings || [];
        }
        return report;
      },

      get currentReport() {
        return this.expertDomain ? (this.expertReports[this.expertDomain] || null) : null;
      },

      async expertBuild() {
        if (!this.expertCanBuild) {
          return;
        }
        var domain = this.expertDomain;
        this.expertBusy = true;
        this.expertConfirm = false;
        this.shell.error = null;
        try {
          this.expertReports[domain] = this.normalizeReport(await window.Api.post('/api/ha-ports/expert/build', { domain: domain }));
        } catch (err) {
          this.shell.fail(err);
        } finally {
          this.expertBusy = false;
        }
      },

      // reasonText: der Grund eines abgelehnten oder fehlgeschlagenen Baus,
      // sonst der Bericht selbst.
      reasonText(report) {
        var key = 'configure.expert.reason.' + String(report.reason || '').split(' ')[0];
        var text = report.reason ? window.I18n.t(key) : '';
        return text && text !== key ? text : (report.detail || report.reason || '');
      },

      // Das Detail eines Fehlschlags, sonst ''. Die Oberflaeche zeigt es unter dem Grund.
      expertDetail(report, text) {
        return window.Services.reportDetail(report, text);
      },

      needsStates(report) {
        return window.Services.needsStates(report && report.missing_names);
      },

      openIssue(report) {
        if (window.Services.isGithubUrl(report.issue_url)) {
          window.open(report.issue_url, '_blank', 'noopener');
        }
      },

      // Ohne gespeicherten Text: ein fertiger Bericht bringt seine Felder mit,
      // sonst die alte Vorlage.
      expertText(domain) {
        if (this.expertDeviceText[domain] !== undefined) {
          return this.expertDeviceText[domain];
        }
        var report = this.reportFor(domain);
        if (report && report.status === 'ok') {
          return window.Services.expertTemplateFor(domain, report.devices_hint, domain);
        }
        return window.Services.expertTemplate;
      },

      // Der Bericht einer Domain: ein Core-Probebau oder der letzte HACS-Bau.
      // HACS-Berichte liegen nie in expertReports, sonst kaeme ein HACS-Port
      // unbestaetigt in den Core-Pool.
      reportFor(domain) {
        if (this.expertReports[domain]) {
          return this.expertReports[domain];
        }
        var hacs = this.hacsReport;
        return hacs && hacs.domain === domain ? hacs : null;
      },

      // Die Felder der Komponente, nur bei einem ok-Bericht mit mindestens einem Schluessel.
      get currentHint() {
        var report = this.currentReport;
        var hint = report && report.status === 'ok' ? report.devices_hint : null;
        return hint && hint.keys.length ? hint : null;
      },

      get expertEmptyCount() {
        return window.Services.expertEmptyFields(this.expertText(this.expertDomain));
      },

      get expertHasSecret() {
        return !!this.currentHint && this.currentHint.keys.some(function (item) { return !!item.secret; });
      },

      // Die Liste ist nicht vollstaendig, wenn die Komponente Schluessel dynamisch liest.
      get expertHintDynamic() {
        var hint = this.currentReport && this.currentReport.devices_hint;
        return !!hint && hint.warnings.indexOf('dynamic_access') !== -1;
      },

      get expertHintTruncated() {
        var hint = this.currentReport && this.currentReport.devices_hint;
        return !!hint && hint.warnings.indexOf('truncated') !== -1;
      },

      get expertFields() {
        return window.Services.expertFields(this.currentHint, this.expertText(this.expertDomain));
      },

      setExpertField(input, raw) {
        this.setExpertText(window.Services.expertSetField(this.expertText(this.expertDomain), this.expertDomain, input, raw));
      },

      async copyExpertPrompt() {
        var domain = this.expertDomain;
        var report = this.currentReport;
        var text = window.I18n.t('configure.expert.prompt.text', window.Services.expertPromptParams(domain, report && report.devices_hint));
        try {
          if (!window.navigator.clipboard || !window.navigator.clipboard.writeText) {
            this.expertPromptText = text;
            return;
          }
          await window.navigator.clipboard.writeText(text);
        } catch (err) {
          this.expertPromptText = text;
          return;
        }
        var self = this;
        this.expertPromptText = '';
        this.expertPromptCopied = true;
        window.clearTimeout(this.expertPromptTimer);
        this.expertPromptTimer = window.setTimeout(function () { self.expertPromptCopied = false; }, 2000);
      },

      setExpertText(value) {
        this.setExpertTextFor(this.expertDomain, value);
      },

      setExpertTextFor(domain, value) {
        this.expertDeviceText[domain] = value;
      },

      get expertTextValid() {
        return window.Services.parseExpertDevices(this.expertText(this.expertDomain)) !== null;
      },

      // Alle gewaehlten Expertenports brauchen eine gueltige Geraeteliste.
      get expertValid() {
        var self = this;
        return this.expertPorts.every(function (domain) {
          if (window.Services.hacsIsSource(self.expertSources, domain) && !window.Services.hacsConfirmed(self.expertSources, domain)) {
            return false;
          }
          if (self.pollingProblem(domain) !== '') {
            return false;
          }
          return window.Services.parseExpertDevices(self.expertText(domain)) !== null;
        });
      },

      // Ein gebauter Expertenport, dessen Quellen sich seit dem Bau geaendert haben.
      expertStale(domain) {
        var report = this.expertReports[domain];
        if (window.Services.hacsIsSource(this.expertSources, domain)) {
          // Der Bau dieser Sitzung geht vor dem aus dem Cache.
          var fresh = this.hacsReport && this.hacsReport.domain === domain ? this.hacsReport : null;
          report = fresh || ((this.hacsView && this.hacsView.builds) || {})[domain];
        }
        return !!report && report.status === 'ok' && report.stale === true;
      },

      expertOn(domain) {
        return this.expertPorts.indexOf(domain) !== -1;
      },

      // Ein Expertenport laesst sich nur waehlen, wenn der Bau ok war, die
      // Bestaetigung gesetzt ist und die Geraeteliste gilt. Abwaehlen geht immer.
      toggleExpertPort(domain) {
        if (this.expertOn(domain)) {
          this.expertPorts = this.expertPorts.filter(function (item) { return item !== domain; });
          return;
        }
        var report = this.expertReports[domain];
        if (!report || report.status !== 'ok' || !this.expertConfirm || window.Services.parseExpertDevices(this.expertText(domain)) === null) {
          return;
        }
        if (this.pollingProblem(domain) !== '') {
          return;
        }
        this.expertPorts = this.expertPorts.concat([domain]).sort();
      },

      // Die Kennzeichnung eines Expertenports: HACS-Ports tragen "HACS, experimentell,
      // nicht signiert", alle anderen den Expertentext.
      expertTagText(domain) {
        return window.I18n.t(window.Services.hacsIsSource(this.expertSources, domain) ? 'configure.hacs.tag' : 'configure.expert.tag');
      },

      // HACS-Suche: das Verzeichnis laedt einmal, danach bei jeder Eingabe. Eine
      // ueberholte Antwort (die Eingabe hat sich seither geaendert) wird verworfen.
      ensureHacs() {
        if (!this.hacsView && !this.hacsLoading) {
          this.loadHacs('');
        }
      },

      async loadHacs(query) {
        var q = String(query || '').trim();
        this.hacsLoading = true;
        var view;
        try {
          view = await window.Api.get('/api/ha-ports/hacs?q=' + encodeURIComponent(q));
        } catch (err) {
          view = { status: 'offline', stale: false, fetched_at: '', results: [], builds: {}, updates: {} };
        } finally {
          this.hacsLoading = false;
        }
        if (q !== String(this.hacsQuery || '').trim()) {
          return;
        }
        view.results = view.results || [];
        view.updates = view.updates || {};
        this.hacsView = view;
      },

      hacsSearch() {
        this.loadHacs(this.hacsQuery);
      },

      get hacsOffline() {
        return !!this.hacsView && this.hacsView.status === 'offline';
      },

      // Der Grund, warum ein Probebau nicht startet: der Rechner ohne Python oder
      // ohne Unterstuetzung. Leer, wenn er startet.
      get hacsBuildNote() {
        var view = this.expertView;
        if (!view || view.status === 'ok') {
          return '';
        }
        return window.I18n.t(view.status === 'no_python' ? 'configure.expert.build.no_python' : 'configure.expert.build.unavailable');
      },

      // Bereit fuer einen Probebau. Treffer, Domainwahl und Neu bauen bringen ihr
      // Repository selbst mit, nur der Knopf am Adressfeld braucht dort eines.
      get hacsReady() {
        return !this.hacsBusy && !this.busy && this.expertPythonOk && !this.hacsOffline;
      },

      get hacsRepoText() {
        return window.Services.hacsRepoFrom(this.hacsQuery);
      },

      get hacsCanBuild() {
        return this.hacsReady && !!this.hacsRepoText;
      },

      get hacsDomain() {
        return this.hacsReport && this.hacsReport.status === 'ok' ? this.hacsReport.domain : '';
      },

      get hacsHint() {
        var report = this.hacsReport;
        var hint = report && report.status === 'ok' ? report.devices_hint : null;
        return hint && hint.keys.length ? hint : null;
      },

      get hacsHasSecret() {
        return !!this.hacsHint && this.hacsHint.keys.some(function (item) { return !!item.secret; });
      },

      // Die gewaehlten HACS-Ports, fuer die Updatehinweise.
      get hacsPorts() {
        var self = this;
        return this.expertPorts.filter(function (domain) {
          return window.Services.hacsIsSource(self.expertSources, domain);
        });
      },

      get hacsFields() {
        return window.Services.expertFields(this.hacsHint, this.expertText(this.hacsDomain));
      },

      get hacsEmptyCount() {
        return window.Services.expertEmptyFields(this.expertText(this.hacsDomain));
      },

      get hacsTextValid() {
        return window.Services.parseExpertDevices(this.expertText(this.hacsDomain)) !== null;
      },

      hacsPick(repo) {
        this.hacsBuild(repo, null);
      },

      // hacsBuild: der Probebau eines HACS-Repositorys. Ein neuer Bericht kann
      // den Port aus der Auswahl nehmen, wenn sich der Commit geaendert hat.
      async hacsBuild(repo, domain) {
        if (!repo || !this.hacsReady) {
          return;
        }
        this.hacsBusy = true;
        this.hacsBuildRepo = repo;
        this.shell.error = null;
        try {
          var report = this.normalizeReport(await window.Api.post('/api/ha-ports/hacs/build', { repo: repo, ref: null, domain: domain || null }));
          this.hacsReport = report;
          var next = window.Services.hacsApplyReport(this.expertPorts, this.expertSources, report);
          this.expertPorts = next.ports;
          this.expertSources = next.sources;
        } catch (err) {
          this.shell.fail(err);
        } finally {
          this.hacsBusy = false;
        }
      },

      // Mehrere Integrationen im Repository: die Auswahl baut die gewaehlte Domain.
      hacsChooseDomain(domain) {
        this.hacsBuild(this.hacsBuildRepo, domain);
      },

      // Ein Update fuer einen gewaehlten HACS-Port: neu bauen mit der Quelle aus der Auswahl.
      hacsUpdateAvailable(domain) {
        return !!this.hacsView && this.hacsView.updates[domain] === 'hacs_update_available';
      },

      hacsRebuild(domain) {
        var src = this.expertSources[domain];
        if (src) {
          this.hacsBuild(src.repo, domain);
        }
      },

      hacsConfirmed(domain) {
        return window.Services.hacsConfirmed(this.expertSources, domain);
      },

      // Das Kontrollkaestchen gilt fuer genau diesen Commit. Ohne Haken faellt
      // der Port aus der Auswahl.
      hacsSetConfirm(domain, checked) {
        var src = this.expertSources[domain];
        if (!src) {
          return;
        }
        var next = Object.assign({}, this.expertSources);
        next[domain] = Object.assign({}, src, { confirmed_commit: checked ? src.commit : '' });
        this.expertSources = next;
        if (!checked) {
          this.expertPorts = this.expertPorts.filter(function (item) { return item !== domain; });
        }
      },

      // Auswaehlen nur fuer den gerade gebauten, bestaetigten Commit. Abwaehlen geht immer.
      hacsToggle(domain) {
        if (this.expertOn(domain)) {
          this.expertPorts = this.expertPorts.filter(function (item) { return item !== domain; });
          return;
        }
        var report = this.hacsReport;
        if (!report || report.status !== 'ok' || report.domain !== domain || !this.hacsConfirmed(domain) || !this.hacsTextValid) {
          return;
        }
        if (this.pollingProblem(domain) !== '') {
          return;
        }
        this.expertPorts = this.expertPorts.concat([domain]).sort();
      },

      hacsSetField(domain, input, raw) {
        this.setExpertTextFor(domain, window.Services.expertSetField(this.expertText(domain), domain, input, raw));
      },

      hacsWarningText(warning) {
        return window.Services.hacsWarning(warning, function (key) { return window.I18n.t(key); });
      },

      hacsReasonText(report) {
        return window.Services.hacsReason(report, function (key) { return window.I18n.t(key); });
      },

      hacsDate() {
        return window.Format.day(this.hacsView && this.hacsView.fetched_at, window.I18n.lang);
      },

      // Die Geraetedateien der gewaehlten Expertenports als Objekt fuer die Auswahl.
      expertDevicesPayload() {
        var self = this;
        var out = {};
        this.expertPorts.forEach(function (domain) {
          out[domain] = window.Services.parseExpertDevices(self.expertText(domain)) || [];
        });
        return out;
      },

      // Karte "Abfragen". Ohne Hinweis im Bericht gibt es kein Formular. Ein
      // gespeicherter Block ergibt das Formular, eine gewaehlte Domain ohne
      // Eintrag ist leer, sonst gilt der Vorschlag. Das Ergebnis bleibt gecacht.
      // Der Bericht der Quelle: HACS aus dieser Sitzung oder dem Cache, sonst der Core-Probebau.
      pollingReportFor(domain) {
        if (window.Services.hacsIsSource(this.expertSources, domain)) {
          if (this.hacsReport && this.hacsReport.domain === domain) {
            return this.hacsReport;
          }
          return ((this.hacsView && this.hacsView.builds) || {})[domain] || null;
        }
        return this.expertReports[domain] || null;
      },

      pollingHintFor(domain) {
        var report = this.pollingReportFor(domain);
        return (report && report.polling_hint) || null;
      },

      pollingSourceOf(domain) {
        return window.Services.hacsIsSource(this.expertSources, domain) ? 'hacs' : 'core';
      },

      // Das Formular bleibt gecacht, solange Quelle und Hinweis gleich sind. Ein
      // Quellenwechsel baut es neu. Ein geaenderter Hinweis behaelt die Werte, wenn
      // alle Ziele noch existieren, sonst gilt der Vorschlag des neuen Hinweises.
      pollingFormFor(domain) {
        var hint = this.pollingHintFor(domain);
        if (!hint) {
          return null;
        }
        var source = this.pollingSourceOf(domain);
        var key = JSON.stringify(hint);
        var cached = this.pollingForms[domain];
        if (cached && cached.source === source) {
          if (cached.hintKey !== key) {
            cached.hintKey = key;
            if (!this.pollingTargetsKnown(cached, hint)) {
              this.pollingForms[domain] = this.pollingRebuilt(cached, hint, source, key);
            }
          }
          return this.pollingForms[domain];
        }
        var saved = this.pollingSaved[domain];
        var base = saved || (this.expertOn(domain) ? {} : null);
        var form = window.PollingForm.initial(hint, base);
        form.source = source;
        form.hintKey = key;
        this.pollingForms[domain] = form;
        return form;
      },

      // Haben alle gewaehlten Ziele des Formulars einen Eintrag im Hinweis? Ohne Ziel ja.
      pollingTargetsKnown(form, hint) {
        var known = window.PollingForm.options(hint).map(function (option) { return option.value; });
        return [form.interval.target, form.diagnostic.target].every(function (target) {
          return !target || known.indexOf(target) !== -1;
        });
      },

      // Der Vorschlag des neuen Hinweises, mit den gewaehlten Zielen als gespeichertem Block.
      pollingRebuilt(form, hint, source, key) {
        var block = {};
        if (form.interval.target) {
          block.interval = { targets: [pollingTargetOf(form.interval)] };
        }
        if (form.diagnostic.target) {
          block.diagnostic = { targets: [pollingTargetOf(form.diagnostic)] };
        }
        var rebuilt = window.PollingForm.initial(hint, block);
        rebuilt.source = source;
        rebuilt.hintKey = key;
        return rebuilt;
      },

      pollingProblem(domain) {
        var form = this.pollingFormFor(domain);
        return form ? window.PollingForm.problem(form) : '';
      },

      pollingOptions(domain) {
        var hint = this.pollingHintFor(domain);
        return hint ? window.PollingForm.options(hint) : [];
      },

      pollingUnits() {
        return [{ value: 's', label: 's' }, { value: 'min', label: 'min' }, { value: 'h', label: 'h' }];
      },

      // Eine Zeile mit Schluessel braucht eine Einheit, ein Koordinator nicht.
      pollingNeedsUnit(line) {
        return !!line.target && line.target.indexOf('coordinator:') !== 0;
      },

      setPollingTarget(domain, row, target) {
        var form = this.pollingFormFor(domain);
        if (!form) {
          return;
        }
        if (!target) {
          form[row] = row === 'interval' ? { target: '', unit: '', seconds: '' } : { target: '', unit: '', factor: '' };
          return;
        }
        form[row].target = target;
        if (!this.pollingNeedsUnit(form[row])) {
          form[row].unit = '';
        }
      },

      setPollingUnit(domain, row, unit) {
        var form = this.pollingFormFor(domain);
        if (form) {
          window.PollingForm.withUnit(this.pollingHintFor(domain), form, row, unit);
        }
      },

      setPollingValue(domain, row, field, value) {
        var form = this.pollingFormFor(domain);
        if (form) {
          form[row][field] = value;
        }
      },

      // Die Diagnoserate: Normalabstand mal Faktor, als Stunden oder Minuten.
      pollingRate(domain) {
        var form = this.pollingFormFor(domain);
        if (!form || !form.interval.target || !form.diagnostic.target) {
          return '';
        }
        var seconds = Number(form.interval.seconds) * Number(form.diagnostic.factor);
        var human = this.pollingHuman(seconds);
        return human === '' ? '' : '× ' + form.diagnostic.factor + ' = ' + human;
      },

      // Eine Dauer in Sekunden als kurze Angabe, leer bei einer unlesbaren Zahl.
      pollingHuman(seconds) {
        if (!isFinite(seconds) || seconds <= 0) {
          return '';
        }
        if (seconds >= 3600) {
          return String(Math.round(seconds / 360) / 10) + ' h';
        }
        if (seconds >= 60) {
          return String(Math.round(seconds / 6) / 10) + ' min';
        }
        return String(seconds) + ' s';
      },

      pollingInterval(domain) {
        var form = this.pollingFormFor(domain);
        return form && form.interval.target ? this.pollingHuman(Number(form.interval.seconds)) : '';
      },

      // Ein Koordinator, den keine Zeile trägt, wenn nicht alle gewaehlt sind.
      pollingUnmapped(domain) {
        var form = this.pollingFormFor(domain);
        var hint = this.pollingHintFor(domain);
        if (!form || !hint) {
          return false;
        }
        var targets = [form.interval.target, form.diagnostic.target];
        if (targets.indexOf('coordinator:*') !== -1) {
          return false;
        }
        return (hint.coordinators || []).some(function (coordinator) {
          return targets.indexOf('coordinator:' + coordinator.name) === -1;
        });
      },

      // Das Feld eines Schluessels, der eine Zeile der Karte steuert, ist gesperrt.
      pollingFollows(domain, field) {
        var form = this.pollingFormFor(domain);
        if (!form) {
          return false;
        }
        var id = field.id.replace('.', ':');
        return [form.interval.target, form.diagnostic.target].some(function (target) {
          return !!target && target.split(':').slice(0, 2).join(':') === id;
        });
      },

      // Der Block je gewaehlter Domain fuer die Speicherung. Ohne Hinweis bleibt
      // ein gespeicherter Block unveraendert, sonst entsteht er aus dem Formular.
      pollingPayload() {
        var self = this;
        var out = {};
        this.expertPorts.forEach(function (domain) {
          var form = self.pollingFormFor(domain);
          if (form) {
            var block = window.PollingForm.toPolling(form);
            if (block) {
              out[domain] = block;
            }
          } else if (self.pollingSaved[domain]) {
            out[domain] = clonePlain(self.pollingSaved[domain]);
          }
        });
        return out;
      },

      // Die Module der Konfiguration (services, tuning, example), null ohne Manifest.
      get mods() {
        return this.manifest ? window.Services.modules(this.manifest, { steps: this.steps }, this.shell) : null;
      },

      // Der Hinweis je Gruppe: das zuletzt angetippte Modul, sonst die Vorgabe.
      hintId: {
        services: window.Services.DEFAULT_HINT.services,
        tuning: window.Services.DEFAULT_HINT.tuning,
      },

      toggleModule(mod) {
        this.steps[mod.id] = !mod.on;
        window.Services.dropUnmet(this.manifest, this.steps);
        this.showHint(mod);
      },

      showHint(mod) {
        if (mod.group === 'services') {
          this.hintId.services = mod.id;
        } else if (mod.group === 'tuning') {
          this.hintId.tuning = mod.id;
        }
      },

      get hintText() {
        var mods = this.mods;
        var pick = function (list, id) {
          var found = list.filter(function (mod) { return mod.id === id; })[0] || list[0];
          return found ? found.hint : '';
        };
        if (!mods) {
          return { services: '', tuning: '' };
        }
        return {
          services: pick(mods.services, this.hintId.services),
          tuning: pick(mods.tuning, this.hintId.tuning),
        };
      },

      // Leer heisst "der Node erzeugt eins". Sonst gilt die Regel des Helpers:
      // 8 bis 63 druckbare ASCII-Zeichen oder genau 64 Hex-Ziffern.
      get hotspotPasswordValid() {
        var value = this.hotspotPassword;
        if (value === '' || /^[0-9a-fA-F]{64}$/.test(value)) {
          return true;
        }
        return value.length >= 8 && value.length <= 63 && /^[\x20-\x7e]+$/.test(value);
      },

      // Die Quellen der gewaehlten HACS-Ports, sonst nichts. Jede Speicherung
      // schickt sie mit, damit der Node die Bestaetigung pruefen kann.
      expertSourcesPayload() {
        return window.Services.hacsSources(this.expertPorts, this.expertSources);
      },

      get canStart() {
        return !this.busy && !!this.manifest && !!this.mqttUser && !!this.mqttPassword &&
          !!this.adminPassword && !!this.targetUser && !!this.targetBase && this.hotspotPasswordValid && this.expertValid;
      },

      get canApply() {
        return !this.busy && !!this.manifest && this.expertValid;
      },

      // start reicht die Eingaben an das Dashboard weiter, dort beginnt der
      // Lauf. Die Passwoerter verlassen diesen Bildschirm nur im Speicher der
      // Shell, nie in der Auswahl oder im Lauf selbst.
      start() {
        if (!this.canStart) {
          return;
        }
        this.shell.installInput = {
          expertSource: this.expertSource,
          steps: Object.assign({}, this.steps),
          haPorts: this.haPorts.slice(),
          expertPorts: this.expertPorts.slice(),
          expertSources: this.expertSourcesPayload(),
          expertDeviceText: Object.assign({}, this.expertDeviceText),
          expertDevices: this.expertDevicesPayload(),
          expertPolling: this.pollingPayload(),
          pollingForms: clonePlain(this.pollingForms),
          mqttUser: this.mqttUser,
          mqttPassword: this.mqttPassword,
          adminPassword: this.adminPassword,
          hotspotPassword: this.hotspotPassword,
          targetUser: this.targetUser,
          targetBase: this.targetBase,
        };
        this.shell.go('dashboard');
      },

      async apply() {
        if (!this.canApply) {
          return;
        }
        this.busy = true;
        this.shell.error = null;
        try {
          this.shell.shared.selection = await window.Api.put('/api/selection', {
            steps: this.steps,
            ha_ports: this.haPorts,
            ha_ports_expert: this.expertPorts,
            ha_ports_expert_devices: this.expertDevicesPayload(),
            ha_ports_expert_sources: this.expertSourcesPayload(),
            ha_ports_expert_polling: this.pollingPayload(),
          });
          this.shell.shared.servicesOnly = false;
          this.shell.back('preview');
        } catch (err) {
          this.shell.fail(err);
        } finally {
          this.busy = false;
        }
      },

      back() {
        this.shell.installInput = null;
        if (this.servicesOnly) {
          this.shell.shared.servicesOnly = false;
          this.shell.back('preview');
          return;
        }
        this.shell.back('precheck');
      },
    };
  };
})();
