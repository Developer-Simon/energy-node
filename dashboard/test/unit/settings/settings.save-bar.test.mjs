// The save bar of the general, display and history settings: barSource() lists
// the changes against the saved state, save() sends only the changed fields
// and discard() puts the saved state back. Runs settings.page.js in a jsdom
// vm context like the other settings page tests.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';
import { JSDOM } from 'jsdom';
import { attachStores } from '../../helpers/notify-stores.mjs';
import { installI18n } from '../../helpers/i18n.mjs';
import { jsPath } from '../../helpers/paths.mjs';

const source = (name) => fs.readFileSync(jsPath(name), 'utf8');

const jsonResponse = (body, ok = true) => ({ ok, status: ok ? 200 : 400, json: async () => body });

// The server document as GET /api/v1/settings returns it.
const savedDocument = () => ({
  health_score_threshold: 180, sweep_interval_seconds: 300,
  show_runtime_status: true, device_view_mode: 'compact', theme: 'mint',
  show_config_entities_on_tile: false, show_diagnostic_entities_on_tile: false,
  live_update_interval_seconds: 3, wide_panels: [],
  number_format: 'auto', number_grouping: 'match',
  history_sample_interval_seconds: 10, history_retention_mode: 'time',
  history_retention_hours: 6, history_budget_mb: 512,
  history_raw_window_hours: 24, history_minute_window_days: 7,
  language_switch_hidden: false,
});

// A fake server: it keeps the document, records every PUT and can fail on demand.
function makeServer(overrides = {}) {
  return {
    settings: savedDocument(),
    session: {},
    puts: [],
    getFails: false,
    putFails: false,
    onPut: null,
    ...overrides,
  };
}

function serverFetch(server) {
  return async (url, options = {}) => {
    const target = String(url);
    if (target.endsWith('/api/v1/settings') && options.method === 'PUT') {
      const body = JSON.parse(options.body);
      server.puts.push(body);
      if (server.onPut) server.onPut(body);
      if (server.putFails) return jsonResponse({ message: 'boom' }, false);
      server.settings = body;
      return jsonResponse(body);
    }
    if (target.endsWith('/api/v1/settings')) {
      if (server.getFails) throw new Error('offline');
      return jsonResponse(server.settings);
    }
    if (target.endsWith('/api/v1/auth/session')) return jsonResponse(server.session);
    return jsonResponse({});
  };
}

function createPanel(server = makeServer()) {
  const dom = new JSDOM('<!doctype html><html><body></body></html>', {
    runScripts: 'outside-only',
    url: 'https://dashboard.local/',
  });
  const context = dom.getInternalVMContext();
  const factories = {};
  dom.window.Alpine = { data: (name, fn) => { factories[name] = fn; } };
  dom.window.fetch = serverFetch(server);
  const i18n = installI18n(dom.window);
  vm.runInContext(source('settings-field.js'), context);
  vm.runInContext(source('save-bar.js'), context);
  vm.runInContext(source('settings-model.js'), context);
  vm.runInContext(source('settings.page.js'), context);
  const component = factories.settingsPanel();
  const stores = attachStores(component);
  return { component, window: dom.window, stores, i18n, server };
}

// Plain arrays for deepEqual: the component runs in its own realm.
const plain = (value) => JSON.parse(JSON.stringify(value));
const keysOf = (changes) => plain(changes).map((change) => change.key).sort();

test('after load() the bar is empty, a theme change shows one entry', async () => {
  const { component } = createPanel();
  await component.load();
  assert.deepEqual(plain(component.barSource().changes), []);
  component.theme = 'tageslicht';
  const changes = plain(component.barSource().changes);
  assert.equal(changes.length, 1);
  assert.equal(changes[0].key, 'theme');
});

test('a failed GET leaves the bar empty and save() sends nothing', async () => {
  const server = makeServer({ getFails: true });
  const { component, stores } = createPanel(server);
  await component.load();
  assert.equal(component.savedPayload, null);
  component.theme = 'tageslicht';
  assert.deepEqual(plain(component.barSource().changes), []);
  await component.save();
  assert.deepEqual(server.puts, []);
  assert.equal(component.savedPayload, null);
  assert.equal(stores.toasts.criticals.length, 1);
});

test('discard() after a save shows no phantom change for a field the server changed', async () => {
  const server = makeServer();
  const { component } = createPanel(server);
  await component.load();
  server.settings = { ...server.settings, history_retention_hours: 48 };
  component.theme = 'tageslicht';
  await component.save();
  component.theme = 'mint';
  component.discard();
  assert.deepEqual(plain(component.barSource().changes), []);
  assert.equal(component.historyRetentionHours, 48);
});

test('the bar is shown on general, display and history only', async () => {
  const { component } = createPanel();
  await component.load();
  for (const page of ['general', 'display', 'history']) {
    component.activeSettingsPage = page;
    assert.equal(component.barSource().hidden, false, page);
  }
  component.activeSettingsPage = 'network';
  assert.equal(component.barSource().hidden, true);
});

