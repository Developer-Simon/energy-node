// Bildschirm Konfiguration (Vorlage Konfiguration). Der Knopf "Weiter" fuehrt
// zum Dashboard, dort beginnt mit "Installation starten" der Lauf. Im
// Nur-Dienste-Modus ("Dienste aendern" aus der Vorschau) nur die Auswahl.
(function () {
  'use strict';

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
            this.mqttPassword = kept.mqttPassword;
            this.adminPassword = kept.adminPassword;
            this.hotspotPassword = kept.hotspotPassword || '';
          }
        } catch (err) {
          this.shell.fail(err);
        } finally {
          this.busy = false;
        }
        this.loadPorts();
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

      get portsSelectedCount() {
        return this.haPorts.length;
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

      get canStart() {
        return !this.busy && !!this.manifest && !!this.mqttUser && !!this.mqttPassword &&
          !!this.adminPassword && !!this.targetUser && !!this.targetBase && this.hotspotPasswordValid;
      },

      get canApply() {
        return !this.busy && !!this.manifest;
      },

      // start reicht die Eingaben an das Dashboard weiter, dort beginnt der
      // Lauf. Die Passwoerter verlassen diesen Bildschirm nur im Speicher der
      // Shell, nie in der Auswahl oder im Lauf selbst.
      start() {
        if (!this.canStart) {
          return;
        }
        this.shell.installInput = {
          steps: Object.assign({}, this.steps),
          haPorts: this.haPorts.slice(),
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
          this.shell.shared.selection = await window.Api.put('/api/selection', { steps: this.steps, ha_ports: this.haPorts });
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
