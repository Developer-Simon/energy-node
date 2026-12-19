// Regression tests for mqtt.page.js: role/HTTPS-gated controls, the
// password field never round-tripping a value back from the server, the
// single central broker (test first, save, legacy adopt or discard) and the
// switch requests that work without a broker.
// Run with `npm test` from dashboard/ (Node's built-in test runner plus
// jsdom - no browser or build step required), same approach as
// devicemap.page.test.mjs and config.page.test.mjs.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';
import { JSDOM } from 'jsdom';
import { attachStores, fakeModalStore, fakeToastStore } from '../../helpers/notify-stores.mjs';
import { installI18n, catalog } from '../../helpers/i18n.mjs';
import { jsPath, webuiPath } from '../../helpers/paths.mjs';

const scriptSource = fs.readFileSync(
  jsPath('mqtt.page.js'),
  'utf8',
);

function createMqttPanel({ fetchImpl, url, basePath } = {}) {
  const dom = new JSDOM('<!doctype html><html><body></body></html>', {
    runScripts: 'outside-only',
    url: url || 'https://dashboard.local/',
  });
  const context = dom.getInternalVMContext();
  const factories = {};
  dom.window.Alpine = { data: (name, fn) => { factories[name] = fn; } };
  dom.window.fetch = fetchImpl || (async () => { throw new Error('fetch should not be called'); });
  // base.html sets this from <html data-base-path> before any panel script
  // runs; leaving it undefined is the direct-access case every other test
  // here exercises.
  if (basePath !== undefined) dom.window.__DASHBOARD_BASE_PATH__ = basePath;
  // Initialize i18n with German catalog so t() calls return translated strings
  installI18n(dom.window);
  vm.runInContext(scriptSource, context);
  const component = factories.mqttPanel();
  const stores = attachStores(component);
  return { component, window: dom.window, stores };
}

const configResponse = {
  broker: { host: 'broker.local', port: 1883, username: 'user', password_configured: true },
  source: 'config',
  legacy: null,
  publish_energy_device: true,
  publish_chain_sensors: false,
  simulation_active: false,
  metrics: {},
  energy_sensors: {},
  energy_sensor_options: [],
};

const jsonResponse = (body, ok = true) => ({ ok, status: ok ? 200 : 400, json: async () => body });

const sessionResponse = (overrides = {}) => jsonResponse({
  csrf_token: 'tok', trusted: true, mqtt_config: true, system_actions: true, ...overrides,
});

const legacyResponse = { host: 'old.local', port: 1884, username: 'alt', tls: false };

// Antwortet auf die Ladeaufrufe; extra ueberschreibt einzelne Adressen. calls
// sammelt alle aufgerufenen Adressen in Reihenfolge.
function brokerFetch(extra = {}, calls = []) {
  return async (url, options) => {
    calls.push(url);
    if (url in extra) return extra[url](options);
    if (url === '/api/v1/mqtt') return jsonResponse(configResponse);
    if (url === '/api/v1/auth/session') return sessionResponse();
    if (url === '/api/v1/mqtt/status') return jsonResponse({ connected: true });
    throw new Error(`unexpected fetch ${url}`);
  };
}

test('sourceLabel translates the effective-config sources', () => {
  const { component } = createMqttPanel();
  assert.equal(component.sourceLabel('settings'), 'Dashboard-Einstellungen');
  assert.equal(component.sourceLabel('config'), 'Zentrale Konfigurationsdatei');
  assert.equal(component.sourceLabel(''), '-');
});

test('load() shows the central broker and never a password value', async () => {
  const { component } = createMqttPanel({ fetchImpl: brokerFetch() });
  await component.load();
  assert.equal(component.broker.host, 'broker.local');
  assert.equal(component.broker.port, 1883);
  assert.equal(component.broker.username, 'user');
  assert.equal(component.broker.password_configured, true);
  assert.equal(component.broker.password, undefined);
  assert.equal(component.brokerForm.password, '');
  assert.equal(component.source, 'config');
  assert.equal(component.csrfToken, 'tok');
  assert.equal(component.canConfigure, true);
});

test('load() keeps the legacy connection that the server reports', async () => {
  const { component } = createMqttPanel({
    fetchImpl: brokerFetch({ '/api/v1/mqtt': () => jsonResponse({ ...configResponse, legacy: legacyResponse }) }),
  });
  await component.load();
  assert.deepEqual(component.legacy, legacyResponse);
});

test('canEditBroker needs mqtt_config and system_actions over HTTPS', async () => {
  const cases = [
    [{}, 'https://dashboard.local/', true],
    [{ system_actions: false }, 'https://dashboard.local/', false],
    [{ mqtt_config: false }, 'https://dashboard.local/', false],
    [{ trusted: false }, 'http://dashboard.local/', false],
  ];
  for (const [overrides, url, expected] of cases) {
    const { component } = createMqttPanel({
      url,
      fetchImpl: brokerFetch({ '/api/v1/auth/session': () => sessionResponse(overrides) }),
    });
    await component.load();
    assert.equal(component.canEditBroker, expected, JSON.stringify(overrides));
  }
});