test('save() sends the theme with the retention the server holds now', async () => {
  const server = makeServer();
  const { component } = createPanel(server);
  await component.load();
  server.settings = { ...server.settings, history_retention_hours: 48 };
  component.theme = 'tageslicht';
  await component.save();
  assert.equal(server.puts.length, 1);
  assert.equal(server.puts[0].history_retention_hours, 48);
  assert.equal(server.puts[0].theme, 'tageslicht');
});

test('a change made while the save runs stays as the only change', async () => {
  const server = makeServer();
  const { component } = createPanel(server);
  server.onPut = () => { component.dashboardTitle = 'Mitte'; };
  await component.load();
  component.theme = 'tageslicht';
  await component.save();
  assert.deepEqual(keysOf(component.barSource().changes), ['dashboard_title']);
});

test('a failed PUT keeps every change and shows the error', async () => {
  const server = makeServer({ putFails: true });
  const { component, stores } = createPanel(server);
  await component.load();
  component.theme = 'tageslicht';
  component.dashboardTitle = 'Neu';
  await component.save();
  assert.deepEqual(keysOf(component.barSource().changes), ['dashboard_title', 'theme']);
  assert.equal(stores.toasts.criticals.length, 1);
});

test('discard() restores the fields, the wide panel selection, the language and the excluded devices', async () => {
  const server = makeServer();
  server.settings = { ...savedDocument(), wide_panels: ['overview'], learning_excluded_devices: ['a'] };
  const { component, window, i18n } = createPanel(server);
  let excluded = null;
  window.addEventListener('settings-learning-loaded', (event) => { excluded = event.detail.ids; });
  await component.load();
  const selections = [];
  component.widePanelsChoices = {
    removeActiveItems: () => selections.push('clear'),
    setChoiceByValue: (values) => selections.push(values),
  };
  component.theme = 'tageslicht';
  component.widePanels = ['energy'];
  component.uiLanguage = 'en';
  component.learningExcludedDevices = ['b'];
  component.discard();
  assert.equal(component.theme, 'mint');
  assert.deepEqual(plain(component.widePanels), ['overview']);
  assert.deepEqual(plain(selections.at(-1)), ['overview']);
  assert.equal(component.uiLanguage, i18n.lang);
  assert.deepEqual(plain(excluded), ['a']);
  assert.deepEqual(plain(component.barSource().changes), []);
});

test('a language change alone is saved without a PUT, also without edit rights', async () => {
  const server = makeServer({ session: { roles: [] } });
  const { component, i18n } = createPanel(server);
  const switched = [];
  i18n.setLanguage = (lang) => { switched.push(lang); };
  await component.load();
  component.uiLanguage = 'en';
  assert.equal(component.barSource().blocked, false);
  await component.save();
  assert.deepEqual(server.puts, []);
  assert.deepEqual(switched, ['en']);
});

test('without edit rights a change to the settings is blocked, with edit_settings it is not', async () => {
  const none = createPanel(makeServer({ session: { roles: [] } }));
  await none.component.load();
  none.component.theme = 'tageslicht';
  assert.equal(none.component.barSource().blocked, true);

  const design = createPanel(makeServer({ session: { roles: ['edit_settings'] } }));
  await design.component.load();
  design.component.theme = 'tageslicht';
  assert.equal(design.component.barSource().blocked, false);
});

test('an empty sample interval blocks the bar and names the field', async () => {
  const { component } = createPanel();
  await component.load();
  component.historySampleIntervalSeconds = '';
  const source = component.barSource();
  assert.equal(source.blocked, true);
  assert.equal(source.bad, true);
  assert.match(source.note, /Abtastrate/);
});

test('settings saved on other pages create no change and survive discard()', async () => {
  const { component, window } = createPanel();
  await component.load();
  component.followUpdateCheckSetting();
  component.followLearningExcluded();
  component.followExchange();
  window.dispatchEvent(new window.CustomEvent('performance-live-update-changed', { detail: 9 }));
  window.dispatchEvent(new window.CustomEvent('learning-acknowledged', { detail: { ids: ['x'] } }));
  window.document.dispatchEvent(new window.CustomEvent('update-check-setting-changed', { detail: { disabled: true } }));
  window.document.dispatchEvent(new window.CustomEvent('changelog-history-setting-changed', { detail: { value: 'all' } }));
  assert.deepEqual(plain(component.barSource().changes), []);
  component.discard();
  assert.equal(component.liveUpdateIntervalSeconds, 9);
  assert.deepEqual(plain(component.learningAcknowledged), ['x']);
  assert.equal(component.updateCheckDisabled, true);
  assert.equal(component.changelogHistory, 'all');
});

test('the note says the page reloads for a language or number format change, and is empty otherwise', async () => {
  const { component } = createPanel();
  await component.load();
  component.theme = 'tageslicht';
  assert.equal(component.barSource().note, '');
  component.numberFormat = 'point';
  assert.equal(component.barSource().note, 'Die Seite lädt danach neu');
  component.numberFormat = 'auto';
  component.uiLanguage = 'en';
  assert.equal(component.barSource().note, 'Die Seite lädt danach neu');
});
