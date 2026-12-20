// Dialog zur Geraeteauswahl aus Home Assistant (Spec 6.3). Die Regeln stehen im
// Modell window.HASelectModel (ha-select-model.js). Hier stehen Laden, Anzeige
// und Speichern. Der Dialog oeffnet auf das Fenster-Ereignis ha-select-open
// (detail.filter ist optional) und meldet jedes Speichern mit
// ha-selection-changed.
(() => {
  const t = (key, params) => (window.I18n ? window.I18n.t(key, params) : key);
  const tn = (key, n, params) => (window.I18n ? window.I18n.tn(key, n, params) : key);
  const apiError = (body, fallbackKey) => (window.I18n ? window.I18n.error(body, fallbackKey) : (body && body.message) || fallbackKey || 'common.request_failed');
  const formatNum = (n) => (window.I18n?.formatNumber ? window.I18n.formatNumber(n) : String(n));

  // Die Erinnerung an die Meldung nach dem Speichern, wie im Entwurf.
  const UNDO_MS = 6000;
  const UNDO_DONE_MS = 2000;
  const TICK_MS = 2000;
  const ENDPOINT = '/api/v1/homeassistant/devices';

  const requestJSON = async (url, options) => {
    // Hinter einem Reverse-Proxy setzt base.html das Praefix, sonst bleibt es leer.
    const response = await fetch(`${window.__DASHBOARD_BASE_PATH__ || ''}${url}`, options);
    const body = await response.json().catch(() => ({}));
    if (!response.ok) throw new Error(apiError(body));
    return body;
  };

  // Symbol der Sprite je Katalogsymbol aus der Go-Liste. Unbekannte fallen auf das Geraet zurueck.
  const SPRITE = {
    sun: 'ico-sun',
    battery: 'ico-battery',
    'battery-home': 'ico-battery',
    grid: 'ico-grid',
    'meter-electric': 'ico-grid',
    thermometer: 'ico-thermo',
    home: 'ico-load',
    inverter: 'ico-inverter',
    wallbox: 'ico-wallbox',
    'heat-pump': 'ico-heatpump',
  };
  const spriteRef = (device) => {
    const name = String(device.icon || '').replace(/^energy-node:/, '');
    return `#${SPRITE[name] || 'ico-device'}`;
  };

  // Text je Entitaetsklasse (device_class, sonst Domaene). Ohne Eintrag bleibt der Rohname.
  const CLASS_LABEL = {
    power: 'ha_select.class.power',
    energy: 'ha_select.class.energy',
    voltage: 'ha_select.class.voltage',
    current: 'ha_select.class.current',
    battery: 'ha_select.class.battery',
    temperature: 'ha_select.class.temperature',
    illuminance: 'ha_select.class.illuminance',
    duration: 'ha_select.class.duration',
    switch: 'ha_select.class.switch',
    light: 'ha_select.class.light',
    number: 'ha_select.class.number',
    select: 'ha_select.class.select',
    button: 'ha_select.class.button',
    binary_sensor: 'ha_select.class.binary_sensor',
    enum: 'ha_select.class.enum',
    sensor: 'ha_select.class.sensor',
  };
  const classLabel = (entity) => {
    const key = CLASS_LABEL[entity.device_class] || CLASS_LABEL[entity.domain];
    if (key) return t(key);
    return entity.device_class || entity.domain || '';
  };

  const uniq = (list) => [...new Set(list)];

  const haSelectDialog = () => ({
    loaded: false,
    loading: false,
    saving: false,
    error: '',
    catalog: { initialized: false, devices: [], hidden_devices: 0 },
    status: { restarting: false, since: null },
    mayEdit: false,
    csrfToken: '',
    work: {},
    filter: 'suggested',
    query: '',
    openRows: {},
    listOpen: false,
    askClose: false,
    flash: '',
    undoBody: null,
    flashTimer: null,
    tick: 0,
    timer: null,

    init() {
      window.addEventListener('ha-select-open', (event) => this.openWith(event.detail && event.detail.filter));
    },

    // ---- Zustand ----
    first() { return !this.catalog.initialized; },
    restarting() { void this.tick; return !!this.status.restarting; },
    canEdit() { return this.mayEdit && !this.restarting() && !this.saving; },
    changes() { return this.loaded ? window.HASelectModel.changes(this.catalog, this.work) : []; },
    bar() { return this.loaded && this.canEdit() && this.changes().length > 0; },
    isOn(device) { const entry = this.work[device.key]; return !!(entry && entry.on); },
    tri(device) { return window.HASelectModel.tri(this.work, device); },
    entityOn(device, entity) {
      const entry = this.work[device.key];
      return !!(entry && entry.on && !entry.off.includes(entity.id));
    },

    // ---- Oeffnen, Laden, Schliessen ----
    async openWith(filter) {
      this.openRows = {};
      this.query = '';
      this.listOpen = false;
      this.askClose = false;
      this.error = '';
      const dialog = this.$refs.dlg;
      if (dialog && !dialog.open) dialog.showModal();
      clearInterval(this.timer);
      this.timer = setInterval(() => { this.tick++; }, TICK_MS);
      await this.load();
      this.filter = filter || window.HASelectModel.startFilter(this.catalog);
    },

    async load() {
      this.loading = true;
      try {
        const [data, session] = await Promise.all([
          requestJSON(ENDPOINT),
          this.csrfToken ? null : requestJSON('/api/v1/auth/session').catch(() => null),
        ]);
        if (session) this.csrfToken = session.csrf_token || '';
        this.applyData(data);
      } catch (err) {
        this.error = err.message;
      } finally {
        this.loading = false;
      }
    },

    applyData(data) {
      const catalog = data.catalog || {};
      if (!Array.isArray(catalog.devices)) catalog.devices = [];
      this.catalog = catalog;
      this.status = data.status || { restarting: false, since: null };
      this.mayEdit = !!data.may_edit;
      this.work = window.HASelectModel.initialWork(this.catalog);
      this.loaded = true;
    },

    close(force) {
      if (this.saving) return;
      if (!force && this.changes().length) { this.askClose = true; return; }
      clearInterval(this.timer);
      this.timer = null;
      this.askClose = false;
      const dialog = this.$refs.dlg;
      if (dialog && dialog.open) dialog.close();
    },

    // ---- Liste ----
    chips() {
      const counts = window.HASelectModel.counts(this.catalog);
      const list = [];
      if (this.catalog.initialized && counts.new > 0) list.push({ key: 'new', label: t('ha_select.chip.new', { n: counts.new }) });
      list.push({ key: 'suggested', label: t('ha_select.chip.suggested', { n: counts.suggested }) });
      if (this.catalog.initialized) {
        list.push({ key: 'taken', label: t('ha_select.chip.taken', { n: counts.taken }) });
        list.push({ key: 'ignored', label: t('ha_select.chip.ignored', { n: counts.ignored }) });
      }
      list.push({ key: 'all', label: t('ha_select.chip.all') });
      return list;
    },

    hits() { return window.HASelectModel.filterDevices(this.catalog, this.filter, this.query); },
    narrowed() { return this.query.trim() !== '' || ['new', 'ignored'].includes(this.filter); },
    hitsText() { return t('ha_select.hits', { n: this.hits().length }); },

    sections() {
      if (!this.loaded) return [];
      return window.HASelectModel.sections(this.hits()).map((section) => ({
        key: section.group ? '~group' : (section.area || '~none'),
        label: section.group ? t('ha_select.section.group') : (section.area || t('ha_select.section.none')),
        items: section.devices,
      }));
    },

    emptyText() { return this.filter === 'new' ? t('ha_select.empty.new') : t('ha_select.empty.search'); },
    hiddenText() { return t('ha_select.hidden', { n: this.catalog.hidden_devices || 0 }); },
    showHidden() { return !this.query.trim() && this.filter === 'all' && (this.catalog.hidden_devices || 0) > 0; },

    isNew(device) { return !this.first() && device.state === 'new' && !device.group; },
    iconRef(device) { return spriteRef(device); },
    cls(entity) { return classLabel(entity); },
    fmt(entity) {
      const number = Number(entity.value);
      const value = entity.value !== '' && Number.isFinite(number) ? formatNum(number) : (entity.value || '');
      return entity.unit && value ? `${value} ${entity.unit}` : value;
    },
    lead(device) {
      void this.tick;
      const entity = device.entities.find((e) => e.device_class === 'power' && e.value)
        || device.entities.find((e) => e.device_class === 'battery' && e.value);
      return entity ? this.fmt(entity) : '';
    },

    kinds(device) {
      const seen = uniq(device.entities.map((e) => this.cls(e)));
      return seen.slice(0, 4).join(', ') + (seen.length > 4 ? ' …' : '');
    },
    sub(device) {
      const total = device.entities.length;
      const entry = this.work[device.key];
      const off = entry && entry.on ? entry.off.length : 0;
      const part = off > 0 && off < total
        ? t('ha_select.sub.partial', { taken: total - off, total })
        : tn('ha_select.sub.entities', total, { n: total });
      return `${device.integration} · ${this.kinds(device)} · ${part}`;
    },
    usageNames(device) {
      return uniq(device.entities.flatMap((e) => (e.usage || []).map((u) => u.name)));
    },
    usageText(device) {
      const names = this.usageNames(device);
      return names.length && !this.isOn(device) && !this.first() ? t('ha_select.usage', { list: names.join(', ') }) : '';
    },
    skipText(device) {
      return t('ha_select.unsupported', { list: (device.unsupported || []).join(', ') });
    },

    checkTitle(device) { return this.isOn(device) ? t('ha_select.check.title_on') : t('ha_select.check.title_off'); },
    checkLabel(device) { return t('ha_select.check.label', { name: device.name }); },
    applyLabel() { return this.first() ? t('ha_select.apply_first') : t('ha_select.apply'); },

    expand(device) { this.openRows = { ...this.openRows, [device.key]: !this.openRows[device.key] }; },

    toggleDevice(device, on) {
      if (!this.canEdit()) return;
      window.HASelectModel.toggleDevice(this.work, device, on);
    },
    toggleEntity(device, entity, on) {
      if (!this.canEdit()) return;
      window.HASelectModel.toggleEntity(this.work, device, entity.id, on);
    },
    bulk(on) {
      if (!this.canEdit()) return;
      window.HASelectModel.bulk(this.work, this.hits(), on);
    },

    // ---- Kopf und Leiste ----
    headCount() {
      const devices = this.catalog.devices.filter((d) => !d.group);
      const taken = devices.filter((d) => this.isOn(d)).length;
      const entities = this.catalog.devices
        .filter((d) => this.isOn(d))
        .reduce((sum, d) => sum + d.entities.length - this.work[d.key].off.length, 0);
      return t('ha_select.count', { taken, total: devices.length, ents: formatNum(entities) });
    },
    restartText() {
      void this.tick;
      const since = Date.parse(this.status.since || '');
      const seconds = Number.isFinite(since) ? Math.max(0, Math.floor((Date.now() - since) / 1000)) : 0;
      const time = `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, '0')}`;
      return t('ha_select.restarting', { time });
    },
    summaryText() {
      const parts = window.HASelectModel.summaryText(this.changes());
      const out = [];
      if (parts.take) out.push(t('ha_select.summary.take', { n: parts.take }));
      if (parts.ignore) out.push(t('ha_select.summary.ignore', { n: parts.ignore }));
      if (parts.partial) out.push(t('ha_select.summary.partial', { n: parts.partial }));
      return out.join(', ');
    },
    effectText() { return this.first() ? t('ha_select.effect.first') : t('ha_select.effect.later'); },
    warnText() {
      const names = this.changes().filter((c) => c.warn).map((c) => c.name);
      return names.length ? t('ha_select.warn', { names: names.join(', ') }) : '';
    },
    lines() {
      const list = this.changes();
      return (this.first() ? list.filter((c) => c.to === 'taken') : list).slice(0, 60);
    },
    lineText(change) {
      if (change.to === 'taken' && change.from !== 'taken') return t('ha_select.line.take');
      if (change.to === 'ignored') return t('ha_select.line.stop');
      return t('ha_select.line.entities');
    },

    apply() {
      if (!this.canEdit() || this.saving) return;
      return this.save();
    },
    async save() {
      const before = this.catalog;
      const wasFirst = this.first();
      const body = window.HASelectModel.request(this.catalog, this.work, []);
      const taken = Object.values(body.devices).filter((d) => d.state === 'taken').length;
      this.saving = true;
      try {
        const response = await requestJSON(ENDPOINT, {
          method: 'PUT',
          headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': this.csrfToken },
          body: JSON.stringify(body),
        });
        this.undoBody = window.HASelectModel.undoRequest(before, response);
        this.listOpen = false;
        this.askClose = false;
        this.saving = false;
        await this.load();
        window.dispatchEvent(new CustomEvent('ha-selection-changed', { detail: { summary: response.summary } }));
        this.showFlash(wasFirst ? t('ha_select.flash.first', { n: taken }) : t('ha_select.flash.saved'), UNDO_MS);
      } catch (err) {
        this.error = err.message;
      } finally {
        this.saving = false;
      }
    },
    undo() {
      if (!this.undoBody || this.saving) return;
      return this.restore();
    },
    async restore() {
      const body = this.undoBody;
      this.undoBody = null;
      this.saving = true;
      try {
        await requestJSON(ENDPOINT, {
          method: 'PUT',
          headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': this.csrfToken },
          body: JSON.stringify(body),
        });
        this.saving = false;
        await this.load();
        window.dispatchEvent(new CustomEvent('ha-selection-changed', { detail: {} }));
        this.showFlash(t('ha_select.flash.undone'), UNDO_DONE_MS);
      } catch (err) {
        this.error = err.message;
      } finally {
        this.saving = false;
      }
    },
    showFlash(text, ms) {
      clearTimeout(this.flashTimer);
      this.flash = text;
      this.flashTimer = setTimeout(() => { this.flash = ''; this.undoBody = null; }, ms);
    },
    discard() {
      this.work = window.HASelectModel.initialWork(this.catalog);
      this.listOpen = false;
      this.askClose = false;
    },
  });

  const register = () => {
    if (window.Alpine) window.Alpine.data('haSelectDialog', haSelectDialog);
  };
  if (window.Alpine) register(); else document.addEventListener('alpine:init', register, { once: true });
})();