test('startEdit() fills the form without a password, cancelEdit() closes it and keeps the broker', async () => {
  const { component } = createMqttPanel({ fetchImpl: brokerFetch() });
  await component.load();
  component.startEdit();
  assert.equal(component.editing, true);
  assert.deepEqual({ ...component.brokerForm }, { host: 'broker.local', port: 1883, username: 'user', password: '' });
  component.brokerForm.host = 'other.local';
  component.brokerForm.password = 'x';
  component.cancelEdit();
  assert.equal(component.editing, false);
  assert.equal(component.brokerForm.password, '');
  assert.equal(component.broker.host, 'broker.local');
});

test('testBroker() posts the form with CSRF and keeps the successful result', async () => {
  let body;
  const { component } = createMqttPanel({
    fetchImpl: brokerFetch({
      '/api/v1/mqtt/test': (options) => {
        assert.equal(options.method, 'POST');
        assert.equal(options.headers['X-CSRF-Token'], 'tok');
        body = JSON.parse(options.body);
        return jsonResponse({ ok: true, duration_ms: 42, discovery_messages_seen: 3 });
      },
    }),
  });
  await component.load();
  component.startEdit();
  component.brokerForm.host = 'new.local';
  await component.testBroker();
  assert.equal(body.host, 'new.local');
  assert.equal(body.port, 1883);
  assert.deepEqual(component.testResult, { ok: true, duration_ms: 42, discovery_messages_seen: 3 });
  assert.equal(component.busy, false);
});

test('testBroker() keeps a failed result for the page instead of a toast', async () => {
  const { component, stores } = createMqttPanel({
    fetchImpl: brokerFetch({
      '/api/v1/mqtt/test': () => jsonResponse({ ok: false, error_code: 'connection_refused', message: 'refused' }),
    }),
  });
  await component.load();
  component.startEdit();
  await component.testBroker();
  assert.equal(component.testResult.ok, false);
  assert.equal(component.testErrorText(component.testResult), catalog('de')['mqtt.test.error.connection_refused']);
  assert.deepEqual(stores.toasts.criticals, []);
});

test('saveBroker() and testBroker() and resolveLegacy() do nothing without canEditBroker', async () => {
  let calls = 0;
  const { component } = createMqttPanel({
    fetchImpl: async () => { calls += 1; throw new Error('should not be called'); },
  });
  component.canConfigure = true;
  component.systemActions = false;
  component.broker = { host: 'broker.local', port: 1883, username: '', password_configured: false };
  component.legacy = legacyResponse;
  component.editing = true;
  component.brokerForm = { host: 'new.local', port: 1883, username: '', password: '' };
  await component.saveBroker();
  await component.testBroker();
  await component.resolveLegacy('discard');
  assert.equal(calls, 0);
});

test('saveBroker() does nothing with an empty host', async () => {
  const calls = [];
  const { component } = createMqttPanel({ fetchImpl: brokerFetch({}, calls) });
  await component.load();
  calls.length = 0;
  component.startEdit();
  component.brokerForm.host = '';
  await component.saveBroker();
  assert.deepEqual(calls, []);
  assert.equal(component.editing, true);
});

test('saveBroker() tests first, then PUTs with CSRF and no password when the field is empty', async () => {
  const calls = [];
  let put;
  const { component, stores } = createMqttPanel({
    fetchImpl: brokerFetch({
      '/api/v1/mqtt/test': () => jsonResponse({ ok: true, duration_ms: 1, discovery_messages_seen: 0 }),
      '/api/v1/mqtt/broker': (options) => { put = options; return jsonResponse({ restart_pending: [] }); },
    }, calls),
  });
  await component.load();
  calls.length = 0;
  component.startEdit();
  component.brokerForm.host = 'new.local';
  await component.saveBroker();
  assert.deepEqual(calls.slice(0, 2), ['/api/v1/mqtt/test', '/api/v1/mqtt/broker']);
  assert.equal(put.method, 'PUT');
  assert.equal(put.headers['X-CSRF-Token'], 'tok');
  assert.deepEqual(JSON.parse(put.body), { host: 'new.local', port: 1883, username: 'user' });
  assert.deepEqual(stores.modal.calls, []);
});

test('saveBroker() sends a typed password', async () => {
  const bodies = [];
  const { component } = createMqttPanel({
    fetchImpl: brokerFetch({
      '/api/v1/mqtt/test': (options) => { bodies.push(JSON.parse(options.body)); return jsonResponse({ ok: true }); },
      '/api/v1/mqtt/broker': (options) => { bodies.push(JSON.parse(options.body)); return jsonResponse({ restart_pending: [] }); },
    }),
  });
  await component.load();
  component.startEdit();
  component.brokerForm.password = 's3cret';
  await component.saveBroker();
  assert.equal(bodies[0].password, 's3cret');
  assert.equal(bodies[1].password, 's3cret');
});

test('saveBroker() asks after a failed test and sends nothing when the user says no', async () => {
  const calls = [];
  const { component, stores } = createMqttPanel({
    fetchImpl: brokerFetch({
      '/api/v1/mqtt/test': () => jsonResponse({ ok: false, error_code: 'timeout', message: 'timeout' }),
    }, calls),
  });
  await component.load();
  calls.length = 0;
  stores.modal.answer = false;
  component.startEdit();
  await component.saveBroker();
  assert.deepEqual(calls, ['/api/v1/mqtt/test']);
  assert.equal(stores.modal.calls.length, 1);
  assert.equal(stores.modal.calls[0].body, catalog('de')['mqtt.broker.save_anyway']);
  assert.equal(component.editing, true);
  assert.equal(component.busy, false);
});

