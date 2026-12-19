(() => {
  const t = (key, params) => (window.I18n ? window.I18n.t(key, params) : key);
  // Plural keys end in .one for one and .other for everything else.
  const tn = (key, count, params) => (window.I18n ? window.I18n.tn(key, count, params) : t(key, params));
  const apiError = (body, fallbackKey) => (window.I18n ? window.I18n.error(body, fallbackKey) : (body && body.message) || fallbackKey || 'common.request_failed');

  const withBase = (url) => `${window.__DASHBOARD_BASE_PATH__ || ''}${url}`;

  const requestJSON = async (url) => {
    const response = await fetch(withBase(url));
    const body = await response.json().catch(() => ({}));
    if (!response.ok) throw new Error(apiError(body));
    return body;
  };

  // Sends a body that is already JSON text. A failed answer becomes an Error
  // whose message is the catalog text of the error, or the status fallback.
  const sendRaw = async (url, method, text, csrfToken, fallbackKey = 'settings.system.error.save_failed') => {
    const response = await fetch(withBase(url), {
      method,
      headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': csrfToken }, // i18n-ignore
      body: text,
    });
    const data = await response.json().catch(() => ({}));
    if (!response.ok) {
      const specific = Boolean(data.code || data.message_key);
      throw new Error(specific ? apiError(data) : t(fallbackKey, { status: response.status }));
    }
    return data;
  };

  const csrfToken = () => requestJSON('/api/v1/auth/session')
    .then((session) => (session && session.csrf_token) || '')
    .catch(() => '');

  // The system actions of the page: route, confirmation, and whether it is danger.
  const SYSTEM_ACTIONS = {
    'restart-dashboard': { path: '/api/v1/system/restart-dashboard', title: 'settings.system.confirm.dashboard.title', body: 'settings.system.confirm.dashboard.body', label: 'settings.system.confirm.dashboard.label', danger: false },
    reboot: { feature: 'host_power', path: '/api/v1/system/reboot', title: 'settings.system.confirm.reboot.title', body: 'settings.system.confirm.reboot.body', label: 'settings.system.confirm.reboot.label', danger: true },
    poweroff: { feature: 'host_power', path: '/api/v1/system/poweroff', title: 'settings.system.confirm.poweroff.title', body: 'settings.system.confirm.poweroff.body', label: 'settings.system.confirm.poweroff.label', danger: true },
  };

  // Repair mode when the schema is missing or the file has fields it does not know.
  const repairFor = (schema, config) => {
    if (!schema) return { reason: 'schema', keys: [] };
    const keys = window.SchemaForm.findUnknownKeys(schema, config);
    return keys.length ? { reason: 'unknown', keys } : null;
  };

  // Page state of the system page. The flat form, the saved form and the
  // config it came from; the page model (system-model.js) does the conversion.
  function systemPage() {
    return {
      config: null,
      schema: null,
      form: {},
      saved: {},
      services: [],
      portTitles: {},
      revisions: [],
      pending: [],
      session: null,
      repair: null,
      text: '',
      open: '',
      taktOpen: '',
      techOpen: '',
      copied: '',
      busy: false,
      loading: false,
      copyTimer: null,
      // Per service: run, ok, bad, silent after a save; restart, up around a restart.
      serviceState: {},
      restartLink: '',
      waitingDashboard: false,
      pollTimer: null,
      pollToken: 0,
      // The dashboard port of the first load, a later save does not change it.
      loadedPort: undefined,
      // Services still waiting for a status: id to { baseline, tries }.
      watched: {},
      statusTimer: null,
      statusLoop: false,

      // Only with the right system_actions and over HTTPS (trusted), as the MQTT page decides it.
      get may() {
        return Boolean(this.session && this.session.system_actions && this.session.trusted);
      },

      get canCopy() {
        return typeof navigator !== 'undefined' && Boolean(navigator.clipboard);
      },

      // Services that the installation has on. A service without a record counts as on.
      get serviceIds() {
        const installed = (this.config && this.config.installed_services) || {};
        return Object.keys((this.config && this.config.services) || {}).filter((id) => installed[id] !== false);
      },

      get changes() {
        return this.config ? window.SystemModel.changes(this.saved, this.form, this.serviceIds) : [];
      },

      // The save bar shows with a change, or with edits in the raw editor.
      get dirty() {
        return this.repair ? this.text !== this.json : this.changes.length > 0;
      },

      get levels() {
        return ['ERROR', 'WARNING', 'INFO', 'DEBUG'].map((id) => {
          const key = id.toLowerCase();
          return { id, name: t(`settings.system.log.${key}.name`), text: t(`settings.system.log.${key}.text`) };
        });
      },

      get zones() {
        return typeof Intl.supportedValuesOf === 'function' ? Intl.supportedValuesOf('timeZone') : [];
      },

      get errors() {
        return window.SystemModel.errors(this.form);
      },

      get hasErrors() {
        return Object.keys(this.errors).length > 0;
      },

      get installation() {
        return this.config ? window.SystemModel.installation(this.config) : null;
      },

      get places() {
        return this.config ? window.SystemModel.places(this.config) : [];
      },

      get programs() {
        return this.config ? window.SystemModel.programs(this.config) : [];
      },

      get json() {
        return JSON.stringify(this.config, null, 2);
      },

      // The state of the shared save bar, see static/js/shared/save-bar.js.
      barSource() {
        const repair = Boolean(this.repair);
        return {
          changes: repair ? [] : this.changes.map((change) => ({
            key: `${change.service || ''}:${change.key}`,
            label: this.changeLabel(change),
            from: this.valueText(change, change.from),
            to: this.valueText(change, change.to),
          })),
          title: repair && this.dirty ? t('settings.system.bar.raw') : '',
          note: this.effectText(),
          bad: !repair && this.hasErrors,
          blocked: !repair && this.hasErrors,
          busy: this.busy,
          hidden: false,
          save: () => this.save(),
          discard: () => this.discard(),
        };
      },

      // Starts the page and stops the status polls when it is left.
      async init() {
        window.addEventListener('pagehide', () => this.stopPolls());
        await this.load();
      },

      async load() {
        this.loading = true;
        try {
          // Without the timezone_edit feature the time zone card is not on the page.
          const zonePath = window.apiIf('timezone_edit', '/api/v1/system/timezone');
          const [document, schema, session, zone] = await Promise.all([
            requestJSON('/api/v1/system/config'),
            requestJSON('/api/v1/system/config/schema').catch(() => null),
            requestJSON('/api/v1/auth/session').catch(() => null),
            zonePath ? requestJSON(zonePath).catch(() => null) : Promise.resolve(null),
          ]);
          this.schema = schema;
          this.session = session;
          this.revisions = Array.isArray(document.revisions) ? [...document.revisions].reverse() : [];
          this.pending = document.restart_pending || [];
          this.services = window.SystemModel.services(document.config, document.poll_floors || {});
          this.portTitles = document.port_titles || {};
          this.repair = repairFor(schema, document.config);
          this.adopt(document.config, zone ? zone.timezone : undefined);
          if (this.loadedPort === undefined) this.loadedPort = this.saved['dashboard.port'];
          this.text = JSON.stringify(document.config, null, 2);
          this.taktOpen = '';
        } catch (err) {
          this.$store.toasts.push(err.message, 'critical');
        } finally {
          this.loading = false;
        }
      },

      // Takes a config as the new saved state: the form shows it, with the
      // given time zone.
      adopt(config, timezone) {
        this.config = config;
        const saved = window.SystemModel.toForm(config, timezone);
        this.saved = saved;
        this.form = { ...saved };
      },

      // Saves the form: the config first (fresh copy, own changes only), then
      // the time zone. A failing step keeps its changes on the form.
      async save() {
        if (!this.may || this.busy) return;
        this.busy = true;
        try {
          if (this.repair) await this.saveRaw();
          else await this.saveForm();
        } catch (err) {
          this.$store.toasts.push(err.message, 'critical');
        } finally {
          this.busy = false;
        }
      },

      async saveRaw() {
        try {
          JSON.parse(this.text);
        } catch (err) {
          throw new Error(t('settings.system.error.invalid_json', { error: err.message }));
        }
        const csrf = await csrfToken();
        const data = await sendRaw('/api/v1/system/config', 'PUT', this.text, csrf);
        this.adopt(data.config, this.saved['system.timezone']);
        this.repair = repairFor(this.schema, data.config);
        this.text = JSON.stringify(data.config, null, 2);
        this.pending = data.restart_pending || this.pending;
        this.$store.toasts.push(t('settings.system.saved'));
      },

      async saveForm() {
        const list = this.changes;
        if (!list.length || this.hasErrors) return;
        const csrf = await csrfToken();
        const configChanged = list.some((change) => change.key !== 'system.timezone');
        const zoneChanged = list.some((change) => change.key === 'system.timezone');
        const zone = this.form['system.timezone'];

        if (configChanged) {
          const fresh = await requestJSON('/api/v1/system/config');
          const next = window.SystemModel.applyChanges(fresh.config, this.saved, this.form);
          // The statuses just before the save: only a newer one answers this save.
          const baseline = await requestJSON('/api/v1/system/services/status').catch(() => ({}));
          const data = await sendRaw('/api/v1/system/config', 'PUT', JSON.stringify(next), csrf);
          this.adopt(data.config, this.saved['system.timezone']);
          if (zone !== undefined) this.form['system.timezone'] = zone;
          this.pending = data.restart_pending || this.pending;
          this.showReload(data.reloaded || {}, baseline);
        }
        if (zoneChanged) {
          const data = await sendRaw('/api/v1/system/timezone', 'PUT', JSON.stringify({ timezone: zone }), csrf, 'settings.system.error.timezone_failed');
          this.saved['system.timezone'] = zone;
          this.pending = data.restart_pending || this.pending;
        }
        this.$store.toasts.push(t('settings.system.saved'));
      },

      // Puts a stored revision into the form as unsaved change. Writes nothing.
      async bringBack(name) {
        try {
          const data = await requestJSON(`/api/v1/system/config/revisions/${encodeURIComponent(name)}`);
          const next = window.SystemModel.toForm(data.config, undefined);
          if (this.form['system.timezone'] !== undefined) next['system.timezone'] = this.form['system.timezone'];
          if (!window.SystemModel.changes(this.saved, next, this.serviceIds).length) {
            this.$store.toasts.push(t('settings.system.revision.same'));
            return;
          }
          this.form = next;
        } catch (err) {
          this.$store.toasts.push(err.message, 'critical');
        }
      },

      // Sets HTTPS, switching it off empties the certificate paths.
      setHttps(on) {
        this.form = window.SystemModel.withHttps(this.form, this.saved, on);
      },

      // A saved bind address other than the two presets gets its own choice,
      // which stays while another one is picked.
      customBind() {
        const address = this.saved['dashboard.bind_address'];
        return address !== undefined && address !== '0.0.0.0' && address !== '127.0.0.1';
      },

      accessNote() {
        const address = this.form['dashboard.bind_address'];
        if (address === '127.0.0.1') return t('settings.system.access.bind.local_note');
        if (address === '0.0.0.0') return t('settings.system.access.bind.all_note');
        return t('settings.system.access.bind.custom_note');
      },

      // The catalog text of an error key from the model, empty without one.
      errorText(key) {
        return key ? t(key) : '';
      },

      accessError() {
        const e = this.errors;
        return this.errorText(e['dashboard.port'] || e['dashboard.tls']);
      },

      svcError(svc) {
        return this.errorText(svc.fields.map((f) => this.errors[f.key]).find(Boolean));
      },

      // What the save bar says: the first error, else the restart need, else
      // empty, which the bar shows as "Wirkt sofort". The raw editor has no note.
      effectText() {
        if (this.repair) return '';
        if (this.hasErrors) return this.errorText(Object.values(this.errors)[0]);
        const ids = [...new Set(this.changes.flatMap((change) => change.restart))];
        if (ids.length) return t('settings.system.effect.restart', { names: ids.map((id) => this.serviceName(id)).join(', ') });
        return '';
      },

      changeLabel(change) {
        if (change.service) return `${this.serviceName(change.service)}, ${this.fieldName(change.key)}`;
        return t(`settings.system.change.${change.key.replace(/\./g, '_')}`);
      },

      // A value of a change as text: times, counts, switches and presets.
      valueText(change, value) {
        if (value === undefined || value === null || value === '') return t('settings.system.value.empty');
        if (change.key === 'system.timezone') return String(value).replaceAll('_', ' ');
        if (change.key === 'logging.level') return this.levels.find((l) => l.id === value)?.name || String(value);
        if (change.key === 'dashboard.bind_address') {
          if (value === '127.0.0.1') return t('settings.system.access.bind.local');
          if (value === '0.0.0.0') return t('settings.system.access.bind.all');
          return String(value);
        }
        if (typeof value === 'boolean') return value ? t('settings.system.value.on') : t('settings.system.value.off');
        if (change.key.endsWith('.diag')) return `${value}×`;
        if (/\.(poll|timeout|save)$/.test(change.key)) return this.durationText(value);
        return String(value);
      },

      // The name of a service or the dashboard. Home Assistant ports carry their
      // manifest title in the page language (then en, then de), else their id.
      serviceName(id) {
        if (id.startsWith('ha_')) {
          const titles = this.portTitles[id];
          const lang = window.I18n ? window.I18n.lang : 'de';
          const title = titles && (titles[lang] || titles.en || titles.de);
          return title || id.slice(3).replace(/_/g, ' ');
        }
        return t(`settings.system.service.${id}`);
      },

      serviceSub(id) {
        if (id.startsWith('ha_')) return t('settings.system.inst.from_ha');
        return t(`settings.system.sub.${id}`);
      },

      // The name of a field, by the part of its key after the service id.
      fieldName(key) {
        const suffix = key.slice(key.indexOf('.') + 1);
        if (suffix === 'poll') return t('settings.system.takt');
        return t(`settings.system.field.${suffix}`);
      },

      changedIn(id) {
        return this.changes.some((change) => change.service === id);
      },

      // Seconds as "2 min 30 s", the model gives the parts.
      durationText(seconds) {
        return window.SystemModel.duration(seconds).map((part) => `${part.value} ${t(`settings.system.unit.${part.unit}`)}`).join(' ');
      },

      stepText(field) {
        if (field.key.endsWith('.diag')) return `${this.form[field.key]}×`;
        return this.durationText(this.form[field.key]);
      },

      // The line under a field. The takt starts at its lowest step.
      hint(field) {
        const key = field.key;
        if (key.endsWith('.poll')) return t('settings.system.hint.takt_min', { time: this.durationText(field.steps[0]) });
        if (key.endsWith('.diag')) {
          const count = this.form[key];
          if (count === 1) return t('settings.system.hint.diag_each');
          const poll = Number(this.form[`${key.split('.')[0]}.poll`]) || 0;
          return t('settings.system.hint.diag_every', { count, time: this.durationText(count * poll) });
        }
        const hints = {
          'shelly.webhook': 'settings.system.hint.webhook',
          'shelly.webhook_port': 'settings.system.hint.webhook_port',
          'battery_soc.save': 'settings.system.hint.save',
        };
        if (hints[key]) return t(hints[key]);
        if (key.endsWith('.timeout')) return t('settings.system.hint.timeout');
        return '';
      },

      // Rows of the installation. A service without a record counts as installed.
      installTag(service) {
        return service.on ? '' : t('settings.system.inst.not_installed');
      },

      installNote() {
        return this.installation && !this.installation.recorded ? t('settings.system.inst.unrecorded') : '';
      },

      instSummary() {
        if (!this.installation) return '';
        const list = this.installation.services;
        const on = list.filter((service) => service.on).length;
        if (on === list.length) return t('settings.system.inst.all', { count: on });
        return t('settings.system.inst.summary', { on, total: list.length });
      },

      brokerText() {
        if (!this.installation) return '';
        const broker = this.installation.broker;
        const user = broker.username ? t('settings.system.inst.broker_user', { user: broker.username }) : '';
        return `${broker.host}:${broker.port}${user}`;
      },

      revSummary() {
        const count = this.revisions.length;
        if (count === 0) return t('settings.system.revisions.none');
        return tn('settings.system.revisions', count, { count });
      },

      // A revision name is the time of the save, shown in the browser's format.
      revisionLabel(name) {
        const when = new Date(name.replace(/\.json$/, ''));
        return Number.isNaN(when.getTime()) ? name : window.I18n.formatDateTime(when, { dateStyle: 'medium', timeStyle: 'short' });
      },

      groupName(key) {
        return t(`settings.system.group.${key}`);
      },

      placesCount() {
        return this.places.reduce((sum, group) => sum + group.rows.length, 0);
      },

      programsCount() {
        return this.programs.reduce((sum, group) => sum + group.rows.length, 0);
      },

      // A path row shows its value, a wait shows its duration, a row without a value its fallback text.
      rowValue(row) {
        if (row.seconds !== undefined) return this.durationText(row.seconds);
        if (row.valueKey) return this.label(row.valueKey);
        return row.value || t('settings.system.value.empty');
      },

      // The lead of the raw editor, which replaces the cards.
      repairLead() {
        if (!this.repair) return '';
        if (this.repair.reason === 'schema') return t('settings.system.repair.schema');
        return t('settings.system.repair.unknown', { keys: this.repair.keys.join(', ') });
      },

      // A short clock of the node's time zone, empty when the zone is unknown.
      clock() {
        try {
          return window.I18n.formatTime(new Date(), { timeZone: this.form['system.timezone'], hour: '2-digit', minute: '2-digit' });
        } catch (err) {
          return '';
        }
      },

      discard() {
        if (this.repair) this.text = JSON.stringify(this.config, null, 2);
        else this.form = { ...this.saved };
      },

      // The names of the services that wait for a restart, for the restart band.
      pendingNames() {
        return this.pending.map((id) => this.serviceName(id)).join(', ');
      },

      // The catalog text of a service's state, empty without one.
      stateText(id) {
        const state = this.serviceState[id];
        return state ? t(`settings.system.state.${state}`) : '';
      },

      // Shows what the live reload of each service did. A failed reload is
      // silent at once, its text is the warning. The others wait for a status.
      showReload(reloaded, baseline) {
        const waiting = [];
        for (const [id, result] of Object.entries(reloaded)) {
          if (result === 'ok') {
            this.serviceState[id] = 'run';
            waiting.push(id);
          } else {
            this.serviceState[id] = 'silent';
            this.$store.toasts.push(result, 'warning');
          }
        }
        if (waiting.length) this.watchStatus(waiting, baseline);
      },

      // The answer of a status that is newer than the one read before the
      // save: ok, bad, or null while the service has not answered.
      settledResult(status, before) {
        if (!status || !status.received_at) return null;
        if (before && before.received_at && !(Date.parse(status.received_at) > Date.parse(before.received_at))) return null;
        if (status.runtime_status === 'ok') return 'ok';
        if (status.runtime_status === 'rejected') return 'bad';
        return null;
      },

      // Adds the services of a save to the watch. Each keeps its own baseline
      // and its own 10 s limit, so an earlier save that still runs is polled too.
      watchStatus(ids, baseline) {
        ids.forEach((id) => { this.watched[id] = { baseline: baseline[id], tries: 0 }; });
        if (this.statusLoop) return;
        this.statusLoop = true;
        const token = this.pollToken;
        this.statusTimer = setTimeout(() => this.readStatus(token), 1000);
      },

      // Reads the statuses of every watched service once, settles the answered
      // ones and the ones past 10 s, and schedules the next read while some wait.
      async readStatus(token) {
        if (token !== this.pollToken || this.leftPage()) return;
        const statuses = await requestJSON('/api/v1/system/services/status').catch(() => ({}));
        if (token !== this.pollToken) return;
        for (const [id, entry] of Object.entries(this.watched)) {
          entry.tries += 1;
          const result = this.settledResult(statuses[id], entry.baseline);
          if (result) {
            this.serviceState[id] = result;
            delete this.watched[id];
          } else if (entry.tries >= 10) {
            this.serviceState[id] = 'silent';
            delete this.watched[id];
          }
        }
        if (Object.keys(this.watched).length === 0) {
          this.statusLoop = false;
          this.statusTimer = null;
          return;
        }
        this.statusTimer = setTimeout(() => this.readStatus(token), 1000);
      },

      // Reads /api/v1/health every 2 s while the dashboard restarts, then
      // reloads the pending list.
      waitForDashboard() {
        this.stopPolls();
        const token = this.pollToken;
        this.waitingDashboard = true;
        const check = async () => {
          if (token !== this.pollToken || this.leftPage()) return;
          const up = await fetch(withBase('/api/v1/health')).then((response) => response.ok).catch(() => false);
          if (token !== this.pollToken) return;
          if (!up) {
            this.pollTimer = setTimeout(check, 2000);
            return;
          }
          this.waitingDashboard = false;
          const fresh = await requestJSON('/api/v1/system/config').catch(() => null);
          if (fresh) this.pending = fresh.restart_pending || [];
          this.$store.toasts.push(t('settings.system.restart.done'));
        };
        this.pollTimer = setTimeout(check, 2000);
      },

      stopPolls() {
        this.pollToken += 1;
        clearTimeout(this.pollTimer);
        clearTimeout(this.statusTimer);
        this.statusTimer = null;
        this.statusLoop = false;
        this.watched = {};
      },

      // The page is gone from the document, the polls stop.
      leftPage() {
        return Boolean(this.$el && !this.$el.isConnected);
      },

      postRestart(body) {
        return csrfToken().then((csrf) => sendRaw('/api/v1/system/services/restart', 'POST', JSON.stringify(body), csrf, 'settings.system.error.action_failed'));
      },

      // Shows the state for a short time after a restart, then clears it.
      markUp(ids) {
        ids.forEach((id) => { this.serviceState[id] = 'up'; });
        setTimeout(() => {
          ids.forEach((id) => { if (this.serviceState[id] === 'up') delete this.serviceState[id]; });
        }, 2600);
      },

      // Restarts one service. A failure keeps it pending.
      async restartService(id) {
        if (!this.may) return false;
        this.serviceState[id] = 'restart';
        try {
          const data = await this.postRestart({ service: id });
          this.pending = data.restart_pending || this.pending;
          this.markUp([id]);
          return true;
        } catch (err) {
          delete this.serviceState[id];
          this.$store.toasts.push(err.message, 'critical');
          return false;
        }
      },

      // Restarts every service of the installation, the dashboard keeps running.
      async restartServices() {
        if (!this.may) return;
        const confirmed = await this.$store.modal.confirm({
          title: t('settings.system.confirm.services.title'),
          body: t('settings.system.confirm.services.body'),
          confirmLabel: t('settings.system.confirm.services.label'),
        });
        if (!confirmed) return;
        const ids = this.services.filter((svc) => svc.restart && this.serviceIds.includes(svc.id)).map((svc) => svc.id);
        ids.forEach((id) => { this.serviceState[id] = 'restart'; });
        try {
          const data = await this.postRestart({});
          this.pending = data.restart_pending || this.pending;
          this.markUp(ids);
        } catch (err) {
          ids.forEach((id) => { delete this.serviceState[id]; });
          this.$store.toasts.push(err.message, 'critical');
        }
      },

      // The services that wait for a restart go first, the dashboard last. A
      // failed service stops the chain, so the dashboard keeps running.
      async restartPending() {
        if (!this.may) return;
        const ids = this.pending.filter((id) => id !== 'dashboard');
        for (const id of ids) {
          if (!(await this.restartService(id))) return;
        }
        if (this.pending.includes('dashboard')) await this.restartDashboard();
      },

      // Restarts the dashboard. After a port change, or when the page is opened
      // on another port than the saved one, it links to the new address.
      // Otherwise it waits for the health check.
      async restartDashboard() {
        try {
          await sendRaw(SYSTEM_ACTIONS['restart-dashboard'].path, 'POST', '{}', await csrfToken(), 'settings.system.error.action_failed');
        } catch (err) {
          this.$store.toasts.push(err.message, 'critical');
          return;
        }
        const port = this.saved['dashboard.port'];
        const changed = port !== undefined && String(port) !== String(this.loadedPort);
        const direct = port !== undefined && window.location.port !== '' && String(port) !== window.location.port;
        if (changed || direct) {
          const { protocol, hostname } = window.location;
          this.restartLink = `${protocol}//${hostname}:${port}/`;
          return;
        }
        this.waitForDashboard();
      },

      // A system action after its confirmation: the dashboard, the device reboot or power off.
      async run(action) {
        const spec = SYSTEM_ACTIONS[action];
        if (!spec || !this.may) return;
        if (spec.feature && !window.hasFeature(spec.feature)) return;
        const confirmed = await this.$store.modal.confirm({
          title: t(spec.title),
          body: t(spec.body),
          confirmLabel: t(spec.label),
          danger: spec.danger,
        });
        if (!confirmed) return;
        if (action === 'restart-dashboard') {
          await this.restartDashboard();
          return;
        }
        try {
          await sendRaw(spec.path, 'POST', '{}', await csrfToken(), 'settings.system.error.action_failed');
        } catch (err) {
          this.$store.toasts.push(err.message, 'critical');
          return;
        }
        if (action === 'reboot') this.waitForDashboard();
        else this.$store.toasts.push(t('settings.system.restart.power_done'));
      },

      toggle(id) {
        this.open = this.open === id ? '' : id;
        this.taktOpen = '';
      },

      toggleTakt(key) {
        this.taktOpen = this.taktOpen === key ? '' : key;
      },

      toggleTech(id) {
        this.techOpen = this.techOpen === id ? '' : id;
      },

      nextStep(field, direction) {
        return window.SystemModel.nextStep(field.steps, this.form[field.key], direction);
      },

      atEnd(field, direction) {
        return this.nextStep(field, direction) === undefined;
      },

      step(field, direction) {
        const next = this.nextStep(field, direction);
        if (next !== undefined) this.form[field.key] = next;
      },

      // The catalog text of a row label, the model gives keys without the settings. prefix.
      label(key, params) {
        return t(`settings.${key}`, params);
      },

      copyJson() {
        return this.copy({ labelKey: 'json', value: this.json });
      },

      async copy(row) {
        try {
          await navigator.clipboard.writeText(row.value);
        } catch (err) {
          this.$store.toasts.push(t('settings.system.error.copy_failed'), 'warning');
          return;
        }
        this.copied = row.labelKey;
        clearTimeout(this.copyTimer);
        this.copyTimer = setTimeout(() => { this.copied = ''; }, 1600);
      },
    };
  }

  const register = () => {
    if (window.Alpine) window.Alpine.data('systemPage', systemPage);
  };
  if (window.Alpine) register(); else document.addEventListener('alpine:init', register, { once: true });
})();
