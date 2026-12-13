(() => {
  const t = (key, params) => (window.I18n ? window.I18n.t(key, params) : key);
  const view = window.__automationsView;
  const { canTest, conditionState, describeAction, describeCondition, formatSeconds, gateVerdict, historyResultInfo, meterFraction, meterScale } = view;
  const { ACTION_TYPES, CONDITION_TYPES, FIELD_HELP, WEEKDAY_LABELS, WINDOW_TYPES, SERVICE_TEST_POLL_MS, SERVICE_TEST_TIMEOUT_MS, isNumber, requestJSON } = view.constants;
  const { ROLE_GROUPS, actuatorCandidates, meterCandidates, switchCandidates, setpointCandidates, chipList, pickerItems, entityChip, balanceFieldCandidates, deviceRoleGroup } = window.__automationDevices;

  // Standardwerte beim Wechsel des Vergleichs: 15 Minuten fuer stale, 20 wie
  // beim Anlegen einer Entitaetsbedingung fuer den Vergleichswert.
  const STALE_DEFAULT_MAX_AGE_S = 900;
  const COMPARE_VALUE_DEFAULT = 20;
  // Haltezeit einer neuen Bedingung "Hauszustand": eine halbe Stunde.
  const LEARNED_STATE_HOLD_S = 1800;
  // Ein Lernwert ist ein Bezugsobjekt mit learned-Schluessel, ohne Helfer gilt nichts als Lernwert.
  const isRefValue = (value) => Boolean(window.AutomationLearned && window.AutomationLearned.isRef(value));

  // Messketten-Bedingungen: Signale der Auswahl, Arten einer Meldung und der
  // Startwert eines Messwert-Vergleichs beim Wechsel auf ein Messwert-Signal.
  // i18n-keys: automations.chain.signal.finding, automations.chain.signal.loss_w, automations.chain.signal.efficiency_pct, automations.chain.signal.standby_w, automations.chain.kind.any, automations.chain.signal_label, automations.chain.kind_label, automations.chain.points_label, diagnostics.rule.chain_drift.title, diagnostics.rule.chain_frozen.title, diagnostics.rule.chain_contradiction.title, diagnostics.rule.chain_sign.title, diagnostics.rule.chain_unit.title
  const CHAIN_SIGNAL_LABEL_KEYS = {
    finding: 'automations.chain.signal.finding', loss_w: 'automations.chain.signal.loss_w',
    efficiency_pct: 'automations.chain.signal.efficiency_pct', standby_w: 'automations.chain.signal.standby_w',
  };
  const CHAIN_VALUE_SIGNALS = ['loss_w', 'efficiency_pct', 'standby_w'];
  const CHAIN_KIND_TITLE_KEYS = {
    drift: 'diagnostics.rule.chain_drift.title', frozen: 'diagnostics.rule.chain_frozen.title',
    contradiction: 'diagnostics.rule.chain_contradiction.title', sign: 'diagnostics.rule.chain_sign.title',
    unit: 'diagnostics.rule.chain_unit.title',
  };
  const CHAIN_KINDS = ['any', 'drift', 'frozen', 'contradiction', 'sign', 'unit'];
  const CHAIN_VALUE_DEFAULT = 10;
  // Entwurfsvorschau der Regelpruefung: Wartezeit nach der letzten Aenderung.
  const DRAFT_PREVIEW_DEBOUNCE_MS = 400;
  // Befundarten der statischen Pruefung. Nur sie rechnet die Entwurfsvorschau neu,
  // alle anderen Befunde bleiben waehrend eines Entwurfs aus der gespeicherten Liste.
  const STATIC_FINDING_KINDS = ['regulator_conflict', 'unsatisfiable', 'orphan', 'duplicate', 'contradiction'];

  // Monatstage fuer Zeitfenster und Sonnenfenster, 1 bis 31.
  const MONTH_DAY_NUMBERS = Array.from({ length: 31 }, (_, index) => index + 1);

  // Filter-Chips im Picker: gleiche Gruppen wie die Kacheln, Label wie dort.
  const ROLE_FILTER_LABEL_KEYS = {
    inverter: 'automations.devices.group.inverter',
    wallbox: 'automations.devices.group.wallbox',
    heat_pump: 'automations.devices.group.heat_pump',
    grid: 'automations.devices.group.grid',
    other: 'automations.devices.group.misc',
  };
  const roleFilters = () => ROLE_GROUPS.map((group) => ({ key: group.key, label: t(ROLE_FILTER_LABEL_KEYS[group.key]) }));

  // Art-Label einer Aktionskarte; der Picker nutzt dasselbe Label als Titel.
  const ACTION_KIND_LABEL_KEYS = {
    switch: 'automations.action_kind.switch',
    setpoint: 'automations.action_kind.setpoint',
    notify: 'automations.action_kind.notify',
    mqtt: 'automations.action_kind.mqtt',
  };

  // Ein gespeichertes Geraet, das im Katalog fehlt, bleibt als Kachel sichtbar.
  const unknownChip = (topic) => ({
    id: '',
    unknown: true,
    deviceName: t('automations.devices.unknown'),
    subtitle: topic || '',
    valueText: '',
    icon: 'ico-device',
    tone: '',
    fits: true,
  });

  // Ein fehlendes gespeichertes Geraet nimmt den ersten Platz ein.
  const withUnknown = (list, topic) => (list.missing ? [unknownChip(topic), ...list.chips] : list.chips);

  // Hysterese neuer Bilanz-Bedingungen, in der Einheit des Felds (meist W).
  const DEFAULT_HYSTERESIS = 5;

  const BALANCE_FIELDS_BASE = [
    ['grid_export', 'automations.metric.grid_export'],
    ['grid_import', 'automations.metric.grid_import'],
    ['pv', 'automations.metric.pv'],
    ['load_total', 'automations.metric.load_total'],
    ['base', 'automations.metric.base'],
    ['wallbox', 'automations.metric.wallbox'],
    ['heat_pump', 'automations.metric.heat_pump'],
    ['battery_charge', 'automations.metric.battery_charge'],
    ['battery_discharge', 'automations.metric.battery_discharge'],
    ['gap_applied', 'automations.metric.gap_applied'],
    ['autarkie', 'automations.metric.autarkie'],
    ['eigenverbrauch', 'automations.metric.eigenverbrauch'],
    ['battery_soc', 'automations.metric.battery_soc'],
    ['battery_capacity_kwh', 'automations.metric.battery_capacity_kwh'],
    ['battery_energy_kwh', 'automations.metric.battery_energy_kwh'],
  ];

  const RULE_LIMIT = 16;
  const SCENARIO_LIMIT = 8;
  const UNDO_MS = 10000;
  // Szenario-Diagramm: Geometrie wie im Entwurf, Punkte und Takte in Sekunden.
  const CHART_WIDTH = 600;
  const CHART_HEIGHT = 170;
  const CHART_MAX_POINTS = 300;
  const CHART_REFRESH_MS = 60000;
  const CATALOG_REFRESH_MS = 30000;
  const EXPORT_REFRESH_MS = 300000;
  const LIVE_WINDOW_S = 1800;
  const LIVE_MAX_POINTS = 180;
  const GRID_NOW_MAX_AGE_S = 120;
  const DEFAULT_RANGE = '30m';
  const SHOW_HISTORY_KEY = 'automations.show_history';
  const SPARK_WIDTH = 150;
  const SPARK_HEIGHT = 34;

  // Schalter "Verlaeufe anzeigen": ohne lesbaren Speicher gilt er nur fuer diese Sitzung.
  function readShowHistory() {
    try {
      return window.localStorage.getItem(SHOW_HISTORY_KEY) === '1';
    } catch (error) {
      return false;
    }
  }
  const DEFAULT_DEADBAND_W = 20;
  const GRID_SERIES = 'role:grid';
  // Wie weit der Bearbeiten-Modus fuer den Live-Balken ohne Dienstmeldung zurueckschaut.
  const EDIT_LIVE_WINDOW_MS = 5 * 60 * 1000;

  const outputSeriesName = (id) => `automation_scenario_${id}_output`;

  // Vorzeichen des Minidiagramms: Netz ist im Verlauf positiv beim Bezug, also
  // ist Einspeisung positiv und Bezug nie negativ.
  const ruleSparkValue = (field, avg) => {
    if (field === 'grid_export') return -avg;
    if (field === 'grid_import') return Math.max(0, avg);
    return avg;
  };

  // Zahl des Live-Balkens im Format der Seite: Watt ganz, sonst hoechstens eine Nachkommastelle.
  const formatLiveNumber = (value, unit) => {
    if (!window.I18n) return String(value);
    const rounded = unit === 'W' ? Math.round(value) : Math.round(value * 10) / 10;
    return window.I18n.formatNumber(rounded, Number.isInteger(rounded) ? 0 : 1);
  };

  // Vorzeichen wie im Entwurf: + Bezug, − Einspeisung.
  const signedW = (watts) => {
    const rounded = Math.round(watts);
    return `${rounded > 0 ? '+' : rounded < 0 ? '−' : ''}${Math.abs(rounded)}`;
  };

  const emptyDocument = () => ({
    version: 1,
    settings: { tick_interval_s: 10, settling_seconds: 60, balance_max_age_s: 30,
                history_limit: 10, history_persist: true,
                ha_forward_enabled: false, ha_forward_min_severity: 'warning',
                publish_allowed_prefixes: [], publish_allowed_prefixes_auto: false,
                publish_min_interval_s: 30, regulator_interval_s: 10 },
    rules: [],
    scenarios: [],
  });

  // Zustand des Vorlagen-Assistenten im Ruhezustand (Dialog zu).
  const assistantIdle = () => ({
    open: false, templateId: '', answers: {}, index: 0, name: '', query: '', category: 'all', context: null, effects: {},
    band: { tolOn: false, errors: null }, surplus: null, origin: null,
  });
  // Zielband im Assistenten: Griff und Zustand leben ausserhalb der reaktiven Daten.
  let bandHandle = null;
  let bandState = null;
  // Schwellenskala des presets-Schritts mit scale, ebenfalls ausserhalb der reaktiven Daten.
  let scaleHandle = null;
  let scaleState = null;
  const bandSigned = (value) => (value > 0 ? '+' : (value < 0 ? '\u2212' : '')) + window.I18n.formatNumber(Math.abs(value));
  const assistantTemplateList = () => (window.__automationTemplates ? window.__automationTemplates.TEMPLATES : []);
  // Vorbelegung aus dem Backend (Lernvorschlag) in Antworten des
  // Assistenten. Fehlende Schluessel bleiben beim Standard; ein falsch geformter
  // Wert ergibt null, der Assistent oeffnet dann ohne Vorbelegung.
  const isPrefillText = (value) => typeof value === 'string' && value !== '';
  const isPrefillClock = (value) => typeof value === 'string' && /^([01]\d|2[0-3]):[0-5]\d$/.test(value);
  const isPrefillDays = (value) => Array.isArray(value) && value.every((day) => Number.isInteger(day) && day >= 0 && day <= 6);
  const prefillClockAfter = (clock, minutes) => {
    const [hours, mins] = clock.split(':').map(Number);
    const total = (hours * 60 + mins + minutes) % (24 * 60);
    const pad = (value) => String(value).padStart(2, '0');
    return `${pad(Math.floor(total / 60))}:${pad(total % 60)}`;
  };
  const prefillOnOff = (value) => (value ? 'on' : 'off');
  const PREFILL_MAPPERS = {
    time_point(prefill) {
      const out = {};
      // Der Assistent waehlt den Schalter nach Entitaets-ID, die Vorbelegung
      // nennt sie als entity. Ohne entity gilt das Geraet.
      const device = prefill.entity !== undefined ? prefill.entity : prefill.device;
      if (device !== undefined) {
        if (!isPrefillText(device)) return null;
        out.device = device;
      }
      if (prefill.on !== undefined) {
        if (typeof prefill.on !== 'boolean') return null;
        out.action = prefillOnOff(prefill.on);
      }
      if (prefill.time !== undefined || prefill.days !== undefined) {
        const time = {};
        if (prefill.time !== undefined) {
          if (!isPrefillClock(prefill.time)) return null;
          time.from = prefill.time;
          time.to = prefillClockAfter(prefill.time, 5);
        }
        if (prefill.days !== undefined) {
          if (!isPrefillDays(prefill.days)) return null;
          time.days = [...prefill.days];
        }
        out.time = time;
      }
      // Lernschluessel des Lernvorschlags: der Schritt Quelle waehlt dann die gelernte Uhrzeit.
      if (prefill.learned !== undefined) {
        if (!isPrefillText(prefill.learned)) return null;
        out.learned = prefill.learned;
      }
      // Sonnenbezug des Lernvorschlags: Ereignis und Abstand in Minuten.
      if (prefill.anchor !== undefined) {
        if (prefill.anchor !== 'sunrise' && prefill.anchor !== 'sunset') return null;
        out.anchor = prefill.anchor;
      }
      if (prefill.offset_min !== undefined) {
        if (!Number.isInteger(prefill.offset_min)) return null;
        out.offset_min = prefill.offset_min;
      }
      return out;
    },
    runtime_off(prefill) {
      const out = {};
      const device = prefill.entity !== undefined ? prefill.entity : prefill.device;
      if (device !== undefined) {
        if (!isPrefillText(device)) return null;
        out.device = device;
      }
      if (prefill.minutes !== undefined) {
        if (!Number.isInteger(prefill.minutes)) return null;
        out.minutes = prefill.minutes;
      }
      if (prefill.learned !== undefined) {
        if (!isPrefillText(prefill.learned)) return null;
        out.learned = prefill.learned;
      }
      if (prefill.offset_s !== undefined) {
        if (!Number.isInteger(prefill.offset_s)) return null;
        out.offset_s = prefill.offset_s;
      }
      return out;
    },
    quiet_off(prefill) {
      const out = {};
      // Der Assistent waehlt den Schalter nach Entitaets-ID. Ohne entity gilt das Geraet.
      const device = prefill.entity !== undefined ? prefill.entity : prefill.device;
      if (device !== undefined) {
        if (!isPrefillText(device)) return null;
        out.device = device;
      }
      return out;
    },
    night_off(prefill) {
      const out = {};
      // Der Assistent waehlt den Schalter nach Entitaets-ID. Ohne entity gilt das Geraet.
      const device = prefill.entity !== undefined ? prefill.entity : prefill.device;
      if (device !== undefined) {
        if (!isPrefillText(device)) return null;
        out.device = device;
      }
      return out;
    },
    follow_switch(prefill) {
      const out = {};
      for (const key of ['source', 'target']) {
        const value = prefill[`${key}_entity`] !== undefined ? prefill[`${key}_entity`] : prefill[key];
        if (value === undefined) continue;
        if (!isPrefillText(value)) return null;
        out[key] = value;
      }
      for (const key of ['source_on', 'target_on']) {
        if (prefill[key] === undefined) continue;
        if (typeof prefill[key] !== 'boolean') return null;
        out[key] = prefillOnOff(prefill[key]);
      }
      return out;
    },
    surplus_switch(prefill) { return surplusPrefill(prefill, 'on', true); },
    surplus_wallbox(prefill) { return surplusPrefill(prefill, 'start', false); },
    after_battery_full(prefill) {
      const out = {};
      // Geraet per Geraete-Id vor der Entitaet, wie bei shift_start.
      const device = prefill.device !== undefined ? prefill.device : prefill.entity;
      if (device !== undefined) {
        if (!isPrefillText(device)) return null;
        out.device = device;
      }
      if (prefill.min_run_s !== undefined) {
        if (typeof prefill.min_run_s !== 'number' || !Number.isFinite(prefill.min_run_s) || prefill.min_run_s < 0) return null;
        // Die Auswahl des Schritts: keine 0, kurz 180, standard 300 und lang 600 Sekunden.
        const steps = [['none', 0], ['short', 180], ['standard', 300], ['long', 600]];
        out.min_run_s = steps.reduce((best, step) => (
          Math.abs(step[1] - prefill.min_run_s) < Math.abs(best[1] - prefill.min_run_s) ? step : best
        ))[0];
      }
      return out;
    },
    shift_start(prefill) {
      const out = {};
      // Der Erkenner nennt die Geraete-Id und eine Entitaet, die nicht zwingend ein Schalter ist.
      // Vorrang hat daher die Geraete-Id, die Aufloesung nimmt den Schalter des Geraets.
      const device = prefill.device !== undefined ? prefill.device : prefill.entity;
      if (device !== undefined) {
        if (!isPrefillText(device)) return null;
        out.device = device;
      }
      if (prefill.on_w !== undefined) {
        if (typeof prefill.on_w !== 'number' || !Number.isFinite(prefill.on_w) || prefill.on_w < 0) return null;
        out.on_w = Math.round(prefill.on_w / 100) * 100;
      }
      if (prefill.latest !== undefined) {
        if (!isPrefillClock(prefill.latest)) return null;
        out.latest = { from: prefill.latest, to: prefillClockAfter(prefill.latest, 5), days: [0, 1, 2, 3, 4, 5, 6] };
      }
      return out;
    },
  };
  // Vorbelegung der Ueberschuss-Vorlagen aus dem Erkenner: Geraet, Startleistung (auf 100 W
  // gerundet, Schritt onStep), Quelle export oder reserve. Nur surplus_switch hat eine
  // Laufzeit: min_run_s in Sekunden wird zu Minuten im Raster 10 und setzt die feste Laufzeit.
  // Eine ungueltige Laufzeit laesst den Schritt leer, ungueltige Leistung oder Quelle ergibt null.
  function surplusPrefill(prefill, onStep, withRuntime) {
    const out = {};
    const device = prefill.entity !== undefined ? prefill.entity : prefill.device;
    if (device !== undefined) {
      if (!isPrefillText(device)) return null;
      out.device = device;
    }
    if (prefill.on_w !== undefined) {
      if (typeof prefill.on_w !== 'number' || !Number.isFinite(prefill.on_w) || prefill.on_w < 0) return null;
      out[onStep] = Math.round(prefill.on_w / 100) * 100;
    }
    if (prefill.source !== undefined) {
      if (prefill.source !== 'export' && prefill.source !== 'reserve') return null;
      out.source = prefill.source;
    }
    if (withRuntime && typeof prefill.min_run_s === 'number' && Number.isFinite(prefill.min_run_s)) {
      const minutes = Math.round(prefill.min_run_s / 600) * 10;
      if (minutes >= 10 && minutes <= 600) {
        out.runtime = minutes;
        out.off = 'runtime';
      }
    }
    return out;
  }
  // Reine Funktion: Vorlage und Vorbelegung zu Antworten, oder null bei unbekannter
  // Vorlage oder falscher Form.
  function prefillToAnswers(templateId, prefill) {
    const mapper = Object.prototype.hasOwnProperty.call(PREFILL_MAPPERS, templateId) ? PREFILL_MAPPERS[templateId] : null;
    if (!mapper || !prefill || typeof prefill !== 'object' || Array.isArray(prefill)) return null;
    return mapper(prefill);
  }
  window.__automationsPrefill = { prefillToAnswers };
  // Sprite-Symbole der Bausteine: Geraet je Rolle, Kachel je Option.
  const ASSIST_DEVICE_ICONS = {
    inverter: 'ico-inverter', wallbox: 'ico-wallbox', switch: 'ico-switch',
    grid_target: 'ico-grid', input: 'ico-switch', inverter_measured: 'ico-inverter', chain: 'ico-chain',
  };
  const ASSIST_TILE_ICONS = {
    sun: 'ico-sun', min: 'ico-clock', battery: 'ico-battery', always: 'ico-play', fixed: 'ico-calendar',
    import: 'ico-grid', runtime: 'ico-clock', sunset: 'ico-sun', info: 'ico-info', warning: 'ico-warning', critical: 'ico-bell',
    calm: 'ico-clock', fast: 'ico-flash', time: 'ico-clock', manual: 'ico-power-on', learned: 'ico-learning',
  };

  const automationsPanel = () => ({
    ...window.DevicePicker.mixin(),
    loading: false,
    saving: false,
    document: emptyDocument(),
    categories: {},
    chains: [],
    // Gelernte Werte fuer die Bezugsangaben (GET /api/v1/automations/learned).
    learned: { enabled: false, values: [] },
    entities: [],
    readableEntities: [],
    devices: [],
    assignments: {},
    runtimeState: null,
    online: false,
    csrfToken: '',
    expanded: {},
    flashRule: '',
    liveHistory: {},
    lastHistoryMessageAt: undefined,
    lastStateMessageAt: null,
    historyExpanded: {},
    // Regeln, deren Eintraege schon aufgebaut sind (entstehen beim ersten Oeffnen).
    historyRendered: {},
    // Markierter Eintrag je Regel (Regel-ID -> at).
    historySelected: {},
    editing: {},
    // Vorbelegte Live-Werte im Bearbeiten-Modus (Regel-ID -> Bedingungs-Index -> Wert), wenn der Dienst keinen meldet.
    editLive: {},
    // Stand einer Regel beim Start des Bearbeitens (ID -> Kopie), fuer Verwerfen.
    editSnapshot: {},
    savedDocument: null,
    // Unveraenderte Kopie der Antwort des Servers (vor allen Merges), Grundlage
    // des Nur-Bedienen-Speicherns; der Server vergleicht gegen genau diese Datei.
    storedDocument: null,
    lastStateAt: 0,
    hasAutomationsRole: false,
    // Rollen aus der Sitzung; null, solange keine Sitzung mit Rollenliste da ist.
    sessionRoles: null,
    get canEditAutomations() {
      return this.sessionRoles === null || this.sessionRoles.includes('automations');
    },
    // Befunde haengen an ihrer Marke. Scrollen oder eine neue Fenstergroesse verschieben
    // die Marke, der Popover schliesst dann statt an der falschen Stelle stehen zu bleiben.
    init() {
      const closeOpenFinding = () => { if (this.findingOpen) this.closeFinding(); };
      window.addEventListener('scroll', closeOpenFinding, { passive: true });
      window.addEventListener('resize', closeOpenFinding);
    },
    get canOperateAutomations() {
      return this.sessionRoles === null || this.sessionRoles.includes('operate_automations');
    },
    nowTick: Date.now(),
    statusPollMs: 1000,
    locating: false,

    settingsOpen: false,
    // Reiter der Seitenschale: Szenarien oder Einzelregeln.
    view: 'rules',
    // Frisch angelegte Eintraege (ID -> true) bis zum Speichern.
    newIds: {},
    // Rueckgaengig-Balken nach dem Anlegen, verschwindet nach 10 Sekunden.
    undo: null,
    // Befunde der Regelpruefung, offener Befund mit Popover-Platzierung.
    findings: [],
    findingOpen: null,
    findingStyle: '',
    // Statische Befunde des ungespeicherten Entwurfs (null, solange er dem Gespeicherten entspricht).
    draftFindings: null,
    // Befunde, deren Aenderung im Entwurf steht. Sie bleiben bis zum Speichern oder Verwerfen verborgen.
    appliedFindingIds: [],
    scenarioExpanded: {},
    durationUnits: {},
    scenarioEditing: {},
    // Diagramm je Szenario: Bereich (Start 30 min), gelesene Punkte, Live-Punkte
    // aus den Zustandsupdates, Zeitpunkt des letzten Ladens, Tagesexport in kWh.
    chartRange: {},
    chartPoints: {},
    ruleSparkPoints: {},
    livePoints: {},
    chartLoadedAt: {},
    todayExportKWh: null,
    todayExportAt: 0,
    showHistory: readShowHistory(),
    // Vorlagen-Assistent: Dialogzustand, nur solange er offen ist.
    assistant: assistantIdle(),

    get balanceFields() {
      return BALANCE_FIELDS_BASE.map(([field, key]) => [field, t(key)]);
    },

    // Eigene Kategorien als Bilanzfelder. Eine Regel, die auf eine inzwischen
    // geloeschte Kategorie zeigt, bleibt waehlbar, sonst wird das Select leer.
    get customBalanceFields() {
      const known = Object.entries(this.categories)
        .map(([id, category]) => [`custom:${id}`, category.label])
        .sort((a, b) => window.I18n.compare(a[1], b[1]));
      const used = new Set();
      (this.document.rules || []).forEach((rule) => {
        (rule.conditions || []).forEach((condition) => {
          if (condition.type === 'balance_threshold') used.add(condition.field);
        });
        (rule.actions || []).forEach((action) => {
          if (action.type === 'publish' && action.payload_source === 'balance') used.add(action.field);
        });
      });
      const unknown = [...used]
        .filter((field) => typeof field === 'string' && field.startsWith('custom:')
          && !(field.slice('custom:'.length) in this.categories))
        .sort()
        .map((field) => [field, t('automations.metric.custom_unknown', { id: field.slice('custom:'.length) })]);
      return [...known, ...unknown];
    },

    get publishAllowedPrefixesText() {
      return (this.document.settings.publish_allowed_prefixes || []).join('\n');
    },
    set publishAllowedPrefixesText(value) {
      this.document.settings.publish_allowed_prefixes = value.split('\n').map((line) => line.trim()).filter(Boolean);
    },

    // Benachrichtigungen werden standardmaessig an Home Assistant weitergeleitet.
    // Nur die Ausnahme (false) wird im Dokument gespeichert, damit es klein bleibt.
    forwardsToHA(action) {
      return action.forward_ha !== false;
    },

    setForwardToHA(action, on) {
      if (on) {
        delete action.forward_ha;
      } else {
        action.forward_ha = false;
      }
    },

    // Das Dokument, wie es im Formular steht: eine tiefe Kopie, damit weder
    // der gespeicherte Stand noch die Eingabe des Nutzers verändert werden.
    toDisplayDocument(doc) {
      const display = JSON.parse(JSON.stringify(doc));
      display.scenarios ||= [];
      // Ein auf der Platte gespeichertes Dokument kann aelter sein als ein
      // seither neu hinzugekommenes settings-Feld (z.B. history_limit/
      // history_persist) - ohne diesen Merge wuerde ein fehlendes Feld im
      // Formular als "aus"/leer erscheinen, obwohl der Python-Dienst dafuer
      // seinen eigenen, oft anderen Default anwendet (Dataclass-Default ist
      // die echte Semantik von "nicht gesetzt", siehe AGENTS.md).
      display.settings = { ...emptyDocument().settings, ...display.settings };
      if (display.settings.publish_allowed_prefixes_auto) {
        // Der zuletzt gespeicherte Stand enthaelt die vom Dashboard
        // errechneten Topics - angezeigt wird trotzdem ein leeres Feld,
        // sonst wirkt der Default wie eine manuelle Eingabe.
        display.settings.publish_allowed_prefixes = [];
      }
      return display;
    },

    async load() {
      this.loading = true;
      try {
        const [doc, session, , roles, energy, learned] = await Promise.all([
          requestJSON('/api/v1/configurations/automation_rules'),
          requestJSON('/api/v1/auth/session').catch(() => null),
          this.loadDeviceCatalog(),
          requestJSON('/api/v1/energy/roles').catch(() => null),
          requestJSON('/api/v1/energy').catch(() => null),
          // Ohne Antwort (Fehler, 401, 404) gibt es keine gelernten Werte.
          requestJSON('/api/v1/automations/learned').catch(() => null),
        ]);
        this.learned = {
          enabled: Boolean(learned && learned.enabled),
          values: learned && Array.isArray(learned.values) ? learned.values : [],
        };
        // Die Messketten aus dem Energie-Snapshot; ohne Antwort gibt es keine Kachel.
        this.chains = (energy && energy.chains) || [];
        this.categories = (roles && roles.categories) || {};
        this.assignments = (roles && roles.assignments) || {};
        this.storedDocument = JSON.parse(JSON.stringify(doc && doc.rules ? doc : emptyDocument()));
        this.document = this.toDisplayDocument(doc && doc.rules ? doc : emptyDocument());
        this.view = this.document.scenarios.length ? 'scenarios' : 'rules';
        // Regler-Szenarien starten aufgeklappt; ein Klick des Nutzers bleibt erhalten.
        this.document.scenarios.forEach((scenario) => {
          if (scenario.while && scenario.while.mode === 'regulate') this.scenarioExpanded[scenario.id] ??= true;
        });
        this.newIds = {};
        this.undo = null;
        this.savedDocument = JSON.parse(JSON.stringify(this.document));
        // Erst nach dem ersten Laden: Aenderungen am Entwurf loesen eine Vorschau aus.
        if (!this._draftWatcher) {
          this._draftWatcher = true;
          this.$watch(() => JSON.stringify([this.document.rules, this.document.scenarios, this.document.settings]),
            () => this.scheduleDraftPreview());
        }
        if (window.__automationFocusRequest__) this.focusRule(window.__automationFocusRequest__);
        // dashboard.js schickt die Anfrage auch dann, wenn die Seite schon offen ist.
        if (!this._focusRuleListener) {
          this._focusRuleListener = true;
          window.addEventListener('automation-focus-rule', event => this.focusRule(event.detail && event.detail.id));
        }
        if (window.__automationLocationRequest__) {
          window.__automationLocationRequest__ = null;
          this.openLocationSettings();
        }
        if (!this._openLocationListener) {
          this._openLocationListener = true;
          window.addEventListener('automation-open-location', () => {
            window.__automationLocationRequest__ = null;
            this.openLocationSettings();
          });
        }
        this.csrfToken = (session && session.csrf_token) || '';
        // "automations" liefert der Sitzungsendpunkt seit Task 3; ohne die
        // Rolle werden die Test-Knoepfe gar nicht erst angeboten.
        this.hasAutomationsRole = Boolean(session && session.automations);
        this.sessionRoles = session && 'roles' in session ? (Array.isArray(session.roles) ? session.roles : []) : null;
        this.loadRuntimeState();
        this.loadFindings();
        // dashboard.js verteilt jedes Registry-Update (SSE, mit
        // 30-Sekunden-Fallback) als 'registry-updated' auf window.
        if (!this._registryListener) {
          // Dieselbe Bremse, die publishRegistryUpdate und notifications.js
          // schon haben: ein Hintergrund-Tab braucht keinen Tick.
          this._registryListener = () => {
            if (document.visibilityState !== 'visible') return;
            this.refreshFromRegistry();
          };
          window.addEventListener('registry-updated', this._registryListener);
        }
        // "erfüllt seit" wird rein aus dem "since"-Zeitstempel und der
        // aktuellen Zeit berechnet - dafuer braucht es keine neuen Daten vom
        // Dienst, nur einen reaktiven Sekundentakt im Browser.
        if (!this._clockTimer) {
          this._clockTimer = setInterval(() => { this.nowTick = Date.now(); this.scenarioTick(); }, 1000);
          // Node hat hier ein Timeout-Objekt mit unref() (haelt den Prozess
          // z.B. in Tests nicht am Leben); im Browser ist es nur eine Zahl.
          if (typeof this._clockTimer.unref === 'function') this._clockTimer.unref();
        }
        this.scenarioTick();
      } catch (error) {
        this.$store.toasts.push(error.message, 'critical');
      } finally {
        this.loading = false;
      }
    },

    flattenCommandableEntities(devices) {
      const result = [];
      for (const device of devices || []) {
        for (const entity of device.entities || []) {
          if (entity.command_topic) result.push({ ...entity, deviceName: device.name });
        }
      }
      return result;
    },

    commandableEntityGroups() {
      const groups = new Map();
      for (const entity of this.entities || []) {
        const name = entity.deviceName || t('automations.wizard.device_without_name');
        if (!groups.has(name)) groups.set(name, []);
        groups.get(name).push(entity);
      }
      return Array.from(groups.entries());
    },

    // Beim Speichern mit leerem Praefix-Feld eingesetzt (siehe save()): die
    // exakten command_topics aller bekannten steuerbaren Entitaeten, nicht
    // ein geratebasierter Wildcard-Praefix - neue Entitaeten an bekannten
    // Geraeten brauchen dafuer ein erneutes Speichern, genau wie neue Geraete.
    computeAutoPublishPrefixes() {
      const topics = new Set((this.entities || []).map((entity) => entity.command_topic).filter(Boolean));
      return Array.from(topics).sort();
    },

    flattenReadableEntities(devices) {
      const result = [];
      for (const device of devices || []) {
        for (const entity of device.entities || []) {
          // template_supported kommt aus Go - ob der Dienst den Wert lesen
          // kann, wird dort und nur dort entschieden.
          if (entity.state_topic && entity.template_supported) {
            result.push({ ...entity, deviceName: device.name });
          }
        }
      }
      return result;
    },

    entityForCondition(condition) {
      if (!condition || !condition.entity_id) return null;
      return (this.readableEntities || []).find((entity) => entity.unique_id === condition.entity_id) || null;
    },

    readableEntityGroups() {
      const groups = new Map();
      for (const entity of this.readableEntities || []) {
        const name = entity.deviceName || t('automations.wizard.device_without_name');
        if (!groups.has(name)) groups.set(name, []);
        groups.get(name).push(entity);
      }
      return Array.from(groups.entries());
    },

    computeConditionDrift(condition, entities) {
      if (!condition || !condition.entity_id) return { drifted: false, missing: false, currentTopic: null, currentTemplate: null };
      const entity = (entities || []).find((candidate) => candidate.unique_id === condition.entity_id);
      if (!entity) return { drifted: false, missing: true, currentTopic: null, currentTemplate: null };
      const currentTemplate = entity.value_template || '';
      const drifted = entity.state_topic !== condition.topic || currentTemplate !== (condition.value_template || '');
      return { drifted, missing: false, currentTopic: entity.state_topic, currentTemplate };
    },

    adoptConditionEntity(condition) {
      const entity = this.entityForCondition(condition);
      if (!entity) return;
      condition.topic = entity.state_topic;
      condition.value_template = entity.value_template || '';
    },

    addEntityValueCondition(rule) {
      rule.conditions.push({ type: 'entity_value', entity_id: '', topic: '', value_template: '',
                             comparison: 'below', value: 20, hold_seconds: 60 });
    },

    onConditionEntityChange(condition) {
      this.adoptConditionEntity(condition);
    },

    entityByUniqueId(uniqueId) {
      return (this.entities || []).find((entity) => entity.unique_id === uniqueId) || null;
    },

    automationDevice() {
      return (this.devices || []).find((device) => device.id === 'automation') || null;
    },

    // Der Geraetekatalog speist die Auswahlfelder und die Auto-Praefixe. Er
    // ist rein strukturell - command_topic, state_topic, template_supported,
    // unique_id, name - und aendert sich nur bei Discovery-Aenderungen, nie
    // im Sekundentakt. Deshalb wird er genau zweimal geholt: beim Oeffnen des
    // Tabs und vor dem Speichern. Bewusst getragene Einschraenkung: ein
    // waehrend geoeffnetem Tab neu entdecktes Geraet erscheint erst nach
    // einem Neuladen in den Dropdowns. Das nicht wieder mit einem Vollabruf
    // pro Tick zu "reparieren" ist der ganze Punkt - der saubere Ersatz ist
    // ?view=index aus dem zweiten Serverlast-Spec.
    async loadDeviceCatalog() {
      this.devices = (await requestJSON('/api/v1/devices')) || [];
      this.entities = this.flattenCommandableEntities(this.devices);
      this.readableEntities = this.flattenReadableEntities(this.devices);
    },

    loadRuntimeState() {
      this.applyRuntimeStateFrom(this.automationDevice());
    },

    // Nimmt das Geraet als Argument statt es aus this.devices zu suchen -
    // damit bedient dieselbe Funktion beide Wege: Erstladen aus der Liste,
    // Tick aus der Einzelroute.
    applyRuntimeStateFrom(automationDevice) {
      if (!automationDevice) {
        this.online = false;
        return;
      }
      const stateEntity = (automationDevice.entities || []).find((entity) => entity.object_id === 'state');
      // Die MQTT-Availability des "state"-Sensors ist zugleich das
      // online/offline-Signal des Dienstes - eine eigene "online"-Entity gibt
      // es im Register nicht.
      this.online = Boolean(stateEntity && stateEntity.available);
      // Das Dokument selbst liefert /api/v1/automation/state: last_message ist
      // auf 4096 Byte gekappt und teilt sich den Platz mit der Availability.
      // Der Zeitstempel zeigt nur an, dass seit dem letzten Abruf etwas auf
      // der Entity ankam.
      const stateAt = stateEntity && stateEntity.last_message && stateEntity.last_message.at;
      if (stateEntity && stateAt !== this.lastStateMessageAt) {
        this.lastStateMessageAt = stateAt;
        this.refreshState();
      }
      // Den Verlauf selbst liefert /api/v1/automation/history: last_message
      // ist auf 4096 Byte gekappt und teilt sich den Platz mit der
      // Availability, ein langer Verlauf kam dort abgeschnitten an. Der
      // Zeitstempel zeigt nur an, dass seit dem letzten Abruf etwas auf der
      // Entity ankam, damit nicht jeder Zustands-Tick den Verlauf neu holt.
      const historyEntity = (automationDevice.entities || []).find((entity) => entity.object_id === 'history');
      const historyAt = historyEntity && historyEntity.last_message && historyEntity.last_message.at;
      if (historyEntity && historyAt !== this.lastHistoryMessageAt) {
        this.lastHistoryMessageAt = historyAt;
        this.refreshHistory();
      }
    },

    async refreshHistory() {
      try {
        this.applyHistoryDocument(await requestJSON('/api/v1/automation/history'));
      } catch (error) {
        // voruebergehender Fehler, der naechste Tick versucht es erneut
        this.lastHistoryMessageAt = null;
      }
    },

    // Pro SSE-Tick wird genau ein Geraet geholt (10,9 KB statt 448 KB): der
    // Tick veraendert ausschliesslich den Laufzeitzustand der Automation.
    // Die Auswahlfelder haengen an loadDeviceCatalog() und bleiben stehen.
    async refreshFromRegistry() {
      try {
        const device = await requestJSON('/api/v1/devices/automation');
        this.applyRuntimeStateFrom(device);
      } catch (error) {
        // 404 = diese Instanz hat keinen Automations-Dienst; das ist derselbe
        // Zustand, den loadRuntimeState() aus einer Liste ohne das Geraet
        // ableitet. Alles andere ist voruebergehend - der naechste Tick
        // versucht es erneut und darf die Ansicht nicht leeren.
        if (error.status === 404) this.applyRuntimeStateFrom(null);
      }
    },

    async refreshState() {
      try {
        this.applyStateObject(await requestJSON('/api/v1/automation/state'));
      } catch (error) {
        // voruebergehender Fehler, der naechste Tick versucht es erneut
        this.lastStateMessageAt = null;
      }
    },

    applyStateObject(document) {
      // 204 (noch kein brauchbares Dokument) kommt als {} an und darf die
      // Ansicht so wenig leeren wie ein fremder Payload.
      if (!document || typeof document.rules !== 'object' || document.rules === null) return;
      this.runtimeState = document;
      this.lastStateAt = Date.now();
      this.recordLivePoints(document);
    },

    applyHistoryDocument(document) {
      // 204 (noch kein brauchbares Dokument) kommt als {} an und darf die
      // Ansicht so wenig leeren wie ein fremder Payload.
      if (!document || typeof document.rules !== 'object' || document.rules === null) return;
      this.liveHistory = document.rules;
    },

    ruleState(rule) {
      const rules = this.runtimeState && this.runtimeState.rules;
      return (rules && rules[rule.id]) || null;
    },

    conditionReport(rule, index) {
      const state = this.ruleState(rule);
      return (state && state.conditions && state.conditions[index]) || null;
    },

    conditionState(rule, index) {
      return this.conditionStateOf(this.conditionReport(rule, index));
    },

    // Zustand einer Bedingungszeile aus ihrem Bericht, null heisst noch kein Wert.
    conditionStateOf(report) {
      return window.__automationsView.conditionState(report);
    },

    // Klasse des Zustands: erfuellt, wartet (Haltezeit laeuft) oder offen.
    condStateClass(report) {
      const state = this.conditionStateOf(report);
      if (state === 'met') return 'is-met';
      if (state === 'pending') return 'is-pending';
      return 'is-open';
    },

    // Schluessel des Zustandsabzeichens passend zu condStateClass.
    condStateKey(report) {
      const tone = this.condStateClass(report);
      if (tone === 'is-met') return 'automations.rule.cond_state.met';
      if (tone === 'is-pending') return 'automations.rule.cond_state.pending';
      return 'automations.rule.cond_state.open';
    },

    // Lernwerte der Regel: der Bericht der Bedingung liefert den aktuellen Wert, sonst der Endpunkt.
    learnedContext(report = null) {
      return { report, values: this.learnedList(), devices: this.devices, now: this.nowTick / 1000 };
    },

    describeCondition(condition, report = null) {
      return window.__automationsView.describeCondition(condition, this.entityForCondition(condition), this.categories, this.chains, this.learnedContext(report));
    },

    describeAction(action) {
      return window.__automationsView.describeAction(action, this.entityByUniqueId(action.entity_id));
    },

    gateVerdict(rule) {
      return window.__automationsView.gateVerdict(this.ruleState(rule), this.online);
    },

    formatSeconds(seconds) {
      return window.__automationsView.formatSeconds(seconds);
    },

    // Stepper fuer Zahlenfelder: ein leeres Feld startet beim Standard, das
    // Ergebnis wird auf step gerundet und auf min/max geklemmt. Landet der Wert
    // wieder auf dem Standard, faellt der Schluessel weg, damit Standards nie
    // im Dokument stehen.
    stepValue(target, key, delta, { min, max, step = 1, fallback } = {}) {
      const raw = target[key];
      const empty = raw === undefined || raw === null || raw === '';
      const base = empty ? fallback : Number(raw);
      const start = Number.isFinite(base) ? base : 0;
      const decimals = (String(step).split('.')[1] || '').length;
      let next = Number((Math.round((start + delta * step) / step) * step).toFixed(decimals));
      if (min !== undefined && next < min) next = min;
      if (max !== undefined && next > max) next = max;
      if (next === fallback) {
        delete target[key];
      } else {
        target[key] = next;
      }
      return next;
    },

    conditionStateText(rule, index) {
      return this.conditionTextOf(this.conditionReport(rule, index), rule.conditions[index] || {});
    },

    // Statustext einer Bedingungszeile aus Bericht und Bedingung.
    conditionTextOf(report, condition) {
      const state = this.conditionStateOf(report);
      if (state === 'novalue' && condition.type === 'sun_window') {
        return this.hasLocation() ? t('automations.condition_state.sun_no_event') : t('automations.condition_state.no_location');
      }
      if (state === 'novalue') return t('automations.condition_state.no_value');
      if (state === 'unmet' && WINDOW_TYPES.has(condition.type)) return t('automations.condition_state.outside_window');
      if (state === 'unmet') return t('automations.condition_state.threshold_not_reached');
      const duration = report.since ? this.formatSeconds((this.nowTick / 1000) - report.since) : null;
      if (state === 'pending') {
        const key = duration ? 'automations.condition_state.pending_since' : 'automations.condition_state.pending';
        return t(key, { duration, remaining: this.formatSeconds(report.hold_remaining) });
      }
      if (duration) return t('automations.condition_state.met_since', { duration });
      return t('automations.condition_state.met');
    },

    // Liefert eine Liste von Textbausteinen, keine HTML-Zeichenkette - das
    // Template rendert sie ueber x-for/x-text, damit nichts ungeprueft als
    // HTML in die Seite gelangt.
    gateMeta(rule) {
      const state = this.ruleState(rule);
      if (!state) return [];
      const parts = [t('automations.gate_meta.cooldown', { remaining: this.formatSeconds(state.cooldown_remaining), total: this.formatSeconds(rule.cooldown_seconds) })];
      if (state.fired_at) parts.push(t('automations.gate_meta.last_fired', { time: window.I18n.formatTime(state.fired_at * 1000) }));
      parts.push(t('automations.gate_meta.fire_count', { count: state.fire_count || 0 }));
      return parts;
    },

    meterStyle(rule, index) {
      const view = window.__automationsView;
      const condition = rule.conditions[index];
      const report = this.conditionReport(rule, index);
      const scale = view.meterScale(condition, report, this.entityForCondition(condition));
      const value = report && typeof report.value === 'number' ? report.value : null;
      return { width: `${(view.meterFraction(value, scale) * 100).toFixed(1)}%` };
    },

    markStyle(rule, index) {
      const view = window.__automationsView;
      const condition = rule.conditions[index];
      const report = this.conditionReport(rule, index);
      const scale = view.meterScale(condition, report, this.entityForCondition(condition));
      const target = report && typeof report.target === 'number' ? report.target : null;
      if (target === null) return { display: 'none' };
      return { left: `${(view.meterFraction(target, scale) * 100).toFixed(1)}%` };
    },

    actionPreview(rule, index) {
      const state = this.ruleState(rule);
      return this.actionPreviewOf(state && state.actions && state.actions[index], rule.actions[index]);
    },

    // Vorschau einer Aktionszeile aus ihrem Vorschau-Eintrag, null heisst keine Vorschau.
    actionPreviewOf(preview, action) {
      if (!preview) return { blocked: false, text: t('automations.action_preview.no_preview') };
      if (preview.blocked) return { blocked: true, text: preview.reason || t('automations.action_preview.blocked') };
      if (action && action.type === 'notification') {
        return { blocked: false, text: `„${preview.title || ''}" — ${preview.message || ''}` };
      }
      return { blocked: false, text: `${preview.topic} → ${preview.payload}` };
    },

    isDirty(rule) {
      if (!this.savedDocument) return false;
      const saved = (this.savedDocument.rules || []).find((entry) => entry.id === rule.id);
      if (!saved) return true;
      return JSON.stringify(saved) !== JSON.stringify(rule);
    },

    // Der Schnappschuss entsteht nur beim Beginn, damit ein erneuter Klick auf
    // Bearbeiten die urspruengliche Fassung nicht ueberschreibt.
    startEditing(rule) {
      if (!this.canEditAutomations) return;
      if (!this.editing[rule.id]) {
        this.editSnapshot[rule.id] = JSON.parse(JSON.stringify(rule));
        this.loadEditLive(rule);
      }
      this.editing[rule.id] = true;
      this.expanded[rule.id] = true;
    },
    stopEditing(rule) {
      this.editing[rule.id] = false;
      const next = { ...this.editLive };
      delete next[rule.id];
      this.editLive = next;
    },

    // Vorbelegung der Live-Balken im Bearbeiten-Modus, nur fuer Bilanzbedingungen: der neueste
    // Rohwert der letzten fuenf Minuten, mit denselben Vorzeichen wie das Minidiagramm. Jeder
    // Fehler laesst den Balken bei "—", nie eine Ausnahme.
    async loadEditLive(rule) {
      const store = window.HistoryStore;
      const rollup = window.HistoryRollup;
      const values = {};
      if (store && rollup) {
        const now = Date.now();
        const from = now - EDIT_LIVE_WINDOW_MS;
        for (const [index, condition] of (rule.conditions || []).entries()) {
          const series = condition.type === 'balance_threshold' ? this.seriesForCondition(condition) : null;
          if (!series) continue;
          try {
            const raw = await store.readRange('raw', series, from, now);
            const newest = rollup.normalize(raw || [])
              .filter((row) => row.series === series && row.ts >= from && isNumber(row.avg))
              .sort((left, right) => right.ts - left.ts)[0];
            if (newest) values[index] = ruleSparkValue(condition.field, newest.avg);
          } catch (error) {
            // Ohne Vorbelegung bleibt der Balken bei "—".
          }
        }
      }
      this.editLive = { ...this.editLive, [rule.id]: values };
    },

    // Wert eines Balkens im Bearbeiten-Modus ohne Dienstmeldung: bei Bilanz die Vorbelegung,
    // bei Geraeten der aktuelle Wert der Entitaet, sofern er eine Zahl ist.
    editValueOf(rule, condition, index) {
      if (condition.type === 'balance_threshold') {
        const values = this.editLive[rule.id] || {};
        return isNumber(values[index]) ? values[index] : null;
      }
      const entity = this.entityForCondition(condition);
      if (!entity) return null;
      if (typeof entity.value === 'string' && entity.value.trim() === '') return null;
      if (typeof entity.value !== 'number' && typeof entity.value !== 'string') return null;
      const number = Number(entity.value);
      return Number.isFinite(number) ? number : null;
    },
    // Verwerfen setzt die Felder an Ort und Stelle zurueck, damit Alpine dieselbe Referenz behaelt.
    discardEditing(rule) {
      const snapshot = this.editSnapshot[rule.id];
      if (snapshot) {
        for (const key of Object.keys(rule)) delete rule[key];
        Object.assign(rule, JSON.parse(JSON.stringify(snapshot)));
      }
      this.stopEditing(rule);
    },
    // Collapsing closes the editor too.
    toggleExpanded(rule) {
      const collapsing = this.expanded[rule.id];
      this.expanded[rule.id] = !collapsing;
      if (collapsing) this.editing[rule.id] = false;
    },

    toggleScenarioExpanded(scenario) {
      const collapsing = this.scenarioExpanded[scenario.id];
      this.scenarioExpanded[scenario.id] = !collapsing;
      if (collapsing) this.scenarioEditing[scenario.id] = false;
      else this.loadScenarioChart(scenario);
    },

    setChartRange(scenario, range) {
      this.chartRange[scenario.id] = range;
      this.loadScenarioChart(scenario);
    },

    scenarioRange(id) {
      return this.chartRange[id] || DEFAULT_RANGE;
    },

    scenarioState(scenario) {
      const states = this.runtimeState && this.runtimeState.scenarios;
      return (states && states[scenario.id]) || null;
    },

    // Bericht einer Bedingungszeile der Start- (when) oder Endphase (until).
    scenarioConditionReport(scenario, block, index) {
      const state = this.scenarioState(scenario);
      const reports = state && state[block];
      return (Array.isArray(reports) && reports[index]) || null;
    },

    // Scope eines Szenario-Blocks fuer die gemeinsamen Zeilen-Editoren: der
    // Besitzer ist scenario[key] (als Getter, damit ein Moduswechsel greift),
    // block nennt den Bericht-Block (when, until) oder null bei Aktionen.
    scenarioRows(scenario, key, block) {
      const page = this;
      return {
        showCondTiles: false, showActTiles: false,
        rowsCanTest: false,
        get rowsOwner() { return scenario[key]; },
        rowsReport(index) { return block ? page.scenarioConditionReport(scenario, block, index) : null; },
      };
    },

    scenarioStatus(scenario) {
      return window.__automationScenario.scenarioStatus(scenario, this.scenarioState(scenario), this.online, this.nowTick / 1000);
    },

    // Symbol der Kachel: Wechselrichter bei Einspeisung, sonst das Symbol der ersten Startaktion.
    scenarioIcon(scenario) {
      const regulator = scenario.while && scenario.while.regulator;
      if (regulator) return regulator.direction === 'consumer' ? 'ico-flash' : 'ico-inverter';
      const first = ((scenario.on_start && scenario.on_start.actions) || [])[0];
      return first ? this.describeAction(first).icon : 'ico-power-on';
    },

    // Werte der Regler-Karte: Ziel, Toleranz, Grenzen und der aktuelle Stellwert.
    regulatorFigures(scenario) {
      const regulator = (scenario.while && scenario.while.regulator) || {};
      const output = regulator.output || {};
      const state = this.scenarioState(scenario);
      return {
        target: isNumber(regulator.target_w) ? regulator.target_w : 0,
        band: isNumber(regulator.deadband_w) ? regulator.deadband_w : DEFAULT_DEADBAND_W,
        min: isNumber(output.min) ? output.min : 0,
        max: isNumber(output.max) ? output.max : 0,
        output: this.online && state && isNumber(state.output) ? Math.round(state.output) : '—',
        // Verbraucher-Regler zeigen Stellwert und Verlauf in der Verbraucherfarbe.
        direction: regulator.direction === 'consumer' ? 'consumer' : 'producer',
      };
    },

    todayExportText() {
      return this.todayExportKWh === null ? '—' : window.I18n.formatNumber(this.todayExportKWh, 2);
    },

    // Die drei Phasen der Leiste mit Bezeichnung.
    // i18n-keys: automations.scenario.phase.name.start, automations.scenario.phase.name.while, automations.scenario.phase.name.end
    scenarioPhases(scenario) {
      const names = { start: 'automations.scenario.phase.name.start', while: 'automations.scenario.phase.name.while', end: 'automations.scenario.phase.name.end' };
      return window.__automationScenario
        .phaseSummary(scenario, (condition) => this.describeCondition(condition), (action) => this.describeAction(action))
        .map((row) => ({ ...row, label: t(names[row.phase]) }));
    },

    // Index der aktiven Phase in scenarioPhases, -1 wenn keine aktiv ist.
    activePhaseIndex(scenario) {
      if (!this.online) return -1;
      const phase = window.__automationScenario.activePhase(this.scenarioState(scenario), this.nowTick / 1000);
      return { start: 0, while: 1, end: 2 }[phase] ?? -1;
    },

    // Balken des Startfortschritts, nur solange die Karte wartet oder bereit ist.
    scenarioProgress(scenario) {
      if (!this.online) return null;
      const key = this.scenarioStatus(scenario).key;
      if (key !== 'waiting' && key !== 'ready') return null;
      const progress = window.__automationScenario.startProgress(scenario, this.scenarioState(scenario));
      return progress ? { percent: Math.round(progress.fraction * 100), label: progress.label } : null;
    },

    // Liest Rohwerte und Minutenwerte beider Serien aus dem Verlauf (IndexedDB),
    // fuellt die Luecken der Rohstufe mit Minutenwerten und duennt auf
    // CHART_MAX_POINTS aus. Jeder Fehler ergibt leere Serien, nie eine Ausnahme.
    async loadScenarioChart(scenario) {
      const id = scenario.id;
      const range = this.scenarioRange(id);
      this.chartLoadedAt[id] = Date.now();
      const store = window.HistoryStore;
      const rollup = window.HistoryRollup;
      const chart = window.__automationChart;
      let points = { grid: [], output: [] };
      if (store && rollup && chart) {
        try {
          const bounds = chart.rangeBounds(range, Date.now());
          const fromMs = bounds.from * 1000;
          const toMs = bounds.to * 1000;
          const readSeries = async (series) => {
            const raw = await store.readRange('raw', series, fromMs, toMs);
            const minute = await store.readRange('1m', series, fromMs, toMs);
            const { rows } = rollup.fillRawGaps(rollup.normalize(raw || []), rollup.normalize(minute || []), fromMs, toMs);
            const own = rows.filter((row) => row.series === series).sort((left, right) => left.ts - right.ts);
            // Der Chart arbeitet in Sekunden, der Verlauf speichert Millisekunden.
            return rollup.thin(own, CHART_MAX_POINTS).map((row) => ({ ts: row.ts / 1000, value: row.avg }));
          };
          points = { grid: await readSeries(GRID_SERIES), output: await readSeries(outputSeriesName(id)) };
        } catch (error) {
          points = { grid: [], output: [] };
        }
      }
      // Wechselt der Bereich waehrend des Lesens, gehoert das Ergebnis nicht mehr.
      if (this.scenarioRange(id) === range) this.chartPoints[id] = points;
    },

    // Haengt je Zustandsupdate einen Punkt an, mit Zahl in net und output.
    // Punkte aelter als 30 min fallen weg, es bleiben hoechstens LIVE_MAX_POINTS.
    recordLivePoints(document) {
      const nowSec = Date.now() / 1000;
      const cutoff = nowSec - LIVE_WINDOW_S;
      Object.entries(document.scenarios || {}).forEach(([id, state]) => {
        const point = { ts: nowSec };
        if (state && isNumber(state.net)) point.grid = state.net;
        if (state && isNumber(state.output)) point.output = state.output;
        const kept = (this.livePoints[id] || []).filter((entry) => entry.ts >= cutoff);
        if (point.grid !== undefined || point.output !== undefined) kept.push(point);
        this.livePoints[id] = kept.slice(-LIVE_MAX_POINTS);
      });
    },

    // Gelesene Punkte, danach die Live-Punkte, die juenger sind als der letzte gelesene.
    chartSeries(id, key) {
      const read = (this.chartPoints[id] && this.chartPoints[id][key]) || [];
      const lastRead = read.length ? read[read.length - 1].ts : -Infinity;
      const live = (this.livePoints[id] || [])
        .filter((entry) => isNumber(entry[key]) && entry.ts > lastRead)
        .map((entry) => ({ ts: entry.ts, value: entry[key] }));
      return [...read, ...live];
    },

    chartFor(scenario) {
      const chart = window.__automationChart;
      const regulator = (scenario.while && scenario.while.regulator) || {};
      const bounds = chart.rangeBounds(this.scenarioRange(scenario.id), this.nowTick);
      return chart.scenarioChart({
        grid: this.chartSeries(scenario.id, 'grid'),
        output: this.chartSeries(scenario.id, 'output'),
        target: isNumber(regulator.target_w) ? regulator.target_w : 0,
        deadband: isNumber(regulator.deadband_w) ? regulator.deadband_w : DEFAULT_DEADBAND_W,
        events: this.liveHistory[scenario.id] || [],
        from: bounds.from,
        to: bounds.to,
        width: CHART_WIDTH,
        height: CHART_HEIGHT,
      });
    },

    // Netz jetzt: der Zustand, sonst der letzte Netzpunkt, wenn er juenger als 2 min ist.
    gridNowText(scenario) {
      const net = this.gridNetNow(scenario);
      return net === null ? '—' : signedW(net);
    },

    // Netz als Zahl in W oder null, gleiche Quelle wie gridNowText.
    gridNetNow(scenario) {
      if (!this.online) return null;
      const state = this.scenarioState(scenario);
      if (state && isNumber(state.net)) return state.net;
      const grid = this.chartSeries(scenario.id, 'grid');
      const last = grid[grid.length - 1];
      if (last && this.nowTick / 1000 - last.ts < GRID_NOW_MAX_AGE_S) return last.value;
      return null;
    },

    // Schalter in der Kopfleiste. Beim Einschalten laden alle Regler-Szenarien
    // ihr Diagramm, auch die zugeklappten, damit die Minidiagramme Daten haben.
    setShowHistory(on) {
      this.showHistory = !!on;
      try {
        window.localStorage.setItem(SHOW_HISTORY_KEY, on ? '1' : '0');
      } catch (error) {
        // ohne Speicher bleibt der Schalter bis zum Neuladen erhalten
      }
      if (!on) return Promise.resolve();
      const scenarios = (this.document && this.document.scenarios) || [];
      const regulators = scenarios.filter((scenario) => scenario.while && scenario.while.mode === 'regulate');
      const rules = (this.document && this.document.rules) || [];
      const sparks = rules.filter((rule) => this.ruleSeries(rule) !== null).map((rule) => this.loadRuleSpark(rule));
      return Promise.all([...regulators.map((scenario) => this.loadScenarioChart(scenario)), ...sparks]);
    },

    // Minidiagramm der zugeklappten Regler-Zeile: Netzverlauf der letzten 30 min mit Toleranzband.
    sparklineFor(scenario) {
      const regulator = this.regulatorOf(scenario);
      const bounds = window.__automationChart.rangeBounds('30m', this.nowTick);
      return window.__automationChart.sparkline({
        points: this.chartSeries(scenario.id, 'grid'),
        target: isNumber(regulator.target_w) ? regulator.target_w : 0,
        deadband: isNumber(regulator.deadband_w) ? regulator.deadband_w : DEFAULT_DEADBAND_W,
        from: bounds.from,
        to: bounds.to,
        width: SPARK_WIDTH,
        height: SPARK_HEIGHT,
      });
    },

    // Erste Bilanzbedingung der Regel, sonst null.
    ruleSparkCondition(rule) {
      return (rule.conditions || []).find((condition) => condition.type === 'balance_threshold') || null;
    },

    // Serie des Verlaufs fuer das Feld der ersten Bilanzbedingung, sonst null.
    // Eigene Kategorien heissen role:custom:<basis>:<id>, die Basis kommt aus den Kategorien.
    ruleSeries(rule) {
      return this.seriesForCondition(this.ruleSparkCondition(rule));
    },

    // Serie des Verlaufs fuer das Feld einer Bilanzbedingung, sonst null.
    seriesForCondition(condition) {
      if (!condition || typeof condition.field !== 'string') return null;
      const roles = new Map([
        ['grid_import', 'role:grid'], ['grid_export', 'role:grid'], ['pv', 'role:pv'],
        ['load_total', 'role:load'], ['wallbox', 'role:wallbox'], ['heat_pump', 'role:heat_pump'],
        ['battery_soc', 'role:battery_soc'], ['battery_charge', 'role:battery'], ['battery_discharge', 'role:battery'],
      ]);
      if (roles.has(condition.field)) return roles.get(condition.field);
      if (condition.field.startsWith('custom:')) {
        const id = condition.field.slice('custom:'.length);
        const category = this.categories && this.categories[id];
        return category && category.base ? `role:custom:${category.base}:${id}` : null;
      }
      return null;
    },

    // Liest 30 min Verlauf der Serie der Regel (Rohwerte und Minutenwerte), wie loadScenarioChart.
    // Jeder Fehler ergibt keine Punkte, nie eine Ausnahme.
    async loadRuleSpark(rule) {
      const series = this.ruleSeries(rule);
      const field = (this.ruleSparkCondition(rule) || {}).field;
      const store = window.HistoryStore;
      const rollup = window.HistoryRollup;
      const chart = window.__automationChart;
      let points = [];
      if (series && store && rollup && chart) {
        try {
          const bounds = chart.rangeBounds('30m', Date.now());
          const fromMs = bounds.from * 1000;
          const toMs = bounds.to * 1000;
          const raw = await store.readRange('raw', series, fromMs, toMs);
          const minute = await store.readRange('1m', series, fromMs, toMs);
          const { rows } = rollup.fillRawGaps(rollup.normalize(raw || []), rollup.normalize(minute || []), fromMs, toMs);
          const own = rows.filter((row) => row.series === series).sort((left, right) => left.ts - right.ts);
          points = rollup.thin(own, CHART_MAX_POINTS).map((row) => ({ ts: row.ts / 1000, value: ruleSparkValue(field, row.avg) }));
        } catch (error) {
          points = [];
        }
      }
      this.ruleSparkPoints[rule.id] = points;
    },

    // Minidiagramm der Regel: die Schwelle als Linie, ohne Toleranzband.
    ruleSparkFor(rule) {
      const condition = this.ruleSparkCondition(rule) || {};
      const index = (rule.conditions || []).indexOf(condition);
      const report = index < 0 ? null : this.conditionReport(rule, index);
      const threshold = window.__automationsView.shownValue(condition, 'threshold', this.learnedContext(report));
      const bounds = window.__automationChart.rangeBounds('30m', this.nowTick);
      return window.__automationChart.sparkline({
        points: this.ruleSparkPoints[rule.id] || [],
        target: isNumber(threshold) ? threshold : 0,
        deadband: 0,
        from: bounds.from,
        to: bounds.to,
        width: SPARK_WIDTH,
        height: 30,
      });
    },

    // Kopfzeile des Editors: Status der Regel, dazu die letzte Auslösung, wenn es eine gibt.
    ruleEditStatus(rule) {
      const status = this.gateVerdict(rule).label;
      const marks = this.ruleTriggers(rule).marks;
      if (!marks.length) return status;
      return t('automations.rule.edit.status_last', { status, time: marks[0].label });
    },

    // Kurzstatus der Regel fuer die Listenzeile: erfuellt, wartet, Sperrzeit,
    // nicht erfuellt, Fehler oder aus. Aus gilt vor allem anderen.
    ruleShortStatus(rule) {
      if (!rule.enabled) return { tone: 'disabled', label: t('automations.gate.short.disabled') };
      const verdict = this.gateVerdict(rule);
      const keys = { ok: 'automations.gate.short.ok', wait: 'automations.gate.short.wait', info: 'automations.gate.short.info', off: 'automations.gate.short.off', bad: 'automations.gate.short.bad' };
      return { tone: verdict.tone, label: t(keys[verdict.tone] || 'automations.gate.short.off') };
    },

    // Vorschau des Toleranzbands fuer das Regler-Formular.
    bandPreviewFor(scenario) {
      const regulator = this.regulatorOf(scenario);
      return window.__automationChart.bandPreview({
        target: isNumber(regulator.target_w) ? regulator.target_w : 0,
        deadband: isNumber(regulator.deadband_w) ? regulator.deadband_w : DEFAULT_DEADBAND_W,
        net: this.gridNetNow(scenario),
      });
    },

    // Tagesexport aus den Tagesstatistik. Ein Fehler laesst den alten Wert stehen.
    async refreshTodayExport() {
      try {
        const stats = await requestJSON('/api/v1/energy/stats?period=day');
        const kwh = stats && stats.total && stats.total.kwh && stats.total.kwh.grid_export;
        if (isNumber(kwh)) this.todayExportKWh = kwh;
      } catch (error) {
        // voruebergehender Fehler, der naechste Takt versucht es erneut
      }
    },

    // Takt des Sekundentimers: aufgeklappte Karten alle 60 s neu laden, der
    // Tagesexport alle 5 min, nur bei sichtbarer Seite und mit mindestens einem Regler.
    scenarioTick() {
      this.syncCatalogRefresh();
      if (document.visibilityState !== 'visible') return;
      const nowMs = Date.now();
      const scenarios = this.document.scenarios || [];
      scenarios.forEach((scenario) => {
        if (this.scenarioExpanded[scenario.id] && nowMs - (this.chartLoadedAt[scenario.id] || 0) >= CHART_REFRESH_MS) {
          this.loadScenarioChart(scenario);
        }
      });
      const hasRegulator = scenarios.some((scenario) => scenario.while && scenario.while.mode === 'regulate');
      if (hasRegulator && nowMs - this.todayExportAt >= EXPORT_REFRESH_MS) {
        this.todayExportAt = nowMs;
        this.refreshTodayExport();
      }
    },

    // Zaehlt, was beim naechsten Speichern anders ist: neue, geaenderte und
    // geloeschte Regeln und Szenarien sowie ein Eintrag fuer die Einstellungen.
    unsavedCount() {
      if (!this.savedDocument) return 0;
      const saved = this.savedDocument;
      const countEntries = (kind) => {
        const current = this.document[kind] || [];
        const before = saved[kind] || [];
        const changed = current.filter((entry) => {
          const old = before.find((candidate) => candidate.id === entry.id);
          return !old || JSON.stringify(old) !== JSON.stringify(entry);
        }).length;
        const removed = before.filter((entry) => !current.some((candidate) => candidate.id === entry.id)).length;
        return changed + removed;
      };
      const settingsChanged = JSON.stringify(saved.settings) !== JSON.stringify(this.document.settings) ? 1 : 0;
      return countEntries('rules') + countEntries('scenarios') + settingsChanged;
    },

    canAddRule() { return (this.document.rules || []).length < RULE_LIMIT; },
    canAddScenario() { return (this.document.scenarios || []).length < SCENARIO_LIMIT; },

    // Die Device Map verweist auf eine Regel: aufklappen, zur Regel scrollen
    // und sie kurz hervorheben.
    // Zeigt die Regel im Reiter Regeln, ein Szenario aufgeklappt im Reiter Szenarien.
    focusRule(ruleId) {
      window.__automationFocusRequest__ = null;
      if (!ruleId) return;
      const doc = this.document || {};
      if ((doc.scenarios || []).some((scenario) => scenario.id === ruleId)) {
        this.view = 'scenarios';
        this.scenarioExpanded[ruleId] = true;
        const show = () => {
          const node = document.querySelector(`[data-scenario-id="${CSS.escape(ruleId)}"]`);
          if (node) node.scrollIntoView({behavior: window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth', block: 'start'});
        };
        if (this.$nextTick) this.$nextTick(show); else show();
        return;
      }
      if ((doc.rules || []).some((rule) => rule.id === ruleId)) this.view = 'rules';
      this.expanded[ruleId] = true;
      this.flashRule = ruleId;
      setTimeout(() => { if (this.flashRule === ruleId) this.flashRule = ''; }, 1600);
      const scroll = () => {
        const node = document.querySelector(`[data-rule-id="${CSS.escape(ruleId)}"]`);
        if (node) node.scrollIntoView({behavior: window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth', block: 'start'});
      };
      if (this.$nextTick) this.$nextTick(scroll); else scroll();
    },

    testState(rule, index) {
      const preview = this.actionPreview(rule, index);
      const base = window.__automationsView.canTest({
        online: this.online, dirty: this.isDirty(rule), hasRole: this.hasAutomationsRole,
      });
      if (!base.allowed) return base;
      if (preview.blocked) {
        return { allowed: true, reason: t('automations.test.blocked_action') };
      }
      return base;
    },

    confirmTest(rule, index) {
      const action = rule.actions[index];
      if (!action || action.type !== 'publish') return { required: false, question: '' };
      const preview = this.actionPreview(rule, index);
      return {
        required: true,
        question: t('automations.test.confirm', { action: preview.text }),
      };
    },

    async awaitTestResult(ruleId, actionIndex, sentAt, options = {}) {
      const timeoutMs = options.timeoutMs || SERVICE_TEST_TIMEOUT_MS;
      const pollMs = options.pollMs || SERVICE_TEST_POLL_MS;
      const deadline = Date.now() + timeoutMs;
      // Das Ergebnis-Topic ist retained. Ein Ergebnis zaehlt nur, wenn es
      // juenger ist als die eigene Anfrage - sonst wuerde das letzte Ergebnis
      // vom Vortag als Antwort durchgehen.
      // Das volle Dokument mit rule_id/action_index/at liefert seit der eigenen
      // Route /api/v1/automation/test-result. Die Geraeteliste enthaelt es nicht
      // mehr, sobald der Nutzer kein view_device_analysis hat.
      const sentAtSeconds = sentAt / 1000;
      while (Date.now() < deadline) {
        try {
          const result = await requestJSON('/api/v1/automation/test-result');
          if (result && result.rule_id === ruleId && result.action_index === actionIndex && result.at >= sentAtSeconds) {
            return result;
          }
        } catch (error) {
          // voruebergehender Fehler - beim naechsten Durchlauf erneut versuchen
        }
        await new Promise((resolve) => setTimeout(resolve, pollMs));
        await this.refreshFromRegistry();
      }
      return null;
    },

    async testAction(rule, index, options = {}) {
      const permission = this.testState(rule, index);
      if (!permission.allowed) return;
      if (!options.skipConfirm) {
        const question = this.confirmTest(rule, index);
        if (question.required) {
          const confirmed = await this.$store.modal.confirm({
            title: question.question,
            confirmLabel: t('automations.test.trigger'),
          });
          if (!confirmed) return;
        }
      }
      const sentAt = Date.now();
      try {
        await requestJSON('/api/v1/automations/test', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': this.csrfToken }, // i18n-ignore
          body: JSON.stringify({ rule_id: rule.id, action_index: index }),
        });
      } catch (error) {
        this.notify(t('automations.test.failed', { reason: error.message }), 'critical');
        return;
      }
      const result = await this.awaitTestResult(rule.id, index, sentAt, options);
      if (!result) {
        this.notify(t('automations.test.no_response'), 'warning');
        return;
      }
      if (result.status === 'published') {
        this.notify(t('automations.test.published', { topic: result.topic, payload: result.payload }), 'info');
      } else if (result.status === 'blocked') {
        this.notify(t('automations.test.blocked', { reason: result.reason }), 'warning');
      } else {
        this.notify(t('automations.test.error', { reason: result.reason }), 'critical');
      }
    },

    async testRule(rule) {
      const results = [];
      for (let i = 0; i < (rule.actions || []).length; i++) {
        results.push(await this.testAction(rule, i));
      }
      return results;
    },

    notify(message, severity) {
      this.$store.toasts.push(message, severity);
    },

    addRule() {
      if (!this.canAddRule()) {
        this.notify(t('automations.limit.rules', { max: RULE_LIMIT }), 'warning');
        return;
      }
      const id = `regel_${Date.now()}`;
      this.insertEntry('rule', { id, name: t('automations.new_rule'), enabled: true, history_enabled: true, cooldown_seconds: 60, conditions: [], actions: [] });
    },

    addScenario() {
      if (!this.canAddScenario()) {
        this.notify(t('automations.limit.scenarios', { max: SCENARIO_LIMIT }), 'warning');
        return;
      }
      const id = `szenario_${Date.now()}`;
      this.insertEntry('scenario', window.__automationScenario.emptyScenario(id, t('automations.new_scenario')));
    },

    // Vorlagen-Assistent: Zustand, Schrittfolge und Anlegen. Das Markup folgt
    // in den Teilauftraegen 5b/5c.
    async openAssistant() {
      const active = document.activeElement;
      this.assistantOpener = active && active !== document.body ? active : document.querySelector('.auto-assist-open');
      const [, energy] = await Promise.all([
        this.loadDeviceCatalog(),
        requestJSON('/api/v1/energy').catch(() => null),
      ]);
      const snapshot = energy || { values: {}, entities: [] };
      // Ketten koennen nach dem Laden der Seite dazukommen, etwa direkt nach
      // dem Start des Dashboards. Der Assistent und die Editor-Karten sollen
      // dieselbe Liste sehen.
      if (energy && Array.isArray(energy.chains)) this.chains = energy.chains;
      this.assistant = {
        ...assistantIdle(),
        open: true,
        context: {
          ...window.__automationWizard.buildContext({ devices: this.devices, snapshot, document: this.document }),
          learned: this.learnedMap(),
        },
      };
      const dialog = this.$refs.assistantDialog;
      // Waehrend einer Tour ohne Modalitaet: ein modaler Dialog sperrt die Leiste der Tour.
      if (dialog && typeof dialog.showModal === 'function' && !dialog.open) {
        if (window.Alpine.store('onboarding')?.active) dialog.show(); else dialog.showModal();
      }
      this.attachAssistantSheet();
      const search = this.$refs.assistantSearch;
      if (search && typeof search.focus === 'function') search.focus();
    },

    // Schliesst den Dialog (Escape, Klick daneben, Schliessen-Knopf) und verwirft
    // den Entwurf. Angelegt wird nur in assistantCreate().
    closeAssistant() {
      const dialog = this.$refs.assistantDialog;
      this.detachAssistantSheet();
      const opener = this.assistantOpener;
      this.assistantOpener = null;
      const finish = () => {
        if (dialog && typeof dialog.close === 'function' && dialog.open) dialog.close();
        this.destroyAssistantBand();
        this.destroyAssistantScale();
        this.assistant = assistantIdle();
        if (opener && typeof opener.focus === 'function') opener.focus();
      };
      const slides = typeof window.matchMedia === 'function'
        && window.matchMedia('(max-width: 899.98px) and (prefers-reduced-motion: no-preference)').matches;
      if (dialog && dialog.open && slides) {
        // Auf dem Telefon faehrt das Blatt nach unten weg, dann schliesst der Dialog.
        let done = false;
        const once = () => {
          if (done) return;
          done = true;
          dialog.classList.remove('is-closing');
          finish();
        };
        dialog.style.transform = '';
        dialog.classList.add('is-closing');
        dialog.addEventListener('animationend', (event) => { if (event.target === dialog) once(); }, { once: true });
        setTimeout(once, 480);
        return;
      }
      finish();
    },

    // Blatt unter 900 px: der Griff folgt dem Finger und schliesst, sonst federt es zurueck.
    attachAssistantSheet() {
      this.detachAssistantSheet();
      const dialog = this.$refs.assistantDialog;
      const grab = this.$refs.assistantGrab;
      const sheet = window.__automationSheet;
      const phone = typeof window.matchMedia === 'function' && window.matchMedia('(max-width: 899.98px)').matches;
      if (!sheet || !dialog || !grab || !phone) return;
      this.assistantDetach = sheet.attach(grab, dialog, { onClose: () => this.closeAssistant() });
    },

    detachAssistantSheet() {
      if (typeof this.assistantDetach === 'function') this.assistantDetach();
      this.assistantDetach = null;
    },

    assistantTemplate() {
      const id = this.assistant.templateId;
      if (!id) return null;
      return assistantTemplateList().find((template) => template.id === id) || null;
    },

    // Suchtreffer fuer Galerie: passt zu den Geraeten, und die uebrigen mit Grund.
    assistantTemplates() {
      const { query, category, context } = this.assistant;
      if (!context) return { fitting: [], others: [] };
      return window.__automationWizard.searchTemplates(assistantTemplateList(), { query, category }, context);
    },

    // Geraete fuer einen device-Schritt, mit Sperre und Grund aus dem Kontext.
    assistantDevices(step) {
      if (!step || !this.assistant.context) return [];
      return window.__automationWizard.devicesForStep(step, this.assistant.context, this.assistant.answers);
    },

    startTemplate(id) {
      const template = assistantTemplateList().find((item) => item.id === id);
      if (!template || !this.assistant.context) return;
      this.assistant.templateId = id;
      this.assistant.answers = window.__automationWizard.defaultAnswers(template, this.assistant.context);
      this.assistant.name = t(`automations.templates.${id}.title`);
      this.assistant.index = 0;
      this.assistant.effects = {};
      this.assistant.band = { tolOn: false, errors: null };
      this.refreshEffect(this.assistantStep());
    },

    // Oeffnet den Assistenten auf einer Vorlage mit Vorbelegung (Lernvorschlag). Die
    // Standardantworten bleiben, die Vorbelegung ueberschreibt sie. Unbekannte oder
    // falsch geformte Vorbelegung oeffnet die Galerie ohne Vorbelegung. Vorbelegte
    // Geraete, die es nicht gibt oder die gesperrt sind, werden leer. Danach springt
    // der Assistent zum ersten unvollstaendigen Schritt, sonst zur Zusammenfassung.
    // origin (optional) ist { suggestion, kind, replaceId? } des Vorschlags. assistantCreate
    // setzt daraus learned_from an den angelegten Eintrag.
    async openAssistantWith(templateId, prefill, origin = null) {
      await this.openAssistant();
      const mapped = prefillToAnswers(templateId, prefill);
      if (!mapped || !assistantTemplateList().some((item) => item.id === templateId) || !this.assistant.context) {
        // Ohne Vorlage gibt es keinen Ursprung. Sonst bekaeme eine spaeter von Hand gewaehlte Vorlage learned_from.
        this.assistant.origin = null;
        return;
      }
      this.assistant.origin = origin && origin.suggestion ? origin : null;
      this.startTemplate(templateId);
      const answers = { ...this.assistant.answers };
      for (const [key, value] of Object.entries(mapped)) {
        const merge = value && typeof value === 'object' && !Array.isArray(value) && answers[key] && typeof answers[key] === 'object';
        answers[key] = merge ? { ...answers[key], ...value } : value;
      }
      this.assistant.answers = answers;
      for (const step of this.assistantSteps()) {
        if (step.type !== 'device') continue;
        const options = this.assistantDevices(step).filter((item) => !item.disabled);
        if (options.some((item) => item.id === answers[step.id])) continue;
        // Der Erkenner nennt oft nur die Geraete-Id. Dann gilt der erste nutzbare Eintrag des Geraets.
        const byDevice = options.find((item) => item.deviceId !== undefined && item.deviceId === answers[step.id]);
        answers[step.id] = byDevice ? byDevice.id : '';
      }
      const steps = this.assistantSteps();
      const open = steps.findIndex((step) => !window.__automationWizard.stepComplete(step, answers[step.id]));
      this.assistant.index = open < 0 ? steps.length - 1 : open;
      this.refreshEffect(this.assistantStep());
    },

    // Leere Regel oder leeres Szenario: wie addRule/addScenario, der Dialog schliesst
    // nur, wenn wirklich angelegt wurde.
    startBlank(kind) {
      const full = kind === 'scenario' ? !this.canAddScenario() : !this.canAddRule();
      if (kind === 'scenario') this.addScenario();
      else this.addRule();
      if (!full) this.closeAssistant();
    },

    // Sichtbare Schritte samt Zusammenfassung; leer ohne gewaehlte Vorlage.
    assistantSteps() {
      const template = this.assistantTemplate();
      if (!template) return [];
      return window.__automationWizard.visibleSteps(template, this.assistant.answers, this.assistant.context);
    },

    assistantStep() {
      return this.assistantSteps()[this.assistant.index] || null;
    },

    assistantCanAdvance() {
      const step = this.assistantStep();
      if (!step) return false;
      return window.__automationWizard.stepComplete(step, this.assistant.answers[step.id]);
    },

    assistantNext() {
      if (!this.assistantCanAdvance()) return;
      if (this.assistant.index >= this.assistantSteps().length - 1) return;
      this.assistant.index += 1;
      this.refreshEffect(this.assistantStep());
    },

    // Aus dem ersten Schritt zurueck in die Galerie, sonst einen Schritt zurueck.
    assistantBack() {
      if (!this.assistant.templateId) return;
      if (this.assistant.index === 0) {
        this.destroyAssistantBand();
        this.destroyAssistantScale();
        this.assistant = { ...this.assistant, templateId: '', answers: {}, name: '', effects: {}, band: { tolOn: false, errors: null } };
        return;
      }
      this.assistant.index -= 1;
      this.refreshEffect(this.assistantStep());
    },

    // Springt zu einem Schritt, per ID oder mit dem Schritt selbst (Knopf "aendern").
    assistantGoTo(step) {
      const stepId = typeof step === 'string' ? step : (step && step.id);
      const index = this.assistantSteps().findIndex((item) => item.id === stepId);
      if (index < 0) return;
      this.assistant.index = index;
      this.refreshEffect(this.assistantStep());
    },

    // Wirkung eines Voreinstellungswerts aus den Vortagsdaten; eine inzwischen
    // geaenderte Antwort ueberschreibt den Text nicht.
    async refreshEffect(step) {
      // Jede Wahl legt die Skala neu an, damit sie Grenzen und Wert des Schritts zeigt.
      if (step && step.scale) this.$nextTick(() => this.mountAssistantScale());
      if (!step || step.type !== 'presets' || !step.effect) return;
      if (step.effect === 'band') {
        await this.loadBandErrors();
        return;
      }
      if (step.effect === 'surplus') {
        await this.loadSurplus();
        return;
      }
      if (step.effect === 'price') return;
      const value = this.assistant.answers[step.id];
      const text = await window.__automationWizard.presetEffect(step, value, this.assistant.context, window.HistoryStore);
      if (this.assistant.open && this.assistant.answers[step.id] === value) {
        this.assistant.effects[step.id] = text;
      }
    },

    // Gestrige Minutenwerte fuer das Zielband, einmal je Assistent. Ein Fehler ergibt keine Daten.
    async loadBandErrors() {
      const { band } = this.assistant;
      if (!band || band.errors !== null) return;
      let errors = [];
      try {
        const [from, to] = window.__automationWizard.yesterdayRange();
        const rows = await window.HistoryStore.readRange('1m', 'role:grid', from, to);
        errors = window.__automationBand.errorsFromRows(rows);
      } catch (error) {
        errors = [];
      }
      band.errors = errors;
      if (bandHandle) bandHandle.redraw();
    },

    // Gestrige Viertelstunden des Überschusses für die Vorschau, einmal je Assistent.
    // Ohne Daten bleibt die Reihe leer, dann zeigt die Vorschau nichts.
    async loadSurplus() {
      if (!this.assistant.open || this.assistant.surplus !== null) return;
      let series = [];
      try {
        const [from, to] = window.__automationWizard.yesterdayRange();
        const rows = await window.HistoryStore.readRange('1m', 'role:grid', from, to);
        series = window.__automationWizard.quarterSurplus(rows);
      } catch (error) {
        series = [];
      }
      if (this.assistant.open) this.assistant.surplus = series;
    },

    // Vorschau des Startwerts: Kurve und Schwelle aus den Antworten, '' ohne Daten.
    assistantSurplusMarkup() {
      const step = this.assistantStep();
      if (!step || step.effect !== 'surplus' || !Array.isArray(this.assistant.surplus)) return '';
      const wizard = window.__automationWizard;
      const threshold = this.assistant.answers[step.id];
      return wizard.surplusMarkup(this.assistant.surplus, threshold, {
        start: t('automations.assistant.surplus.start_at', { value: window.I18n.formatNumber(threshold) }),
        aria: t('automations.assistant.surplus.aria'),
        text: wizard.surplusText(this.assistant.surplus, threshold),
      });
    },

    // Abzeichen und Text einer Kachel, je nach Gerätekontext der Antworten.
    assistantBadge(step, option) {
      return window.__automationWizard.optionBadge(option, this.assistant.context, this.assistant.answers);
    },

    assistantTileText(step, option) {
      const field = window.__automationWizard.optionTextField(option, this.assistant.context, this.assistant.answers);
      return this.assistantOptionText(step, option, field);
    },

    // Zieht das Band neu: Ziel und Toleranz aus den Antworten, Toleranz ohne Schalter 20 W.
    assistantBandSync() {
      if (!bandHandle || !bandState) return;
      const { answers, band } = this.assistant;
      bandState.target = answers.target;
      bandState.tol = band.tolOn ? answers.tolerance : 20;
      bandHandle.redraw();
    },

    // Hinweis unter dem Schritt, etwa der Ladehinweis; '' wenn der Schritt keinen hat.
    assistantStepHint() {
      const step = this.assistantStep();
      if (!step || typeof step.hint !== 'function') return '';
      return step.hint(this.assistant.answers, this.assistant.context) || '';
    },

    // Aktueller Preis des gewaehlten Messwerts in ct/kWh, null ohne Wert.
    assistantPriceNow() {
      const prices = (this.assistant.context && this.assistant.context.prices) || [];
      const entry = prices.find((item) => item.id === this.assistant.answers.price);
      const value = entry && entry.entity ? entry.entity.value : undefined;
      if (value === undefined || value === null || value === '') return null;
      const number = Number(value);
      if (!Number.isFinite(number)) return null;
      return window.__automationWizard.priceToCt(number, entry.entity.unit_of_measurement);
    },

    // Aktueller Preis des gewaehlten Messwerts in ct/kWh, null ohne Wert.
    assistantPriceNow() {
      const prices = (this.assistant.context && this.assistant.context.prices) || [];
      const entry = prices.find((item) => item.id === this.assistant.answers.price);
      const value = entry && entry.entity ? entry.entity.value : undefined;
      if (value === undefined || value === null || value === '') return null;
      const number = Number(value);
      if (!Number.isFinite(number)) return null;
      return window.__automationWizard.priceToCt(number, entry.entity.unit_of_measurement);
    },

    // Überschuss jetzt in W aus dem Assistenten-Kontext, null ohne Netzwert.
    assistantSurplusNow() {
      return window.__automationWizard.surplusNow(this.assistant.context);
    },

    // Satz unter der Skala: Jetzt-Preis oder Jetzt-Überschuss gegen die Schwelle, '' sonst.
    assistantScaleText() {
      const step = this.assistantStep();
      if (!step || !step.scale) return '';
      const thr = this.assistant.answers[step.id];
      if (step.effect === 'price') return window.__automationWizard.priceNowText(this.assistantPriceNow(), thr);
      if (step.effect === 'surplus') return window.__automationWizard.surplusNowText(this.assistantSurplusNow(), thr);
      return '';
    },

    // Istwert der Markierung auf der Skala: Preis bei Tarif, Überschuss bei Leistung, sonst null.
    assistantScaleNow() {
      const step = this.assistantStep();
      if (!step || !step.scale) return null;
      if (step.effect === 'price') return this.assistantPriceNow();
      if (step.effect === 'surplus' || step.effect === 'starts') return this.assistantSurplusNow();
      return null;
    },

    // Legt die Skala des Schritts in den SVG-Knoten. Eine vorherige Skala wird vorher aufgeloest.
    mountAssistantScale() {
      this.destroyAssistantScale();
      const svg = this.$refs.assistScale;
      const step = this.assistantStep();
      if (!svg || !step || !step.scale || !window.__automationBand) return;
      const page = this;
      const { scale } = step;
      const fmt = (value) => window.I18n.formatNumber(value, scale.step < 1 ? 1 : 0);
      // Der Tarif behält seine Katalogtexte ("unter 15 ct", "15 ct pro kWh"), sonst Zahl und Einheit.
      const tariff = step.effect === 'price';
      const plain = (value) => `${fmt(value)} ${scale.unit}`;
      scaleState = { thr: this.assistant.answers[step.id] };
      scaleHandle = window.__automationBand.mountScale(svg, {
        state: scaleState,
        min: scale.min,
        max: scale.max,
        step: scale.step,
        ticks: scale.ticks,
        grow: scale.grow,
        fill: scale.fill,
        presets: step.options.map((option) => option.id),
        now: () => page.assistantScaleNow(),
        tickLabel: fmt,
        labels: {
          threshold: tariff ? (value) => t('automations.assistant.price.threshold', { value: fmt(value) }) : plain,
          valueText: tariff ? (value) => t('automations.assistant.price.value_text', { value: fmt(value) }) : plain,
        },
        onChange: (state) => { page.assistant.answers[step.id] = state.thr; },
      });
    },

    destroyAssistantScale() {
      if (scaleHandle) scaleHandle.destroy();
      scaleHandle = null;
      scaleState = null;
    },

    // Legt das Band in den SVG-Knoten des Schritts. Ein vorheriges Band wird vorher aufgeloest.
    mountAssistantBand() {
      this.destroyAssistantBand();
      const svg = this.$refs.assistBand;
      if (!svg || !window.__automationBand) return;
      const page = this;
      const { answers, band } = this.assistant;
      bandState = { target: answers.target, tol: band.tolOn ? answers.tolerance : 20 };
      bandHandle = window.__automationBand.mountBand(svg, {
        state: bandState,
        tolEditable: () => page.assistant.band.tolOn,
        errors: () => (page.assistant.band.errors || []),
        labels: {
          feedIn: t('automations.assistant.band.feed_in'),
          import: t('automations.assistant.band.import'),
          axis: t('automations.assistant.band.axis'),
          axisShort: t('automations.assistant.band.axis_short'),
          target: (value) => t('automations.assistant.band.target', { value: bandSigned(value) }),
          targetTol: (value, tol) => t('automations.assistant.band.target_tol', { value: bandSigned(value), tol }),
          valueText: (value, tol) => (page.assistant.band.tolOn
            ? t('automations.assistant.band.target_tol', { value: bandSigned(value), tol })
            : t('automations.assistant.band.target', { value: bandSigned(value) })),
        },
        onChange: (state) => {
          page.assistant.answers.target = Math.round(state.target);
          if (page.assistant.band.tolOn) page.assistant.answers.tolerance = Math.round(state.tol);
        },
      });
    },

    destroyAssistantBand() {
      if (bandHandle) bandHandle.destroy();
      bandHandle = null;
      bandState = null;
    },

    // Schalter "Toleranz anpassen": aus setzt die Toleranz zurueck auf 20 W.
    assistantBandToggleTolerance() {
      const { answers, band } = this.assistant;
      band.tolOn = !band.tolOn;
      if (!band.tolOn) answers.tolerance = 20;
      this.assistantBandSync();
    },

    // Preset-Karte: Feder vom aktuellen Wert aus, ohne Schalter die Toleranz 20 W.
    assistantBandPreset(value) {
      const { answers, band } = this.assistant;
      if (!band.tolOn) answers.tolerance = 20;
      if (bandHandle && bandState) {
        if (!band.tolOn) bandState.tol = 20;
        bandHandle.setTarget(value);
      } else {
        answers.target = value;
      }
    },

    // Fusshinweis des Zielbands: das Netz bei diesem Wert halten.
    assistantBandHint() {
      return t('automations.assistant.band.hold', { value: bandSigned(this.assistant.answers.target) });
    },

    // Kennzahlen des Bands fuer die drei Kacheln, null ohne Daten.
    assistantBandStats() {
      const { answers, band } = this.assistant;
      if (!window.__automationBand) return null;
      const stats = window.__automationBand.bandStats(band.errors || [], answers.target, answers.tolerance ?? 20);
      if (!stats) return null;
      return {
        fed: window.I18n.formatNumber(stats.fedKwh, 2),
        drawn: window.I18n.formatNumber(stats.drawnKwh, 2),
        moves: window.I18n.formatNumber(stats.movesPerHour, 1),
      };
    },

    // Der Eintrag der Vorlage mit dem eingegebenen Namen, oder null ohne gueltige Antworten.
    assistantBuild() {
      const template = this.assistantTemplate();
      const { answers, context, name } = this.assistant;
      if (!template || !context) return null;
      let built;
      try {
        built = template.build(answers, context);
      } catch (error) {
        return null;
      }
      // Der Name gilt fuer den ersten Eintrag. Eine Vorlage mit zwei Regeln (kind rules) legt beide an.
      if (name && name.trim() !== '') (built.kind === 'rules' ? built.entries[0] : built.entry).name = name.trim();
      return built;
    },

    // Ob count neue Eintraege der Art kind in die volle Liste passen wuerden.
    assistantFull(kind, count = 1) {
      if (kind === 'scenario') return (this.document.scenarios || []).length + count > SCENARIO_LIMIT;
      return (this.document.rules || []).length + count > RULE_LIMIT;
    },

    // Zeilen der Zusammenfassung: Phase, Text und der Schritt zum Aendern.
    assistantSummary() {
      const template = this.assistantTemplate();
      if (!template || !template.summary) return [];
      return template.summary(this.assistant.answers, this.assistant.context);
    },

    // Vorschau des ersten Grenzwerts, nur bei Reglern.
    assistantPreview() {
      const built = this.assistantBuild();
      if (!built || built.kind !== 'scenario') return '';
      return window.__automationWizard.regulatorPreview(built.entry, this.assistant.context);
    },

    assistantListFull() {
      const built = this.assistantBuild();
      if (!built) return false;
      const { kind, entries } = this.assistantEntries(built);
      return this.assistantFull(kind, entries.length);
    },

    // Art (rule oder scenario) und Eintraege eines Builds. Ein Build mit kind rules liefert zwei Regeln.
    assistantEntries(built) {
      if (built.kind === 'rules') return { kind: 'rule', entries: built.entries };
      return { kind: built.kind, entries: [built.entry] };
    },

    // Legt die Vorlage an: ungespeichert, aktiv, mit Rueckgaengig. Bei voller Liste
    // passiert nichts, der Dialog bleibt offen. Alle Eintraege sind schon gebaut, bevor
    // der erste eingefuegt wird, daher bleibt bei einem Fehler nichts halb angelegt.
    // Kommt die Vorlage aus einem vorschlag (origin), traegt jeder Eintrag learned_from.
    // Mit replaceId ersetzt der erste Eintrag die Regel mit dieser ID, die ID bleibt.
    assistantCreate() {
      const built = this.assistantBuild();
      if (!built) return;
      const { kind, entries } = this.assistantEntries(built);
      const origin = this.assistant.origin;
      const list = kind === 'scenario' ? this.document.scenarios : this.document.rules;
      const replaceIndex = origin && origin.replaceId ? list.findIndex((entry) => entry.id === origin.replaceId) : -1;
      if (replaceIndex < 0 && this.assistantFull(kind, entries.length)) return;
      if (origin) {
        const at = Math.floor(Date.now() / 1000);
        entries.forEach((entry) => {
          entry.learned_from = { suggestion: origin.suggestion, kind: origin.kind, at };
        });
      }
      if (replaceIndex < 0) {
        this.insertEntries(kind, entries);
      } else {
        const [first, ...rest] = entries;
        first.id = list[replaceIndex].id;
        list.splice(replaceIndex, 1, first);
        this.newIds[first.id] = true;
        this.expanded[first.id] = true;
        this.editing[first.id] = true;
        this.view = kind === 'scenario' ? 'scenarios' : 'rules';
        if (rest.length) this.insertEntries(kind, rest);
      }
      this.closeAssistant();
    },

    // Anzeige-Helfer des Assistenten-Markups: Texte aus dem Katalog, Symbole,
    // Sperren mit Grund und Voreinstellungen.
    assistantCopy(template, path, params) {
      return template ? t(`automations.templates.${template.id}.${path}`, params) : '';
    },

    // Platzhalter der Katalogtexte: Antworten und Ladestand aus dem Kontext.
    assistantTextParams() {
      return window.__automationWizard.textParams(this.assistant.context, this.assistant.answers);
    },

    assistantStepText(step, field) {
      if (!step) return '';
      if (step.id === 'summary') return t('automations.assistant.summary.short');
      return this.assistantCopy(this.assistantTemplate(), `steps.${step.id}.${field}`);
    },

    assistantOptionText(step, option, field) {
      return this.assistantCopy(this.assistantTemplate(), `steps.${step.id}.options.${option.id}.${field}`,
        this.assistantTextParams());
    },

    // Reveal-Zeile einer Kachel: Titel, Untertext und Einheit aus dem Katalog der gewaehlten Option.
    assistantRevealTitle(step) {
      const option = this.assistantRevealOption(step);
      return option ? this.assistantOptionText(step, option, 'reveal.title') : '';
    },

    assistantRevealSub(step) {
      const option = this.assistantRevealOption(step);
      if (!option) return '';
      return this.assistantOptionText(step, option, window.__automationWizard.revealTextKey(this.assistantTextParams()));
    },

    assistantRevealUnit(step) {
      const option = this.assistantRevealOption(step);
      return option ? this.assistantOptionText(step, option, 'reveal.unit') : '';
    },

    // Symbol eines numbers-Feldes mit Ausweichsymbol.
    assistantFieldIcon(field) {
      return window.__automationWizard.fieldIcon(field);
    },

    assistantCategories() {
      return ['all', ...window.__automationWizard.CATEGORIES];
    },

    assistantCategoryLabel(category) {
      return t(`automations.assistant.category.${category}`);
    },

    assistantAvailability(template) {
      return window.__automationWizard.templateAvailability(template, this.assistant.context);
    },

    assistantReason(step, option) {
      return window.__automationWizard.optionUnavailable(option, this.assistant.context, this.assistant.answers);
    },

    assistantDeviceIcon(step) {
      const role = typeof step.filter === 'string' ? step.filter : step.filter.role;
      return ASSIST_DEVICE_ICONS[role] || 'ico-device';
    },

    assistantTileIcon(option) {
      return ASSIST_TILE_ICONS[option.id] || 'ico-flash';
    },

    // Waehlt einen Wert; bei Voreinstellungen wird die Wirkung neu berechnet.
    assistantPick(step, value) {
      window.__automationWizard.chooseOption(step, this.assistant.answers, value);
      if (step.effect === 'band') this.assistantBandSync();
      this.refreshEffect(step);
    },

    // Mehrfachauswahl eines devices-Schritts: ID an- oder abschalten.
    assistantToggleDevice(step, id) {
      this.assistant.answers[step.id] = window.__automationWizard.toggleDevice(this.assistant.answers[step.id], id);
    },

    assistantPicked(step, id) {
      const list = this.assistant.answers[step.id];
      return Array.isArray(list) && list.includes(id);
    },

    // Option mit reveal, die gerade gewaehlt ist, sonst null.
    assistantRevealOption(step) {
      if (!step || !step.options) return null;
      const chosen = step.options.find((option) => option.id === this.assistant.answers[step.id]);
      return chosen && chosen.reveal ? chosen : null;
    },

    // Texte eines numbers-Feldes aus dem Katalog.
    assistantFieldText(step, field, key) {
      return this.assistantCopy(this.assistantTemplate(), `steps.${step.id}.fields.${field.id}.${key}`);
    },

    // Grenzen und Schritt eines Stepper-Feldes, auch fuer reveal-Werte.
    assistantFieldOpts(field) {
      return { min: field.min, max: field.max, step: field.step || 1 };
    },

    assistantIsCustom(step) {
      return !step.options.some((option) => option.id === this.assistant.answers[step.id]);
    },

    // Eigener Wert: der naechste Wert ueber dem aktuellen, der keine Voreinstellung ist.
    // Schrittweite wie beim Stepper, bei Nachkommastellen etwa 0,5.
    assistantCustom(step) {
      const increment = step.step || 5;
      const decimals = window.__automationWizard.decimalsOf(increment);
      let value = Number(this.assistant.answers[step.id]) || 0;
      while (step.options.some((option) => option.id === value)) {
        value = Number((value + increment).toFixed(decimals));
      }
      this.assistantPick(step, value);
      // Mit Schieber setzt der Knopf den Fokus auf die Skala, Tasten ändern dann den Wert.
      if (step.scale) this.$nextTick(() => { const svg = this.$refs.assistScale; if (svg) svg.focus(); });
    },

    // Schaltet einen Wochentag (0 bis 6) in einer Liste um, etwa bei Zeit und Mehrfachwahl.
    assistantToggleDay(holder, key, day) {
      const days = holder[key] || [];
      holder[key] = days.includes(day) ? days.filter((item) => item !== day) : [...days, day].sort();
    },

    assistantBackLabel() {
      if (this.assistant.index === 0) return t('automations.assistant.gallery');
      return this.assistantStepText(this.assistantSteps()[this.assistant.index - 1], 'short');
    },

    assistantNextLabel() {
      return this.assistantStepText(this.assistantSteps()[this.assistant.index + 1], 'short');
    },

    // Gemeinsamer Kern fuer neue Regeln und Szenarien: anlegen, als neu
    // markieren, aufklappen, Editor oeffnen, Reiter wechseln, Rueckgaengig anbieten.
    insertEntry(kind, entry) {
      this.insertEntries(kind, [entry]);
      return entry;
    },

    // Mehrere Eintraege einer Art, ein Rueckgaengig nimmt alle zurueck.
    insertEntries(kind, entries) {
      for (const entry of entries) {
        if (kind === 'scenario') {
          this.document.scenarios.push(entry);
          this.scenarioExpanded[entry.id] = true;
          this.scenarioEditing[entry.id] = true;
        } else {
          this.document.rules.push(entry);
          this.expanded[entry.id] = true;
          this.editing[entry.id] = true;
        }
        this.newIds[entry.id] = true;
      }
      this.view = kind === 'scenario' ? 'scenarios' : 'rules';
      this.armUndo({
        label: kind === 'scenario' ? t('automations.undo.scenario_added') : t('automations.undo.rule_added'),
        kind,
        id: entries[0].id,
        ids: entries.map((entry) => entry.id),
      });
      return entries;
    },

    armUndo(undo) {
      clearTimeout(this._undoTimer);
      this.undo = undo;
      this._undoTimer = setTimeout(() => { this.undo = null; }, UNDO_MS);
      if (this._undoTimer && this._undoTimer.unref) this._undoTimer.unref();
    },

    // Entfernt den zuletzt angelegten Eintrag per ID, auch wenn er inzwischen
    // bearbeitet wurde.
    undoInsert() {
      const undo = this.undo;
      if (!undo) return;
      if (undo.discarded) return this.undoDiscard(undo);
      if (undo.findingId) return this.undoIgnoredFinding(undo);
      const ids = undo.ids || [undo.id];
      if (undo.kind === 'scenario') {
        this.document.scenarios = this.document.scenarios.filter((entry) => !ids.includes(entry.id));
      } else {
        this.document.rules = this.document.rules.filter((entry) => !ids.includes(entry.id));
      }
      for (const id of ids) {
        if (undo.kind === 'scenario') {
          delete this.scenarioExpanded[id];
          delete this.scenarioEditing[id];
        } else {
          delete this.expanded[id];
          delete this.editing[id];
        }
        delete this.newIds[id];
      }
      clearTimeout(this._undoTimer);
      this.undo = null;
    },

    // Verwirft alle ungespeicherten Aenderungen: der Entwurf kehrt zum
    // gespeicherten Stand zurueck. Die Rueckgaengig-Leiste stellt die Sicherung wieder her.
    discardAll() {
      if (!(this.canEditAutomations || this.canOperateAutomations)) return;
      if (this.saving || this.unsavedCount() === 0) return;
      const backup = {
        document: JSON.parse(JSON.stringify(this.document)),
        newIds: JSON.parse(JSON.stringify(this.newIds)),
        appliedFindingIds: [...this.appliedFindingIds],
      };
      this.document = JSON.parse(JSON.stringify(this.savedDocument));
      this.editing = {};
      this.editSnapshot = {};
      this.editLive = {};
      this.scenarioEditing = {};
      this.newIds = {};
      this.appliedFindingIds = [];
      this.draftFindings = null;
      // Aufklappzustand bleibt nur fuer Eintraege, die es nach dem Verwerfen noch gibt.
      const keepExpanded = (map, entries) => {
        const ids = new Set(entries.map((entry) => entry.id));
        for (const id of Object.keys(map)) if (!ids.has(id)) delete map[id];
      };
      keepExpanded(this.expanded, this.document.rules || []);
      keepExpanded(this.scenarioExpanded, this.document.scenarios || []);
      this.loadFindings();
      this.armUndo({ label: t('automations.undo.discarded'), discarded: backup });
      // Der Verwerfen-Knopf verschwindet mit der Anzeige, der Fokus wandert zum Rueckgaengig-Knopf.
      this.$nextTick(() => this.$refs.undoButton && this.$refs.undoButton.focus());
    },

    // Stellt den Entwurf aus der Sicherung von discardAll wieder her.
    undoDiscard(undo) {
      clearTimeout(this._undoTimer);
      this.undo = null;
      const draft = JSON.parse(JSON.stringify(undo.discarded.document));
      this.document = draft;
      this.newIds = JSON.parse(JSON.stringify(undo.discarded.newIds));
      this.appliedFindingIds = [...undo.discarded.appliedFindingIds];
      this.findings = this.findings.filter((entry) => !this.appliedFindingIds.includes(entry.id));
    },

    // Befunde: die Liste kommt vom Dienst. Ein Fehler laesst die bisherige Liste stehen.
    async loadFindings() {
      try {
        const doc = await requestJSON('/api/v1/automations/findings');
        this.findings = (doc && doc.findings) || [];
        window.dispatchEvent(new CustomEvent('automation-findings-changed'));
        // Nach dem Speichern entspricht der Entwurf dem Gespeicherten; die Vorschau folgt dem Entwurf.
        this.draftFindings = null;
        this.appliedFindingIds = [];
        this.refreshDraftPreview();
      } catch {
        // Die bisherige Liste bleibt sichtbar.
      }
    },
    // Statische Befunde des ungespeicherten Entwurfs, ohne Speichern. Ein Fehler
    // laesst den bisherigen Stand stehen. Eine aeltere Antwort ueberschreibt nie eine neuere.
    async refreshDraftPreview() {
      if (!this.canEditAutomations || !this.savedDocument) return;
      const seq = (this._draftSeq || 0) + 1;
      this._draftSeq = seq;
      if (JSON.stringify(this.document) === JSON.stringify(this.savedDocument)) {
        this.draftFindings = null;
        this.appliedFindingIds = [];
        return;
      }
      try {
        const body = await requestJSON('/api/v1/automations/findings/preview', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': this.csrfToken }, // i18n-ignore
          body: JSON.stringify({ ...this.document, scenarios: this.scenariosPayload() }),
        });
        if (seq !== this._draftSeq) return;
        this.draftFindings = Array.isArray(body && body.findings) ? body.findings : [];
      } catch {
        // Der bisherige Stand bleibt stehen, ohne Meldung.
      }
    },
    scheduleDraftPreview() {
      clearTimeout(this._draftTimer);
      this._draftTimer = setTimeout(() => this.refreshDraftPreview(), DRAFT_PREVIEW_DEBOUNCE_MS);
    },
    // Befunde fuer Anzeige und Zaehler: die statischen kommen aus dem Entwurf, wenn
    // es einen gibt. Alle anderen (beobachtete und gelernte) bleiben aus der gespeicherten
    // Liste. Ein Befund, dessen Aenderung im Entwurf steht, ist bis zum Speichern verborgen.
    allFindings() {
      const shown = (finding) => !this.appliedFindingIds.includes(finding.id);
      if (this.draftFindings === null) return this.findings.filter(shown);
      const kept = this.findings.filter((finding) => !STATIC_FINDING_KINDS.includes(finding.kind));
      return [...this.draftFindings, ...kept].filter(shown);
    },
    findingFor(ruleId) {
      return this.allFindings().find((finding) => (finding.rule_ids || []).includes(ruleId)) || null;
    },
    findingText(finding) {
      // Schluessel und Parameter teilen sich Vorschlagsband und Regelmarken (automation-suggestions.js).
      // Wirkung und Jahreszeit nennen die Regel beim Namen (withRuleName).
      const named = finding.kind === 'effect' || finding.kind === 'season_shift'
        ? window.AutomationSuggestions.withRuleName(finding, this.document)
        : finding;
      const { code, params } = window.AutomationSuggestions.resolveSummary(named.summary, t);
      return {
        title: t(`automations.learn.${code}.title`, params),
        text: t(`automations.learn.${code}.text`, params),
      };
    },
    fixLabel(fix) {
      const first = (fix.ops || [])[0];
      const params = {};
      if (first && first.value !== undefined) {
        params.value = typeof first.value === 'number' ? window.I18n.formatNumber(first.value) : first.value;
      }
      return t(`automations.learn.fix.${fix.code}`, params);
    },
    toggleFinding(ruleId, markEl) {
      const finding = this.findingFor(ruleId);
      if (!finding) return;
      if (this.findingOpen === finding.id) {
        this.closeFinding();
        return;
      }
      this.findingOpen = finding.id;
      this.$nextTick(() => this.placeFinding(markEl));
    },
    closeFinding() {
      this.findingOpen = null;
      this.findingStyle = '';
    },
    // Platzierung aus dem Entwurf (alMark.place): 360 px breit, 16 px Rand zum
    // Viewport, nur nach oben, wenn unten kein Platz ist.
    placeFinding(markEl) {
      if (!this.findingOpen || !markEl) return;
      const rect = markEl.getBoundingClientRect();
      const viewWidth = document.documentElement.clientWidth || window.innerWidth;
      const width = Math.min(360, viewWidth - 32);
      const left = Math.max(16, Math.min(rect.right - width, viewWidth - width - 16));
      const below = window.innerHeight - rect.bottom;
      const pop = this.$refs && this.$refs.findingPop;
      const height = pop ? pop.offsetHeight : 260;
      const up = below < height + 24 && rect.top > height + 24;
      const top = up ? rect.top - height - 8 : rect.bottom + 8;
      const originX = rect.left + rect.width / 2 - left;
      this.findingStyle = `left:${left}px;top:${top}px;width:${width}px;transform-origin:${originX}px ${up ? '100%' : '0'};`;
    },
    // Schreibt die Ops als Pfade in den Entwurf der Regel. Gespeichert wird nicht.
    // Alle Ziele werden zuerst aufgeloest. Fehlt ein Pfadteil (die Regel hat sich
    // seit dem Befund geaendert), wird nichts geschrieben, die Regel oeffnet sich trotzdem.
    // Ein Befund mit fix.rules aendert mehrere Regeln: alle oder keine.
    // finding (optional) ist der Befund des Popovers, er bleibt bis zum Speichern verborgen.
    // Mit finding setzt jede Regel oder jedes Szenario, auf die alle Ops geschrieben wurden,
    // learned_from mit der Befund-Id als suggestion.
    applyFix(fix, finding = null, asSuggestion = true) {
      // Ein Ersatz-Vorschlag oeffnet den Assistenten mit der Vorbelegung. Die Regel
      // bleibt unveraendert, bis der Assistent sie ersetzt.
      if (fix.template && fix.replace) {
        const summary = (finding && finding.summary) || {};
        const origin = {
          suggestion: (summary.params || {}).suggestion,
          kind: String(summary.code || '').split('.')[1],
          replaceId: fix.rule_id,
        };
        // Der Befund bleibt offen, bis der Assistent offen ist. Sonst sucht er seine Flaeche im entfernten Popover.
        return Promise.resolve(this.openAssistantWith(fix.template, fix.prefill, origin)).then(() => this.closeFinding());
      }
      const groups = Array.isArray(fix.rules) && fix.rules.length
        ? fix.rules.map((entry) => ({ code: fix.code, rule_id: entry.rule_id, ops: entry.ops || [] }))
        : [{ code: fix.code, rule_id: fix.rule_id, ops: fix.ops || [] }];
      const targetOf = (rule, path) => {
        let node = rule;
        path.slice(0, -1).forEach((key) => {
          node = node && typeof node === 'object' ? node[key] : undefined;
        });
        if (path.length === 0 || !node || typeof node !== 'object') return null;
        return { parent: node, key: path[path.length - 1] };
      };
      const plans = groups.map((group) => {
        // Ein Regler-Befund nennt ein Szenario mit derselben Id. Ein Szenario wird nur
        // gesucht, wenn keine Regel dazu passt.
        const rule = this.document.rules.find((entry) => entry.id === group.rule_id);
        const scenario = rule ? null : (this.document.scenarios || []).find((entry) => entry.id === group.rule_id);
        const entry = rule || scenario || null;
        if (!entry) return { entry: null, kind: null, writes: [] };
        // Ein add_condition nennt den Index, den die Bedingung beim Befund hatte.
        // Seitdem kann eine Bedingung dazugekommen sein, deshalb wird angehaengt.
        const writes = group.ops.map((op) => {
          const target = targetOf(entry, op.path || []);
          if (group.code === 'add_condition') {
            return { target: target && Array.isArray(target.parent) ? { parent: target.parent, append: true } : null, value: op.value };
          }
          return { target, value: op.value };
        });
        return { entry, kind: rule ? 'rule' : 'scenario', writes };
      });
      const opened = plans.filter((plan) => plan.entry);
      if (opened.length === 0) return;
      if (plans.every((plan) => plan.entry && plan.writes.every((write) => write.target))) {
        plans.forEach((plan) => plan.writes.forEach((write) => {
          if (write.target.append) write.target.parent.push(write.value);
          else write.target.parent[write.target.key] = write.value;
        }));
        // Ein Ersatz mit Ops (etwa ein Schwellen-Befund) erneuert die Markierung auf den
        // Vorschlag des Befunds, damit der Verlauf der Regel weiterlaeuft.
        const renewal = fix.replace && !fix.template && finding && finding.summary
          && finding.summary.params && finding.summary.params.suggestion;
        if (renewal) {
          const at = Math.floor(Date.now() / 1000);
          const kind = String(finding.summary.code || '').split('.')[1];
          plans.forEach((plan) => {
            if (plan.entry && plan.writes.length > 0) {
              plan.entry.learned_from = { suggestion: finding.summary.params.suggestion, kind, at };
            }
          });
        } else if (asSuggestion && finding && finding.id) {
          const at = Math.floor(Date.now() / 1000);
          plans.forEach((plan) => {
            if (plan.entry && plan.writes.length > 0) {
              plan.entry.learned_from = { suggestion: finding.id, kind: finding.kind, at };
            }
          });
        }
        if (finding && finding.id && !this.appliedFindingIds.includes(finding.id)) {
          this.appliedFindingIds = [...this.appliedFindingIds, finding.id];
        }
      }
      // Geoeffnet wird der erste gefundene Eintrag: eine Regel im Editor, ein Szenario
      // im Editor des Szenario-Reiters. Alle gefundenen Eintraege klappen auf.
      const first = opened[0];
      if (first.kind === 'rule') {
        this.startEditing(first.entry);
      } else {
        this.view = 'scenarios';
        this.scenarioEditing[first.entry.id] = true;
      }
      opened.forEach((plan) => {
        if (plan.kind === 'rule') this.expanded[plan.entry.id] = true;
        else this.scenarioExpanded[plan.entry.id] = true;
      });
      this.closeFinding();
    },
    postFindingIgnore(id, undo) {
      return requestJSON('/api/v1/automations/findings/ignore', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': this.csrfToken }, // i18n-ignore
        body: JSON.stringify({ id, undo }),
      });
    },
    async ignoreFinding(finding) {
      try {
        await this.postFindingIgnore(finding.id, false);
      } catch (error) {
        this.$store.toasts.push(error.message, 'critical');
        return;
      }
      this.findings = this.findings.filter((entry) => entry.id !== finding.id);
      if (this.draftFindings) this.draftFindings = this.draftFindings.filter((entry) => entry.id !== finding.id);
      this.closeFinding();
      this.armUndo({ label: t('automations.learn.undo.ignored'), findingId: finding.id });
      window.dispatchEvent(new CustomEvent('automation-findings-changed'));
    },
    async undoIgnoredFinding(undo) {
      clearTimeout(this._undoTimer);
      this.undo = null;
      try {
        await this.postFindingIgnore(undo.findingId, true);
      } catch (error) {
        this.$store.toasts.push(error.message, 'critical');
        return;
      }
      await this.loadFindings();
    },

    async removeScenario(scenarioId) {
      const scenario = this.document.scenarios.find((entry) => entry.id === scenarioId);
      const confirmed = await this.$store.modal.confirm({
        title: t('automations.delete_scenario.title', { name: (scenario && scenario.name) || scenarioId }),
        body: t('automations.delete_scenario.body'),
        confirmLabel: t('common.delete'),
        danger: true,
      });
      if (!confirmed) return;
      this.document.scenarios = this.document.scenarios.filter((entry) => entry.id !== scenarioId);
      if (this.undo && this.undo.id === scenarioId) this.undo = null;
    },

    // Der Loeschknopf traegt seit dem Umbau nur noch ein Icon - ein
    // Fehlgriff ist dadurch leichter, also fragt er nach. Endgueltig weg ist
    // die Regel trotzdem erst mit dem naechsten Speichern.
    async removeRule(ruleId) {
      const rule = this.document.rules.find((entry) => entry.id === ruleId);
      const confirmed = await this.$store.modal.confirm({
        title: t('automations.delete_rule.title', { name: (rule && rule.name) || ruleId }),
        body: t('automations.delete_rule.body'),
        confirmLabel: t('common.delete'),
        danger: true,
      });
      if (!confirmed) return;
      this.document.rules = this.document.rules.filter((entry) => entry.id !== ruleId);
    },

    toggleEnabled(ruleId) {
      const rule = this.document.rules.find((entry) => entry.id === ruleId);
      if (rule) rule.enabled = !rule.enabled;
    },

    // Die Messketten-Kachel fehlt ohne Kette, eine Bedingung darauf waere leer.
    conditionTypes() {
      const hasChains = (this.chains || []).length > 0;
      return CONDITION_TYPES
        .filter((type) => type.key !== 'chain' || hasChains)
        .map((type) => ({ ...type, label: t(type.label), hint: t(type.hint), short: t(type.short) }));
    },
    actionTypes() { return ACTION_TYPES.map((type) => ({ ...type, label: t(type.label), hint: t(type.hint), short: t(type.short) })); },
    fieldHelp(key) { return FIELD_HELP[key] ? t(FIELD_HELP[key]) : ''; },

    addBalanceCondition(rule) {
      rule.conditions.push({ type: 'balance_threshold', field: 'grid_export', comparison: 'above', threshold: 800, hysteresis: DEFAULT_HYSTERESIS, hold_seconds: 300 });
    },

    addTimeWindowCondition(rule) {
      rule.conditions.push({ type: 'time_window', start: '08:00', end: '18:00', weekdays: [] });
    },

    addSunWindowCondition(rule) {
      rule.conditions.push({ type: 'sun_window', from: 'sunrise', from_offset_min: 0,
                             to: 'sunset', to_offset_min: 0, weekdays: [] });
    },

    // Hauszustand: eine halbe Stunde ruhig, mindestens das Veroeffentlichungs-Minimum,
    // sonst lehnt der Dienst die Regel mit einer Schalt-Aktion ab.
    addLearnedStateCondition(rule) {
      rule.conditions.push({ type: 'learned_state', learned: 'site/house_state', equals: 'quiet',
                             fallback: 'active', max_age_s: 7200,
                             hold_seconds: Math.max(LEARNED_STATE_HOLD_S, this.minPublishInterval()) });
    },

    // Gelernter Zahlwert: PV-Reserve ueber 1500 W, mit Hysterese und Ersatzwert. Der Ausgangswert entspricht dem Beispiel im Plan.
    addLearnedValueCondition(rule) {
      rule.conditions.push({ type: 'learned_value', learned: 'site/pv_reserve_w', comparison: 'above', threshold: 1500,
                             hysteresis: 100, fallback: 0, max_age_s: 1800,
                             hold_seconds: Math.max(LEARNED_STATE_HOLD_S, this.minPublishInterval()) });
    },

    // Lernwerte fuer das Feld learned eines gelernten Zahlwerts. Der gewaehlte Schluessel bleibt auch ohne Eintrag sichtbar.
    learnedValueOptions(condition) {
      const AL = window.AutomationLearned;
      const options = this.learnedChoices(condition, 'learned')
        .map((entry) => ({ key: entry.key, label: AL.keyLabel(entry.key, this.devices, t) }));
      const key = condition.learned;
      if (key && !options.some((option) => option.key === key)) {
        options.push({ key, label: AL.keyLabel(key, this.devices, t) });
      }
      return options;
    },

    // Eintrag des Endpunkts zu einem Lernwert-Schluessel, sonst null.
    learnedEntry(key) {
      return this.learnedList().find((value) => value && value.key === key) || null;
    },

    // Ist-Zustand im Editor der Bedingung "Hauszustand": der gelernte Zustand mit Herkunft,
    // ohne frischen Wert der Hinweis, dass die Ersatzwahl gilt.
    // i18n-keys: automations.learned.state.now, automations.learned.state.none, automations.learned.state.stale, automations.learned.state.active, automations.learned.state.quiet
    learnedStateNow(condition) {
      const word = (state) => t(state === 'active' ? 'automations.learned.state.active' : 'automations.learned.state.quiet');
      const entry = this.learnedEntry(condition.learned);
      const fallback = word(condition.fallback);
      if (!entry) return { tone: 'none', text: t('automations.learned.state.none', { state: fallback }) };
      const nowS = this.nowTick / 1000;
      const age = nowS - (isNumber(entry.at) ? entry.at : 0);
      const maxAge = isNumber(condition.max_age_s) ? condition.max_age_s : 604800;
      if (age > maxAge) {
        return { tone: 'stale', text: t('automations.learned.state.stale', { age: formatSeconds(maxAge), state: fallback }) };
      }
      const tone = entry.value === condition.equals ? 'met' : 'open';
      return { tone, text: t('automations.learned.state.now', { state: word(entry.value), n: entry.n, age: formatSeconds(Math.max(0, age)) }) };
    },

    // Hinweis zur Ersatzwahl mit dem Alter, ab dem ein Wert nicht mehr gilt.
    // i18n-keys: automations.learned.state.fallback_help
    learnedStateHelp(condition) {
      const maxAge = isNumber(condition.max_age_s) ? condition.max_age_s : 604800;
      return t('automations.learned.state.fallback_help', { age: formatSeconds(maxAge) });
    },

    // Lernwerte der Art, die das Feld verlangt. Ohne Werte gibt es keinen Schalter.
    learnedChoices(condition, field) {
      const AL = window.AutomationLearned;
      const kind = AL.kindOf(condition.type, field);
      return kind ? AL.choices(this.learnedList(), kind, this.learnUnitOf(condition, field)) : [];
    },

    // Einheit der Lernwerte fuer ein Zahlfeld: Schwellen in W, sonst die Einheit der Entitaet.
    learnUnitOf(condition, field) {
      if (this.learnKind(condition, field) !== 'number') return undefined;
      // Der gelernte Zahlwert selbst nimmt jede Einheit, die Schwelle die des Lernwerts oder ihrer Bezugsangabe.
      if (field === 'learned') return undefined;
      if (condition.type === 'learned_value') {
        const ref = isRefValue(condition.threshold) ? condition.threshold.learned : condition.learned;
        return window.AutomationLearned.unitOfKey(ref) || undefined;
      }
      if (field === 'threshold') return 'W';
      const entity = this.entityForCondition(condition);
      return (entity && entity.unit_of_measurement) || undefined;
    },

    learnedList() {
      return (this.learned && Array.isArray(this.learned.values)) ? this.learned.values : [];
    },

    // Gelernte Werte als Karte Schluessel zu Wert, so liest sie die Vorlagen (Vorbelegung aus op_power_w).
    learnedMap() {
      return new Map(this.learnedList().filter((v) => v && typeof v.key === 'string').map((v) => [v.key, v.value]));
    },

    // Der Schalter "Fester Wert / Lernwert" erscheint bei passenden Werten oder wenn das Feld schon einen Bezug hat.
    learnOffered(condition, field) {
      return this.learnedChoices(condition, field).length > 0 || this.isLearnedRef(condition, field);
    },

    isLearnedRef(condition, field) {
      return window.AutomationLearned.isRef(condition[field]);
    },

    learnKind(condition, field) {
      return window.AutomationLearned.kindOf(condition.type, field);
    },

    learnUnit(condition, field) {
      const kind = this.learnKind(condition, field);
      if (kind === 'duration') return t('automations.condition.unit_seconds');
      if (kind === 'number') return this.describeCondition(condition).unit || '';
      return '';
    },

    // Wechsel auf Lernwert: der erste gelernte Wert der Art, die Grenzen kommen aus prefill.
    switchToLearned(condition, field) {
      const AL = window.AutomationLearned;
      const [choice] = this.learnedChoices(condition, field);
      if (!choice || this.isLearnedRef(condition, field)) return false;
      const bounds = AL.prefill(this.learnKind(condition, field), choice.value);
      if (!bounds) return false;
      condition[field] = { learned: choice.key, ...bounds };
      return true;
    },

    // Zurueck auf festen Wert: der Ersatzwert wird zur Zahl oder Uhrzeit.
    switchToFixed(condition, field) {
      if (!this.isLearnedRef(condition, field)) return;
      condition[field] = condition[field].fallback;
    },

    learnedBound(condition, field, bound) {
      if (!this.isLearnedRef(condition, field)) return '';
      const value = condition[field][bound];
      return value === null || value === undefined ? '' : value;
    },

    // Grenzen und Ersatzwert: Uhrzeit als Text, Zahlen als Zahl, leer wird null.
    setLearnedBound(condition, field, bound, raw) {
      if (!this.isLearnedRef(condition, field)) return;
      const timeText = bound !== 'offset' && this.learnKind(condition, field) === 'time';
      if (timeText) condition[field][bound] = raw;
      else condition[field][bound] = raw === '' || raw === null ? null : Number(raw);
    },

    // Auswahl der Lernwerte; ein Bezug auf einen fehlenden Wert bleibt sichtbar.
    learnedOptions(condition, field) {
      const AL = window.AutomationLearned;
      const options = this.learnedChoices(condition, field)
        .map((entry) => ({ key: entry.key, label: AL.keyLabel(entry.key, this.devices, t) }));
      const key = (condition[field] || {}).learned;
      if (key && !options.some((option) => option.key === key)) {
        options.push({ key, label: AL.keyLabel(key, this.devices, t) });
      }
      return options;
    },

    // Aktueller Wert des gewaehlten Lernwerts, oder der Hinweis, dass noch nichts gelernt ist.
    learnedCurrent(condition, field) {
      const key = (condition[field] || {}).learned;
      const entry = this.learnedEntry(key);
      if (!entry) return t('automations.learned.current.none');
      const kind = this.learnKind(condition, field);
      const text = kind === 'duration' ? formatSeconds(entry.value) : String(entry.value);
      return `${t('automations.learned.current')}: ${text}${window.AutomationLearned.valueSuffix(entry, kind, t)}`;
    },

    // Kurzform im Feld, wenn ein Lernwert gilt: der aufgeloeste Wert, wie ihn die Regel gerade nimmt.
    learnedPill(condition, field) {
      if (!this.isLearnedRef(condition, field)) return '';
      const descriptor = (this.describeCondition(condition).learned || []).find((item) => item.field === field);
      return descriptor ? descriptor.text : '';
    },

    // Herkunft des Lernwerts im Editor: gelernt, auf die Grenze gesetzt oder Ersatzwert.
    learnedOrigin(condition, field) {
      if (!this.isLearnedRef(condition, field)) return '';
      const descriptor = (this.describeCondition(condition).learned || []).find((item) => item.field === field);
      return descriptor ? descriptor.origin : '';
    },

    // Ziel der Stepper fuer Grenzen, Ersatzwert und Verschiebung. Laufzeiten stehen im Editor in
    // Minuten, gespeichert bleiben Sekunden. Ein leeres Feld wird null, eine Verschiebung 0 entfaellt.
    learnedStepTarget(condition, field) {
      const ref = condition[field];
      if (!window.AutomationLearned.isRef(ref)) return {};
      const minutes = this.learnKind(condition, field) === 'duration';
      const target = {};
      for (const bound of ['min', 'max', 'fallback', 'offset']) {
        Object.defineProperty(target, bound, {
          enumerable: true,
          get() {
            const value = ref[bound];
            if (!isNumber(value)) return bound === 'offset' ? 0 : null;
            return minutes ? Math.round(value / 60) : value;
          },
          set(raw) {
            const n = Number(raw);
            const empty = raw === null || raw === undefined || String(raw).trim() === '' || !Number.isFinite(n);
            if (bound === 'offset') {
              if (empty || n === 0) delete ref.offset;
              else ref.offset = minutes ? Math.round(n * 60) : n;
              return;
            }
            ref[bound] = empty ? null : (minutes ? Math.round(n * 60) : n);
          },
        });
      }
      return target;
    },

    // Einheit der Stepper im Lernwert-Feld: Minuten bei Laufzeiten, sonst die Einheit der Bedingung.
    learnedStepUnit(condition, field) {
      const kind = this.learnKind(condition, field);
      if (kind === 'duration' || kind === 'time') return t('automations.condition.sun_window.unit_min');
      return this.describeCondition(condition).unit || '';
    },

    // Bezugsangaben der Bedingung in der Pruefung vor dem Speichern, mit den Meldungen aus dem Katalog.
    learnedErrors(condition) {
      const AL = window.AutomationLearned;
      if (!AL) return [];
      const codes = [];
      for (const field of ['threshold', 'value', 'start', 'end', 'hold_seconds']) {
        const kind = AL.kindOf(condition.type, field);
        if (kind && AL.isRef(condition[field])) codes.push(...AL.validate(condition[field], kind));
      }
      if (condition.type === 'learned_state' || condition.type === 'learned_value') {
        codes.push(...AL.validate({ learned: condition.learned }, 'state'));
      }
      const keys = {
        'learned.min_max': 'automations.learned.error.min_max',
        'learned.fallback_range': 'automations.learned.error.fallback_range',
        'learned.missing': 'automations.learned.error.missing',
      };
      return codes.map((code) => t(keys[code]));
    },

    // Neue Messketten-Bedingung: Meldung auf der ersten Kette. Ohne Kette legt
    // sie nichts an, die Kachel fehlt dann ohnehin.
    addChainCondition(rule) {
      const first = (this.chains || [])[0];
      if (!first) return;
      rule.conditions.push({ type: 'chain_finding', chain_id: first.id, kind: 'any', points: [], min_age_s: 0, once: false });
    },

    // Holt die Ketten neu, ohne die Seite zu stoeren. Ein Fehler laesst die
    // bisherige Liste stehen.
    async refreshChains() {
      const energy = await requestJSON('/api/v1/energy').catch(() => null);
      if (energy && Array.isArray(energy.chains)) this.chains = energy.chains;
    },

    chainById(id) {
      return (this.chains || []).find((chain) => chain.id === id) || null;
    },

    // Die Signalwahl baut die Bedingung um, die Kette bleibt. Meldung
    // bekommt die Felder von chain_finding, ein Messwert die von chain_value.
    setChainSignal(condition, signal) {
      if (signal !== 'finding' && !CHAIN_VALUE_SIGNALS.includes(signal)) return;
      const chainId = condition.chain_id;
      for (const key of Object.keys(condition)) delete condition[key];
      if (signal === 'finding') {
        Object.assign(condition, { type: 'chain_finding', chain_id: chainId, kind: 'any', points: [], min_age_s: 0, once: false });
      } else {
        Object.assign(condition, { type: 'chain_value', chain_id: chainId, field: signal, comparison: 'above', value: CHAIN_VALUE_DEFAULT, hold_seconds: 0 });
      }
    },

    chainSignal(condition) {
      return condition.type === 'chain_finding' ? 'finding' : condition.field;
    },

    chainSignalOptions() {
      return ['finding', ...CHAIN_VALUE_SIGNALS].map((key) => ({ key, label: t(CHAIN_SIGNAL_LABEL_KEYS[key]) }));
    },

    chainKindOptions() {
      return CHAIN_KINDS.map((kind) => ({
        key: kind,
        label: kind === 'any' ? t('automations.chain.kind.any') : t(CHAIN_KIND_TITLE_KEYS[kind]),
      }));
    },

    // Kettenauswahl: alle bekannten Ketten, dazu die gespeicherte ID, auch wenn
    // die Kette fehlt, damit Speichern die Bedingung nicht veraendert.
    chainOptions(condition) {
      const options = (this.chains || []).map((chain) => ({ id: chain.id, label: chain.label }));
      if (condition.chain_id && !this.chainById(condition.chain_id)) {
        options.push({ id: condition.chain_id, label: t('automations.chain.missing') });
      }
      return options;
    },

    chainPointChips(condition) {
      const chain = this.chainById(condition.chain_id);
      return chain ? chain.points || [] : [];
    },

    hasChainPoint(condition, entityId) {
      return (condition.points || []).includes(entityId);
    },

    toggleChainPoint(condition, entityId) {
      const points = new Set(condition.points || []);
      if (points.has(entityId)) points.delete(entityId);
      else points.add(entityId);
      condition.points = [...points];
    },

    // Live-Wert einer Messwert-Bedingung aus dem Bericht des Dienstes, so wie
    // der Wert einer Geraetebedingung im Dashboard erscheint. Meldungen haben
    // keinen Messwert, sie zeigen leer.
    chainLiveText(condition, report) {
      if (condition.type !== 'chain_value' || !report || !isNumber(report.value)) return '';
      const unit = this.describeCondition(condition).unit;
      return `${Math.round(report.value * 10) / 10}${unit ? ` ${unit}` : ''}`;
    },

    weekdayLabels() { return WEEKDAY_LABELS.map((key) => t(key)); },

    hasWeekday(condition, day) {
      return (condition.weekdays || []).includes(day);
    },

    toggleWeekday(condition, day) {
      const days = new Set(condition.weekdays || []);
      if (days.has(day)) days.delete(day);
      else days.add(day);
      condition.weekdays = [...days].sort((a, b) => a - b);
    },

    monthDayNumbers() { return MONTH_DAY_NUMBERS; },

    hasMonthDay(condition, day) {
      return (condition.month_days || []).includes(day);
    },

    toggleMonthDay(condition, day) {
      const days = new Set(condition.month_days || []);
      if (days.has(day)) days.delete(day);
      else days.add(day);
      condition.month_days = [...days].sort((a, b) => a - b);
    },

    hasLocation() {
      const settings = this.document.settings || {};
      return isNumber(settings.latitude) && isNumber(settings.longitude);
    },

    needsLocation(rule) {
      return (rule.conditions || []).some((condition) => condition.type === 'sun_window') && !this.hasLocation();
    },

    // Die Einstellungen liegen im eingeklappten Fortgeschrittenen-Bereich.
    // Der Hinweis an der Sonnenzeit-Karte klappt ihn auf und springt hin.
    openLocationSettings() {
      this.settingsOpen = true;
      // Scroll only after the collapse has rendered, the field is hidden until then.
      const focusField = () => {
        const field = window.document.getElementById('automations-latitude');
        if (field) {
          field.scrollIntoView({ block: 'center' });
          field.focus();
        }
      };
      if (this.$nextTick) this.$nextTick(focusField); else focusField();
    },

    // Der Browser gibt die Position nur in einem sicheren Kontext heraus:
    // HTTPS (z. B. ueber Caddy) oder localhost. Unter reinem HTTP bleibt der
    // Knopf aus und die Felder werden von Hand ausgefuellt.
    geolocationAvailable() {
      return Boolean(window.isSecureContext && window.navigator && window.navigator.geolocation);
    },

    async useCurrentLocation() {
      if (!this.geolocationAvailable() || this.locating) return;
      this.locating = true;
      try {
        const position = await new Promise((resolve, reject) => {
          window.navigator.geolocation.getCurrentPosition(resolve, reject,
            { enableHighAccuracy: false, timeout: 15000, maximumAge: 600000 });
        });
        // Drei Nachkommastellen sind rund 100 m - fuer Sonnenzeiten mehr als
        // genug, und die gespeicherte Adresse bleibt unscharf.
        const round = (value) => Math.round(value * 1000) / 1000;
        this.document.settings.latitude = round(position.coords.latitude);
        this.document.settings.longitude = round(position.coords.longitude);
      } catch (error) {
        const denied = error && error.code === 1;
        this.$store.toasts.push(denied
          ? t('automations.geolocation.denied')
          : t('automations.geolocation.failed'), 'critical');
      } finally {
        this.locating = false;
      }
    },

    // Ein Dispatcher statt drei Knoepfen im Template: die Kacheln kommen aus
    // CONDITION_TYPES, also muss auch das Anlegen ueber denselben Schluessel
    // gehen. Unbekannter Schluessel legt bewusst nichts an.
    addCondition(rule, key) {
      let result;
      if (key === 'balance') result = this.addBalanceCondition(rule);
      if (key === 'entity') result = this.addEntityValueCondition(rule);
      if (key === 'time') result = this.addTimeWindowCondition(rule);
      if (key === 'sun') result = this.addSunWindowCondition(rule);
      if (key === 'learned_state') result = this.addLearnedStateCondition(rule);
      if (key === 'learned_value') result = this.addLearnedValueCondition(rule);
      if (key === 'chain') result = this.addChainCondition(rule);
      this.loadEditLive(rule);
      return result;
    },

    // "entity" oeffnet den Geraete-Picker, die Aktion entsteht erst mit der Wahl.
    addAction(rule, key) {
      if (key === 'notify') return void rule.actions.push(this.buildNotificationAction());
      if (key === 'mqtt') return void rule.actions.push(this.buildMqttAction());
      if (key === 'entity') return this.addDeviceAction(rule);
    },

    // Neue Geraete-Aktion: Schalter und Sollwerte in einem Picker. Ein Schalter
    // startet auf Ein, ein Sollwert mit dem aktuellen Wert, sonst dem Minimum.
    async addDeviceAction(rule) {
      const seen = new Set();
      const candidates = [...switchCandidates(this.devices, this.assignments), ...setpointCandidates(this.devices, this.assignments)]
        .filter((candidate) => !seen.has(candidate.id) && seen.add(candidate.id));
      const uniqueId = await this.openPicker({
        title: t('automations.action.device.pick_title'),
        items: pickerItems(candidates),
        mode: 'single',
        filters: roleFilters(),
      });
      const entity = uniqueId && this.entityByUniqueId(uniqueId);
      if (!entity) return null;
      let action;
      if (entity.payload_on !== undefined && entity.payload_on !== null && entity.payload_on !== '') {
        action = this.buildSwitchAction(entity, 'on');
      } else {
        const current = window.__automationDevices.toNumber(entity.value);
        action = this.buildSetpointAction(entity, { mode: 'constant', value: current ?? entity.min_value });
      }
      rule.actions.push(action);
      return action;
    },

    removeCondition(rule, index) {
      rule.conditions.splice(index, 1);
    },

    buildSwitchAction(entity, targetState) {
      return {
        type: 'publish', topic: entity.command_topic, retain: false, payload_source: 'constant',
        payload: targetState === 'on' ? entity.payload_on : entity.payload_off,
        entity_id: entity.unique_id,
      };
    },

    buildSetpointAction(entity, source) {
      const action = {
        type: 'publish', topic: entity.command_topic, retain: false,
        payload_source: source.mode, entity_id: entity.unique_id,
        min: entity.min_value, max: entity.max_value, step: entity.step,
      };
      if (source.mode === 'balance') {
        action.field = source.field;
        action.scale = source.scale ?? 1;
        action.offset = source.offset ?? 0;
      } else {
        action.payload = String(source.value ?? '');
      }
      return action;
    },

    buildToggleAction(entity) {
      return {
        type: 'publish', topic: entity.command_topic, retain: false, payload_source: 'toggle',
        source_topic: entity.state_topic, value_template: entity.value_template || '',
        payload_on: entity.payload_on, payload_off: entity.payload_off, entity_id: entity.unique_id,
      };
    },

    buildMqttAction() {
      return { type: 'publish', topic: '', retain: false, payload_source: 'constant', payload: '' };
    },

    buildNotificationAction() {
      return { type: 'notification', severity: 'info', title: '', message: '' };
    },

    // Entitaet hinter einer Publish-Aktion: ueber entity_id, sonst ueber das
    // Topic (aeltere Aktionen und reine MQTT-Aktionen auf ein Geraete-Topic).
    actionEntity(action) {
      if (!action || action.type !== 'publish') return null;
      if (action.entity_id) return this.entityByUniqueId(action.entity_id);
      if (!action.topic) return null;
      return (this.entities || []).find((entity) => entity.command_topic === action.topic) || null;
    },

    // Art einer Aktion fuer die Karte: switch, setpoint, notify oder mqtt.
    // Schalter erkennt man am Umschalt-Modus oder an Ein/Aus-Payloads der
    // Entitaet, Sollwerte an den Grenzen min/max der Aktion oder der Entitaet.
    // MQTT bleibt nur, wenn kein Geraet hinter dem Topic steht.
    actionKind(action) {
      if (!action) return 'mqtt';
      if (action.type === 'notification') return 'notify';
      const entity = this.actionEntity(action);
      if (action.type === 'publish' && (entity || action.entity_id)) {
        const hasPayload = action.payload !== undefined && action.payload !== '';
        const isOnOff = Boolean(entity) && hasPayload
          && (action.payload === entity.payload_on || action.payload === entity.payload_off);
        if (action.payload_source === 'toggle' || isOnOff) return 'switch';
        if (isNumber(action.min) && isNumber(action.max)) return 'setpoint';
        if (entity && isNumber(entity.min_value) && isNumber(entity.max_value)) return 'setpoint';
      }
      return 'mqtt';
    },

    // Grenzen eines Sollwerts: aus der Aktion, sonst aus der Entitaet.
    actionBounds(action) {
      const entity = this.actionEntity(action) || {};
      return {
        min: isNumber(action.min) ? action.min : entity.min_value,
        max: isNumber(action.max) ? action.max : entity.max_value,
        step: isNumber(action.step) ? action.step : (isNumber(entity.step) ? entity.step : 1),
        unit: entity.unit_of_measurement || '',
      };
    },

    // Kachel des Geraets einer Aktion mit Rolle und aktuellem Wert.
    actionChip(action) {
      const entity = this.actionEntity(action);
      return (entity && entityChip(this.devices, this.assignments, entity.unique_id)) || unknownChip(action && action.topic);
    },

    actionKindLabel(action) {
      return t(ACTION_KIND_LABEL_KEYS[this.actionKind(action)]);
    },

    // Schaltet eine Schalt-Aktion auf Ein, Aus oder Umschalten. Die Entitaet
    // bleibt, die Aktion wird ueber die Builder neu aufgebaut.
    setSwitchState(owner, index, state) {
      const action = owner.actions[index];
      const entity = this.actionEntity(action);
      if (!entity) return;
      const next = state === 'toggle' ? this.buildToggleAction(entity) : this.buildSwitchAction(entity, state);
      owner.actions.splice(index, 1, next);
    },

    // Geraetewahl fuer Schalter und Sollwert. Der Picker zeigt nur die zur Art
    // passenden Entitaeten; Art sowie Umschalt- bzw. Quellmodus bleiben erhalten.
    async chooseActionDevice(owner, index) {
      const action = owner.actions[index];
      const kind = this.actionKind(action);
      if (kind !== 'switch' && kind !== 'setpoint') return;
      const candidates = kind === 'switch'
        ? switchCandidates(this.devices, this.assignments)
        : setpointCandidates(this.devices, this.assignments);
      const uniqueId = await this.openPicker({
        title: t(ACTION_KIND_LABEL_KEYS[kind]),
        items: pickerItems(candidates),
        mode: 'single',
        filters: roleFilters(),
        selected: this.actionEntity(action) ? [this.actionEntity(action).unique_id] : [],
      });
      if (!uniqueId) return;
      const entity = this.entityByUniqueId(uniqueId);
      if (!entity) return;
      if (kind === 'switch') {
        const previous = this.actionEntity(action);
        const wasOff = Boolean(previous) && action.payload === previous.payload_off;
        const next = action.payload_source === 'toggle'
          ? this.buildToggleAction(entity)
          : this.buildSwitchAction(entity, wasOff ? 'off' : 'on');
        owner.actions.splice(index, 1, next);
        return;
      }
      const source = action.payload_source === 'balance'
        ? { mode: 'balance', field: action.field ?? 'pv', scale: action.scale, offset: action.offset }
        : { mode: 'constant', value: action.payload };
      owner.actions.splice(index, 1, this.buildSetpointAction(entity, source));
    },

    // Quelle eines Sollwerts: fester Wert oder Messwert aus der Bilanz. Die
    // Entitaet und ihre Grenzen bleiben unveraendert.
    setSetpointSource(action, mode) {
      if (mode === 'balance') {
        action.payload_source = 'balance';
        action.field = action.field || 'pv';
        action.scale = action.scale ?? 1;
        action.offset = action.offset ?? 0;
        delete action.payload;
        return;
      }
      action.payload_source = 'constant';
      action.payload = String(action.payload ?? '');
      delete action.field;
      delete action.scale;
      delete action.offset;
    },

    // Ton der Sollwert-Karte: Rollenfarbe des Geraets, sonst neutral.
    actionTone(action) {
      return this.actionChip(action).tone || '';
    },

    // Zahlenfeld des Sollwert-Steppers. Das Payload bleibt Text (so verlangt es
    // der Dienst), der Stepper rechnet mit Zahlen.
    setpointValueTarget(action) {
      return {
        get value() {
          const payload = action.payload;
          return payload === undefined || payload === null || payload === '' ? '' : Number(payload);
        },
        set value(next) {
          const number = Number(next);
          action.payload = next === '' || next === null || next === undefined || !Number.isFinite(number) ? '' : String(number);
        },
      };
    },

    removeAction(rule, index) {
      rule.actions.splice(index, 1);
    },

    computeDrift(action, entities) {
      if (!action.entity_id) return { drifted: false, currentTopic: null };
      const entity = (entities || []).find((candidate) => candidate.unique_id === action.entity_id);
      if (!entity || entity.command_topic === action.topic) return { drifted: false, currentTopic: entity ? entity.command_topic : null };
      return { drifted: true, currentTopic: entity.command_topic };
    },

    badgeLabel(result) {
      // Use badge keys where the text differs from gate verdicts (E8 requirement)
      const badgeMap = {
        fired: 'automations.history_result.fired',
        conditions_not_met: 'automations.gate.conditions_not_met',
        hold_pending: 'automations.gate.hold_pending',
        cooldown: 'automations.badge.cooldown',
        settling: 'automations.badge.settling',
        balance_stale: 'automations.badge.balance_stale',
        blocked: 'automations.history_result.blocked',
        disabled: 'automations.badge.disabled',
        error: 'automations.history_result.error',
      };
      const key = badgeMap[result];
      return key ? t(key) : result;
    },

    // Kleinster Abstand fuer Befehle, vom Dienst mit dem Standard 30 s vorgegeben.
    minPublishInterval() {
      const configured = this.document.settings && this.document.settings.publish_min_interval_s;
      return isNumber(configured) ? configured : 30;
    },

    hasToggleAction(rule) {
      return (rule.actions || []).some((action) => action.type === 'publish' && action.payload_source === 'toggle');
    },

    // Icon der Kachel: die erste Aktion bestimmt sie, ohne Aktion ein Blitz.
    ruleIcon(rule) {
      const first = (rule.actions || [])[0];
      return first ? this.describeAction(first).icon : 'ico-flash';
    },

    // Kurzvorschau der zugeklappten Regel: Bedingungen mit ihrem Live-Zustand,
    // dann die Aktionen, jeweils nur als Icon.
    rulePreview(rule) {
      return {
        conditions: (rule.conditions || []).map((condition, index) => ({
          icon: this.describeCondition(condition).icon,
          state: this.conditionState(rule, index),
        })),
        actions: (rule.actions || []).map((action) => ({ icon: this.describeAction(action).icon })),
      };
    },

    // Live-Balken fuer jede Zahlen-Bedingung (Bilanz, Entitaet ueber/unter), danach je
    // Lernwert ein Strahl von der unteren zur oberen Grenze mit der Marke am aktuellen Wert.
    liveBars(rule) {
      const bars = (rule.conditions || [])
        .map((condition, index) => {
          const numeric = condition.type === 'balance_threshold'
            || (condition.type === 'entity_value' && (condition.comparison === 'above' || condition.comparison === 'below'));
          if (!numeric) return null;
          const report = this.conditionReport(rule, index);
          const hasReport = report && isNumber(report.value);
          const fallback = this.editing[rule.id] && !hasReport ? this.editValueOf(rule, condition, index) : null;
          const bar = this.liveBarOf(condition, report, fallback);
          return { ...bar, index, title: this.describeCondition(condition).title, tone: this.liveTone(condition) };
        })
        .filter(Boolean);
      return bars.concat(this.learnedBars(rule));
    },

    // Strahlen der Lernwerte einer Regel. Ohne Grenzen (Hauszustand) gibt es keinen Strahl.
    // i18n-keys: automations.learned.live.caption
    learnedBars(rule) {
      const out = [];
      const seen = new Set();
      (rule.conditions || []).forEach((condition, index) => {
        const report = this.conditionReport(rule, index);
        for (const item of this.describeCondition(condition, report).learned || []) {
          if (!item.scale) continue;
          // Start und Ende eines Fensters teilen meist denselben Lernwert, ein Strahl genuegt dann.
          const key = `${item.name}|${item.scale.range}`;
          if (seen.has(key)) continue;
          seen.add(key);
          const mark = isNumber(item.scale.marker) ? item.scale.marker : 0;
          out.push({
            index: `${index}-${item.field}`,
            learned: true,
            caption: t('automations.learned.live.caption', { name: item.name }),
            tone: item.source === 'fallback' ? 'learned-fallback' : 'learned',
            fraction: mark, mark, band: null,
            year: item.scale.year || null,
            valueText: item.text,
            rangeText: item.scale.range,
            label: item.scale.label,
          });
        }
      });
      return out;
    },

    // Ton des Live-Balkens nach der Rolle des Felds, sonst Netz.
    liveTone(condition) {
      const tones = {
        grid_export: 'grid', grid_import: 'grid', pv: 'pv', load_total: 'load', base: 'load',
        wallbox: 'wallbox', heat_pump: 'heatpump', battery_charge: 'battery', battery_discharge: 'battery',
      };
      return tones[condition.field] || 'grid';
    },

    // Live-Balken der ersten Bilanzbedingung, wie vor liveBars.
    liveBar(rule) {
      const index = (rule.conditions || []).findIndex((condition) => condition.type === 'balance_threshold');
      if (index < 0) return null;
      return this.liveBarOf(rule.conditions[index], this.conditionReport(rule, index));
    },

    // Balken einer Bedingung. Das Band liegt zwischen Schwelle und
    // Schwelle -/+ Hysterese: bei "above" darunter, bei "below" darueber.
    liveBarOf(condition, report, fallback = null) {
      const view = window.__automationsView;
      const threshold = view.shownValue(condition, condition.type === 'entity_value' ? 'value' : 'threshold', this.learnedContext(report));
      const reported = report && isNumber(report.value) ? report.value : null;
      const value = reported !== null ? reported : (isNumber(fallback) ? fallback : null);
      const target = report && isNumber(report.target) ? report.target : threshold;
      const scale = view.meterScale(condition, { value, target }, this.entityForCondition(condition));
      const hysteresis = isNumber(condition.hysteresis) ? condition.hysteresis : 0;
      let band = null;
      if (hysteresis > 0 && isNumber(threshold)) {
        const [low, high] = condition.comparison === 'below'
          ? [threshold, threshold + hysteresis]
          : [threshold - hysteresis, threshold];
        const left = view.meterFraction(low, scale);
        band = { left, width: view.meterFraction(high, scale) - left };
      }
      const unit = this.describeCondition(condition).unit;
      const valueText = value === null ? '—' : `${formatLiveNumber(value, unit)} ${unit}`.trim();
      const thresholdText = isNumber(threshold) ? `${formatLiveNumber(threshold, unit)} ${unit}`.trim() : '';
      return { fraction: view.meterFraction(value, scale), mark: view.meterFraction(target, scale), band, valueText, thresholdText };
    },

    // Auslöse-Leiste der letzten vier Auslösungen, Sekunden wie der Dienst sie liefert.
    ruleTriggers(rule) {
      return window.__automationChart.lastTriggers(this.liveHistory[rule.id] || [], this.nowTick / 1000);
    },

    // "once" loescht das Wiederholintervall, "repeat" setzt es auf den groesseren
    // Wert aus einer Minute und dem Veroeffentlichungs-Minimum. Mit einer
    // Umschalt-Aktion bleibt Wiederholen gesperrt, dann gibt es false zurueck.
    setRepeatMode(rule, mode) {
      if (mode === 'once') {
        delete rule.repeat_seconds;
        return true;
      }
      if (this.hasToggleAction(rule)) return false;
      rule.repeat_seconds = Math.max(60, this.minPublishInterval());
      return true;
    },

    // Bilanz kennt nur ueber/unter, Entitaet und Topic auch gleich/ungleich
    // und "stale" (keine neuen Werte seit max_age_s). Wechsel zu stale setzt
    // den Standard von 15 Minuten, der Wechsel zurueck den Vergleichswert.
    setComparison(condition, value) {
      // Der Dienst kennt fuer Messwerte nur above und below.
      const numeric = condition.type === 'balance_threshold' || condition.type === 'chain_value';
      const allowed = numeric ? ['above', 'below'] : ['above', 'below', 'equals', 'not_equals', 'stale'];
      if (!allowed.includes(value)) return;
      const wasStale = condition.comparison === 'stale';
      condition.comparison = value;
      if (value === 'stale') {
        if (!isNumber(condition.max_age_s)) condition.max_age_s = STALE_DEFAULT_MAX_AGE_S;
        return;
      }
      if (!wasStale) return;
      delete condition.max_age_s;
      // Ein Lernwert im Vergleichswert bleibt beim Rueckwechsel erhalten.
      if (!isNumber(condition.value) && !isRefValue(condition.value)) condition.value = COMPARE_VALUE_DEFAULT;
    },

    // Kachel des Bilanzfelds einer Bedingung mit Rollen-Icon.
    conditionFieldChip(condition) {
      const fields = [...this.balanceFields, ...this.customBalanceFields];
      const chip = balanceFieldCandidates(fields).find((candidate) => candidate.id === condition.field);
      return chip || { ...unknownChip(condition.field), deviceName: condition.field || t('automations.devices.unknown') };
    },

    async chooseConditionField(condition, rule) {
      const fields = [...this.balanceFields, ...this.customBalanceFields];
      const field = await this.openPicker({
        title: t('automations.condition.balance.field_label'),
        items: pickerItems(balanceFieldCandidates(fields)),
        mode: 'single',
        filters: roleFilters(),
        selected: condition.field ? [condition.field] : [],
      });
      if (!field) return;
      condition.field = field;
      if (rule) this.loadEditLive(rule);
    },

    // Kachel der Entitaet einer Bedingung, ohne Wahl ein Platzhalter.
    conditionEntityChip(condition) {
      if (!condition.entity_id) return null;
      return entityChip(this.devices, this.assignments, condition.entity_id) || unknownChip(condition.topic);
    },

    async chooseConditionEntity(condition, rule) {
      const uniqueId = await this.openPicker({
        title: t('automations.condition.entity.entity_label'),
        items: pickerItems(meterCandidates(this.devices, this.assignments)),
        mode: 'single',
        filters: roleFilters(),
        selected: condition.entity_id ? [condition.entity_id] : [],
      });
      if (!uniqueId) return;
      condition.entity_id = uniqueId;
      this.adoptConditionEntity(condition);
      if (rule) this.loadEditLive(rule);
    },

    validateRuleBeforeSave(rule) {
      const errors = [];
      if (!/^[a-z0-9][a-z0-9_-]{0,63}$/.test(rule.id || '')) errors.push(t('automations.validation.invalid_id', { name: rule.name }));
      if (!rule.conditions || rule.conditions.length < 1 || rule.conditions.length > 8) errors.push(t('automations.validation.condition_count', { name: rule.name }));
      if (!rule.actions || rule.actions.length < 1 || rule.actions.length > 8) errors.push(t('automations.validation.action_count', { name: rule.name }));
      const hasPublish = (rule.actions || []).some((action) => action.type === 'publish');
      const minimum = this.minPublishInterval();
      const repeat = rule.repeat_seconds || 0;
      if (hasPublish) {
        if ((rule.cooldown_seconds || 0) < minimum) errors.push(t('automations.validation.cooldown_too_short', { name: rule.name, min: minimum }));
        for (const condition of rule.conditions || []) {
          // Ein Lernwert prueft seine Untergrenze, sonst wuerde der Vergleich mit dem Objekt ins Leere laufen.
          const hold = isRefValue(condition.hold_seconds) ? condition.hold_seconds.min : condition.hold_seconds;
          const holdTooShort = isRefValue(condition.hold_seconds) ? isNumber(hold) && hold < minimum : hold < minimum;
          if ('hold_seconds' in condition && holdTooShort) {
            errors.push(t('automations.validation.hold_seconds_too_short', { name: rule.name, min: minimum }));
          }
        }
      }
      if (repeat > 0) {
        if (this.hasToggleAction(rule)) {
          errors.push(t('automations.validation.repeat_with_toggle', { name: rule.name }));
        } else if (hasPublish && repeat < minimum) {
          errors.push(t('automations.validation.repeat_too_short', { name: rule.name, min: minimum }));
        }
      }
      for (const condition of rule.conditions || []) {
        errors.push(...this.learnedErrors(condition));
      }
      for (const condition of rule.conditions || []) {
        if (condition.type !== 'sun_window') continue;
        const offsets = [condition.from_offset_min, condition.to_offset_min];
        if (offsets.some((offset) => !Number.isInteger(offset) || Math.abs(offset) > 240)) {
          errors.push(t('automations.validation.sun_offset_invalid', { name: rule.name }));
        }
      }
      return errors;
    },

    // Das Regler-Ziel eines Szenarios, sonst null.
    regulatorOf(scenario) {
      return (scenario.while && scenario.while.regulator) || {};
    },

    // Standard der Schrittweite: Schrittweite der gewaehlten Entitaet, sonst 1.
    regulatorStepDefault(scenario) {
      const entity = this.entityByUniqueId((this.regulatorOf(scenario).output || {}).entity_id);
      return entity && isNumber(entity.step) ? entity.step : 1;
    },

    // Stellglied-Kacheln: gewaehltes zuerst, dazu hoechstens zwei passende.
    actuatorChips(scenario) {
      const regulator = this.regulatorOf(scenario);
      const output = regulator.output || {};
      const list = chipList(actuatorCandidates(this.devices, this.assignments, regulator.direction), output.entity_id, 2);
      return {
        chips: withUnknown(list, output.topic),
        more: list.more,
        hint: list.chips.length ? '' : t('automations.scenario.edit.no_actuator'),
      };
    },

    // Messgeraete fuer den Messwert "Gerät", gleicher Aufbau wie die Stellglieder.
    meterChips(scenario) {
      const base = this.regulatorOf(scenario).base || {};
      const selected = base.source === 'entity' ? base.entity_id : undefined;
      const list = chipList(meterCandidates(this.devices, this.assignments), selected, 2);
      return { chips: withUnknown(list, base.topic), more: list.more };
    },

    async chooseActuator(scenario) {
      const regulator = this.regulatorOf(scenario);
      const selected = regulator.output && regulator.output.entity_id;
      const uniqueId = await this.openPicker({
        title: t('automations.scenario.edit.regulator.output_label'),
        items: pickerItems(actuatorCandidates(this.devices, this.assignments, regulator.direction)),
        mode: 'single',
        filters: roleFilters(),
        selected: selected ? [selected] : [],
      });
      if (uniqueId) this.setRegulatorOutput(scenario, uniqueId);
    },

    async chooseMeter(scenario) {
      const base = this.regulatorOf(scenario).base || {};
      const uniqueId = await this.openPicker({
        title: t('automations.scenario.edit.regulator.base_entity_label'),
        items: pickerItems(meterCandidates(this.devices, this.assignments)),
        mode: 'single',
        filters: roleFilters(),
        selected: base.source === 'entity' && base.entity_id ? [base.entity_id] : [],
      });
      if (uniqueId) this.setRegulatorBase(scenario, 'entity', uniqueId);
    },

    // Solange ein Szenario-Editor offen ist, holt sich die Seite den Geraetekatalog
    // alle 30 s neu, damit die Live-Werte in den Kacheln stimmen. Der Sekundentakt
    // stoppt den Timer, sobald kein Editor mehr offen ist.
    syncCatalogRefresh() {
      const editing = Object.values(this.scenarioEditing).some(Boolean);
      if (editing && !this._catalogTimer) {
        this._catalogTimer = setInterval(() => { this.loadDeviceCatalog().catch(() => {}); this.refreshChains(); }, CATALOG_REFRESH_MS);
        if (typeof this._catalogTimer.unref === 'function') this._catalogTimer.unref();
      } else if (!editing && this._catalogTimer) {
        clearInterval(this._catalogTimer);
        this._catalogTimer = null;
      }
    },

    regulatorTopic(scenario) {
      const current = scenario.while;
      if (!current || current.mode !== 'regulate' || !current.regulator || !current.regulator.output) return null;
      return current.regulator.output.topic || null;
    },

    // Stellglieder fuer den Regler: steuerbare Zahlen-Entitaeten mit Grenzen.
    regulatorOutputEntities() {
      return (this.entities || []).filter((entity) => isNumber(entity.min_value) && isNumber(entity.max_value));
    },

    // Das Stellglied uebernimmt Topic und Grenzen. Beim Wechselrichter ist der
    // Ersatzwert Pflicht, er kommt als Hoechstwert des Stellglieds.
    setRegulatorOutput(scenario, uniqueId) {
      const entity = this.entityByUniqueId(uniqueId);
      const regulator = scenario.while && scenario.while.regulator;
      if (!entity || !regulator) return;
      const output = { topic: entity.command_topic, entity_id: entity.unique_id, min: entity.min_value, max: entity.max_value };
      if (isNumber(entity.step)) output.step = entity.step;
      regulator.output = output;
      // Wallbox und Waermepumpe sind Verbraucher, ein Wechselrichter erzeugt.
      // Sonstige Geraete lassen die Richtung stehen.
      const device = (this.devices || []).find((item) => (item.entities || []).some((other) => other.unique_id === uniqueId));
      const group = device ? deviceRoleGroup(device, this.assignments) : 'other';
      if (group === 'wallbox' || group === 'heat_pump') this.setRegulatorDirection(scenario, 'consumer');
      else if (group === 'inverter') this.setRegulatorDirection(scenario, 'producer');
      if (regulator.direction === 'producer') regulator.fallback = { payload: String(entity.max_value) };
    },

    // Die Basis kommt von einem Geraet (entity), aus der Bilanz (balance)
    // oder vom zuletzt gesendeten Stellwert (last).
    setRegulatorBase(scenario, source, uniqueId) {
      const regulator = scenario.while && scenario.while.regulator;
      if (!regulator) return;
      if (source === 'entity') {
        const entity = (this.readableEntities || []).find((candidate) => candidate.unique_id === uniqueId);
        if (!entity) return;
        regulator.base = { source, entity_id: entity.unique_id, topic: entity.state_topic, value_template: entity.value_template || '' };
      } else if (source === 'balance') {
        regulator.base = { source, field: 'pv' };
      } else {
        regulator.base = { source: 'last' };
      }
    },

    // Der Ersatzwert bleibt beim Wechsel zum Verbraucher stehen, er ist dort
    // nur optional. Fehlt er beim Wechsel zum Wechselrichter, kommt der Hoechstwert.
    setRegulatorDirection(scenario, direction) {
      const regulator = scenario.while && scenario.while.regulator;
      if (!regulator || !['producer', 'consumer'].includes(direction)) return;
      regulator.direction = direction;
      const hasFallback = Boolean(regulator.fallback && regulator.fallback.payload);
      if (direction === 'producer' && !hasFallback && isNumber(regulator.output && regulator.output.max)) {
        regulator.fallback = { payload: String(regulator.output.max) };
      }
    },

    // Schalter "Eigene Endbedingung" und Moduswahl "Regeln, Halten, Nichts".
    toggleUntil(scenario, on) {
      window.__automationScenario.setUntil(scenario, on);
    },

    // Einheit der Laufzeit je Szenario. Sie liegt im reaktiven Seitenzustand
    // (durationUnits), damit der Wechsel Stepper und Auswahl sofort neu
    // zeichnet. Gespeichert wird nur die Sekundenzahl.
    maxDurationUnit(scenario) {
      return window.__automationScenario.maxDurationUnit(scenario, this.durationUnits[scenario.id]);
    },

    setMaxDurationUnit(scenario, unit) {
      const applied = window.__automationScenario.setMaxDurationUnit(scenario, unit);
      this.durationUnits = { ...this.durationUnits, [scenario.id]: applied };
    },

    maxDurationValue(scenario) {
      return window.__automationScenario.maxDurationValue(scenario, this.durationUnits[scenario.id]);
    },

    setMaxDurationValue(scenario, value) {
      // Die Einheit festhalten, bevor sich der Wert aendert: ohne Wahl wuerde
      // ein Bruch wie 1,5 min sonst wieder als Sekunden erkannt.
      const unit = this.maxDurationUnit(scenario);
      this.durationUnits = { ...this.durationUnits, [scenario.id]: unit };
      window.__automationScenario.setMaxDurationValue(scenario, value, unit);
    },

    minRunMinutes(scenario) {
      return window.__automationScenario.minRunMinutes(scenario);
    },

    setMinRunMinutes(scenario, minutes) {
      window.__automationScenario.setMinRunMinutes(scenario, minutes);
    },

    cooldownMinutes(scenario) {
      return window.__automationScenario.cooldownMinutes(scenario);
    },

    setCooldownMinutes(scenario, minutes) {
      window.__automationScenario.setCooldownMinutes(scenario, minutes);
    },

    changeWhileMode(scenario, mode) {
      window.__automationScenario.setWhileMode(scenario, mode);
    },

    // Regler-Schalter "Im besten Wirkungsgradbereich regeln": nur im Regler-Modus,
    // und nur mit Ketten oder mit gesetzter Option.
    efficiencyVisible(scenario) {
      if (!scenario.while || scenario.while.mode !== 'regulate') return false;
      const regulator = scenario.while.regulator || {};
      return (this.chains || []).length > 0 || Boolean(regulator.efficiency);
    },

    toggleEfficiency(scenario, on) {
      window.__automationScenario.toggleEfficiency(scenario, on, this.chains || [], this.devices || []);
    },

    efficiencyStatus(scenario) {
      return window.__automationScenario.efficiencyStatus(scenario, this.scenarioState(scenario));
    },

    // Kettenauswahl des Schalters; die gespeicherte Kette bleibt auch ohne Treffer sichtbar.
    efficiencyOptions(scenario) {
      return this.chainOptions(this.regulatorOf(scenario).efficiency || {});
    },

    validateDocumentBeforeSave() {
      const errors = (this.document.rules || []).flatMap((rule) => this.validateRuleBeforeSave(rule));
      const scenarios = this.document.scenarios || [];
      const minInterval = this.minPublishInterval();
      for (const scenario of scenarios) {
        const otherOutputs = scenarios
          .filter((other) => other !== scenario)
          .map((other) => this.regulatorTopic(other))
          .filter(Boolean);
        errors.push(...window.__automationScenario.validateScenarioBeforeSave(scenario, { minInterval, otherOutputs }));
      }
      const settings = this.document.settings || {};
      if (isNumber(settings.latitude) !== isNumber(settings.longitude)) {
        errors.push(t('automations.validation.location_incomplete'));
      }
      return errors;
    },

    // Szenarien fuer den Speicherkoerper: Regler-Defaults fallen weg, und
    // ein null taucht nicht im Dokument auf (der Dienst liest null nicht).
    scenariosPayload() {
      const strip = window.__automationScenario.stripRegulatorDefaults;
      const withoutNulls = (value) => {
        if (Array.isArray(value)) return value.map(withoutNulls);
        if (value && typeof value === 'object') {
          const out = {};
          for (const [key, entry] of Object.entries(value)) {
            if (entry !== null && entry !== undefined) out[key] = withoutNulls(entry);
          }
          return out;
        }
        return value;
      };
      return (this.document.scenarios || []).map((scenario) => {
        const copy = { ...scenario };
        if (copy.while && copy.while.regulator) {
          copy.while = { ...copy.while, regulator: strip(copy.while.regulator) };
        }
        return withoutNulls(copy);
      });
    },

    // Nur Ein-Aus-Schalter (operate_automations ohne automations): gespeichert
    // wird der zuletzt gespeicherte Stand mit neuen enabled-Werten.
    operatePayload() {
      const payload = JSON.parse(JSON.stringify(this.storedDocument));
      const enabledById = (list) => new Map((list || []).map((entry) => [entry.id, entry.enabled]));
      const rules = enabledById(this.document.rules);
      const scenarios = enabledById(this.document.scenarios);
      (payload.rules || []).forEach((rule) => { if (rules.has(rule.id)) rule.enabled = rules.get(rule.id); });
      (payload.scenarios || []).forEach((scenario) => { if (scenarios.has(scenario.id)) scenario.enabled = scenarios.get(scenario.id); });
      return payload;
    },

    async saveOperate() {
      this.saving = true;
      try {
        const payload = this.operatePayload();
        const saved = await requestJSON('/api/v1/configurations/automation_rules', {
          method: 'PUT',
          headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': this.csrfToken }, // i18n-ignore
          body: JSON.stringify(payload),
        });
        this.$store.toasts.push(t('automations.saved'));
        this.savedDocument = this.toDisplayDocument(payload);
        this.storedDocument = JSON.parse(JSON.stringify(payload));
        if (this.undo && this.undo.discarded) this.undo = null;
        this.loadFindings();
        await this.pollRuntimeStatus(saved.checksum);
      } catch (error) {
        this.$store.toasts.push(error.message, 'critical');
      } finally {
        this.saving = false;
      }
    },

    async save() {
      if (!this.canEditAutomations) {
        if (this.canOperateAutomations) await this.saveOperate();
        return;
      }
      const errors = this.validateDocumentBeforeSave();
      if (errors.length > 0) {
        // Validierungsfehler vor dem Speichern - bleibt als critical stehen,
        // waehrend der Nutzer korrigiert.
        this.$store.toasts.push(errors.join(' / '), 'critical');
        return;
      }
      this.saving = true;
      try {
        // Ein leeres Praefix-Feld bleibt in der Anzeige leer (kein manuell
        // wirkender Auto-Default), aber gespeichert wird die konkrete Liste
        // aller aktuell bekannten command_topics - siehe
        // computeAutoPublishPrefixes(). this.document selbst bleibt dabei
        // unveraendert, sonst wuerde das Feld nach dem Speichern ploetzlich
        // befuellt angezeigt.
        // Die Auto-Praefixe entstehen aus this.entities, und die wird seit A6
        // nicht mehr pro Tick aktualisiert. Ein veralteter Praefix-Satz waere
        // fail-closed und damit ein fachlicher Fehler (der Dienst darf dann
        // nicht mehr publizieren), kein Darstellungsproblem - deshalb hier
        // einmal frisch holen. Ein Abruf pro Speichervorgang ist zu
        // verschmerzen; das Speichern ist selten und interaktiv ausgeloest.
        await this.loadDeviceCatalog();
        const manualPrefixes = this.document.settings.publish_allowed_prefixes || [];
        const settingsToSave = manualPrefixes.length > 0
          ? { ...this.document.settings, publish_allowed_prefixes_auto: false }
          : { ...this.document.settings, publish_allowed_prefixes: this.computeAutoPublishPrefixes(),
              publish_allowed_prefixes_auto: true };
        // Ein geleertes Zahlenfeld liefert '' - das Schema will eine Zahl oder
        // gar nichts. Ohne Standort bleiben beide Felder weg.
        if (!this.hasLocation()) {
          delete settingsToSave.latitude;
          delete settingsToSave.longitude;
        }
        const sent = { ...this.document, settings: settingsToSave, scenarios: this.scenariosPayload() };
        const saved = await requestJSON('/api/v1/configurations/automation_rules', {
          method: 'PUT',
          headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': this.csrfToken }, // i18n-ignore
          body: JSON.stringify(sent),
        });
        this.$store.toasts.push(t('automations.saved'));
        this.savedDocument = JSON.parse(JSON.stringify(this.document));
        this.storedDocument = JSON.parse(JSON.stringify(sent));
        this.newIds = {};
        clearTimeout(this._undoTimer);
        this.undo = null;
        this.loadFindings();
        await this.pollRuntimeStatus(saved.checksum);
      } catch (error) {
        this.$store.toasts.push(error.message, 'critical');
      } finally {
        this.saving = false;
      }
    },

    async pollRuntimeStatus(checksum) {
      const result = await window.ConfigStatus.watch({
        fetchStatus: () => requestJSON('/api/v1/configurations/automation_rules/status'),
        revision: checksum,
        intervalMs: this.statusPollMs ?? 1000,
      });
      if (result.state === 'rejected') {
        this.$store.toasts.push(t('automations.save_status.rejected', { reason: window.ConfigStatus.errorText(result.status) }), 'critical');
      } else if (result.state === 'applied') {
        this.$store.toasts.push(t('automations.save_status.applied'));
      } else {
        this.$store.toasts.push(t('automations.save_status.no_response'), 'warning');
      }
    },

    toggleHistory(rule, box) {
      return this.setHistoryOpen(rule, !this.historyExpanded[rule.id], box);
    },

    // box ist die Flaeche aus Streifen und Achse. Die Eintraege entstehen beim
    // ersten Oeffnen und bleiben danach bestehen, sonst koennte das Aufklappen
    // nicht animieren.
    async setHistoryOpen(rule, open, box) {
      if (!!this.historyExpanded[rule.id] === open) return;
      if (open && !this.historyRendered[rule.id]) {
        this.historyRendered[rule.id] = true;
        await new Promise((resolve) => this.$nextTick(resolve));
        if (box) box.getBoundingClientRect();
      }
      this.historyExpanded[rule.id] = open;
      if (!open) delete this.historySelected[rule.id];
      if (box) this.flyHistoryMarks(box, open);
    },

    // Die Punkte fliegen zwischen Streifen und Achse, mit Kurve und Dauer der
    // Flaeche (automations.css), damit sie innerhalb der wachsenden Kante
    // bleiben. Ein laufender Flug startet vom aktuellen Wert neu, deshalb laesst
    // sich jede Bewegung mitten drin umkehren.
    flyHistoryMarks(box, open) {
      const dots = box.querySelectorAll('.auto-axis-dot');
      const reduced = window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
      if (reduced) {
        dots.forEach((dot) => { dot.style.opacity = ''; });
        return;
      }
      const duration = open ? 280 : 220;
      const flights = box.historyFlights || (box.historyFlights = new Map());
      const position = (element) => {
        let x = 0;
        let y = 0;
        for (let node = element; node && node !== box; node = node.offsetParent) {
          x += node.offsetLeft;
          y += node.offsetTop;
        }
        return `translate(${x}px, ${y}px)`;
      };
      box.querySelectorAll('.auto-fires-dot[data-at]').forEach((mark) => {
        const at = mark.dataset.at;
        const target = box.querySelector(`.auto-axis-dot[data-at="${at}"]`);
        if (!target) return;
        const running = flights.get(at);
        let from = position(open ? mark : target);
        if (running) {
          from = window.getComputedStyle(running.ghost).transform;
          running.animation.cancel();
          running.ghost.remove();
        }
        const ghost = document.createElement('span');
        ghost.className = mark.className;
        ghost.classList.remove('on');
        ghost.classList.add('is-ghost');
        box.appendChild(ghost);
        target.style.opacity = '0';
        const animation = ghost.animate(
          [{ transform: from }, { transform: position(open ? target : mark) }],
          { duration, easing: 'cubic-bezier(.32, .72, 0, 1)', fill: 'forwards' },
        );
        flights.set(at, { ghost, animation });
        animation.onfinish = () => {
          flights.delete(at);
          ghost.remove();
          if (open) target.style.opacity = '';
        };
      });
    },

    // Die Linie laeuft vom ersten bis zum letzten Punkt. Der Beobachter misst
    // neu, wenn Eintraege dazukommen oder der Text anders umbricht.
    watchHistoryAxis(axis) {
      if (!window.ResizeObserver) return;
      const top = (element) => {
        let y = 0;
        for (let node = element; node && node !== axis; node = node.offsetParent) y += node.offsetTop;
        return y;
      };
      new window.ResizeObserver(() => {
        const dots = axis.querySelectorAll('.auto-axis-dot');
        const line = axis.querySelector('.auto-axis-line');
        if (!line || !dots.length) return;
        line.style.top = `${top(dots[0]) + 7}px`;
        line.style.height = `${top(dots[dots.length - 1]) - top(dots[0])}px`;
      }).observe(axis);
    },

    // Punkt im Streifen: oeffnet den Verlauf und zeigt den Eintrag.
    async selectHistoryMark(rule, at, box) {
      this.historySelected[rule.id] = at;
      await this.setHistoryOpen(rule, true, box);
      const row = box && box.querySelector(`.auto-axis-row[data-at="${at}"]`);
      if (!row || !row.scrollIntoView) return;
      const reduced = window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
      window.setTimeout(() => row.scrollIntoView({ block: 'nearest', behavior: reduced ? 'auto' : 'smooth' }), 300);
    },

    // Eintrag auf der Achse: markiert ihn und seinen Punkt, zweiter Klick hebt auf.
    toggleHistoryEntry(rule, at) {
      if (this.historySelected[rule.id] === at) delete this.historySelected[rule.id];
      else this.historySelected[rule.id] = at;
    },

    historyEntries(rule) {
      return this.liveHistory[rule.id] || [];
    },

    historyDays(rule) {
      return window.__automationChart.historyDays(this.historyEntries(rule).slice(), this.nowTick / 1000);
    },

    historyResultInfo(result) {
      return window.__automationsView.historyResultInfo(result);
    },

    historyEventParts(event) {
      return window.__automationsView.historyEventParts(event);
    },

    historyTimestamp(event) {
      return window.I18n.formatTime(event.at * 1000, { hour: '2-digit', minute: '2-digit', second: '2-digit' });
    },
  });

  window.Alpine.data('automationsPanel', automationsPanel);
})();
