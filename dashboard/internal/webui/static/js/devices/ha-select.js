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
  // Wechsel zu Home Assistant (Modus switch): Auftrag alle Sekunde, Neustart alle 2 s, höchstens 120 s.
  const SWITCH = '/api/v1/homeassistant/switch';
  const SUMMARY = '/api/v1/homeassistant/devices/summary';
  const JOB_MS = 1000;
  const RESTART_MS = 2000;
  const RESTART_MAX_MS = 120 * 1000;
  const JOB_MISS_MAX = 60;
  const PHASE_NO = { check: 1, devices: 2, preview: 3 };

  const freshSwitch = () => ({
    phase: 'check',
    busy: false,
    check: null,
    report: null,
    areas: [],
    job: '',
    step: 0,
    restarting: false,
    since: 0,
    missed: 0,
    staleFailed: '',
    timedOut: false,
    failed: false,
    result: { devices: 0, rules: 0 },
    timer: null,
  });

  const requestJSON = async (url, options) => {
    // Hinter einem Reverse-Proxy setzt base.html das Praefix, sonst bleibt es leer.
    const response = await fetch(`${window.__DASHBOARD_BASE_PATH__ || ''}${url}`, options);
    const body = await response.json().catch(() => ({}));
    if (!response.ok) throw new Error(apiError(body));
    return body;
  };

  // Die Geraeteicons kommen aus dem Katalog (GET /api/v1/device/icons), wie im Geraetedialog.
  const STORE_MS = 60000;
  const LIVE_EVERY = 5;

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
    deviceIcons: [],
    mayEdit: false,
    csrfToken: '',
    work: {},
    filter: 'suggested',
    query: '',
    openRows: {},
    listOpen: false,
    askClose: false,
    mode: 'manage',
    sw: freshSwitch(),
    flash: '',
    undoBody: null,
    flashTimer: null,
    tick: 0,
    timer: null,

    init() {
      window.addEventListener('ha-select-open', (event) => this.openWith(event.detail || {}));
    },

    isSwitch() { return this.mode === 'switch'; },
    // Die Liste mit Suche und Chips zeigt sich in der Verwaltung und im Schritt Geräte.
    listShown() { return this.loaded && (!this.isSwitch() || this.sw.phase === 'devices'); },

    // ---- Zustand ----
    first() { return !this.catalog.initialized; },
    // Der Status kommt aus dem Store haSelection, damit die Sperre einem Neustart folgt.
    liveStatus() {
      const store = window.Alpine && window.Alpine.store ? window.Alpine.store('haSelection') : null;
      return (store && store.loaded && store.status) || this.status;
    },
    refreshStatus() {
      const store = window.Alpine && window.Alpine.store ? window.Alpine.store('haSelection') : null;
      if (store) store.refresh();
    },
    restarting() { void this.tick; return !!this.liveStatus().restarting; },
    canEdit() { return this.mayEdit && !this.restarting() && !this.saving; },
    changes() { return this.loaded && !this.isSwitch() ? window.HASelectModel.changes(this.catalog, this.work) : []; },
    bar() { return !this.isSwitch() && this.loaded && this.canEdit() && this.changes().length > 0; },
    isOn(device) { const entry = this.work[device.key]; return !!(entry && entry.on); },
    tri(device) { return window.HASelectModel.tri(this.work, device); },
    entityOn(device, entity) {
      const entry = this.work[device.key];
      return !!(entry && entry.on && !entry.off.includes(entity.id));
    },

    // ---- Oeffnen, Laden, Schliessen ----
    async openWith(detail) {
      if (detail.mode === 'switch') return this.openSwitch();
      this.mode = 'manage';
      this.sw = freshSwitch();
      this.openRows = {};
      this.query = '';
      this.listOpen = false;
      this.askClose = false;
      this.error = '';
      this.catalog = { initialized: false, devices: [], hidden_devices: 0 };
      this.work = {};
      this.loaded = false;
      const dialog = this.$refs.dlg;
      if (dialog && !dialog.open) dialog.showModal();
      clearInterval(this.timer);
      this.timer = setInterval(() => {
        this.tick++;
        // Alle paar Sekunden die Statusanzeige nachziehen, damit die Sperre einem Neustart folgt.
        if (this.tick % LIVE_EVERY === 0) this.refreshStatus();
      }, TICK_MS);
      this.loadDeviceIcons();
      await this.load();
      this.filter = detail.filter || window.HASelectModel.startFilter(this.catalog);
    },

    // Wechsel zu Home Assistant: Prüfen, Geräte, Vorschau, Wechseln, Ergebnis im selben Dialog.
    async openSwitch() {
      this.mode = 'switch';
      this.sw = freshSwitch();
      this.openRows = {};
      this.query = '';
      this.listOpen = false;
      this.askClose = false;
      this.error = '';
      this.catalog = { initialized: false, devices: [], hidden_devices: 0 };
      this.work = {};
      this.loaded = false;
      this.mayEdit = true;
      const dialog = this.$refs.dlg;
      if (dialog && !dialog.open) dialog.showModal();
      clearInterval(this.timer);
      this.timer = null;
      this.loadDeviceIcons();
      await this.runCheck();
    },

    titleText() { return this.isSwitch() ? t('ha_switch.dialog.title') : t('ha_select.title'); },

    // Schreibwege des Wechsels brauchen das CSRF-Token wie das Speichern.
    async postSwitch(path, body) {
      await this.ensureCsrf();
      return requestJSON(`${SWITCH}${path}`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': this.csrfToken },
        body: JSON.stringify(body || {}),
      });
    },

    goSwitch(phase) {
      this.error = '';
      this.sw.phase = phase;
    },

    async runCheck() {
      this.sw.busy = true;
      this.error = '';
      // Ohne erfolgreiche Prüfung gibt es weder Weiter noch Vorschau.
      this.sw.check = null;
      this.sw.report = null;
      try {
        const data = await this.postSwitch('/check');
        const catalog = data.catalog || {};
        if (!Array.isArray(catalog.devices)) catalog.devices = [];
        this.catalog = catalog;
        this.sw.check = data.check || null;
        this.work = window.HASelectModel.switchWork(data.selection, this.catalog);
        this.loaded = true;
        this.filter = catalog.devices.some((d) => d.previous) ? 'previous' : 'suggested';
      } catch (err) {
        this.error = err.message;
      } finally {
        this.sw.busy = false;
      }
    },

    async toPreview() {
      if (this.sw.busy || !this.sw.check) return;
      this.sw.busy = true;
      this.error = '';
      this.sw.report = null;
      try {
        const report = await this.postSwitch('/preview', window.HASelectModel.switchDecisions(this.catalog, this.work));
        this.sw.report = report;
        this.sw.areas = window.HASelectModel.previewAreas(report);
        this.sw.phase = 'preview';
      } catch (err) {
        this.error = err.message;
      } finally {
        this.sw.busy = false;
      }
    },

    // Schritte 1 bis 3 folgen dem Auftrag, danach wartet der Dialog auf den Neustart.
    async startSwitch() {
      if (this.sw.busy || this.sw.phase !== 'preview' || !this.sw.report) return;
      this.sw.busy = true;
      this.error = '';
      this.sw.phase = 'run';
      this.sw.step = 0;
      this.sw.restarting = false;
      this.sw.missed = 0;
      this.sw.timedOut = false;
      this.sw.failed = false;
      try {
        await this.ensureCsrf();
        const before = await requestJSON(SWITCH).catch(() => null);
        this.sw.staleFailed = (before && before.failed) || '';
        const started = await requestJSON(SWITCH, {
          method: 'POST',
          headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': this.csrfToken },
          body: JSON.stringify(window.HASelectModel.switchDecisions(this.catalog, this.work)),
        });
        this.sw.job = started.job;
        this.scheduleRun(JOB_MS);
      } catch (err) {
        this.error = err.message;
        this.sw.phase = 'preview';
      } finally {
        this.sw.busy = false;
      }
    },

    scheduleRun(ms) {
      clearTimeout(this.sw.timer);
      this.sw.timer = setTimeout(() => this.pollRun(), ms);
    },

    async pollRun() {
      if (this.sw.phase !== 'run') return;
      if (this.sw.restarting) return this.pollRestart();
      let job = null;
      try {
        job = await requestJSON('/api/v1/backup/job');
      } catch (err) {
        job = null;
      }
      if (!job || job.id !== this.sw.job) {
        // Der Neustart nimmt den Auftrag mit. Nach der Phase Neustart oder nach vielen Ausfällen wartet der Dialog.
        this.sw.missed += 1;
        if (this.sw.step >= 3 || this.sw.missed >= JOB_MISS_MAX) return this.startRestart();
        return this.scheduleRun(JOB_MS);
      }
      this.sw.missed = 0;
      if (job.error) {
        this.error = job.error;
        return this.endRun({ failed: true, status: null });
      }
      const phase = ((job.phases || [])[job.current] || {}).key;
      if (job.running) {
        this.sw.step = window.HASelectModel.switchStepIndex(phase);
        return this.scheduleRun(JOB_MS);
      }
      return this.startRestart();
    },

    startRestart() {
      this.sw.restarting = true;
      this.sw.since = Date.now();
      this.sw.step = window.HASelectModel.switchStepIndex('restart');
      this.scheduleRun(0);
    },

    // Fehler beim Abfragen sind im Neustart normal. Der Dialog fragt weiter, bis die Zeit abläuft.
    // Der Auftrag lebt nur im alten Prozess: erst wenn der Auftrag mit dieser ID fehlt, antwortet der neue.
    async pollRestart() {
      if (Date.now() - this.sw.since > RESTART_MAX_MS) {
        this.sw.timedOut = true;
        return this.endRun({ failed: false, status: null });
      }
      const job = await requestJSON('/api/v1/backup/job').catch(() => null);
      if (!job || job.id === this.sw.job) return this.scheduleRun(RESTART_MS);
      const status = await requestJSON(SWITCH).catch(() => null);
      if (status && status.failed && status.failed !== this.sw.staleFailed) {
        return this.endRun({ failed: true, status });
      }
      if (status && status.source === 'ha') {
        const data = await requestJSON(SUMMARY).catch(() => null);
        if (data && data.status && data.status.connected) {
          this.sw.step = window.HASelectModel.switchStepIndex('values');
          if (data.summary && data.summary.entities > 0) {
            this.sw.step = window.HASelectModel.switchStepIndex('done');
            return this.endRun({ failed: false, status });
          }
        }
      }
      return this.scheduleRun(RESTART_MS);
    },

    endRun({ failed, status }) {
      clearTimeout(this.sw.timer);
      this.sw.timer = null;
      this.sw.restarting = false;
      this.sw.failed = failed;
      this.sw.phase = 'done';
      this.sw.step = window.HASelectModel.switchStepIndex('done');
      this.sw.result = {
        devices: status ? status.devices || 0 : 0,
        rules: status && status.disabled_rules ? status.disabled_rules.length : 0,
      };
    },

    runSteps() {
      const states = window.HASelectModel.switchRunStates(this.sw.step);
      return window.HASelectModel.switchSteps().map((s, i) => ({ key: s.key, label: t(s.label), state: states[i] }));
    },
    stepClass(n) {
      const current = PHASE_NO[this.sw.phase] || 0;
      if (n === current) return 'is-active';
      return n < current ? 'is-done' : '';
    },
    foundText() { return t('ha_switch.check.found', { found: this.sw.check ? this.sw.check.found : 0, total: this.sw.check ? this.sw.check.total : 0 }); },
    reasonText(code) { return t(`ha_switch.reason.${code}`); },
    areaName(area) { return t(area.label); },
    // Verlauf hat keine Einzelzeilen (es wären Hunderte), nur eine Erklärung.
    canExpand(area) { return area.lines.length > 0 || area.key === 'history'; },
    countText(area) { return t('ha_switch.preview.count', { ok: area.ok, total: area.total }); },
    // Zu einer Zeile der Vorschau: das neue Ziel oder der Grund, warum sie nicht übernommen wird.
    lineText(area, line) {
      if (!line.ok) return this.reasonText(line.reason);
      if (area.key === 'rules') return `→ ${t('ha_switch.preview.rule_runs')}`;
      return line.new ? `→ ${line.new}` : '';
    },
    prevTag(device) { return this.isSwitch() && device.previous ? t('ha_switch.devices.previous_tag') : ''; },
    doneDevices() { return t('ha_switch.done.devices', { count: this.sw.result.devices }); },
    doneRules() { return t('ha_switch.done.rules_off', { count: this.sw.result.rules }); },
    openRules() {
      window.location.href = `${window.__DASHBOARD_BASE_PATH__ || ''}/automations`;
    },
    // Nach einem gelungenen Wechsel zeigt die Seite die neue Quelle.
    finishSwitch() {
      const ok = !this.sw.failed && !this.sw.timedOut;
      this.close(true);
      if (ok) window.location.reload();
    },

    async loadDeviceIcons() {
      if (this.deviceIcons.length) return;
      try {
        const list = await requestJSON('/api/v1/device/icons');
        this.deviceIcons = Array.isArray(list) ? list : [];
      } catch (err) {
        this.deviceIcons = [];
      }
    },

    // Ohne Token (etwa nach einem abgelaufenen Login) die Sitzung neu holen.
    async ensureCsrf() {
      if (this.csrfToken) return;
      const session = await requestJSON('/api/v1/auth/session').catch(() => null);
      if (session) this.csrfToken = session.csrf_token || '';
    },

    async load() {
      this.error = '';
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
      if (this.isSwitch() && this.sw.phase === 'run') return;
      if (!force && this.changes().length) { this.askClose = true; return; }
      clearTimeout(this.sw.timer);
      clearInterval(this.timer);
      this.timer = null;
      this.askClose = false;
      const dialog = this.$refs.dlg;
      if (dialog && dialog.open) dialog.close();
    },

    // ---- Liste ----
    chips() {
      const counts = window.HASelectModel.counts(this.catalog);
      if (this.isSwitch()) {
        return [
          { key: 'previous', label: t('ha_switch.devices.previous') },
          { key: 'suggested', label: t('ha_select.chip.suggested', { n: counts.suggested }) },
          { key: 'all', label: t('ha_select.chip.all') },
        ];
      }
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

    isNew(device) { return !this.isSwitch() && !this.first() && device.state === 'new' && !device.group; },
    // Dasselbe Muster wie iconMarkup im Geraetedialog: Katalogname mit oder ohne Praefix, sonst der Chip.
    iconMarkup(device) {
      const name = String(device.icon || '');
      const bare = name.replace(/^energy-node:/, '');
      const icons = Array.isArray(this.deviceIcons) ? this.deviceIcons : [];
      const found = icons.find((icon) => icon.name === name)
        || icons.find((icon) => icon.name === `energy-node:${bare}`)
        || icons.find((icon) => icon.name === bare)
        || icons.find((icon) => icon.name === 'energy-node:chip');
      const markup = found ? found.markup : '';
      return `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false">${markup}</svg>`;
    },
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
      const since = Date.parse(this.liveStatus().since || '');
      const seconds = Number.isFinite(since) ? Math.max(0, Math.floor((Date.now() - since) / 1000)) : 0;
      const time = `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, '0')}`;
      return t('ha_select.restarting', { time });
    },
    summaryText() {
      const parts = window.HASelectModel.summaryText(this.changes(), this.catalog, this.work);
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
      this.error = '';
      this.saving = true;
      try {
        await this.ensureCsrf();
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
      this.error = '';
      // Offene Änderungen an Geräten, die der Rückgängig-Stand nicht berührt, bleiben erhalten.
      const saved = window.HASelectModel.undoRequest(this.catalog, {}).devices;
      const pending = {};
      for (const [key, entry] of Object.entries(this.work)) {
        if (JSON.stringify(body.devices[key]) === JSON.stringify(saved[key])) {
          pending[key] = { on: entry.on, off: [...entry.off] };
        }
      }
      this.saving = true;
      try {
        await this.ensureCsrf();
        await requestJSON(ENDPOINT, {
          method: 'PUT',
          headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': this.csrfToken },
          body: JSON.stringify(body),
        });
        this.saving = false;
        await this.load();
        for (const key of Object.keys(pending)) {
          if (key in this.work) this.work[key] = pending[key];
        }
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

  // Summe und Status fuer den Punkt am Reiter Geraete und die Sperre des Dialogs.
  // Nur auf einer Home-Assistant-Quelle (body data-ha-source) laeuft etwas.
  const haSelectStore = () => ({
    summary: null,
    status: { restarting: false, since: null },
    loaded: false,
    enabled() { return document.body.dataset.haSource === 'true'; },
    init() {
      if (!this.enabled()) return;
      this.refresh();
      window.setInterval(() => this.refresh(), STORE_MS);
      window.addEventListener('ha-selection-changed', () => this.refresh());
    },
    async refresh() {
      if (!this.enabled()) return;
      try {
        const data = await requestJSON('/api/v1/homeassistant');
        const selection = data.selection || {};
        this.summary = selection.summary || null;
        this.status = selection.status || { restarting: false, since: null };
        this.loaded = true;
      } catch (err) {
        // Die letzte Summe bleibt stehen, der naechste Lauf versucht es erneut.
      }
    },
  });

  const register = () => {
    if (!window.Alpine) return;
    window.Alpine.data('haSelectDialog', haSelectDialog);
    window.Alpine.store('haSelection', haSelectStore());
  };
  if (window.Alpine) register(); else document.addEventListener('alpine:init', register, { once: true });
})();
