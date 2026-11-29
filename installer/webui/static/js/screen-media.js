// Bildschirme des Mediums: Geraet (Schritt 1) und Einstellungen (Schritt 2).
// Laufwerk, Schreiben und Fertig folgen auf eigenen Bildschirmen.
(function () {
  'use strict';

  var MEDIA_KEY = 'energy-node-installer.media';
  var DOCS_URL = 'https://developer-simon.github.io/energy-node/installer.html';
  var NAME_DELAY = 400;
  var DRIVE_POLL = 2000;
  var WRITE_POLL = 500;
  var DONE_CLOCK = 1000;
  var DONE_POLL = 5000;
  // Unter dieser Groesse wird es beim Einrichten eines Pi eng (Karten "8 GB" haben gut 7,5 Milliarden Byte).
  var SETUP_MIN_BYTES = 7e9;
  // DEVICE_HINTS: die Zeile unter dem Namen einer Debian-Zeile.
  var DEVICE_HINTS = { 'deb-amd64': 'media.device.deb-amd64.hint', 'deb-arm64': 'media.device.deb-arm64.hint' };

  window.Screens = window.Screens || {};

  // screenMediaDevice: Schritt 1. Prueft beim Eintritt den Rechner und den
  // Imager, zeigt bei Fehlern eine Karte statt der Liste und merkt sich die Wahl.
  window.Screens.screenMediaDevice = function screenMediaDevice() {
    return {
      // state: '' laedt, 'unsupported', 'missing' (Imager fehlt oder ist zu
      // alt, imagerKey ist 'missing' oder 'old'), 'failed' oder 'ready'.
      state: '',
      imagerKey: '',
      // platform: 'linux' oder 'windows' aus dem Status. Bestimmt die Texte der Karte.
      platform: 'linux',
      // copied: die Art des Links, dessen Befehl eben kopiert wurde (2 s).
      copied: '',
      copyTimer: null,
      links: [],
      devices: [],
      groups: [],
      picked: '',

      get shell() {
        return window.Installer.shell;
      },

      init() {
        this.picked = (this.shell.shared.media && this.shell.shared.media.device) || '';
        return this.load();
      },

      async load() {
        this.state = '';
        var status;
        try {
          status = await window.Api.get('/api/media/status');
        } catch (err) {
          this.state = 'failed';
          this.shell.fail(err);
          return;
        }
        this.links = status.links || [];
        this.platform = status.platform || 'linux';
        this.shell.shared.mediaPlatform = this.platform;
        if (!status.supported) {
          this.state = 'unsupported';
          return;
        }
        if (!status.imager.found || status.imager.too_old) {
          this.imagerKey = status.imager.found ? 'old' : 'missing';
          this.state = 'missing';
          return;
        }
        try {
          var catalog = await window.Api.get('/api/media/catalog');
        } catch (err) {
          this.state = 'failed';
          this.shell.fail(err);
          return;
        }
        this.devices = catalog.devices || [];
        this.groups = window.MediaModel.groups(this.devices);
        this.state = 'ready';
      },

      recheck() {
        return this.load();
      },

      // imagerTextKey: der Text der Karte. Off Linux ein eigener Schluessel mit Plattformsuffix.
      get imagerTextKey() {
        return 'media.imager.' + this.imagerKey + '.text' + (this.platform === 'linux' ? '' : '.' + this.platform);
      },

      // copyCommand: den Befehl in die Zwischenablage. Ohne Zwischenablage oder
      // bei Ablehnung bleibt der Befehl markierbar und es erscheint kein Kopiert.
      async copyCommand(link) {
        try {
          if (!window.navigator.clipboard || !window.navigator.clipboard.writeText) {
            return;
          }
          await window.navigator.clipboard.writeText(link.command);
        } catch (err) {
          return;
        }
        var self = this;
        this.copied = link.kind;
        window.clearTimeout(this.copyTimer);
        this.copyTimer = window.setTimeout(function () {
          self.copied = '';
          self.copyTimer = null;
        }, 2000);
      },

      get device() {
        var id = this.picked;
        return this.devices.find(function (item) {
          return item.id === id;
        }) || null;
      },

      get canContinue() {
        return !!(this.device && this.device.image);
      },

      // summary: was das gewaehlte Geraet laden wuerde. offline, wenn die
      // Liste der Images fuer dieses Geraet nicht da ist.
      get summary() {
        var device = this.device;
        if (!device) {
          return null;
        }
        if (!device.image) {
          return { offline: true };
        }
        return {
          offline: false,
          name: device.image.name,
          pkg: this.shell.t('media.result.package', { arch: device.image.arch }),
          size: window.Format.megabytes(device.image.download_size, this.shell.lang),
          cached: device.image.cached,
        };
      },

      // tagFor: das Etikett einer Geraetezeile. Nur fehlende Tests tragen eins,
      // nicht unterstuetzte Geraete ein eigenes.
      tagFor(device) {
        if (device && device.unsupported) {
          return this.shell.t('media.tag.unsupported');
        }
        return device && device.experimental ? this.shell.t('media.tag.experimental') : '';
      },

      // hintFor: die Zeile unter dem Namen, nur bei den Debian-Geraeten.
      hintFor(device) {
        var key = device && DEVICE_HINTS[device.id];
        return key ? this.shell.t(key) : '';
      },

      // pick: ein nicht unterstuetztes Geraet laesst sich nicht waehlen.
      pick(id) {
        var item = this.devices.find(function (device) {
          return device.id === id;
        });
        if (!item || item.unsupported) {
          return;
        }
        this.picked = id;
      },

      openLink(link) {
        this.shell.openExternal(link.url);
      },

      openDocs() {
        this.shell.openExternal(DOCS_URL);
      },

      next() {
        if (!this.canContinue) {
          return;
        }
        this.shell.shared.media.device = this.picked;
        this.shell.go('media-settings');
      },
    };
  };

  // screenMediaSettings: Schritt 2. Vorbelegt aus den Vorgaben des Rechners und
  // dem, was sich der Installer gemerkt hat. Passwoerter werden nie gemerkt.
  window.Screens.screenMediaSettings = function screenMediaSettings() {
    return {
      form: window.MediaModel.defaultSettings({}, ''),
      timezones: [],
      keyboards: [],
      // picker: die offene Liste der Region, 'zone', 'keyboard' oder ''.
      picker: '',
      zoneQuery: '',
      defaults: {},
      // nameState: '' vor der Pruefung, 'invalid', 'checking', 'ok', 'taken'
      // oder 'failed' (die Anfrage ist gescheitert, der Name bleibt erlaubt).
      nameState: '',
      suggestion: '',
      nameTimer: null,
      nameSeq: 0,
      // wifiState: '' ohne Pruefung, 'checking', 'match', 'mismatch', 'unknown'
      // oder 'failed'. Nur match und mismatch zeigen etwas an.
      wifiState: '',
      // wifiVia: das Netz auf dem anderen Band, gegen das geprueft wurde.
      wifiVia: '',
      wifiTimer: null,
      wifiSeq: 0,
      // manual: "Anderes Netz" ist gewaehlt, der Name wird getippt.
      manual: false,
      // scanning: der Suchlauf nach Netzen laeuft noch.
      scanning: false,
      // group: die Gruppe des Geraets, 'pi', 'debian' oder '' ohne Katalog.
      group: '',

      get shell() {
        return window.Installer.shell;
      },

      // deviceId: das gewaehlte Geraet aus Schritt 1.
      get deviceId() {
        return (this.shell.shared.media || {}).device || '';
      },

      // isDebian: Debian statt Pi. Dann gibt es kein WLAN, dafuer den Abschnitt Installation.
      get isDebian() {
        return this.group === 'debian';
      },

      // noNetworkScan: auf macOS ohne Netzliste gibt es keinen Suchlauf und keine
      // Passwortpruefung. Nur Name und Passwort bleiben.
      get noNetworkScan() {
        return this.shell.shared.mediaPlatform === 'darwin' && !(this.defaults.wifi_networks || []).length;
      },

      // showEraseWarning: ohne Rueckfrage warnt der Bildschirm in Warnfarbe.
      get showEraseWarning() {
        return this.isDebian && !this.form.askBeforeErase;
      },

      // installChoices: die Sprachen der Installation, leer wenn es keine Wahl gibt.
      get installChoices() {
        return window.MediaModel.installLangChoice(this.deviceId, this.uiLang);
      },

      get showLangSelect() {
        return this.isDebian && this.installChoices.length > 0;
      },

      // showArmHint: ARM-Geraete haben keine Sprachwahl, sie bekommen einen festen Hinweis.
      get showArmHint() {
        return this.isDebian && this.deviceId === 'deb-arm64';
      },

      async init() {
        var media = this.shell.shared.media || {};
        var defaults = {};
        // Die Gruppe kommt aus der Geraete-ID, nicht aus dem Katalog: scheitert
        // der Abruf, bleibt ein Debian-Lauf ein Debian-Lauf.
        var group = window.MediaModel.groupFor(media.device);
        this.group = group;
        try {
          var catalog = await window.Api.get('/api/media/catalog');
          defaults = catalog.defaults || {};
          this.defaults = defaults;
          this.timezones = defaults.timezones || [];
          this.keyboards = defaults.keyboards || [];
        } catch (err) {
          this.shell.fail(err);
        }

        var form = window.MediaModel.defaultSettings(defaults, group, media.device || '', this.uiLang);
        var remembered = this.remembered();
        var self = this;
        Object.keys(window.MediaModel.remembered(form)).forEach(function (key) {
          if (remembered && Object.prototype.hasOwnProperty.call(remembered, key)) {
            // Ein leerer gemerkter WLAN-Name ersetzt nicht den erkannten.
            if (key === 'ssid' && remembered[key] === '') {
              return;
            }
            form[key] = remembered[key];
          }
        });
        // Was in dieser Sitzung schon eingegeben war, gilt vor den Vorgaben.
        if (media.settings) {
          Object.assign(form, media.settings);
        }
        this.form = form;
        // Das Land folgt immer der Zeitzone, auch nach gemerkten Werten.
        var country = window.MediaModel.countryFor(form.timezone, defaults);
        if (country) {
          form.country = country;
        }
        // Ein Name, der nicht in der Liste steht, ist ein getipptes Netz.
        this.manual = !!form.ssid && !(defaults.wifi_networks || []).some(function (n) {
          return n.ssid === form.ssid;
        });

        if (this.$watch) {
          this.$watch('form.hostname', function () {
            self.onNameInput();
          });
          this.$watch('form.timezone', function (timezone) {
            var country = window.MediaModel.countryFor(timezone, self.defaults);
            if (country) {
              self.form.country = country;
            }
          });
          this.$watch('form.ssid', function () {
            self.onWifiInput();
          });
          this.$watch('form.wifiPassword', function () {
            self.onWifiInput();
          });
          this.$watch('form.wifiOn', function () {
            self.onWifiInput();
          });
        }
        // Die Netze in Reichweite brauchen einen Suchlauf von einigen
        // Sekunden. Der Bildschirm wartet nicht darauf.
        if (!this.noNetworkScan) {
          this.loadNetworks();
        }
        await this.checkName();
      },

      remembered() {
        try {
          var raw = window.localStorage.getItem(MEDIA_KEY);
          return raw ? JSON.parse(raw) : null;
        } catch (err) {
          return null;
        }
      },

      // onNameInput: beim Tippen sofort lokal pruefen, die Anfrage ans Netz
      // erst nach einer Pause.
      onNameInput() {
        clearTimeout(this.nameTimer);
        if (!window.MediaModel.validHostname(this.form.hostname)) {
          this.checkName();
          return;
        }
        this.nameSeq++;
        this.nameState = 'checking';
        var self = this;
        this.nameTimer = setTimeout(function () {
          self.checkName();
        }, NAME_DELAY);
      },

      // checkName: lokal ungueltig ist ohne Anfrage ungueltig. Eine Antwort zu
      // einem alten Namen wird verworfen.
      async checkName() {
        var name = this.form.hostname;
        var seq = ++this.nameSeq;
        this.suggestion = '';
        if (!window.MediaModel.validHostname(name)) {
          this.nameState = 'invalid';
          return;
        }
        this.nameState = 'checking';
        var result;
        try {
          result = await window.Api.get('/api/media/name?name=' + encodeURIComponent(name));
        } catch (err) {
          if (seq === this.nameSeq) {
            this.nameState = 'failed';
          }
          return;
        }
        if (seq !== this.nameSeq) {
          return;
        }
        if (result.taken) {
          this.nameState = 'taken';
          this.suggestion = result.suggestion || '';
        } else {
          this.nameState = result.valid ? 'ok' : 'invalid';
        }
      },

      async useSuggestion() {
        if (!this.suggestion) {
          return;
        }
        this.form.hostname = this.suggestion;
        await this.checkName();
      },

      // togglePicker: oeffnet eine Liste der Region und schliesst die andere.
      // Die Zeitzone bekommt den Fokus im Suchfeld, die gewaehlte Zeile steht
      // sichtbar in der Liste.
      togglePicker(name) {
        this.picker = this.picker === name ? '' : name;
        this.zoneQuery = '';
        if (this.picker !== 'zone' || !this.$nextTick) {
          return;
        }
        var self = this;
        this.$nextTick(function () {
          var refs = self.$refs || {};
          if (refs.zoneSearch) {
            refs.zoneSearch.focus();
          }
          if (refs.zoneList) {
            var on = refs.zoneList.querySelector('.media-pick-opt.on');
            if (on && on.scrollIntoView) {
              on.scrollIntoView({ block: 'center' });
            }
          }
        });
      },

      pickZone(zone) {
        this.form.timezone = zone;
        this.picker = '';
      },

      pickKeyboard(code) {
        this.form.keyboard = code;
        this.picker = '';
      },

      pickNetwork(ssid) {
        this.form.ssid = ssid;
        this.manual = false;
      },

      // pickOther: "Anderes Netz". Ein Name aus der Liste wird geleert, ein
      // getippter bleibt stehen. Das Feld bekommt den Fokus.
      pickOther() {
        if (!this.manual) {
          var ssid = this.form.ssid;
          if (this.rows.some(function (row) {
            return row.ssid === ssid;
          })) {
            this.form.ssid = '';
          }
          this.manual = true;
        }
        var self = this;
        if (this.$nextTick) {
          this.$nextTick(function () {
            if (self.$refs && self.$refs.ssidInput) {
              self.$refs.ssidInput.focus();
            }
          });
        }
      },

      // loadNetworks: ein neuer Suchlauf. Bekannte Zeilen bleiben an ihrem
      // Platz. Bleibt er leer oder scheitert, gilt die Liste des Katalogs.
      async loadNetworks() {
        this.scanning = true;
        var nets;
        try {
          nets = await window.Api.get('/api/media/wifi-networks');
        } catch (err) {
          nets = null;
        }
        this.scanning = false;
        if (!Array.isArray(nets) || !nets.length) {
          return;
        }
        var merged = window.MediaModel.mergeNetworks(this.defaults.wifi_networks, nets);
        this.defaults = Object.assign({}, this.defaults, { wifi_networks: merged });
        var ssid = this.form.ssid;
        if (this.manual && ssid && merged.some(function (n) {
          return n.ssid === ssid;
        })) {
          this.manual = false;
        }
      },

      // onWifiInput: die Pruefung erst nach einer Pause, wie beim Namen.
      onWifiInput() {
        clearTimeout(this.wifiTimer);
        this.wifiSeq++;
        this.wifiState = '';
        this.wifiVia = '';
        var self = this;
        this.wifiTimer = setTimeout(function () {
          self.checkWifi();
        }, NAME_DELAY);
      },

      // checkWifi: fragt, ob dieser Rechner das Netz mit genau diesem Passwort
      // kennt. Das gespeicherte Passwort bleibt auf dem Rechner, zurueck kommt
      // nur das Ergebnis. Eine Antwort zu alten Eingaben wird verworfen.
      async checkWifi() {
        var seq = ++this.wifiSeq;
        if (this.noNetworkScan || !this.form.wifiOn || !this.form.ssid || !this.form.wifiPassword) {
          this.wifiState = '';
          this.wifiVia = '';
          return;
        }
        this.wifiState = 'checking';
        var result;
        try {
          result = await window.Api.post('/api/media/wifi-check', { ssid: this.form.ssid, password: this.form.wifiPassword });
        } catch (err) {
          if (seq === this.wifiSeq) {
            this.wifiState = 'failed';
          }
          return;
        }
        if (seq !== this.wifiSeq) {
          return;
        }
        this.wifiState = result.result || 'unknown';
        this.wifiVia = result.via || '';
      },

      get passwordShort() {
        return this.form.emergency && this.form.password !== '' && this.form.password.length < 8;
      },

      get passwordMismatch() {
        return this.form.emergency && this.form.password2 !== '' && this.form.password !== this.form.password2;
      },

      // countryKnown: das Land kommt aus der Zeitzone oder der Sprache. Nur
      // ohne beides fragt das Formular danach.
      get countryKnown() {
        return window.MediaModel.countryFor(this.form.timezone, this.defaults) !== '';
      },

      get uiLang() {
        return (this.shell && this.shell.lang) || (window.I18n && window.I18n.lang) || 'de';
      },

      get zoneGroups() {
        return window.MediaModel.zoneGroups(this.timezones, this.defaults, this.uiLang, this.zoneQuery);
      },

      get zoneSummary() {
        return window.MediaModel.zoneSummary(this.form.timezone, this.defaults, this.uiLang);
      },

      get keyboardSummary() {
        return window.MediaModel.keyboardLabel(this.form.keyboard, this.uiLang);
      },

      get keyboardRows() {
        var lang = this.uiLang;
        return this.keyboards.map(function (code) {
          return { code: code, label: window.MediaModel.keyboardLabel(code, lang) };
        });
      },

      get fiveGhzOnly() {
        var media = this.shell.shared.media || {};
        return window.MediaModel.fiveGhzOnly(media.device, this.form.ssid, this.defaults);
      },

      get rows() {
        return window.MediaModel.networkRows(this.defaults, this.form.ssid);
      },

      // showInput: das Namensfeld bei "Anderes Netz" oder ohne Netze in Reichweite.
      get showInput() {
        return this.manual || this.rows.length === 0;
      },

      // lacks5: das Geraet erreicht keine 5-GHz-Netze sicher (alles vor Pi 4).
      get lacks5() {
        var device = (this.shell.shared.media || {}).device;
        return device !== 'pi4' && device !== 'pi5';
      },

      // sibling: dasselbe Netz auf 2,4 GHz, nur wenn das gewaehlte zu weit oben funkt.
      get sibling() {
        return this.fiveGhzOnly ? window.MediaModel.siblingFor(this.form.ssid, this.defaults) : '';
      },

      get canContinue() {
        return window.MediaModel.settingsComplete(this.form, this.group);
      },

      back() {
        this.shell.back('media-device');
      },

      next() {
        if (!this.canContinue) {
          return;
        }
        try {
          window.localStorage.setItem(MEDIA_KEY, JSON.stringify(window.MediaModel.remembered(this.form)));
        } catch (err) {
          // ohne Speicher bleibt es bei dieser Sitzung
        }
        this.shell.shared.media.settings = Object.assign({}, this.form);
        // Die Gruppe reist mit, damit das Schreiben die Debian-Felder schickt.
        this.shell.shared.media.group = this.group;
        this.shell.go('media-drive');
      },
    };
  };

  // screenMediaDrive: Schritt 3. Holt die Laufwerke, solange der Bildschirm
  // offen ist, und hebt eine Auswahl auf, sobald ihr Laufwerk verschwindet.
  window.Screens.screenMediaDrive = function screenMediaDrive() {
    return {
      drives: [],
      showInternal: false,
      // limit: die Groesse, die das Image beim Entpacken braucht; kleinere
      // Laufwerke sind ausgegraut. group steuert, welcher Abschnitt erscheint.
      limit: 0,
      group: '',
      selected: null,
      checked: false,
      typed: '',
      timer: null,
      seq: 0,

      get shell() {
        return window.Installer.shell;
      },

      async init() {
        var media = this.shell.shared.media || {};
        this.selected = media.drive ? media.drive.path : null;
        this.group = window.MediaModel.groupFor(media.device);
        var catalog;
        try {
          catalog = await window.Api.get('/api/media/catalog');
        } catch (err) {
          this.shell.fail(err);
          return;
        }
        var device = (catalog.devices || []).find(function (item) {
          return item.id === media.device;
        });
        this.limit = device && device.image ? device.image.extract_size : 0;
        this.timer = window.setInterval(() => this.load(), DRIVE_POLL);
        return this.load();
      },

      // load: holt die Liste. Antwortet eine altere Anfrage nach einer neueren,
      // zaehlt nur die neuere.
      async load() {
        if (this.shell.screen !== 'media-drive') {
          this.destroy();
          return;
        }
        var seq = ++this.seq;
        var drives;
        try {
          drives = await window.Api.get('/api/media/drives' + (this.showInternal ? '?internal=1' : ''));
        } catch (err) {
          if (seq === this.seq) {
            this.shell.fail(err);
          }
          return;
        }
        if (seq !== this.seq) {
          return;
        }
        this.drives = drives || [];
        if (this.selected && !this.selectedDrive) {
          this.clearSelection();
        } else {
          this.syncShared();
        }
      },

      // setInternal: der Schalter fuer interne Laufwerke. Die Liste wird gleich
      // neu geholt, mit oder ohne internal=1.
      setInternal(on) {
        this.showInternal = !!on;
        return this.load();
      },

      get visible() {
        var showInternal = this.showInternal;
        return this.drives.filter(function (item) {
          return showInternal || item.removable;
        });
      },

      get selectedDrive() {
        var path = this.selected;
        return this.visible.find(function (item) {
          return item.path === path;
        }) || null;
      },

      get canErase() {
        var drive = this.selectedDrive;
        return !!drive && this.fits(drive) && window.MediaModel.confirmed(drive, this.checked, this.typed);
      },

      get isDebian() {
        return this.group === 'debian';
      },

      // eraseWithoutAsk: Debian ohne Rueckfrage am Zielgeraet, dann warnt die
      // Karte mit dem Satz ohne Rueckfrage. Der Schalter kommt aus Schritt 2.
      get eraseWithoutAsk() {
        var settings = this.shell.shared.media.settings;
        return this.isDebian && !!settings && settings.askBeforeErase === false;
      },

      get debianWarnKey() {
        return this.eraseWithoutAsk ? 'media.warn.debian_noask' : 'media.warn.debian_ask';
      },

      get showLayout() {
        return this.group === 'pi' && !!this.selectedDrive;
      },

      get tightForSetup() {
        var drive = this.selectedDrive;
        return this.group === 'pi' && !!drive && drive.size < SETUP_MIN_BYTES;
      },

      fits(drive) {
        return !this.limit || drive.size >= this.limit;
      },

      labelFor(drive) {
        return drive.removable ? this.shell.t('media.drive.removable') : this.shell.t('media.drive.internal');
      },

      sizeText(drive) {
        return window.Format.gigabytes(drive.size / (1024 * 1024), this.shell.lang);
      },

      driveName(drive) {
        return drive.model || drive.path;
      },

      partitionsText(drive) {
        return this.shell.tn('media.warn.partitions', drive.partitions.length, { n: drive.partitions.length });
      },

      partitionText(part) {
        var used = part.used > 0
          ? this.shell.t('media.warn.used', { size: window.Format.megabytes(part.used, this.shell.lang) })
          : '';
        return [part.label || part.name, part.fstype, used].filter(Boolean).join(', ');
      },

      pick(path) {
        var drive = this.visible.find(function (item) {
          return item.path === path;
        });
        if (!drive || !this.fits(drive)) {
          return;
        }
        if (this.selected !== path) {
          this.selected = path;
          this.checked = false;
          this.typed = '';
        }
        this.syncShared();
      },

      clearSelection() {
        this.selected = null;
        this.checked = false;
        this.typed = '';
        this.shell.shared.media.drive = null;
        this.shell.shared.media.confirm = '';
      },

      // syncShared: die Auswahl steht im Gedaechtnis der Sitzung, damit das
      // Schreiben das Laufwerk kennt. Die Bestaetigung kommt erst mit erase().
      syncShared() {
        var drive = this.selectedDrive;
        this.shell.shared.media.drive = drive ? Object.assign({}, drive) : null;
      },

      back() {
        this.destroy();
        this.shell.back('media-settings');
      },

      erase() {
        if (!this.canErase) {
          return;
        }
        var drive = this.selectedDrive;
        this.shell.shared.media.drive = Object.assign({}, drive);
        this.shell.shared.media.confirm = window.MediaModel.confirmationFor(drive);
        // Platzhalter fuer P3.4: heute nur die Karte, spaeter Stick oder Platte.
        this.shell.shared.media.target = 'card';
        this.destroy();
        this.shell.go('media-write');
      },

      destroy() {
        if (this.timer) {
          window.clearInterval(this.timer);
          this.timer = null;
        }
      },
    };
  };

  // screenMediaWrite: Schritt 4. Startet den Auftrag beim Eintritt und fragt
  // ihn alle 500 ms ab. Ende: Fertig. Fehler oder Abbruch: Banner, dann
  // Wiederholen oder Zurueck.
  window.Screens.screenMediaWrite = function screenMediaWrite() {
    return {
      job: null,
      running: false,
      failed: false,
      timer: null,
      // group: 'pi' oder 'debian', bestimmt die Ersatzschritte.
      group: '',
      // Zeitpunkte der letzten Aenderung, fuer die Zeile unter dem Balken.
      now: 0,
      changedAt: 0,
      stepAt: 0,
      mark: '',
      stepId: '',

      get shell() {
        return window.Installer.shell;
      },

      init() {
        var media = this.shell.shared.media || {};
        if (!media.drive || !media.settings) {
          this.shell.go('media-device');
          return;
        }
        this.group = media.group || window.MediaModel.groupFor(media.device);
        return this.start();
      },

      // rows: die Schritte des Auftrags, bis er antwortet alle wartend.
      get rows() {
        var rows = window.MediaModel.stepRows(this.job);
        if (rows.length) {
          return rows;
        }
        return window.MediaModel.fallbackSteps(this.group).map(function (id) {
          return { id: id, state: 'pending', labelKey: 'media.step.' + id };
        });
      },

      // platform: 'linux' oder 'windows', vom Geraet-Bildschirm gemerkt.
      get platform() {
        return this.shell.shared.mediaPlatform || 'linux';
      },

      get percent() {
        return this.job ? Math.max(0, Math.min(100, this.job.percent || 0)) : 0;
      },

      get remainingText() {
        if (!this.running || this.cancelling) {
          return '';
        }
        var status = window.MediaModel.writeStatus(this.job, this.now - this.changedAt, this.now - this.stepAt);
        if (!status) {
          return '';
        }
        return this.shell.t(status.key, {
          time: window.Format.elapsed(status.seconds * 1000),
          rate: window.Format.megabytes(this.job.rate, this.shell.lang),
        });
      },

      // cancelling: der Abbruch ist verlangt, der Imager laeuft noch.
      get cancelling() {
        return this.running && !!(this.job && this.job.cancelling);
      },

      // rightsNote: der Hinweis auf die Abfrage von Windows oder macOS, solange sie noch kommt oder offen ist.
      rightsNote(row) {
        return row.id === 'rights' && (this.platform === 'windows' || this.platform === 'darwin') && (row.state === 'pending' || row.state === 'active');
      },

      // track: merkt sich, wann sich Schritt und Prozent zuletzt geaendert haben.
      track(job) {
        var now = Date.now();
        var active = (job.steps || []).find(function (step) {
          return step.state === 'active';
        });
        var stepId = active ? active.id : '';
        var mark = stepId + ':' + job.percent;
        if (stepId !== this.stepId) {
          this.stepId = stepId;
          this.stepAt = now;
        }
        if (mark !== this.mark) {
          this.mark = mark;
          this.changedAt = now;
        }
        this.now = now;
      },

      get log() {
        return this.job && this.job.log ? this.job.log : [];
      },

      // start: POST /api/media/write. Erst nach der Annahme gilt der Lauf als
      // laufend und die Jobabfrage beginnt.
      async start() {
        var media = this.shell.shared.media;
        this.failed = false;
        this.job = null;
        this.mark = '';
        this.stepId = '';
        try {
          await window.Api.post('/api/media/write', {
            device: media.device,
            drive: media.drive.path,
            confirm: window.MediaModel.confirmationFor(media.drive),
            settings: window.MediaModel.toRequest(media.settings, media.group || ''),
          });
        } catch (err) {
          this.failed = true;
          this.shell.fail(err);
          return;
        }
        this.shell.mutating = true;
        this.running = true;
        this.timer = window.setInterval(() => this.poll(), WRITE_POLL);
        return this.poll();
      },

      async poll() {
        var job;
        try {
          job = await window.Api.get('/api/media/job');
        } catch (err) {
          if (this.running) {
            this.finish();
            this.failed = true;
            this.shell.fail(err);
          }
          return;
        }
        if (!this.running) {
          return;
        }
        this.job = job;
        this.track(job);
        if (job.state === 'idle' || job.state === 'running') {
          return;
        }
        this.finish();
        if (job.state === 'done') {
          this.shell.shared.media.target = job.target;
          this.shell.go('media-done');
          return;
        }
        this.failed = true;
        var error = job.error || { code: job.state === 'cancelled' ? 'MEDIA_CANCELLED' : 'MEDIA_WRITE_FAILED', detail: '' };
        this.shell.fail({ code: error.code, detail: error.detail });
      },

      // finish beendet Abfrage und Sperre. Jeder Ausgang geht hier durch.
      finish() {
        this.stop();
        this.shell.mutating = false;
      },

      stop() {
        this.running = false;
        if (this.timer) {
          window.clearInterval(this.timer);
          this.timer = null;
        }
      },

      cancel() {
        return window.Api.post('/api/media/cancel', {}).catch((err) => {
          this.shell.fail(err);
        });
      },

      retry() {
        this.shell.error = null;
        return this.start();
      },

      back() {
        this.destroy();
        this.shell.back('media-drive');
      },

      save() {
        this.shell.saveFile('energy-node-media.log', this.log.join('\n'));
      },

      destroy() {
        this.stop();
      },
    };
  };

  // screenMediaDone: Schritt 5. Wartet, bis der fertige Rechner antwortet,
  // zeigt nach der Wartezeit der Gruppe die Karte mit der Adresseingabe und
  // uebergibt an die Einrichtung. Debian bekommt die Anleitung fuer den Stick.
  window.Screens.screenMediaDone = function screenMediaDone() {
    return {
      host: '',
      user: '',
      keyPath: '',
      ip: '',
      reachable: false,
      keyMatches: false,
      startedAt: 0,
      now: 0,
      slow: false,
      // group: 'pi' oder 'debian', bestimmt Anleitung und Wartezeit.
      group: '',
      clockTimer: null,
      pollTimer: null,
      seq: 0,

      get shell() {
        return window.Installer.shell;
      },

      get isDebian() {
        return this.group === 'debian';
      },

      // eraseWithoutAsk: Debian ohne Rueckfrage am Zielgeraet, dann mit dem Zusatz zur Platte.
      get eraseWithoutAsk() {
        var settings = this.shell.shared.media.settings;
        return this.isDebian && !!settings && settings.askBeforeErase === false;
      },

      init() {
        var media = this.shell.shared.media;
        var target = media.target;
        if (!target) {
          this.shell.go('media-device');
          return;
        }
        this.group = media.group || window.MediaModel.groupFor(media.device);
        this.host = target.host || '';
        this.user = target.user || '';
        this.keyPath = target.key_path || '';
        this.startedAt = Date.now();
        this.now = this.startedAt;
        this.clockTimer = window.setInterval(() => this.tick(), DONE_CLOCK);
        this.pollTimer = window.setInterval(() => this.check(), DONE_POLL);
        return this.check();
      },

      // address: nach der Karte zaehlt die eingetippte IP-Adresse, sonst der Name.
      get address() {
        return this.ip.trim() || this.host;
      },

      get found() {
        return this.reachable && this.keyMatches;
      },

      get foreign() {
        return this.reachable && !this.keyMatches;
      },

      get waiting() {
        return !this.reachable;
      },

      get elapsed() {
        return window.Format.elapsed(this.now - this.startedAt);
      },

      tick() {
        this.now = Date.now();
        this.slow = this.now - this.startedAt >= window.MediaModel.waitLimit(this.group);
      },

      // check: fragt den Rechner ab. Eine Antwort zu einer alten Adresse zaehlt nicht.
      async check() {
        var seq = ++this.seq;
        var address = this.address;
        var result;
        try {
          result = await window.Api.get('/api/media/reachable?host=' + encodeURIComponent(address));
        } catch (err) {
          return;
        }
        if (seq !== this.seq) {
          return;
        }
        this.reachable = !!result.reachable;
        this.keyMatches = !!result.key_matches;
      },

      toSetup() {
        var address = this.address;
        this.destroy();
        this.shell.openSetup({ host: address, user: this.user, keyPath: this.keyPath });
      },

      another() {
        this.destroy();
        var media = this.shell.shared.media;
        media.drive = null;
        media.confirm = '';
        media.target = null;
        this.shell.go('media-device');
      },

      destroy() {
        if (this.clockTimer) {
          window.clearInterval(this.clockTimer);
          this.clockTimer = null;
        }
        if (this.pollTimer) {
          window.clearInterval(this.pollTimer);
          this.pollTimer = null;
        }
      },
    };
  };
})();
