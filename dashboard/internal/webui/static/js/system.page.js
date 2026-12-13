(() => {
  const t = (key, params) => (window.I18n ? window.I18n.t(key, params) : key);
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
      revisions: [],
      pending: [],
      session: null,
      repair: null,
      text: '',
      lastShown: [],
      open: '',
      taktOpen: '',
      techOpen: '',
      copied: '',
      busy: false,
      loading: false,
      copyTimer: null,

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

      // The last non empty change set, so the change text stays while it fades out.
      get shown() {
        const list = this.changes;
        if (list.length) this.lastShown = list;
        return this.lastShown;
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

      async load() {
        this.loading = true;
        try {
          const [document, schema, session, zone] = await Promise.all([
            requestJSON('/api/v1/system/config'),
            requestJSON('/api/v1/system/config/schema').catch(() => null),
            requestJSON('/api/v1/auth/session').catch(() => null),
            requestJSON('/api/v1/system/timezone').catch(() => null),
          ]);
          this.schema = schema;
          this.session = session;
          this.revisions = Array.isArray(document.revisions) ? [...document.revisions].reverse() : [];
          this.pending = document.restart_pending || [];
          this.services = window.SystemModel.services(document.config, document.poll_floors || {});
          this.repair = repairFor(schema, document.config);
          this.adopt(document.config, zone ? zone.timezone : undefined);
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
          const data = await sendRaw('/api/v1/system/config', 'PUT', JSON.stringify(next), csrf);
          this.adopt(data.config, this.saved['system.timezone']);
          if (zone !== undefined) this.form['system.timezone'] = zone;
          this.pending = data.restart_pending || this.pending;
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

      discard() {
        if (this.repair) this.text = JSON.stringify(this.config, null, 2);
        else this.form = { ...this.saved };
        this.$store.toasts.push(t('settings.system.discarded'));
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
      label(key) {
        return t(`settings.${key}`);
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