test('saveBroker() saves after a failed test when the user confirms', async () => {
  const calls = [];
  const { component, stores } = createMqttPanel({
    fetchImpl: brokerFetch({
      '/api/v1/mqtt/test': () => jsonResponse({ ok: false, error_code: 'timeout', message: 'timeout' }),
      '/api/v1/mqtt/broker': () => jsonResponse({ restart_pending: [] }),
    }, calls),
  });
  await component.load();
  calls.length = 0;
  stores.modal.answer = true;
  component.startEdit();
  await component.saveBroker();
  assert.deepEqual(calls.slice(0, 2), ['/api/v1/mqtt/test', '/api/v1/mqtt/broker']);
  assert.equal(component.editing, false);
});

test('saveBroker() warns with the restart targets, closes the form and clears the password', async () => {
  const calls = [];
  const { component, stores } = createMqttPanel({
    fetchImpl: brokerFetch({
      '/api/v1/mqtt/test': () => jsonResponse({ ok: true, duration_ms: 1, discovery_messages_seen: 0 }),
      '/api/v1/mqtt/broker': () => jsonResponse({ restart_pending: ['dashboard', 'mosquitto'] }),
    }, calls),
  });
  await component.load();
  component.startEdit();
  component.brokerForm.password = 's3cret';
  await component.saveBroker();
  assert.equal(component.editing, false);
  assert.equal(component.brokerForm.password, '');
  const warning = stores.toasts.items.find((item) => item.severity === 'warning');
  assert.equal(warning.message, 'Neustart erforderlich für: Dashboard, Mosquitto');
  assert.deepEqual(stores.toasts.criticals, []);
  assert.ok(calls.includes('/api/v1/mqtt'), 'the page reloads the broker after saving');
});

test('the legacy text names the dashboard and the central address', async () => {
  const { component } = createMqttPanel({
    fetchImpl: brokerFetch({ '/api/v1/mqtt': () => jsonResponse({ ...configResponse, legacy: legacyResponse }) }),
  });
  await component.load();
  assert.equal(component.legacyText, 'Dashboard: old.local:1884. Dienste: broker.local:1883. Künftig gibt es nur noch einen Broker für alle.');
});

test('resolveLegacy(adopt) confirms, then posts the action with CSRF', async () => {
  const calls = [];
  let put;
  const { component, stores } = createMqttPanel({
    fetchImpl: brokerFetch({
      '/api/v1/mqtt': () => jsonResponse({ ...configResponse, legacy: legacyResponse }),
      '/api/v1/mqtt/legacy': (options) => { put = options; return jsonResponse({ restart_pending: ['dashboard'] }); },
    }, calls),
  });
  await component.load();
  calls.length = 0;
  assert.equal(component.adoptBlocked, false);
  await component.resolveLegacy('adopt');
  assert.equal(stores.modal.calls.length, 1);
  assert.equal(stores.modal.calls[0].confirmLabel, catalog('de')['mqtt.legacy.adopt']);
  assert.equal(stores.modal.calls[0].body, component.legacyText);
  assert.equal(put.method, 'POST');
  assert.equal(put.headers['X-CSRF-Token'], 'tok');
  assert.deepEqual(JSON.parse(put.body), { action: 'adopt' });
  assert.ok(calls.includes('/api/v1/mqtt/legacy'));
});

test('resolveLegacy(discard) sends nothing when declined and the action when confirmed', async () => {
  const bodies = [];
  const { component, stores } = createMqttPanel({
    fetchImpl: brokerFetch({
      '/api/v1/mqtt': () => jsonResponse({ ...configResponse, legacy: legacyResponse }),
      '/api/v1/mqtt/legacy': (options) => { bodies.push(JSON.parse(options.body)); return jsonResponse({ restart_pending: [] }); },
    }),
  });
  await component.load();
  stores.modal.answer = false;
  await component.resolveLegacy('discard');
  assert.deepEqual(bodies, []);
  stores.modal.answer = true;
  await component.resolveLegacy('discard');
  assert.deepEqual(bodies, [{ action: 'discard' }]);
  assert.equal(stores.modal.calls[1].confirmLabel, catalog('de')['mqtt.legacy.discard']);
});

test('adopt is blocked for a TLS legacy broker and says why', async () => {
  const calls = [];
  const { component, stores } = createMqttPanel({
    fetchImpl: brokerFetch({
      '/api/v1/mqtt': () => jsonResponse({ ...configResponse, legacy: { ...legacyResponse, tls: true } }),
    }, calls),
  });
  await component.load();
  assert.equal(component.adoptBlocked, true);
  assert.equal(component.adoptBlockedReason, catalog('de')['error.mqtt_legacy_tls']);
  calls.length = 0;
  await component.resolveLegacy('adopt');
  assert.deepEqual(calls, []);
  assert.deepEqual(stores.modal.calls, []);
});

// Die Stepper im Verbindungs-Formular schreiben brokerForm.port ueber
// stepField() mit fester Schrittweite und hartem Clamp an 1 und 65535.
test('stepField erhoeht den Port um 1 und clampt bei 65535', () => {
  const { component } = createMqttPanel();
  component.brokerForm.port = 1883;
  component.stepField('port', 1);
  assert.equal(component.brokerForm.port, 1884);
  component.brokerForm.port = 65535;
  component.stepField('port', 1);
  assert.equal(component.brokerForm.port, 65535);
});

