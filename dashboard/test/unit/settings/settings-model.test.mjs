// The change model of the general settings (settings-model.js). It is pure
// data work: changes() lists what differs for the save bar, patch() returns
// what to send, error() checks the number ranges. The payload test reads the
// real settings page so a new field without a model entry fails here.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';
import { JSDOM } from 'jsdom';
import { catalog, installI18n } from '../../helpers/i18n.mjs';
import { jsPath } from '../../helpers/paths.mjs';

const saveBarSource = fs.readFileSync(jsPath('save-bar.js'), 'utf8');
const modelSource = fs.readFileSync(jsPath('settings-model.js'), 'utf8');
const pageSource = fs.readFileSync(jsPath('settings.page.js'), 'utf8');
const fieldSource = fs.readFileSync(jsPath('settings-field.js'), 'utf8');

function newDom() {
  const dom = new JSDOM('<!doctype html><html><body></body></html>', { runScripts: 'outside-only', url: 'http://localhost/' });
  installI18n(dom.window);
  return dom;
}

function loadModel() {
  const dom = newDom();
  const context = dom.getInternalVMContext();
  vm.runInContext(saveBarSource, context);
  vm.runInContext(modelSource, context);
  const model = dom.window.SettingsModel;
  // Results come from the vm realm, so copy them into this realm for deepEqual.
  const plain = (value) => JSON.parse(JSON.stringify(value));
  return {
    ...model,
    changes: (saved, current) => plain(model.changes(saved, current)),
    patch: (saved, current) => plain(model.patch(saved, current)),
  };
}

// A complete settings document, as payload() plus ui_language.
const base = () => ({
  ui_language: 'de',
  device_view_mode: 'compact',
  theme: 'mint',
  dashboard_title: '',
  dashboard_subtitle: '',
  dashboard_title_hidden: false,
  dashboard_subtitle_hidden: false,
  language_switch_hidden: false,
  number_format: 'auto',
  number_grouping: 'match',
  show_config_entities_on_tile: false,
  show_diagnostic_entities_on_tile: false,
  show_runtime_status: true,
  wide_panels: [],
  history_sample_interval_seconds: 10,
  history_raw_window_hours: 24,
  history_minute_window_days: 7,
  history_retention_mode: 'time',
  history_retention_hours: 720,
  history_budget_mb: 512,
  history_exchange_disabled: false,
  energy_stats_recording: 'always',
  chain_suggestions_disabled: false,
  chain_learning_disabled: false,
  automation_patterns_disabled: false,
  automation_habits_disabled: false,
  automation_reliability_disabled: false,
  automation_energy_disabled: false,
  learning_excluded_devices: [],
  learning_profile_days: 90,
  learning_season_year_disabled: false,
  learning_minutes_mode: 'auto',
  learning_minutes_location: 'auto',
  learning_minutes_days: 30,
  learning_ha_reconcile_disabled: false,
});

test('equal documents give no changes and an empty patch', () => {
  const M = loadModel();
  assert.deepEqual(M.changes(base(), base()), []);
  assert.deepEqual(M.patch(base(), base()), {});
});

test('no saved document gives no changes', () => {
  const M = loadModel();
  assert.deepEqual(M.changes(null, base()), []);
  assert.deepEqual(M.patch(null, base()), {});
});

test('a number given as text is not a change', () => {
  const M = loadModel();
  const current = { ...base(), history_sample_interval_seconds: '10' };
  assert.deepEqual(M.changes(base(), current), []);
});

test('a changed theme shows both colour scheme names', () => {
  const M = loadModel();
  const current = { ...base(), theme: 'tageslicht' };
  assert.deepEqual(M.changes(base(), current), [
    { key: 'theme', label: 'Farbschema', from: 'Mint', to: 'Tageslicht' },
  ]);
  assert.equal(M.patch(base(), current).theme, 'tageslicht');
});

