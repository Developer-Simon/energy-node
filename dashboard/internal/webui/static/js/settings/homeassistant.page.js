(() => {
  const t = (key, params) => (window.I18n ? window.I18n.t(key, params) : key);
  const tn = (key, count, params) => (window.I18n ? window.I18n.tn(key, count, params) : key);
  const apiError = (body, fallbackKey) => (window.I18n ? window.I18n.error(body, fallbackKey) : (body && body.message) || fallbackKey || 'common.request_failed');
  const M = () => window.HAModel;

  const requestJSON = async (url, options) => {
    // Behind a reverse-proxy subpath base.html puts the prefix into
    // __DASHBOARD_BASE_PATH__; on direct access it is empty.
    const response = await fetch(`${window.__DASHBOARD_BASE_PATH__ || ''}${url}`, options);
    const body = await response.json().catch(() => ({}));
    if (!response.ok) {
      throw new Error(apiError(body));
    }
    return body;
  };

  // The pairing code is shown with a 1 s countdown; the state is reloaded
  // every PAIRING_RELOAD_TICKS seconds while it is open.
  const PAIRING_RELOAD_TICKS = 3;
  // How long the copy button shows "Copied".
  const COPIED_MS = 1800;
  // The switch back restarts the dashboard: poll every second, give up after two minutes.
  const SWITCH_POLL_MS = 1000;
  const SWITCH_RESTART_MAX_MS = 120 * 1000;

  // Whole seconds left until an ISO time, 0 when it is past or unreadable.
  const secondsUntil = (iso) => {
    const seconds = Math.ceil((Date.parse(iso) - Date.now()) / 1000);
    return Number.isFinite(seconds) ? Math.max(0, seconds) : 0;
  };

  // Change rules (what differs, what each save sends) live in window.HAModel.
  // This file holds the draft, the saved base and the API calls.
  const haPage = () => ({
    form: 'pi',
    // GET /api/v1/auth/session, for the CSRF token and the own rights.
    session: null,
    // GET /api/v1/homeassistant: form, companion, companion_http, ha_roles.
    info: null,
    // GET /api/v1/mqtt, only with ha_return or mqtt_page.
    mqtt: null,
    // Draft, see HAModel.snapshot.
    state: null,
    // State as saved, the draft is compared against it.
    base: null,
    // {energy_sensors, metrics} as the server had them, kept for requests().
    stored: null,
    // energy_sensor_options from GET /api/v1/mqtt.
    sensorOptions: [],
    // True while a request of a save or an action runs.
    busy: false,
    // Bumped by every save. A load that started before answers only if it is still current.
    generation: 0,
    // Inline confirmation of the unpair action.
    confirmUnpair: false,
    // Open pairing code, '' when none is shown.
    pairingCode: '',
    // ISO time the open code expires, null when none.
    pairingExpiresAt: null,
    // Seconds left on the open code.
    pairingRemaining: 0,
    // Id of the 1 s countdown timer while a code is shown, else null.
    pairingTimer: null,
    // True for a short time after the code was copied.
    pairingCopied: false,
    // Companion state when the shown code was created: paired or not, and paired_at.
    pairingWasPaired: false,
    pairingBaseline: null,
    // Id of the timer that clears pairingCopied, else null.
    pairingCopiedTimer: null,
    // Inline confirmation of "Zurück zu MQTT" in the switch card.
    switchConfirmBack: false,
    // True from the switch back until the restarted dashboard is reloaded.
    switchRestarting: false,
    // The error of a failed switch back, shown on the card.
    switchError: '',

    has(name) { return window.hasFeature(name); },
    isAddon() { return this.form === 'addon'; },
    companionState() { return (this.info && this.info.companion) || {paired: false}; },
    mayPair() { return Boolean(this.info && this.info.companion); },
    mayReturn() { return Boolean(this.session && this.session.mqtt_config && this.session.trusted); },
    mayPort() { return Boolean(this.session && this.session.system_actions && this.session.trusted); },
    mayPresets() { return Boolean(this.info && this.info.ha_roles); },
    // The server sends ha_roles as null before presets are set, so the key decides.
    seesPresets() { return Boolean(this.info && 'ha_roles' in this.info); },

    async init() { await this.load(); },

    // Stops the timers when the page goes away.
    destroy() {
      this.stopPairingTimer();
      window.clearTimeout(this.pairingCopiedTimer);
    },

    async load() {
      // A load during a save would read the server before the save lands.
      if (this.busy) return;
      const generation = this.generation;
      const wantMqtt = this.has('ha_return') || this.has('mqtt_page');
      const wantConfig = this.has('companion');
      const [session, info, mqtt, config] = await Promise.all([
        requestJSON('/api/v1/auth/session').catch(() => null),
        requestJSON('/api/v1/homeassistant').catch(() => null),
        wantMqtt ? requestJSON('/api/v1/mqtt').catch(() => null) : null,
        wantConfig ? requestJSON('/api/v1/system/config').catch(() => null) : null,
      ]);
      // A save started meanwhile: this answer may predate it, drop it.
      if (generation !== this.generation) return;
      // A failed read keeps the saved state of the last good load. Only the
      // first load falls back to defaults.
      if (this.base && (!info || (wantMqtt && !mqtt) || (wantConfig && !config))) return;
      this.session = session || this.session;
      this.info = info;
      this.form = (info && info.form) || 'pi';
      this.mqtt = mqtt;
      this.sensorOptions = (mqtt && mqtt.energy_sensor_options) || [];
      this.stored = {
        energy_sensors: (mqtt && mqtt.energy_sensors) || {},
        metrics: (mqtt && mqtt.metrics) || {},
      };
      // A key the server never saved counts as on.
      const sensors = {};
      for (const option of this.sensorOptions) {
        const map = this.stored.energy_sensors;
        sensors[option.key] = !(option.key in map) || map[option.key] === true;
      }
      const metrics = {};
      for (const key of M().METRIC_KEYS) {
        const map = this.stored.metrics;
        metrics[key] = !(key in map) || map[key] === true;
      }
      const dash = (config && config.config && config.config.dashboard) || {};
      const roles = info && info.ha_roles;
      this.adoptBase(M().snapshot({
        httpActions: Boolean(info && info.companion_http),
        port: dash.companion_enabled !== false,
        energyDevice: !mqtt || mqtt.publish_energy_device !== false,
        chains: Boolean(mqtt && mqtt.publish_chain_sensors),
        sensors,
        metrics,
        presets: roles ? {admin: roles.admin, user: roles.user} : null,
      }));
      // A pairing is done when the companion is paired and either was not paired
      // when the code was created or has a new paired_at. A re-pair of an already
      // paired companion keeps the code until the new pairing shows up.
      const companion = this.companionState();
      const pairingDone = companion.paired
        && (!this.pairingWasPaired || (companion.paired_at || null) !== this.pairingBaseline);
      if (this.pairingCode && pairingDone) {
        this.clearPairingCode();
        this.$store.toasts.push(t('users.ha.paired_toast'));
      }
    },

    // Takes a fresh saved state. A field the user did not change follows the
    // server, a field the user changed keeps the draft. So a reload does not
    // wipe unsaved switches (the pairing countdown reloads every few seconds).
    adoptBase(base) {
      const previous = this.base;
      this.base = base;
      if (!this.state || !previous) {
        this.state = M().snapshot(base);
        return;
      }
      const draft = this.state;
      // The draft value unless it still equals the old saved value.
      const merge = (value, old, fresh) => {
        if (fresh === undefined) return value;
        if (value === undefined || value === old) return fresh;
        return value;
      };
      const keysOf = (a, b, c) => new Set([...Object.keys(a || {}), ...Object.keys(b || {}), ...Object.keys(c || {})]);
      const mapOf = (draftMap, oldMap, freshMap) => {
        const out = {};
        for (const key of keysOf(draftMap, oldMap, freshMap)) {
          const value = merge((draftMap || {})[key], (oldMap || {})[key], (freshMap || {})[key]);
          if (value !== undefined) out[key] = value;
        }
        return out;
      };
      const presetsOf = (draftPresets, oldPresets, freshPresets) => {
        if (!freshPresets) return null;
        if (!draftPresets || !oldPresets) return {admin: freshPresets.admin, user: freshPresets.user};
        const same = (a, b) => JSON.stringify(a) === JSON.stringify(b);
        const pick = (id) => (same(draftPresets[id], oldPresets[id]) ? freshPresets[id] : draftPresets[id]);
        return {admin: pick('admin'), user: pick('user')};
      };
      this.state = M().snapshot({
        httpActions: merge(draft.httpActions, previous.httpActions, base.httpActions),
        port: merge(draft.port, previous.port, base.port),
        energyDevice: merge(draft.energyDevice, previous.energyDevice, base.energyDevice),
        chains: merge(draft.chains, previous.chains, base.chains),
        sensors: mapOf(draft.sensors, previous.sensors, base.sensors),
        metrics: mapOf(draft.metrics, previous.metrics, base.metrics),
        presets: presetsOf(draft.presets, previous.presets, base.presets),
      });
    },

    // Loads the energy sensor options again, so new chain sensors show up. The
    // new options take their saved value in base and draft, running changes to
    // other keys stay.
    async reloadSensorOptions() {
      const mqtt = await requestJSON('/api/v1/mqtt').catch(() => null);
      if (!mqtt) return;
      this.mqtt = mqtt;
      this.sensorOptions = mqtt.energy_sensor_options || [];
      this.stored.energy_sensors = mqtt.energy_sensors || {};
      const map = this.stored.energy_sensors;
      const fresh = {};
      for (const option of this.sensorOptions) {
        if (!(option.key in this.base.sensors)) fresh[option.key] = !(option.key in map) || map[option.key] === true;
      }
      if (Object.keys(fresh).length === 0) return;
      this.base = {...this.base, sensors: {...this.base.sensors, ...fresh}};
      this.state = {...this.state, sensors: {...fresh, ...this.state.sensors}};
    },

    // Label of an energy sensor option, the same names as on the MQTT page.
    sensorLabel(option) {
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

    changes() { return M().changes(this.base, this.state); },

    changeLabel(key) {
      const [kind, id] = key.split(':');
      if (kind === 'sensor') return t('homeassistant.change.sensor', {name: this.sensorLabel(this.sensorOptions.find((o) => o.key === id) || {key: id})});
      if (kind === 'metric') return t('homeassistant.change.metric', {name: t(`mqtt.metric_labels.${id}`)});
      if (kind === 'preset') return t(id === 'admin' ? 'homeassistant.login.preset_admin' : 'homeassistant.login.preset_user');
      return t(`homeassistant.change.${kind}`);
    },

    valueText(value) {
      if (Array.isArray(value)) return tn('homeassistant.login.roles_count', value.length, {count: value.length});
      return window.SaveBar.valueText(value);
    },

    // The contract the save bar reads (see shared/save-bar.js).
    barSource() {
      const list = this.changes();
      return {
        changes: list.map((c) => ({key: c.key, label: this.changeLabel(c.key), from: this.valueText(c.from), to: this.valueText(c.to)})),
        title: '',
        note: list.some((c) => c.key === 'companion_port') ? t('homeassistant.effect.restart') : '',
        bad: false,
        blocked: false,
        busy: this.busy,
        hidden: false,
        save: () => this.save(),
        discard: () => this.discard(),
      };
    },

    discard() {
      this.state = M().snapshot(this.base);
    },

    async send(method, url, body) {
      const options = {method, headers: {'X-CSRF-Token': (this.session && this.session.csrf_token) || ''}}; // i18n-ignore
      if (body !== undefined) {
        options.headers['Content-Type'] = 'application/json'; // i18n-ignore
        options.body = JSON.stringify(body);
      }
      return requestJSON(url, options);
    },

    // Saves in a fixed order. A step that fails stops the rest and keeps the
    // bar open with what is still unsaved. sent is the draft at send time, so a
    // change made while saving stays a change afterwards.
    async save() {
      if (this.busy) return false;
      this.generation += 1;
      const sent = M().snapshot(this.state);
      const plan = M().requests(this.base, sent, this.stored);
      const done = M().snapshot(this.base);
      let energySaved = false;
      this.busy = true;
      try {
        if (plan.companionHTTP) {
          await this.send('PUT', '/api/v1/users/companion-http', plan.companionHTTP);
          done.httpActions = sent.httpActions;
        }
        if (plan.energyDevice) {
          await this.send('PUT', '/api/v1/mqtt/energy-device', plan.energyDevice);
          done.energyDevice = sent.energyDevice;
          done.chains = sent.chains;
          done.sensors = {...sent.sensors};
          energySaved = true;
        }
        if (plan.metrics) {
          await this.send('POST', '/api/v1/mqtt/node-settings', {metrics: plan.metrics});
          done.metrics = {...sent.metrics};
        }
        if (plan.haRoles) {
          const path = this.isAddon() ? '/api/v1/homeassistant/roles' : '/api/v1/users/ha-roles';
          await this.send('PUT', path, plan.haRoles);
          done.presets = {admin: [...sent.presets.admin], user: [...sent.presets.user]};
        }
        if (plan.companionPort !== undefined) {
          // Read the whole config again and change only the port switch, so
          // fields saved since the load survive the write.
          const fresh = await requestJSON('/api/v1/system/config');
          const doc = fresh.config;
          doc.dashboard = {...(doc.dashboard || {}), companion_enabled: plan.companionPort};
          await this.send('PUT', '/api/v1/system/config', doc);
          done.port = sent.port;
          this.$store.toasts.push(t('homeassistant.effect.restart_toast'));
        }
      } catch (error) {
        this.$store.toasts.push(error.message || t('common.request_failed'), 'critical');
      } finally {
        this.base = done;
        this.busy = false;
      }
      if (energySaved) await this.reloadSensorOptions();
      return true;
    },

    // Switches a sensor on or off in the draft.
    toggleSensor(key) {
      if (!this.mayReturn() || !this.state) return;
      this.state.sensors[key] = !this.state.sensors[key];
    },

    // Switches a node metric on or off in the draft.
    toggleMetric(key) {
      if (!this.mayReturn() || !this.state) return;
      this.state.metrics[key] = !this.state.metrics[key];
    },

    // Adds or removes a role of the preset 'admin' or 'user' in the draft.
    toggleRole(preset, role) {
      if (!this.mayPresets() || !this.state || !this.state.presets) return;
      const roles = new Set(this.state.presets[preset]);
      if (roles.has(role)) roles.delete(role); else roles.add(role);
      this.state.presets[preset] = [...roles].sort();
    },

    // The roles of an add-on account: its own roles when it has custom ones,
    // else the preset of its kind (admin or user). Empty without ha_roles.
    accountRoles(account) {
      const presets = this.info && this.info.ha_roles;
      if (!presets) return [];
      if (account.roles_custom) return [...(account.roles || [])].sort();
      return [...(account.ha_admin ? presets.admin : presets.user)];
    },

    // Adds or removes a role of one add-on account. It saves at once, not
    // through the save bar, and reloads the state afterwards.
    async toggleAccountRole(account, role) {
      if (!this.mayPresets()) return false;
      const roles = new Set(this.accountRoles(account));
      if (roles.has(role)) roles.delete(role); else roles.add(role);
      return this.action(() => this.send(
        'PUT',
        `/api/v1/homeassistant/accounts/${encodeURIComponent(account.ha_user_id)}`,
        {roles: [...roles].sort(), disabled: Boolean(account.disabled), roles_custom: true},
      ));
    },

    // Runs a request, shows its toast and reloads the state. False on error.
    async action(request, message) {
      if (this.busy) return false;
      this.busy = true;
      let done = false;
      try {
        await request();
        if (message) this.$store.toasts.push(message);
        done = true;
      } catch (error) {
        this.$store.toasts.push(error.message, 'critical');
      } finally {
        this.busy = false;
      }
      if (done) await this.load();
      return done;
    },

    // --- Switch card -------------------------------------------------------

    // The status of GET /api/v1/homeassistant/switch, null without the feature.
    switchStatus() { return this.$store.haSwitch ? this.$store.haSwitch.sw : null; },

    // 'offer', 'quiet', 'switched' or 'none', see HAModel.switchOffer.
    switchKind() {
      return window.HAModel ? window.HAModel.switchOffer(this.switchStatus()) : 'none';
    },

    // The day of the switch in the local format.
    switchDate() {
      const status = this.switchStatus();
      if (!status || !status.switched_at) return '';
      return window.I18n && window.I18n.formatDate ? window.I18n.formatDate(new Date(status.switched_at)) : '';
    },

    // Stays on MQTT: the offer is dismissed on the server, the card reads it again.
    async switchStay() {
      return this.action(async () => {
        await this.send('POST', '/api/v1/homeassistant/switch/stay');
        await this.$store.haSwitch.reload();
      });
    },

    // Restores the backup of the switch. The dashboard restarts, so the page
    // waits for it and reloads afterwards.
    async switchBack() {
      if (this.busy) return false;
      this.busy = true;
      this.switchError = '';
      let started = null;
      try {
        started = await this.send('POST', '/api/v1/homeassistant/switch/back');
      } catch (error) {
        this.$store.toasts.push(error.message, 'critical');
        return false;
      } finally {
        this.busy = false;
      }
      this.switchConfirmBack = false;
      this.switchRestarting = true;
      this.waitForSwitchBack(started && started.job ? started.job : '');
      return true;
    },

    // Waits for the restart of the switch back. The job lives only in the old
    // process, so the new process is the one that no longer knows the job id.
    // The config file flips before the restart, so source alone does not end
    // the wait. A failed job shows its error on the card and ends the wait.
    async waitForSwitchBack(jobId) {
      const deadline = Date.now() + SWITCH_RESTART_MAX_MS;
      while (Date.now() < deadline) {
        await new Promise((resolve) => setTimeout(resolve, SWITCH_POLL_MS));
        const job = await requestJSON('/api/v1/backup/job').catch(() => null); // i18n-ignore
        if (job && job.id === jobId && job.error) {
          this.switchRestarting = false;
          this.switchError = job.error;
          return;
        }
        if (!job || job.id === jobId) continue;
        const status = await requestJSON('/api/v1/homeassistant/switch').catch(() => null);
        if (status && status.source !== 'ha') break;
      }
      window.location.reload();
    },

    // --- Home Assistant pairing -------------------------------------------

    // 'code' while a pairing code is shown, 'paired', else 'none'. A code shown
    // while the companion is still paired is a re-pair in progress.
    pairingStage() {
      if (this.pairingCode) return 'code';
      if (this.companionState().paired) return 'paired';
      return 'none';
    },

    // One group of four characters of the code, which the server returns with dashes.
    codeGroup(g) { return this.pairingCode.replace(/-/g, '').slice(g * 4, g * 4 + 4); },

    // The copy button label: 'Copied' for a short time after a copy.
    get copyLabel() {
      return this.pairingCopied ? t('users.ha.copied') : t('users.ha.copy');
    },

    // Asks the server for a new code and counts it down.
    async createPairingCode() {
      try {
        const body = await this.send('POST', '/api/v1/users/companion/pairing-code');
        this.pairingWasPaired = Boolean(this.companionState().paired);
        this.pairingBaseline = this.companionState().paired_at || null;
        this.pairingCode = body.code;
        this.pairingExpiresAt = body.expires_at;
        this.pairingRemaining = secondsUntil(body.expires_at);
        this.startPairingTimer();
        return true;
      } catch (error) {
        this.$store.toasts.push(error.message, 'critical');
        return false;
      }
    },

    // Discards the shown code. The server drops it too, so a later pairing
    // with the same code fails.
    async dropPairingCode() {
      this.clearPairingCode();
      try {
        await this.send('DELETE', '/api/v1/users/companion/pairing-code');
        return true;
      } catch (error) {
        this.$store.toasts.push(error.message, 'critical');
        return false;
      }
    },

    // Ends the pairing. The Home Assistant accounts stay. The page asks first
    // through confirmUnpair, this runs once the user confirmed.
    async unpair() {
      this.confirmUnpair = false;
      this.clearPairingCode();
      return this.action(
        () => this.send('DELETE', '/api/v1/users/companion'),
        t('users.ha.unpaired_toast'),
      );
    },

    // Copies the shown code. False when there is no code or the clipboard
    // is not available (it needs HTTPS or localhost).
    async copyPairingCode() {
      if (!this.pairingCode) return false;
      try {
        await navigator.clipboard.writeText(this.pairingCode);
      } catch (error) {
        return false;
      }
      this.pairingCopied = true;
      window.clearTimeout(this.pairingCopiedTimer);
      this.pairingCopiedTimer = window.setTimeout(() => {
        this.pairingCopied = false;
        this.pairingCopiedTimer = null;
      }, COPIED_MS);
      return true;
    },

    // One tick per second: counts the code down, reloads the state every few
    // seconds and drops the code when its time is up.
    pairingTick() {
      this.pairingRemaining = Math.max(0, this.pairingRemaining - 1);
      if (this.pairingRemaining === 0) {
        this.clearPairingCode();
        this.$store.toasts.push(t('users.ha.code_expired'));
        return;
      }
      if (this.pairingRemaining % PAIRING_RELOAD_TICKS === 0 && !this.busy) this.load();
    },

    startPairingTimer() {
      this.stopPairingTimer();
      this.pairingTimer = window.setInterval(() => this.pairingTick(), 1000);
    },

    stopPairingTimer() {
      if (this.pairingTimer === null) return;
      window.clearInterval(this.pairingTimer);
      this.pairingTimer = null;
    },

    // Forgets the shown code without a request.
    clearPairingCode() {
      this.stopPairingTimer();
      this.pairingCode = '';
      this.pairingExpiresAt = null;
      this.pairingRemaining = 0;
    },
  });

  const register = () => {
    if (window.Alpine) window.Alpine.data('haPage', haPage);
  };
  if (window.Alpine) register(); else document.addEventListener('alpine:init', register, {once: true});
})();