test('stepField ignoriert ein unbekanntes Feld, statt NaN in brokerForm zu schreiben', () => {
  const { component } = createMqttPanel();
  component.stepField('nichtVorhanden', 1);
  assert.equal(component.brokerForm.nichtVorhanden, undefined);
});

test('every request goes through the reverse-proxy base path when one is set', async () => {
  const seen = [];
  const { component } = createMqttPanel({
    basePath: '/node',
    fetchImpl: async (url) => {
      seen.push(url);
      if (url === '/node/api/v1/mqtt') return jsonResponse(configResponse);
      if (url === '/node/api/v1/auth/session') return jsonResponse({ csrf_token: 'tok', trusted: true, mqtt_config: true });
      if (url === '/node/api/v1/mqtt/status') return jsonResponse({ connected: true });
      throw new Error(`unexpected fetch ${url}`);
    },
  });
  await component.load();
  assert.deepEqual(
    [...seen].sort(),
    ['/node/api/v1/auth/session', '/node/api/v1/mqtt', '/node/api/v1/mqtt/status'],
  );
  assert.equal(component.broker.host, 'broker.local');
});

test('testErrorText() formats error with detail using error.with_detail', () => {
  const { component, window } = createMqttPanel();
  const catalogDe = catalog('de');
  const result = component.testErrorText({ok: false, error_code: 'auth_failed', message: 'x', detail: 'not authorized'});
  const expectedMessage = catalogDe['mqtt.test.error.auth_failed'];
  const expectedFormat = catalogDe['error.with_detail'];
  const expected = expectedFormat.replace('{message}', expectedMessage).replace('{detail}', 'not authorized');
  assert.equal(result, expected);
});

test('testErrorText() formats error without detail', () => {
  const { component, window } = createMqttPanel();
  const catalogDe = catalog('de');
  const result = component.testErrorText({ok: false, error_code: 'timeout', message: 'Verbindungsaufbau hat das Zeitlimit überschritten'});
  const expected = catalogDe['mqtt.test.error.timeout'];
  assert.equal(result, expected);
});

test('testErrorText() falls back to error code and message for unknown error codes', () => {
  const { component, window } = createMqttPanel();
  const result = component.testErrorText({ok: false, error_code: 'weird', message: 'boom'});
  assert.equal(result, 'weird: boom');
});

test('testErrorText() returns empty string without a result', () => {
  const { component, window } = createMqttPanel();
  const result = component.testErrorText(null);
  assert.equal(result, '');
});

test('testErrorText() returns empty string when the result is ok', () => {
  const { component, window } = createMqttPanel();
  const result = component.testErrorText({ok: true});
  assert.equal(result, '');
});

test('selectedMetrics() treats missing keys as enabled', () => {
  const { component } = createMqttPanel();
  component.form.metrics = { ram: false, tailscale: true };
  const selected = component.selectedMetrics();
  assert.equal(selected.includes('ram'), false);
  assert.equal(selected.includes('tailscale'), true);
  assert.equal(selected.includes('cpu_temp'), true);
  assert.deepEqual(selected, component.metricKeys.filter((k) => k !== 'ram'));
});

test('metricsFromSelection() writes every known key explicitly and keeps unknown stored keys', () => {
  const { component } = createMqttPanel();
  component.form.metrics = { future_metric: false };
  const map = component.metricsFromSelection(['cpu_temp', 'ram']);
  assert.equal(map.cpu_temp, true);
  assert.equal(map.ram, true);
  assert.equal(map.disk, false);
  assert.equal(map.future_metric, false);
  for (const key of component.metricKeys) assert.equal(typeof map[key], 'boolean');
});

test('onMetricsChange() posts the full map to node-settings', async () => {
  const calls = [];
  const { component } = createMqttPanel({
    fetchImpl: async (url, options) => { calls.push({ url, options }); return jsonResponse({}); },
  });
  component.canConfigure = true;
  component.csrfToken = 'tok';
  component.metricsChoices = { getValue: () => ['cpu_temp'] };
  await component.onMetricsChange();
  assert.equal(calls.length, 1);
  assert.equal(calls[0].url, '/api/v1/mqtt/node-settings');
  const body = JSON.parse(calls[0].options.body);
  assert.equal(body.metrics.cpu_temp, true);
  assert.equal(body.metrics.ram, false);
  assert.equal(component.form.metrics.ram, false);
});

test('onMetricsChange() does nothing without canConfigure (guest view)', async () => {
  const { component } = createMqttPanel();
  component.canConfigure = false;
  component.metricsChoices = { getValue: () => [] };
  await component.onMetricsChange();
  assert.equal(Object.keys(component.form.metrics).length, 0);
});

test('onMetricsChange() rolls the selection back when saving fails', async () => {
  const { component } = createMqttPanel({
    fetchImpl: async () => jsonResponse({ message: 'kaputt' }, false),
  });
  component.canConfigure = true;
  component.form.metrics = { ram: false };
  const restored = [];
  component.metricsChoices = {
    getValue: () => ['ram'],
    removeActiveItems: () => {},
    setChoiceByValue: (values) => restored.push(...values),
  };
  await component.onMetricsChange();
  assert.deepEqual(component.form.metrics, { ram: false });
  assert.equal(restored.includes('ram'), false);
  assert.equal(restored.includes('cpu_temp'), true);
});