test('a switched exchange flag reads on and off and is in the patch', () => {
  const M = loadModel();
  const current = { ...base(), history_exchange_disabled: true };
  const [change] = M.changes(base(), current);
  assert.equal(change.key, 'history_exchange_disabled');
  assert.equal(change.from, 'An');
  assert.equal(change.to, 'Aus');
  assert.equal(M.patch(base(), current).history_exchange_disabled, true);
});

test('wide panels in another order are no change, a new entry is', () => {
  const M = loadModel();
  const saved = { ...base(), wide_panels: ['history', 'energy'] };
  assert.deepEqual(M.changes(saved, { ...base(), wide_panels: ['energy', 'history'] }), []);
  const [change] = M.changes(saved, { ...base(), wide_panels: ['energy', 'history', 'stats'] });
  assert.equal(change.key, 'wide_panels');
  assert.equal(change.label, 'Tabs ohne Breitendeckelung');
});

test('excluded devices: count text, and a swapped device without a from text', () => {
  const M = loadModel();
  const [added] = M.changes(base(), { ...base(), learning_excluded_devices: ['a', 'b'] });
  assert.equal(added.from, 'Keine');
  assert.equal(added.to, '2 Geräte ausgenommen');

  const saved = { ...base(), learning_excluded_devices: ['a', 'b'] };
  const [swapped] = M.changes(saved, { ...base(), learning_excluded_devices: ['a', 'c'] });
  assert.equal(swapped.to, 'geändert');
  assert.equal('from' in swapped, false);
});

test('ui_language is in the changes but never in the patch', () => {
  const M = loadModel();
  const current = { ...base(), ui_language: 'en' };
  const [change] = M.changes(base(), current);
  assert.equal(change.key, 'ui_language');
  assert.equal(change.label, 'Sprache');
  assert.equal(change.to, 'English');
  assert.equal('ui_language' in M.patch(base(), current), false);
});

test('error() reports the first number outside its range', () => {
  const M = loadModel();
  assert.equal(M.error({ ...base(), history_sample_interval_seconds: 0 }), 'Abtastrate: erlaubt sind 5 bis 3600');
  assert.equal(M.error(base()), '');
});

test('error() treats an empty or non-number value as out of range', () => {
  const M = loadModel();
  assert.equal(M.error({ ...base(), history_budget_mb: '' }), 'Speicherbudget: erlaubt sind 16 bis 8192');
  assert.equal(M.error({ ...base(), history_budget_mb: 'viel' }), 'Speicherbudget: erlaubt sind 16 bis 8192');
});

test('every key the settings page saves is a field or an external key', () => {
  const M = loadModel();
  const dom = newDom();
  const factories = {};
  dom.window.Alpine = { data: (name, fn) => { factories[name] = fn; } };
  dom.window.fetch = async () => { throw new Error('fetch should not be called'); };
  const context = dom.getInternalVMContext();
  vm.runInContext(fieldSource, context);
  vm.runInContext(pageSource, context);
  const keys = Object.keys(factories.settingsPanel().payload());
  const known = new Set([...M.FIELDS.map((field) => field.key), ...M.EXTERNAL]);
  assert.deepEqual(keys.filter((key) => !known.has(key)), []);
});

test('every catalog key named in the model exists in de and en', () => {
  const M = loadModel();
  const de = catalog('de');
  const en = catalog('en');
  const keys = [];
  for (const field of M.FIELDS) {
    keys.push(...[field.label].flat(), ...(field.unit ? [field.unit] : []));
  }
  for (const key of keys) {
    assert.ok(key in de, `${key} missing in de`);
    assert.ok(key in en, `${key} missing in en`);
  }
});

test('the minute location auto is never named as the old value', () => {
  const M = loadModel();
  const [change] = M.changes(base(), {...base(), learning_minutes_location: 'ram'});
  assert.equal(change.key, 'learning_minutes_location');
  assert.equal(change.from, undefined);
});
