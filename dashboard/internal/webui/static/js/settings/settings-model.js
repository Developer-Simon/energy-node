// Change model of the general settings. The save bar lists what differs from
// the saved document, patch() returns what to send, and error() checks the
// number ranges. Pure data work, no DOM. Loaded before settings.page.js.
(() => {
  const t = (key, params) => (window.I18n ? window.I18n.t(key, params) : key);
  const tn = (key, n, params) => (window.I18n ? window.I18n.tn(key, n, params) : key);
  const valueText = (value) => window.SaveBar.valueText(value);
  const isEmpty = (value) => value === undefined || value === null || value === '';

  // i18n-keys: settings.device_view.compact, settings.device_view.control,
  // settings.theme.mint, settings.theme.signalgelb, settings.theme.stromblau,
  // settings.theme.tageslicht, settings.number_format.auto,
  // settings.number_format.comma, settings.number_format.point,
  // settings.number_format.grouping_match, settings.number_format.grouping_thin,
  // settings.history.retention.mode.time, settings.history.retention.mode.size,
  // settings.history.energy_stats.mode.always, settings.history.energy_stats.mode.pause,
  // settings.history.energy_stats.mode.off, settings.learning.minutes.mode.always,
  // settings.learning.minutes.mode.pause, settings.learning.minutes.mode.off,
  // settings.learning.minutes.loc.system, settings.learning.minutes.loc.drive,
  // settings.learning.minutes.loc.ram, nav.<tab key>
  // Choice text: a value from the given catalog prefix, with aliases for the
  // values whose key does not follow the value's name.
  const choice = (prefix, alias = {}) => (value) => {
    if (isEmpty(value)) return valueText(value);
    return t(alias[value] || `${prefix}${value}`);
  };

  // Number text with its unit, or the empty text.
  const number = (unit) => (value) => (isEmpty(value) ? valueText(value) : `${value} ${t(unit)}`);

  const onOff = (value) => valueText(Boolean(value));
  const inverted = (value) => valueText(!Boolean(value));

  const language = (value) => {
    if (isEmpty(value)) return valueText(value);
    try {
      return new Intl.DisplayNames([value], { type: 'language' }).of(value);
    } catch {
      return String(value);
    }
  };

  const tabNames = (keys) => (keys || []).map((key) => t(`nav.${key}`));

  // Field kinds: bool (on/off), inverted (the stored flag is the opposite
  // of what is shown), choice, text, list (order does not matter), number,
  // count (a list shown as a count), language.
  const FIELDS = [
    { key: 'device_view_mode', label: 'settings.device_view.label', kind: 'choice', text: choice('settings.device_view.') },
    { key: 'theme', label: 'settings.theme.label', kind: 'choice', text: choice('settings.theme.') },
    { key: 'dashboard_title', label: 'settings.masthead.title_label', kind: 'text', text: valueText },
    { key: 'dashboard_subtitle', label: 'settings.masthead.subtitle_label', kind: 'text', text: valueText },
    { key: 'dashboard_title_hidden', label: 'settings.masthead.show_title', kind: 'inverted', text: inverted },
    { key: 'dashboard_subtitle_hidden', label: 'settings.masthead.show_subtitle', kind: 'inverted', text: inverted },
    { key: 'ui_language', label: 'language.label', kind: 'language', text: language },
    { key: 'language_switch_hidden', label: 'settings.language_switch.label', kind: 'inverted', text: inverted },
    { key: 'number_format', label: 'settings.number_format.label', kind: 'choice', text: choice('settings.number_format.') },
    { key: 'number_grouping', label: 'settings.number_format.grouping_label', kind: 'choice', text: choice('settings.number_format.grouping_') },
    { key: 'show_config_entities_on_tile', label: 'settings.tiles.config', kind: 'bool', text: onOff },
    { key: 'show_diagnostic_entities_on_tile', label: 'settings.tiles.diagnostic', kind: 'bool', text: onOff },
    { key: 'show_runtime_status', label: 'settings.runtime_status.show', kind: 'bool', text: onOff },
    { key: 'wide_panels', label: 'settings.wide_tabs.label', kind: 'list', text: (keys) => valueText(tabNames(keys).join(', ') || '') },
    { key: 'history_sample_interval_seconds', label: 'settings.history.sample_interval.label', kind: 'number', min: 5, max: 3600, unit: 'settings.history.sample_interval.unit' },
    { key: 'history_raw_window_hours', label: 'settings.history.raw_window.label', kind: 'number', min: 1, max: 168, unit: 'settings.history.raw_window.unit' },
    { key: 'history_minute_window_days', label: 'settings.history.minute_window.label', kind: 'number', min: 1, max: 365, unit: 'settings.history.minute_window.unit' },
    { key: 'history_retention_mode', label: 'settings.history.retention.mode.label', kind: 'choice', text: choice('settings.history.retention.mode.') },
    { key: 'history_retention_hours', label: 'settings.history.retention.time.label', kind: 'number', min: 1, max: 8760, unit: 'settings.history.retention.time.unit' },
    { key: 'history_budget_mb', label: 'settings.history.retention.size.label', kind: 'number', min: 16, max: 8192, unit: 'settings.history.retention.size.unit' },
    { key: 'history_exchange_disabled', label: 'settings.history.exchange.label', kind: 'inverted', text: inverted },
    { key: 'energy_stats_recording', label: 'settings.history.energy_stats.mode.label', kind: 'choice',
      text: choice('settings.history.energy_stats.mode.', { pause_with_companion: 'settings.history.energy_stats.mode.pause' }) },
    { key: 'chain_suggestions_disabled', label: ['settings.learning.chains.title', 'settings.learning.chains.suggestions'], kind: 'inverted', text: inverted },
    { key: 'chain_learning_disabled', label: ['settings.learning.chains.title', 'settings.learning.chains.learning'], kind: 'inverted', text: inverted },
    { key: 'automation_patterns_disabled', label: ['settings.learning.auto.title', 'settings.learning.auto.patterns'], kind: 'inverted', text: inverted },
    { key: 'automation_habits_disabled', label: ['settings.learning.auto.title', 'settings.learning.auto.habits'], kind: 'inverted', text: inverted },
    { key: 'automation_reliability_disabled', label: ['settings.learning.auto.title', 'settings.learning.auto.reliability'], kind: 'inverted', text: inverted },
    { key: 'automation_energy_disabled', label: ['settings.learning.auto.title', 'settings.learning.auto.energy'], kind: 'inverted', text: inverted },
    { key: 'learning_excluded_devices', label: 'settings.learning.auto.excluded', kind: 'count' },
    { key: 'learning_profile_days', label: 'settings.learning.record.days', kind: 'number', min: 14, max: 365, unit: 'settings.unit.days' },
    { key: 'learning_season_year_disabled', label: 'settings.learning.record.season_year', kind: 'inverted', text: inverted },
    { key: 'learning_minutes_mode', label: 'settings.learning.minutes.toggle', kind: 'choice',
      text: choice('settings.learning.minutes.mode.', { auto: 'settings.number_format.auto', pause_with_companion: 'settings.learning.minutes.mode.pause' }) },
    { key: 'learning_minutes_location', label: 'settings.learning.minutes.where', kind: 'choice',
      text: choice('settings.learning.minutes.loc.', { auto: 'settings.number_format.auto' }) },
    { key: 'learning_minutes_days', label: 'settings.learning.minutes.days', kind: 'number', min: 1, max: 365, unit: 'settings.unit.days' },
    { key: 'learning_ha_reconcile_disabled', label: 'settings.learning.minutes.reconcile', kind: 'inverted', text: inverted },
  ];

  // Keys that other pages set, so they never take part in a save of this page.
  const EXTERNAL = [
    'live_update_interval_seconds',
    'history_extra_entities',
    'history_views',
    'learning_acknowledged',
    'learning_level',
    'learning_round_seconds',
    'update_check_disabled',
    'changelog_history',
  ];

  const labelText = (label) => (Array.isArray(label) ? label.map((key) => t(key)).join(', ') : t(label));

  // Same value for the change check: numbers as numbers, lists as sets.
  const sameValue = (field, a, b) => {
    if (field.kind === 'number') {
      const x = Number(a);
      const y = Number(b);
      return x === y || (Number.isNaN(x) && Number.isNaN(y));
    }
    if (field.kind === 'bool' || field.kind === 'inverted') return Boolean(a) === Boolean(b);
    if (field.kind === 'list' || field.kind === 'count') {
      return [...(a || [])].sort().join('\n') === [...(b || [])].sort().join('\n');
    }
    return String(a ?? '') === String(b ?? '');
  };

  // The stored value to send: normalised the way payload() writes it.
  const normalised = (field, value) => {
    if (field.kind === 'number') return Number(value);
    if (field.kind === 'bool' || field.kind === 'inverted') return Boolean(value);
    if (field.kind === 'list' || field.kind === 'count') return [...(value || [])];
    return value;
  };

  // Text of one side of a change. A count field shows the number of entries.
  const countText = (list) => {
    const n = (list || []).length;
    return n ? tn('settings.learning.exclude.count', n, { n }) : t('settings.learning.exclude.none');
  };

  const shownText = (field, value) => {
    if (field.kind === 'count') return countText(value);
    if (field.kind === 'number') return number(field.unit)(value);
    if (field.kind === 'list') return valueText(tabNames(value).join(', ') || '');
    return field.text(value);
  };

  // The changes of the document against the saved one. An exchange of
  // devices at the same count has no from text, only "changed".
  const changes = (saved, current) => {
    if (saved === null || saved === undefined) return [];
    const out = [];
    for (const field of FIELDS) {
      if (sameValue(field, saved[field.key], current[field.key])) continue;
      const change = { key: field.key, label: labelText(field.label) };
      if (field.kind === 'count' && (saved[field.key] || []).length === (current[field.key] || []).length) {
        change.to = t('save_bar.changed');
      } else {
        // The minute fields have no radio for "auto", so it is not named.
        const hidden = field.key.startsWith('learning_minutes_') && saved[field.key] === 'auto';
        if (!hidden) change.from = shownText(field, saved[field.key]);
        change.to = shownText(field, current[field.key]);
      }
      out.push(change);
    }
    return out;
  };

  const patch = (saved, current) => {
    if (saved === null || saved === undefined) return {};
    const out = {};
    for (const field of FIELDS) {
      if (field.key === 'ui_language') continue;
      if (sameValue(field, saved[field.key], current[field.key])) continue;
      out[field.key] = normalised(field, current[field.key]);
    }
    return out;
  };

  // The first number field outside its range, as a text for the save bar.
  // An empty or non-number value is out of range too.
  const error = (current) => {
    for (const field of FIELDS) {
      if (field.kind !== 'number') continue;
      const raw = current[field.key];
      const n = typeof raw === 'number' ? raw : (typeof raw === 'string' && raw.trim() !== '' ? Number(raw) : NaN);
      if (Number.isFinite(n) && n >= field.min && n <= field.max) continue;
      return t('save_bar.range', { name: t(field.label), min: field.min, max: field.max });
    }
    return '';
  };

  window.SettingsModel = { FIELDS, EXTERNAL, changes, patch, error };
})();