test('initMetricsChoices() disables the select for guests', () => {
  const { component, window } = createMqttPanel();
  let disabled = false;
  window.Choices = class { constructor() {} disable() { disabled = true; } removeActiveItems() {} setChoiceByValue() {} };
  component.$refs = { metricsSelect: window.document.createElement('select') };
  component.canConfigure = false;
  component.initMetricsChoices();
  assert.equal(disabled, true);
});

const energySensorOptions = [
  {key: 'wallbox', role: 'wallbox'},
  {key: 'custom_sauna', label: 'Sauna'},
];

test('selectedEnergySensors() treats missing keys as on, like the node config', () => {
  const { component } = createMqttPanel();
  component.energySensorOptions = energySensorOptions;
  component.form.energy_sensors = { wallbox: false };
  assert.deepEqual(component.selectedEnergySensors(), ['custom_sauna']);
});

test('energySensorLabel() uses the role label, or the custom label for categories', () => {
  const { component } = createMqttPanel();
  assert.equal(component.energySensorLabel(energySensorOptions[0]), 'Wallbox');
  assert.equal(component.energySensorLabel(energySensorOptions[1]), 'Sauna');
});

test('onEnergySensorsChange() PUTs the map with the publish flag to energy-device', async () => {
  const calls = [];
  const { component, stores } = createMqttPanel({
    fetchImpl: async (url, options) => {
      calls.push(url);
      if (url === '/api/v1/mqtt/energy-device') {
        assert.equal(options.method, 'PUT');
        assert.equal(options.headers['X-CSRF-Token'], 'tok');
        assert.deepEqual(JSON.parse(options.body), {
          publish_energy_device: true,
          energy_sensors: { wallbox: true, custom_sauna: false },
        });
        return jsonResponse({ publish_energy_device: true, energy_sensors: { wallbox: true, custom_sauna: false } });
      }
      throw new Error(`unexpected fetch ${url}`);
    },
  });
  component.canConfigure = true;
  component.csrfToken = 'tok';
  component.energySensorOptions = energySensorOptions;
  component.form.energy_sensors = { wallbox: false };
  component.energySensorsChoices = { getValue: () => ['wallbox'] };

  await component.onEnergySensorsChange();

  assert.deepEqual(calls, ['/api/v1/mqtt/energy-device']);
  assert.deepEqual(JSON.parse(JSON.stringify(component.form.energy_sensors)), { wallbox: true, custom_sauna: false });
  assert.equal(stores.toasts.last(), 'Gespeichert.');
});

test('onEnergySensorsChange() restores the previous map when the PUT fails and keeps the publish flag', async () => {
  const { component, stores } = createMqttPanel({
    fetchImpl: async () => { throw new Error('boom'); },
  });
  component.canConfigure = true;
  component.csrfToken = 'tok';
  component.energySensorOptions = energySensorOptions;
  component.form = { ...component.form, publish_energy_device: true, energy_sensors: { wallbox: false } };
  const restored = [];
  component.energySensorsChoices = {
    getValue: () => ['wallbox'],
    removeActiveItems: () => {},
    setChoiceByValue: (values) => restored.push(...values),
  };

  await component.onEnergySensorsChange();

  assert.deepEqual(JSON.parse(JSON.stringify(component.form.energy_sensors)), { wallbox: false });
  assert.equal(component.form.publish_energy_device, true);
  assert.deepEqual(restored, ['custom_sauna']);
  assert.equal(stores.toasts.criticals.at(-1), 'boom');
});

test('initEnergySensorChoices() disables the select for guests', () => {
  const { component, window } = createMqttPanel();
  let disabled = false;
  window.Choices = class { constructor() {} disable() { disabled = true; } removeActiveItems() {} setChoiceByValue() {} };
  component.$refs = { energySensorsSelect: window.document.createElement('select') };
  component.canConfigure = false;
  component.initEnergySensorChoices();
  assert.equal(disabled, true);
});

// Fake Choices: records the select it was built on, the values it was told
// to pre-select and whether destroy() ran.
function fakeChoicesClass(instances) {
  return class {
    constructor(element) { this.element = element; this.selected = []; this.destroyed = false; instances.push(this); }
    removeActiveItems() { this.selected = []; }
    setChoiceByValue(values) { this.selected.push(...values); }
    getValue() { return []; }
    disable() { this.disabled = true; }
    destroy() { this.destroyed = true; }
  };
}

test('energySensorsFromSelection() keeps stale custom keys that are no longer offered', () => {
  const { component } = createMqttPanel();
  component.energySensorOptions = energySensorOptions;
  component.form.energy_sensors = { custom_old: false };
  const map = component.energySensorsFromSelection(['wallbox']);
  assert.deepEqual(JSON.parse(JSON.stringify(map)), { custom_old: false, wallbox: true, custom_sauna: false });
});

test('initEnergySensorChoices() builds Choices on the select and pre-selects the enabled sensors', () => {
  const { component, window } = createMqttPanel();
  const instances = [];
  window.Choices = fakeChoicesClass(instances);
  const select = window.document.createElement('select');
  component.$refs = { energySensorsSelect: select };
  component.canConfigure = true;
  component.energySensorOptions = energySensorOptions;
  component.form.energy_sensors = { wallbox: false };
  component.initEnergySensorChoices();
  assert.equal(instances.length, 1);
  assert.equal(instances[0].element, select);
  assert.deepEqual([...instances[0].selected], ['custom_sauna']);
});

