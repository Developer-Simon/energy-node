(() => {
  const t = (key, params) => (window.I18n ? window.I18n.t(key, params) : key);
  const apiError = (body, fallbackKey) => (window.I18n ? window.I18n.error(body, fallbackKey) : (body && body.message) || fallbackKey || 'common.request_failed');

  const requestJSON = async (url, options) => {
    // The single chokepoint for every URL literal in this file: behind a
    // reverse-proxy subpath base.html puts the prefix into
    // __DASHBOARD_BASE_PATH__; on direct access it is empty.
    const response = await fetch(`${window.__DASHBOARD_BASE_PATH__ || ''}${url}`, options);
    const body = await response.json().catch(() => ({}));
    if (!response.ok) {
      const error = new Error(apiError(body));
      error.body = body;
      throw error;
    }
    return body;
  };

  // Adresse eines Brokers als host:port, für Hinweise und Warnungen.
  const brokerAddress = (broker) => `${broker.host}:${broker.port}`;

  // Schrittweite und Grenzen des Port-Steppers im Broker-Formular; die Grenzen
  // spiegeln min/max des Feldes und brokerValid unten wider, ein Klick kann
  // also nie einen Wert erzeugen, den das Speichern ablehnt.
  const STEP_FIELDS_MQTT = {
    port: {min: 1, max: 65535, step: 1},
  };
  const STEP_FIELDS_BRIDGE = {
    port: {min: 1, max: 65535, step: 1},
    restart_timeout: {min: 5, max: 600, step: 1},
    keepalive_seconds: {min: 10, max: 300, step: 1},
  };

  // form haelt nur die Schalter und Stepper, die ohne gueltigen Broker
  // speicherbar sind. Die Verbindung selbst steht in broker und brokerForm.
  const defaultForm = () => ({
    publish_energy_device: true,
    publish_chain_sensors: false,
    simulation_active: false,
    metrics: {},
    energy_sensors: {},
  });

  const defaultBrokerForm = () => ({host: '', port: 1883, username: '', password: ''});

  const mqttPanel = () => ({
    form: defaultForm(),
    // Der eine Broker für Dashboard und Dienste, ohne Passwort.
    broker: {host: '', port: 1883, username: '', password_configured: false},
    // Alte, aus einer früheren Version gewanderte Verbindung, sonst null.
    legacy: null,
    editing: false,
    brokerForm: defaultBrokerForm(),
    testResult: null,
    source: '',
    status: null,
    csrfToken: '',
    canConfigure: false,
    // Whether the session may change the configuration, from trusted in GET /api/v1/auth/session.
    trusted: false,
    // system_actions aus GET /api/v1/auth/session: nötig, um den Broker zu ändern.
    systemActions: false,
    loading: false,
    statusLoading: false,
    busy: false,
    metricsChoices: null,
    energySensorOptions: [],
    energySensorsChoices: null,
    energySensorsChoicesSignature: '',
    // Die Bridge-Komponente, meldet sich über registerBridge() beim Laden.
    bridgePanel: null,

    async load() {
      this.loading = true;
      try {
        const [config, session] = await Promise.all([
          requestJSON('/api/v1/mqtt'),
          requestJSON('/api/v1/auth/session').catch(() => null),
        ]);
        this.applyConfig(config);
        this.csrfToken = (session && session.csrf_token) || '';
        this.trusted = Boolean(session && session.trusted);
        this.canConfigure = Boolean(session && session.mqtt_config) && this.trusted;
        this.systemActions = Boolean(session && session.system_actions);
        await this.loadStatus();
        if (this.$nextTick) this.$nextTick(() => {
          this.initMetricsChoices();
          this.initEnergySensorChoices();
        });
      } catch (error) {
        this.$store.toasts.push(error.message || t('common.request_failed'), 'critical');
      } finally {
        this.loading = false;
      }
    },

    applyConfig(config) {
      const broker = config.broker || {};
      this.broker = {
        host: broker.host || '',
        port: broker.port || 1883,
        username: broker.username || '',
        password_configured: Boolean(broker.password_configured),
      };
      this.legacy = config.legacy || null;
      this.form = {
        publish_energy_device: config.publish_energy_device !== false,
        publish_chain_sensors: Boolean(config.publish_chain_sensors),
        simulation_active: Boolean(config.simulation_active),
        metrics: config.metrics || {},
        energy_sensors: config.energy_sensors || {},
      };
      this.energySensorOptions = config.energy_sensor_options || [];
      this.source = config.source || '';
    },

    sourceLabel(source) {
      if (source === 'settings') return t('mqtt.source_label.dashboard_settings');
      if (source === 'config') return t('mqtt.source_label.central_config');
      if (!source) return '-';
      return t('mqtt.source_label.unknown');
    },

    // i18n-keys: mqtt.test.error.auth_failed, mqtt.test.error.connection_refused, mqtt.test.error.timeout, mqtt.test.error.tls_failed
    testErrorText(result) {
      if (!result || result.ok) return '';
      const key = `mqtt.test.error.${result.error_code}`;
      if (!window.I18n || !window.I18n.has(key)) return `${result.error_code}: ${result.message}`; // i18n-ignore: unknown code, server text
      return result.detail ? t('error.with_detail', {message: t(key), detail: result.detail}) : t(key);
    },

    formatTime(value) {
      return value ? window.I18n.formatDateTime(value) || '-' : '-';
    },

    async loadStatus() {
      this.statusLoading = true;
      try {
        this.status = await requestJSON('/api/v1/mqtt/status');
      } catch (error) {
        // Status is a best-effort display; keep whatever was shown before.
      } finally {
        this.statusLoading = false;
      }
    },

    // Der Broker ist die eine Verbindung für Dashboard und alle Dienste. Ändern
    // braucht mqtt_config und system_actions, und zwar über HTTPS (trusted).
    get canEditBroker() {
      return this.canConfigure && this.systemActions;
    },

    get brokerValid() {
      return Boolean(this.brokerForm.host) && this.brokerForm.port >= 1 && this.brokerForm.port <= 65535;
    },

    // Eine verschlüsselte alte Verbindung können die Dienste nicht übernehmen.
    get adoptBlocked() {
      return Boolean(this.legacy && this.legacy.tls);
    },

    get adoptBlockedReason() {
      return this.adoptBlocked ? t('error.mqtt_legacy_tls') : '';
    },

    get legacyText() {
      if (!this.legacy) return '';
      return t('mqtt.legacy.text', {legacy: brokerAddress(this.legacy), central: brokerAddress(this.broker)});
    },

    startEdit() {
      this.brokerForm = {host: this.broker.host, port: this.broker.port, username: this.broker.username, password: ''};
      this.testResult = null;
      this.editing = true;
    },

    cancelEdit() {
      this.editing = false;
      this.testResult = null;
      this.brokerForm = defaultBrokerForm();
    },

    // Das Formular als Verbindungsdaten für den Test. Ein leeres Passwort heißt
    // auf dem Server: unverändert.
    brokerPayload() {
      return {
        host: this.brokerForm.host,
        port: this.brokerForm.port,
        username: this.brokerForm.username,
        password: this.brokerForm.password,
      };
    },

    // Prüft die Verbindung aus dem Formular. Das Ergebnis bleibt in testResult
    // stehen; ein Fehler der Anfrage selbst wirft.
    async runBrokerTest() {
      const result = await requestJSON('/api/v1/mqtt/test', {
        method: 'POST',
        headers: {'Content-Type': 'application/json', 'X-CSRF-Token': this.csrfToken},
        body: JSON.stringify(this.brokerPayload()),
      });
      this.testResult = result;
      return result;
    },

    async testBroker() {
      if (!this.canEditBroker || !this.editing || !this.brokerValid || this.busy) return;
      this.busy = 'test';
      try {
        await this.runBrokerTest();
      } catch (error) {
        this.$store.toasts.push(error.message || t('common.request_failed'), 'critical');
      } finally {
        this.busy = false;
      }
    },

    // Speichern prüft zuerst. Schlägt der Test fehl, fragt die Oberfläche nach,
    // und ohne Zustimmung geht kein Speichern an den Server. Ein leeres
    // Passwort fehlt im Body, dann bleibt das gespeicherte.
    // Gibt true zurück, wenn der Broker gespeichert ist, sonst false.
    async saveBroker() {
      if (!this.canEditBroker || !this.editing || !this.brokerValid || this.busy) return false;
      this.busy = 'save';
      try {
        const result = await this.runBrokerTest();
        if (!result.ok) {
          const confirmed = await this.$store.modal.confirm({
            title: t('mqtt.connection.title'),
            body: t('mqtt.broker.save_anyway'),
            confirmLabel: t('common.save'),
          });
          if (!confirmed) return false;
        }
        const body = {host: this.brokerForm.host, port: this.brokerForm.port, username: this.brokerForm.username};
        if (this.brokerForm.password) body.password = this.brokerForm.password;
        const response = await requestJSON('/api/v1/mqtt/broker', {
          method: 'PUT',
          headers: {'Content-Type': 'application/json', 'X-CSRF-Token': this.csrfToken},
          body: JSON.stringify(body),
        });
        this.$store.toasts.push(t('common.saved') + '.');
        this.restartWarning(response.restart_pending);
        this.cancelEdit();
        await this.load();
        return true;
      } catch (error) {
        this.$store.toasts.push(error.message || t('common.request_failed'), 'critical');
        return false;
      } finally {
        this.busy = false;
      }
    },

    // Warnt mit den Diensten, die nach einer Änderung neu starten müssen. Die
    // Namen kommen aus dem Katalog der Dienste, unbekannte bleiben als ID.
    restartWarning(restartPending) {
      const ids = restartPending || [];
      if (!ids.length) return;
      const names = ids.map((id) => {
        const key = `performance.js.unit.${id}`;
        return window.I18n && window.I18n.has(key) ? t(key) : id;
      });
      this.$store.toasts.push(`${t('settings.system.config.restart_required')} ${names.join(', ')}`, 'warning');
    },

    // action ist 'adopt' (für alle übernehmen) oder 'discard' (zentralen
    // Broker verwenden). Beide fragen vorher nach.
    async resolveLegacy(action) {
      if (action !== 'adopt' && action !== 'discard') return;
      if (!this.canEditBroker || !this.legacy || this.busy) return;
      if (action === 'adopt' && this.adoptBlocked) return;
      const confirmed = await this.$store.modal.confirm({
        title: t('mqtt.legacy.title'),
        body: this.legacyText,
        confirmLabel: action === 'adopt' ? t('mqtt.legacy.adopt') : t('mqtt.legacy.discard'),
      });
      if (!confirmed) return;
      this.busy = action;
      try {
        const response = await requestJSON('/api/v1/mqtt/legacy', {
          method: 'POST',
          headers: {'Content-Type': 'application/json', 'X-CSRF-Token': this.csrfToken},
          body: JSON.stringify({action}),
        });
        this.restartWarning(response.restart_pending);
        await this.load();
      } catch (error) {
        this.$store.toasts.push(error.message || t('common.request_failed'), 'critical');
      } finally {
        this.busy = false;
      }
    },

    // Die Bridge meldet sich beim Laden an, damit die eine Speicherleiste
    // Broker und Bridge zusammen zeigt.
    registerBridge(bridge) {
      this.bridgePanel = bridge;
    },

    // Der Broker-Entwurf, nur solange das Formular offen ist.
    brokerChanges() {
      return this.canEditBroker && this.editing ? window.MqttChanges.broker(this.broker, this.brokerForm) : [];
    },

    // Die Speicherleiste der Seite: Broker und Bridge in einer Liste, siehe mqtt-changes.js.
    barSource() {
      const bridge = this.bridgePanel;
      const brokerChanges = this.brokerChanges();
      const bridgeChanges = bridge ? bridge.changes() : [];
      const both = brokerChanges.length > 0 && bridgeChanges.length > 0;
      const brokerInvalid = brokerChanges.length > 0 && !this.brokerValid;
      const bridgeInvalid = bridgeChanges.length > 0 && !bridge.valid;
      const part = (changes, prefix) => changes.map((change) => ({...change, label: both ? prefix + change.label : change.label}));
      let note;
      if (bridgeInvalid) note = t('bridge.bar.invalid');
      else if (brokerInvalid) note = t('mqtt.bar.invalid');
      else note = brokerChanges.length ? t('mqtt.bar.restart') : t('bridge.bar.apply');
      const bad = brokerInvalid || bridgeInvalid;
      return {
        changes: [
          ...part(brokerChanges, t('mqtt.bar.broker_part')),
          ...part(bridgeChanges, t('bridge.bar.bridge_part')),
        ],
        title: '',
        note,
        bad,
        blocked: bad,
        busy: Boolean(this.busy) || Boolean(bridge && bridge.busy),
        hidden: this.activeSettingsPage !== 'mqtt',
        save: () => this.saveAll(),
        discard: () => this.discardAll(),
      };
    },

    // Speichert zuerst den Broker, dann die Bridge. Scheitert der Broker oder
    // bleibt er ungespeichert, geht kein Bridge-Schreiben an den Server.
    async saveAll() {
      if (this.brokerChanges().length && !(await this.saveBroker())) return false;
      if (this.bridgePanel && this.bridgePanel.changes().length) return this.bridgePanel.save();
      return true;
    },

    // Schließt das Broker-Formular und verwirft den Bridge-Entwurf.
    discardAll() {
      this.cancelEdit();
      if (this.bridgePanel) this.bridgePanel.discard();
    },

    // saveEnergyDevice persists form.publish_energy_device and the optional
    // energy sensor map via their own endpoint, so the switch works whether
    // or not the dashboard-managed connection is enabled and without a full,
    // valid broker config. The switch fires it from its change event.
    // Optionen: rollback macht eine fehlgeschlagene Aenderung rueckgaengig
    // (Standard: der Schalter kippt zurueck), success ersetzt den Erfolgstext.
    async saveEnergyDevice({rollback = null, success = null} = {}) {
      if (!this.canConfigure) return false;
      const desired = this.form.publish_energy_device;
      try {
        await requestJSON('/api/v1/mqtt/energy-device', {
          method: 'PUT',
          headers: {'Content-Type': 'application/json', 'X-CSRF-Token': this.csrfToken},
          body: JSON.stringify({publish_energy_device: desired, energy_sensors: this.form.energy_sensors || {}}),
        });
        this.$store.toasts.push(success || (desired
          ? t('mqtt.energy_device.enabled_toast')
          : t('mqtt.energy_device.disabled_toast')), 'info');
        return true;
      } catch (error) {
        if (rollback) rollback(); else this.form.publish_energy_device = !desired;
        this.$store.toasts.push(error.message || t('common.request_failed'), 'critical');
        return false;
      }
    },

    // Hauslasten, Wallbox und Waermepumpe nutzen feste Bezeichnungen, eigene
    // Kategorien bringen ihr Label selbst mit. Die Schluessel stehen literal
    // da, damit der Katalog-Test sie findet.
    energySensorLabel(option) {
      if (option.role === 'house_load_measured') return t('mqtt.energy_sensors.house_load_measured');
      if (option.role === 'house_load_calculated') return t('mqtt.energy_sensors.house_load_calculated');
      if (option.role === 'wallbox') return t('energy.role_label.wallbox');
      if (option.role === 'heat_pump') return t('energy.role_label.heat_pump');
      // Messkette: der Name der Kette, sonst ihre ID.
      if (option.kind) {
        const chain = option.label || option.chain;
        if (option.kind === 'chain_efficiency') return t('mqtt.energy_sensors.chain_efficiency', {chain});
        if (option.kind === 'chain_loss') return t('mqtt.energy_sensors.chain_loss', {chain});
        if (option.kind === 'chain_loss_energy') return t('mqtt.energy_sensors.chain_loss_energy', {chain});
      }
      // Eigene Kategorie ohne Label: die ID nach dem Praefix custom_ zeigen.
      if (option.label) return option.label;
      return option.key.startsWith('custom_') ? option.key.slice('custom_'.length) : option.key;
    },

    // saveChainSensors persists form.publish_chain_sensors through the energy
    // device endpoint, which works without a full, valid broker config. That
    // endpoint needs publish_energy_device in every request, so the current
    // value goes along, or it would be switched off. Then the energy sensor
    // options are loaded again, so the chain sensors show up in the list.
    // Failure rolls the switch back.
    async saveChainSensors() {
      if (!this.canConfigure) return false;
      const desired = this.form.publish_chain_sensors;
      try {
        await requestJSON('/api/v1/mqtt/energy-device', {
          method: 'PUT',
          headers: {'Content-Type': 'application/json', 'X-CSRF-Token': this.csrfToken},
          body: JSON.stringify({
            publish_energy_device: this.form.publish_energy_device,
            publish_chain_sensors: desired,
          }),
        });
        const config = await requestJSON('/api/v1/mqtt');
        this.energySensorOptions = config.energy_sensor_options || [];
        this.initEnergySensorChoices();
        this.$store.toasts.push(t('common.saved') + '.');
        return true;
      } catch (error) {
        this.form.publish_chain_sensors = !desired;
        this.$store.toasts.push(error.message || t('common.request_failed'), 'critical');
        return false;
      }
    },

    // Ein fehlender Schluessel bedeutet an, wie in der Node-Konfiguration.
    selectedEnergySensors() {
      const map = this.form.energy_sensors || {};
      return this.energySensorOptions
        .filter((option) => !(option.key in map) || map[option.key] === true)
        .map((option) => option.key);
    },

    // Schreibt jeden bekannten Sensor explizit, unbekannte Schluessel bleiben erhalten.
    energySensorsFromSelection(selected) {
      const map = {...(this.form.energy_sensors || {})};
      for (const option of this.energySensorOptions) map[option.key] = selected.includes(option.key);
      return map;
    },

    // Gleiche Choices-Einrichtung wie bei den Metriken, erst nach dem Rendern der Optionen.
    // Bei einem erneuten load() mit geaenderten Optionen (z.B. neue Wallbox
    // oder Kategorie) wird die Choices-Instanz abgebaut und neu gebaut. Bei
    // unveraenderten Optionen genuegt die Auswahl neu zu setzen.
    initEnergySensorChoices() {
      if (!window.Choices || !this.$refs || !this.$refs.energySensorsSelect) return;
      const signature = JSON.stringify(this.energySensorOptions);
      if (this.energySensorsChoices) {
        if (this.energySensorsChoicesSignature === signature) {
          this.setEnergySensorSelection(this.selectedEnergySensors());
          return;
        }
        this.energySensorsChoices.destroy();
        this.energySensorsChoices = null;
      }
      this.energySensorsChoicesSignature = signature;
      this.energySensorsChoices = new Choices(this.$refs.energySensorsSelect, {
        removeItemButton: true, searchEnabled: true, shouldSort: false,
        placeholderValue: t('settings.choices.placeholder'), noChoicesText: t('settings.choices.no_results'),
      });
      this.setEnergySensorSelection(this.selectedEnergySensors());
      if (!this.canConfigure) this.energySensorsChoices.disable();
    },

    setEnergySensorSelection(values) {
      if (!this.energySensorsChoices) return;
      this.energySensorsChoices.removeActiveItems();
      if (values.length) this.energySensorsChoices.setChoiceByValue(values);
    },

    async onEnergySensorsChange() {
      if (!this.canConfigure || !this.energySensorsChoices) return;
      const previous = this.form.energy_sensors || {};
      this.form.energy_sensors = this.energySensorsFromSelection(this.energySensorsChoices.getValue(true));
      await this.saveEnergyDevice({
        success: t('common.saved') + '.',
        rollback: () => {
          this.form.energy_sensors = previous;
          this.setEnergySensorSelection(this.selectedEnergySensors());
        },
      });
    },

    // metricKeys must stay word-for-word in sync with nodeagent.Metrics
    // (order does not matter, the set does) - webui.TestMetricKeysMatchNodeagent
    // enforces it.
    metricKeys: ['cpu_temp', 'cpu_load', 'ram', 'disk', 'wifi_signal', 'undervoltage', 'throttled', 'last_boot', 'ip_address', 'mosquitto', 'tailscale', 'apt_updates'],
    get metricLabels() {
      return {
        cpu_temp: t('mqtt.metric_labels.cpu_temp'),
        cpu_load: t('mqtt.metric_labels.cpu_load'),
        ram: t('mqtt.metric_labels.ram'),
        disk: t('mqtt.metric_labels.disk'),
        wifi_signal: t('mqtt.metric_labels.wifi_signal'),
        undervoltage: t('mqtt.metric_labels.undervoltage'),
        throttled: t('mqtt.metric_labels.throttled'),
        last_boot: t('mqtt.metric_labels.last_boot'),
        ip_address: t('mqtt.metric_labels.ip_address'),
        mosquitto: t('mqtt.metric_labels.mosquitto'),
        tailscale: t('mqtt.metric_labels.tailscale'),
        apt_updates: t('mqtt.metric_labels.apt_updates'),
      };
    },

    metricEnabled(metric) {
      const m = this.form.metrics || {};
      return !(metric in m) || m[metric] === true;
    },

    selectedMetrics() {
      return this.metricKeys.filter((metric) => this.metricEnabled(metric));
    },

    // The node agent reads a missing key as enabled. Writing every known key
    // explicitly keeps the stored map unambiguous, and keys this page does
    // not know (other node agent version) are passed through untouched.
    metricsFromSelection(selected) {
      const map = {...(this.form.metrics || {})};
      for (const metric of this.metricKeys) map[metric] = selected.includes(metric);
      return map;
    },

    // Same Choices setup as the status bar items on the General tab. No
    // x-model on the <select>, see settings.page.js syncFromChoices for why.
    initMetricsChoices() {
      if (!window.Choices || !this.$refs || !this.$refs.metricsSelect || this.metricsChoices) return;
      this.metricsChoices = new Choices(this.$refs.metricsSelect, {
        removeItemButton: true, searchEnabled: true, shouldSort: false,
        placeholderValue: t('settings.choices.placeholder'), noChoicesText: t('settings.choices.no_results'),
      });
      this.setMetricsSelection(this.selectedMetrics());
      if (!this.canConfigure) this.metricsChoices.disable();
    },

    setMetricsSelection(values) {
      if (!this.metricsChoices) return;
      this.metricsChoices.removeActiveItems();
      if (values.length) this.metricsChoices.setChoiceByValue(values);
    },

    async onMetricsChange() {
      if (!this.canConfigure || !this.metricsChoices) return;
      const previous = this.form.metrics || {};
      const selected = this.metricsChoices.getValue(true);
      this.form.metrics = this.metricsFromSelection(selected);
      if (!(await this.saveNodeSettings())) {
        this.form.metrics = previous;
        this.setMetricsSelection(this.selectedMetrics());
      }
    },

    // saveNodeSettings persists the two node-broadcast controls
    // (simulation_active + the metrics map) via their own endpoint, so
    // they work without a full, valid broker config. Returns whether the
    // save went through.
    async saveNodeSettings() {
      if (!this.canConfigure) return false;
      try {
        await requestJSON('/api/v1/mqtt/node-settings', {
          method: 'POST',
          headers: {'Content-Type': 'application/json', 'X-CSRF-Token': this.csrfToken},
          body: JSON.stringify({
            simulation_active: this.form.simulation_active,
            metrics: this.form.metrics || {},
          }),
        });
        return true;
      } catch (error) {
        this.$store.toasts.push(error.message, 'critical');
        return false;
      }
    },

    // Ein Klick auf - / + des Port-Steppers im Broker-Formular. dir ist +1 oder
    // -1; der Wert bleibt in den Feldgrenzen aus STEP_FIELDS_MQTT.
    stepField(name, dir) {
      const cfg = STEP_FIELDS_MQTT[name];
      if (!cfg) return;
      const current = Number(this.brokerForm[name]);
      const base = Number.isFinite(current) ? current : cfg.min;
      const next = base + (dir < 0 ? -cfg.step : cfg.step);
      this.brokerForm[name] = Math.min(cfg.max, Math.max(cfg.min, next));
    },

    // Gedrueckt halten: der erste Schritt kommt ueber x-on:click (auch per
    // Tastatur), hier startet nur der Wiederholeinsatz - nach 400 ms alle
    // 80 ms ein weiterer Schritt, wie eine gehaltene Taste.
    startRepeat(name, dir) {
      this.releaseStep();
      this._holdTimer = setTimeout(() => {
        this._holdInterval = setInterval(() => this.stepField(name, dir), 80);
      }, 400);
    },

    releaseStep() {
      clearTimeout(this._holdTimer);
      clearInterval(this._holdInterval);
      this._holdTimer = null;
      this._holdInterval = null;
    },
  });

  const defaultBridgeForm = () => ({
    enabled: false,
    name: '',
    address: '',
    port: 1883,
    remote_client_id: '',
    remote_username: '',
    topics: [],
    try_private: true,
    start_type_auto: true,
    restart_timeout: 30,
    keepalive_seconds: 60,
    cleansession: false,
  });

  const mqttBridgePanel = () => ({
    form: defaultBridgeForm(),
    // Der zuletzt gespeicherte Stand, Vergleich für die Speicherleiste.
    savedForm: null,
    password: '',
    passwordConfigured: false,
    configured: false,
    addressWarning: '',
    addressWarningKey: '',
    preview: '',
    status: null,
    csrfToken: '',
    canConfigure: false,
    canApply: false,
    canRestart: false,
    trusted: false,
    loading: false,
    statusLoading: false,
    busy: false,

    async load() {
      this.loading = true;
      try {
        const session = await requestJSON('/api/v1/auth/session').catch(() => null);
        this.csrfToken = (session && session.csrf_token) || '';
        this.trusted = Boolean(session && session.trusted);
        this.canConfigure = Boolean(session && session.mqtt_config) && this.trusted;
        this.canApply = this.canConfigure && Boolean(session && session.system_actions);
        this.canRestart = Boolean(session && session.system_actions) && this.trusted;
        // GET /api/v1/mqtt/bridge needs mqtt_config over HTTPS. Without it
        // the request would only produce a 403 in the browser console, so
        // guests get the status card and the help list, not the form.
        if (this.canConfigure) {
          const config = await requestJSON('/api/v1/mqtt/bridge').catch(() => null);
          if (config) this.applyConfig(config);
        }
        await this.loadStatus();
      } catch (error) {
        this.$store.toasts.push(error.message, 'critical');
      } finally {
        this.loading = false;
      }
    },

    applyConfig(config) {
      this.configured = Boolean(config.configured);
      this.form = {
        enabled: Boolean(config.enabled),
        name: config.name || '',
        address: config.address || '',
        port: config.port || 1883,
        remote_client_id: config.remote_client_id || '',
        remote_username: config.remote_username || '',
        topics: (config.topics || []).map((topic) => ({
          pattern: topic.pattern || '',
          direction: topic.direction || 'out',
          qos: topic.qos || 0,
          comment: topic.comment || '',
        })),
        try_private: config.try_private !== false,
        start_type_auto: config.start_type_auto !== false,
        restart_timeout: config.restart_timeout || 30,
        keepalive_seconds: config.keepalive_seconds || 60,
        cleansession: Boolean(config.cleansession),
      };
      this.savedForm = JSON.parse(JSON.stringify(this.form));
      this.passwordConfigured = Boolean(config.password_configured);
      this.addressWarning = config.address_warning || '';
      this.addressWarningKey = config.address_warning_key || '';
      this.preview = config.preview || '';
    },

    async loadStatus() {
      this.statusLoading = true;
      try {
        this.status = await requestJSON('/api/v1/mqtt/bridge/status');
      } catch (error) {
        // Status is a best-effort display; keep whatever was shown before.
      } finally {
        this.statusLoading = false;
      }
    },

    bridgeConnectionLabel() {
      if (!this.status || !this.status.bridge || !this.status.bridge.configured) return t('bridge.connection.not_configured');
      return this.status.bridge.connected ? t('bridge.connection.connected') : t('bridge.connection.disconnected');
    },

    driftLabel() {
      const drift = this.status && this.status.drift;
      if (!drift || !drift.known) return t('bridge.drift.unknown');
      return drift.matches ? t('bridge.drift.yes') : t('bridge.drift.no_match');
    },

    lastApplyLabel() {
      const record = this.status && this.status.last_apply;
      if (!record) return '-';
      const when = this.formatTime(record.at);
      if (record.ok) {
        return record.user
          ? t('bridge.last_apply.successful_with_user', {user: record.user, time: when})
          : t('bridge.last_apply.successful_no_user', {time: when});
      } else {
        return record.user
          ? t('bridge.last_apply.failed_with_user', {user: record.user, time: when, error: record.error || ''})
          : t('bridge.last_apply.failed_no_user', {time: when, error: record.error || ''});
      }
    },

    formatTime(value) {
      return value ? window.I18n.formatDateTime(value) || '-' : '-';
    },

    addTopic() {
      if (this.form.topics.length >= 32) return;
      this.form.topics.push({pattern: '', direction: 'out', qos: 0, comment: ''});
    },

    removeTopic(index) {
      this.form.topics.splice(index, 1);
    },

    get valid() {
      return Boolean(this.form.name) && Boolean(this.form.address) && Boolean(this.form.remote_client_id) &&
        this.form.port >= 1 && this.form.port <= 65535 &&
        this.form.topics.length >= 1 && this.form.topics.length <= 32 &&
        this.form.topics.every((topic) => Boolean(topic.pattern) && ['in', 'out', 'both'].includes(topic.direction) && topic.qos >= 0 && topic.qos <= 2) &&
        this.form.restart_timeout >= 5 && this.form.restart_timeout <= 600 &&
        this.form.keepalive_seconds >= 10 && this.form.keepalive_seconds <= 300;
    },

    async savePasswordIfChanged() {
      if (!this.password) return;
      const result = await requestJSON('/api/v1/mqtt/bridge/credentials', {
        method: 'POST',
        headers: {'Content-Type': 'application/json', 'X-CSRF-Token': this.csrfToken},
        body: JSON.stringify({password: this.password}),
      });
      this.passwordConfigured = Boolean(result.password_configured);
      this.password = '';
    },

    // saveInternal does the actual PUT/credentials round trip without the
    // busy-flag/validity guard save() and apply() each need with their own
    // busy value ('save' vs 'apply') - apply() calls this directly so it is
    // not blocked by save()'s own "already busy" guard.
    async saveInternal() {
      await this.savePasswordIfChanged();
      const result = await requestJSON('/api/v1/mqtt/bridge', {
        method: 'PUT',
        headers: {'Content-Type': 'application/json', 'X-CSRF-Token': this.csrfToken},
        body: JSON.stringify(this.form),
      });
      this.applyConfig(result);
    },

    // Die Änderungen der Bridge gegen den gespeicherten Stand, für die Speicherleiste.
    changes() {
      if (!this.canConfigure || !this.savedForm) return [];
      return window.MqttChanges.bridge(this.savedForm, this.form, this.password);
    },

    // Setzt den Entwurf auf den gespeicherten Stand zurück, auch das Passwortfeld.
    discard() {
      if (!this.savedForm) return;
      this.form = JSON.parse(JSON.stringify(this.savedForm));
      this.password = '';
    },

    // Gibt true zurück, wenn die Bridge gespeichert ist, sonst false.
    async save() {
      if (!this.canConfigure || !this.valid || this.busy) return false;
      this.busy = 'save';
      try {
        await this.saveInternal();
        this.$store.toasts.push(t('common.saved') + '.');
        await this.loadStatus();
        return true;
      } catch (error) {
        this.$store.toasts.push(error.message || t('common.request_failed'), 'critical');
        return false;
      } finally {
        this.busy = false;
      }
    },

    async apply() {
      if (!this.canApply || !this.valid || this.busy) return;
      const confirmed = await this.$store.modal.confirm({
        title: t('bridge.apply_confirm.title'),
        body: t('bridge.apply_confirm.body'),
        confirmLabel: t('bridge.apply_confirm.label'),
        danger: true,
      });
      if (!confirmed) return;
      this.busy = 'apply';
      try {
        await this.saveInternal();
        await requestJSON('/api/v1/mqtt/bridge/apply', {
          method: 'POST',
          headers: {'Content-Type': 'application/json', 'X-CSRF-Token': this.csrfToken},
          body: JSON.stringify({confirm: true}),
        });
        this.$store.toasts.push(t('bridge.apply_success'));
        await this.loadStatus();
      } catch (error) {
        this.$store.toasts.push(error.message || t('common.request_failed'), 'critical');
      } finally {
        this.busy = false;
      }
    },

    async restartOnly() {
      if (!this.canRestart || this.busy) return;
      const confirmed = await this.$store.modal.confirm({
        title: t('bridge.restart_confirm.title'),
        body: t('bridge.restart_confirm.body'),
        confirmLabel: t('bridge.restart_confirm.label'),
        danger: true,
      });
      if (!confirmed) return;
      this.busy = 'restart';
      try {
        await requestJSON('/api/v1/mqtt/bridge/restart', {
          method: 'POST',
          headers: {'X-CSRF-Token': this.csrfToken},
        });
        this.$store.toasts.push(t('bridge.restart_success'));
        await this.loadStatus();
      } catch (error) {
        this.$store.toasts.push(error.message || t('common.request_failed'), 'critical');
      } finally {
        this.busy = false;
      }
    },

    // Ein Klick auf - / + eines Stepper-Felds in der Bridge-Konfiguration.
    // dir ist +1 oder -1; der Wert bleibt in den Feldgrenzen aus
    // STEP_FIELDS_BRIDGE.
    stepField(name, dir) {
      const cfg = STEP_FIELDS_BRIDGE[name];
      if (!cfg) return;
      const current = Number(this.form[name]);
      const base = Number.isFinite(current) ? current : cfg.min;
      const next = base + (dir < 0 ? -cfg.step : cfg.step);
      this.form[name] = Math.min(cfg.max, Math.max(cfg.min, next));
    },

    startRepeat(name, dir) {
      this.releaseStep();
      this._holdTimer = setTimeout(() => {
        this._holdInterval = setInterval(() => this.stepField(name, dir), 80);
      }, 400);
    },

    releaseStep() {
      clearTimeout(this._holdTimer);
      clearInterval(this._holdInterval);
      this._holdTimer = null;
      this._holdInterval = null;
    },
  });

  const register = () => {
    if (!window.Alpine) return;
    Alpine.data('mqttPanel', mqttPanel);
    Alpine.data('mqttBridgePanel', mqttBridgePanel);
  };
  if (window.Alpine) register(); else document.addEventListener('alpine:init', register, {once: true});
})();