test('energySensorLabel() names heat pumps by role and falls back to the ID of a label-less custom option', () => {
  const { component } = createMqttPanel();
  const catalogDe = catalog('de');
  assert.equal(component.energySensorLabel({key: 'heat_pump', role: 'heat_pump'}), catalogDe['energy.role_label.heat_pump']);
  assert.equal(component.energySensorLabel({key: 'custom_garage'}), 'garage');
  assert.equal(component.energySensorLabel({key: 'custom_sauna', label: 'Sauna'}), 'Sauna');
});

test('a repeated load() with new energy sensor options destroys and rebuilds Choices', async () => {
  const instances = [];
  let options = [{key: 'wallbox', role: 'wallbox'}];
  const { component, window } = createMqttPanel({
    fetchImpl: async (url) => {
      if (url === '/api/v1/mqtt') return jsonResponse({ ...configResponse, energy_sensors: {}, energy_sensor_options: options });
      if (url === '/api/v1/auth/session') return jsonResponse({ csrf_token: 'tok', trusted: true, mqtt_config: true });
      if (url === '/api/v1/mqtt/status') return jsonResponse({ connected: true });
      throw new Error(`unexpected fetch ${url}`);
    },
  });
  window.Choices = fakeChoicesClass(instances);
  component.$refs = { energySensorsSelect: window.document.createElement('select') };
  component.$nextTick = (fn) => fn();

  await component.load();
  assert.equal(instances.length, 1);
  assert.deepEqual([...instances[0].selected], ['wallbox']);

  options = [{key: 'wallbox', role: 'wallbox'}, {key: 'custom_sauna', label: 'Sauna'}];
  await component.load();
  assert.equal(instances.length, 2);
  assert.equal(instances[0].destroyed, true);
  assert.equal(instances[1].destroyed, false);
  assert.deepEqual([...instances[1].selected], ['wallbox', 'custom_sauna']);
});

const chainSensorOptions = [
  {key: 'chain_balkon_efficiency', kind: 'chain_efficiency', chain: 'balkon', label: 'Balkon'},
  {key: 'chain_balkon_loss', kind: 'chain_loss', chain: 'balkon', label: 'Balkon'},
  {key: 'chain_balkon_loss_energy', kind: 'chain_loss_energy', chain: 'balkon', label: 'Balkon'},
];

test('chain sensor switch saves through the energy device endpoint and reloads the sensor options', async () => {
  const calls = [];
  const bodies = [];
  const { component, stores } = createMqttPanel({
    fetchImpl: async (url, options) => {
      calls.push(`${options && options.method || 'GET'} ${url}`);
      if (url === '/api/v1/mqtt/energy-device') {
        bodies.push(JSON.parse(options.body));
        return jsonResponse({ publish_energy_device: true, publish_chain_sensors: true });
      }
      if (url === '/api/v1/mqtt') {
        return jsonResponse({ ...configResponse, publish_chain_sensors: true, energy_sensor_options: chainSensorOptions });
      }
      throw new Error(`unexpected fetch ${url}`);
    },
  });
  component.canConfigure = true;
  component.csrfToken = 'tok';
  component.applyConfig({ ...configResponse, publish_energy_device: true, publish_chain_sensors: false });
  component.form.publish_chain_sensors = true;

  const saved = await component.saveChainSensors();

  assert.equal(saved, true);
  assert.deepEqual(calls, ['PUT /api/v1/mqtt/energy-device', 'GET /api/v1/mqtt']);
  assert.deepEqual(bodies[0], { publish_energy_device: true, publish_chain_sensors: true });
  assert.deepEqual(component.energySensorOptions, chainSensorOptions);
  assert.equal(stores.toasts.criticals.length, 0);
});

test('chain sensor switch keeps publish_energy_device as stored, even when it is off', async () => {
  const bodies = [];
  const { component } = createMqttPanel({
    fetchImpl: async (url, options) => {
      if (url === '/api/v1/mqtt/energy-device') {
        bodies.push(JSON.parse(options.body));
        return jsonResponse({});
      }
      if (url === '/api/v1/mqtt') return jsonResponse({ ...configResponse, energy_sensor_options: [] });
      throw new Error(`unexpected fetch ${url}`);
    },
  });
  component.canConfigure = true;
  component.csrfToken = 'tok';
  component.form = { ...component.form, publish_energy_device: false, publish_chain_sensors: false };
  component.form.publish_chain_sensors = true;

  await component.saveChainSensors();

  assert.deepEqual(bodies[0], { publish_energy_device: false, publish_chain_sensors: true });
});

test('saveChainSensors() reverts the switch when the PUT fails', async () => {
  const urls = [];
  const { component, stores } = createMqttPanel({
    fetchImpl: async (url) => { urls.push(url); throw new Error('boom'); },
  });
  component.canConfigure = true;
  component.csrfToken = 'tok';
  component.form = { ...component.form, publish_chain_sensors: true };

  const saved = await component.saveChainSensors();

  assert.equal(saved, false);
  assert.deepEqual(urls, ['/api/v1/mqtt/energy-device']);
  assert.equal(component.form.publish_chain_sensors, false);
  assert.equal(stores.toasts.criticals.at(-1), 'boom');
});

test('chain sensor options get chain labels', () => {
  const catalogDe = catalog('de');
  const catalogEn = catalog('en');
  const { component } = createMqttPanel();
  assert.equal(component.energySensorLabel({kind: 'chain_loss', chain: 'balkon', label: 'Balkon'}), 'Balkon: Verlust');
  assert.equal(component.energySensorLabel({kind: 'chain_loss_energy', chain: 'balkon', label: 'Balkon'}), 'Balkon: Verlustenergie');
  assert.equal(component.energySensorLabel({kind: 'chain_efficiency', chain: 'balkon'}), 'balkon: Wirkungsgrad');
  assert.equal(catalogDe['mqtt.energy_sensors.chain_loss'], '{chain}: Verlust');
  assert.equal(catalogEn['mqtt.energy_sensors.chain_loss_energy'], '{chain}: Loss energy');
});

test('chain sensor switch hides while the energy device is off', () => {
  // The switch lives in the template, so check its markup directly.
  const template = fs.readFileSync(
    webuiPath('templates', 'mqtt.html'),
    'utf8',
  );
  const match = template.match(/<label class="switch-row" for="mqtt-publish-chain-sensors"[^>]*>/);
  assert.ok(match, 'chain sensor switch is missing');
  assert.match(match[0], /x-show="form\.publish_energy_device"/);
});

// Broker and bridge together, as the page runs them: save-bar.js, the change
// model, then both components. The bridge registers itself with the panel the
// way its x-init does in the template.
// Plain copy of a value built in the vm realm, so deepEqual compares content.
const plain = (value) => JSON.parse(JSON.stringify(value));

const pagesBridgeConfig = {
  configured: true, enabled: true, name: 'aussen', address: '100.64.1.2', port: 1883,
  remote_client_id: 'pi', remote_username: 'ha', topics: [{ pattern: 'outstation/#', direction: 'both', qos: 0 }],
  try_private: true, start_type_auto: true, restart_timeout: 30, keepalive_seconds: 60,
  cleansession: false, password_configured: false, preview: '',
};

function createMqttPages({ fetchImpl, confirmResult = true, page = 'mqtt' } = {}) {
  const dom = new JSDOM('<!doctype html><html><body></body></html>', {
    runScripts: 'outside-only',
    url: 'https://dashboard.local/',
  });
  const context = dom.getInternalVMContext();
  const factories = {};
  dom.window.Alpine = { data: (name, fn) => { factories[name] = fn; } };
  dom.window.fetch = fetchImpl;
  installI18n(dom.window);
  for (const file of ['save-bar.js', 'mqtt-changes.js', 'mqtt.page.js']) {
    vm.runInContext(fs.readFileSync(jsPath(file), 'utf8'), context);
  }
  const toasts = fakeToastStore();
  const modal = fakeModalStore({ answer: confirmResult });
  const panel = factories.mqttPanel();
  const bridge = factories.mqttBridgePanel();
  attachStores(panel, { toasts, modal });
  attachStores(bridge, { toasts, modal });
  panel.activeSettingsPage = page;
  panel.registerBridge(bridge);
  return { panel, bridge, toasts, modal };
}

// Every request as "METHOD url", so a test can tell a PUT from a GET.
function pagesFetch({ extra = {}, calls = [], canConfigure = true } = {}) {
  return async (url, options = {}) => {
    calls.push(`${options.method || 'GET'} ${url}`);
    if (url in extra) return extra[url](options);
    if (url === '/api/v1/mqtt') return jsonResponse(configResponse);
    if (url === '/api/v1/auth/session') return sessionResponse({ mqtt_config: canConfigure });
    if (url === '/api/v1/mqtt/status') return jsonResponse({ connected: true });
    if (url === '/api/v1/mqtt/bridge') return jsonResponse(pagesBridgeConfig);
    if (url === '/api/v1/mqtt/bridge/status') return jsonResponse({ service_state: 'active' });
    throw new Error(`unexpected fetch ${url}`);
  };
}

// A bridge PUT answers with the body it was sent, as the server does.
const bridgeEcho = (options) => jsonResponse(options.method === 'PUT' ? JSON.parse(options.body) : pagesBridgeConfig);

async function loadPages(options = {}) {
  const calls = [];
  const pages = createMqttPages({ fetchImpl: pagesFetch({ ...options, calls }), ...options });
  await pages.panel.load();
  await pages.bridge.load();
  calls.length = 0;
  return { ...pages, calls };
}

test('the bar shows nothing after startEdit(), and a changed address opens it', async () => {
  const { panel } = await loadPages();
  panel.startEdit();
  assert.deepEqual(plain(panel.barSource().changes), []);
  panel.brokerForm.host = 'other.local';
  assert.equal(panel.barSource().changes.length, 1);
  assert.equal(panel.barSource().hidden, false);
});

test('the bar is hidden outside the MQTT page', async () => {
  const { panel } = await loadPages({ page: 'general' });
  assert.equal(panel.barSource().hidden, true);
});

test('the bar is empty without canConfigure', async () => {
  const { panel, bridge } = await loadPages({ canConfigure: false });
  bridge.form.name = 'neu';
  assert.deepEqual(plain(panel.barSource().changes), []);
});

test('discardAll() closes the broker form and drops the bridge draft', async () => {
  const { panel, bridge } = await loadPages();
  panel.startEdit();
  panel.brokerForm.host = 'other.local';
  bridge.form.name = 'neu';
  bridge.password = 'geheim';
  panel.discardAll();
  assert.equal(panel.editing, false);
  assert.equal(bridge.form.name, 'aussen');
  assert.equal(bridge.password, '');
  assert.deepEqual(plain(panel.barSource().changes), []);
});

test('saveAll() with only a bridge change sends no broker request', async () => {
  const { panel, bridge, calls } = await loadPages({ extra: { '/api/v1/mqtt/bridge': bridgeEcho } });
  bridge.form.name = 'neu';
  const saved = await panel.saveAll();
  assert.equal(saved, true);
  assert.equal(calls.some((call) => call.includes('/api/v1/mqtt/broker')), false);
  assert.ok(calls.includes('PUT /api/v1/mqtt/bridge'));
});

test('saveAll() saves the broker first, then the bridge', async () => {
  const calls = [];
  const pages = createMqttPages({
    fetchImpl: pagesFetch({
      calls,
      extra: {
        '/api/v1/mqtt/test': () => jsonResponse({ ok: true, duration_ms: 1, discovery_messages_seen: 0 }),
        '/api/v1/mqtt/broker': () => jsonResponse({ restart_pending: [] }),
        '/api/v1/mqtt/bridge': bridgeEcho,
      },
    }),
  });
  await pages.panel.load();
  await pages.bridge.load();
  calls.length = 0;
  pages.panel.startEdit();
  pages.panel.brokerForm.host = 'new.local';
  pages.bridge.form.name = 'neu';
  assert.equal(await pages.panel.saveAll(), true);
  const brokerAt = calls.indexOf('PUT /api/v1/mqtt/broker');
  const bridgeAt = calls.indexOf('PUT /api/v1/mqtt/bridge');
  assert.ok(brokerAt >= 0 && bridgeAt > brokerAt, calls.join(', '));
});

test('saveAll() after a failed broker test asks, and a no sends nothing and keeps both drafts', async () => {
  const { panel, bridge, calls, modal } = await loadPages({
    confirmResult: false,
    extra: {
      '/api/v1/mqtt/test': () => jsonResponse({ ok: false, error_code: 'timeout', message: 'timeout' }),
    },
  });
  panel.startEdit();
  panel.brokerForm.host = 'new.local';
  bridge.form.name = 'neu';
  assert.equal(await panel.saveAll(), false);
  assert.equal(modal.calls.length, 1);
  assert.equal(calls.some((call) => call.startsWith('PUT')), false);
  assert.equal(panel.brokerForm.host, 'new.local');
  assert.equal(bridge.form.name, 'neu');
  assert.equal(panel.barSource().changes.length, 2);
});

test('a failing bridge PUT keeps the saved broker out of the list and the bridge in it', async () => {
  const { panel, bridge } = await loadPages({
    extra: {
      '/api/v1/mqtt/test': () => jsonResponse({ ok: true, duration_ms: 1, discovery_messages_seen: 0 }),
      '/api/v1/mqtt/broker': () => jsonResponse({ restart_pending: [] }),
      '/api/v1/mqtt/bridge': (options) => (options.method === 'PUT' ? jsonResponse({ message: 'nope' }, false) : jsonResponse(pagesBridgeConfig)),
    },
  });
  panel.startEdit();
  panel.brokerForm.host = 'new.local';
  bridge.form.name = 'neu';
  assert.equal(await panel.saveAll(), false);
  const labels = plain(panel.barSource().changes.map((change) => change.key));
  assert.deepEqual(labels, ['bridge.name']);
  assert.equal(bridge.form.name, 'neu');
});

test('the bar names the part when both sides changed', async () => {
  const { panel, bridge } = await loadPages();
  panel.startEdit();
  panel.brokerForm.host = 'new.local';
  bridge.form.name = 'neu';
  const changes = panel.barSource().changes;
  assert.deepEqual(plain(changes.map((change) => change.label)), ['Broker, Adresse', 'Bridge, Verbindungsname']);
});

test('the second line: a broker change asks for a restart, a bridge change only for the apply', async () => {
  const { panel, bridge } = await loadPages();
  bridge.form.name = 'neu';
  assert.equal(panel.barSource().note, catalog('de')['bridge.bar.apply']);
  assert.equal(panel.barSource().bad, false);
  panel.startEdit();
  panel.brokerForm.host = 'new.local';
  assert.equal(panel.barSource().note, catalog('de')['mqtt.bar.restart']);
});

test('an invalid bridge is an error that blocks the bar', async () => {
  const { panel, bridge } = await loadPages();
  bridge.form.name = '';
  const source = panel.barSource();
  assert.equal(source.note, catalog('de')['bridge.bar.invalid']);
  assert.equal(source.bad, true);
  assert.equal(source.blocked, true);
});

test('an invalid broker is an error that blocks the bar, below an invalid bridge', async () => {
  const { panel, bridge } = await loadPages();
  panel.startEdit();
  panel.brokerForm.host = '';
  assert.equal(panel.barSource().note, catalog('de')['mqtt.bar.invalid']);
  assert.equal(panel.barSource().blocked, true);
  bridge.form.name = '';
  assert.equal(panel.barSource().note, catalog('de')['bridge.bar.invalid']);
});

test('a saved bridge leaves an empty list, password field included', async () => {
  const { panel, bridge } = await loadPages({
    extra: {
      '/api/v1/mqtt/bridge': bridgeEcho,
      '/api/v1/mqtt/bridge/credentials': () => jsonResponse({ password_configured: true }),
    },
  });
  bridge.form.name = 'neu';
  bridge.password = 'geheim';
  assert.equal(await bridge.save(), true);
  assert.equal(bridge.password, '');
  assert.deepEqual(plain(panel.barSource().changes), []);
});
