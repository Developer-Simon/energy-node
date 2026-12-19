// Tests for homeassistant.page.js: the Alpine component of the settings page
// Home Assistant. It loads the state, saves the changed parts in a fixed order
// and keeps what failed open in the save bar. ha-model.js is loaded first, as
// base.html does. Run with `npm test` from dashboard/.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';
import { JSDOM } from 'jsdom';
import { catalog, installI18n } from '../../helpers/i18n.mjs';
import { attachStores, fakeModalStore } from '../../helpers/notify-stores.mjs';
import { jsPath } from '../../helpers/paths.mjs';

const modelSource = fs.readFileSync(jsPath('ha-model.js'), 'utf8');
const saveBarSource = fs.readFileSync(jsPath('save-bar.js'), 'utf8');
const pageSource = fs.readFileSync(jsPath('homeassistant.page.js'), 'utf8');

const clone = (value) => JSON.parse(JSON.stringify(value));

// The fake server. Its state answers GET and records every request. The hook
// runs before a request answers, so a test can change the draft mid-save.
function createServer(options = {}) {
  const server = {
    form: options.form ?? 'pi',
    session: options.session ?? { csrf_token: 'tok', trusted: true, system_actions: true, mqtt_config: true },
    info: options.info ?? {
      form: options.form ?? 'pi',
      companion: { paired: false },
      companion_http: false,
      companion_http_editable: true,
      ha_roles: { admin: ['ha_admin', 'ha_owner'], user: ['ha_user'] },
      ha_accounts: [],
    },
    mqtt: options.mqtt ?? {
      publish_energy_device: true,
      publish_chain_sensors: false,
      simulation_active: false,
      energy_sensors: { wallbox: false },
      energy_sensor_options: [
        { key: 'house_load_measured', role: 'house_load_measured' },
        { key: 'wallbox', role: 'wallbox' },
      ],
      metrics: { cpu_temp: true, ram: false },
    },
    config: options.config ?? {
      config: {
        dashboard: { port: 8080, companion_enabled: false, node_device_name: 'Energy Node' },
        mqtt: { host: 'localhost', port: 1883 },
      },
    },
    // Lifetime of a new pairing code in ms.
    pairingMs: 600000,
    // Requests that answer with an error, as 'METHOD /url' keys.
    fail: new Set(options.fail ?? []),
    // Called with the call before its answer; may change the component.
    hook: options.hook ?? null,
  };
  return server;
}

const ok = (body = {}) => ({ status: 200, body });

function route(server, method, url, body) {
  if (url === '/api/v1/auth/session') return ok(server.session);
  if (url === '/api/v1/homeassistant' && method === 'GET') return ok(clone(server.info));
  if (url === '/api/v1/mqtt' && method === 'GET') return ok(clone(server.mqtt));
  if (url === '/api/v1/system/config' && method === 'GET') return ok(clone(server.config));
  if (url === '/api/v1/system/config' && method === 'PUT') {
    server.config = { config: clone(body) };
    return ok({ config: body, restart_pending: ['dashboard'] });
  }
  if (url === '/api/v1/users/companion-http' && method === 'PUT') {
    server.info.companion_http = body.enabled;
    return ok({});
  }
  if (url === '/api/v1/mqtt/energy-device' && method === 'PUT') {
    server.mqtt.publish_energy_device = body.publish_energy_device;
    server.mqtt.publish_chain_sensors = body.publish_chain_sensors;
    server.mqtt.energy_sensors = clone(body.energy_sensors);
    return ok({});
  }
  if (url === '/api/v1/mqtt/node-settings' && method === 'POST') {
    server.mqtt.metrics = clone(body.metrics);
    return ok({});
  }
  if ((url === '/api/v1/users/ha-roles' || url === '/api/v1/homeassistant/roles') && method === 'PUT') {
    server.info.ha_roles = clone(body);
    return ok({});
  }
  if (url.startsWith('/api/v1/homeassistant/accounts/') && method === 'PUT') {
    const id = decodeURIComponent(url.slice('/api/v1/homeassistant/accounts/'.length));
    const account = server.info.ha_accounts.find((a) => a.ha_user_id === id);
    Object.assign(account, clone(body));
    return ok({});
  }
  if (url === '/api/v1/users/companion/pairing-code' && method === 'POST') {
    return ok({ code: 'K7MQ2XWP9HDT', expires_at: new Date(Date.now() + server.pairingMs).toISOString() });
  }
  if (url === '/api/v1/users/companion/pairing-code' && method === 'DELETE') return ok({ status: 'pairing_code_dropped' });
  if (url === '/api/v1/users/companion' && method === 'DELETE') {
    server.info.companion = { paired: false };
    return ok({ status: 'unpaired' });
  }
  throw new Error(`unexpected ${method} ${url}`);
}

// Replaces window.setInterval and clearInterval, so a test can see which
// timers are running and fire them by hand.
function fakeTimers(window) {
  const active = new Map();
  let nextId = 1;
  window.setInterval = (fn, ms) => {
    const id = nextId;
    nextId += 1;
    active.set(id, { fn, ms });
    return id;
  };
  window.clearInterval = (id) => { active.delete(id); };
  return {
    get running() { return [...active.values()].map((timer) => timer.ms); },
    tick() { [...active.values()].forEach((timer) => timer.fn()); },
  };
}

function createPage({ server = createServer(), features = null } = {}) {
  const dom = new JSDOM('<!doctype html><html><body></body></html>', {
    runScripts: 'outside-only',
    url: 'https://dashboard.local/',
  });
  const context = dom.getInternalVMContext();
  const factories = {};
  const calls = [];
  const offered = new Set(features ?? ['companion', 'ha_return', 'mqtt_page', 'homeassistant_login']);
  dom.window.hasFeature = (name) => offered.has(name);
  dom.window.Alpine = { data: (name, fn) => { factories[name] = fn; } };
  dom.window.fetch = async (url, options = {}) => {
    const method = options.method || 'GET';
    const body = options.body ? JSON.parse(options.body) : undefined;
    calls.push({ url, method, body, headers: options.headers || {} });
    if (server.hook) await server.hook({ url, method, body }, page);
    if (server.fail.has(`${method} ${url}`)) {
      return { ok: false, status: 500, json: async () => ({ message: 'boom' }) };
    }
    const result = route(server, method, url, body);
    return { ok: result.status < 400, status: result.status, json: async () => result.body };
  };
  installI18n(dom.window);
  vm.runInContext(modelSource, context);
  vm.runInContext(saveBarSource, context);
  vm.runInContext(pageSource, context);
  const page = factories.haPage();
  const stores = attachStores(page, { modal: fakeModalStore({ answer: true }) });
  return { component: page, calls, server, stores, window: dom.window, timers: fakeTimers(dom.window) };
}

// Requests that change something, without the reads.
const writes = (calls) => calls.filter((call) => call.method !== 'GET' && !call.url.startsWith('/api/v1/auth/'));

test('load in the Pi form reads the port switch and treats missing keys as on', async () => {
  const { component } = createPage();
  await component.init();
  assert.equal(component.form, 'pi');
  assert.equal(component.base.port, false, 'companion_enabled false in the config');
  assert.equal(component.base.sensors.house_load_measured, true, 'a sensor the server never saved is on');
  assert.equal(component.base.sensors.wallbox, false, 'a saved off stays off');
  assert.equal(component.base.metrics.cpu_temp, true);
  assert.equal(component.base.metrics.ram, false);
  assert.equal(component.base.metrics.disk, true, 'a metric the server never saved is on');
  assert.deepEqual(clone(component.changes()), [], 'the draft starts equal to the saved state');
});

test('load without user_management hides pairing and presets but keeps the return path', async () => {
  const server = createServer({
    info: { form: 'pi' },
    session: { csrf_token: 'tok', trusted: true, mqtt_config: true, system_actions: false },
  });
  const { component } = createPage({ server, features: ['ha_return'] });
  await component.init();
  assert.equal(component.mayPair(), false);
  assert.equal(component.mayPresets(), false);
  assert.equal(component.mayReturn(), true);
  assert.equal(component.mayPort(), false);
});

test('barSource shows the restart note only with a port change', async () => {
  const { component, window } = createPage();
  await component.init();
  assert.equal(component.barSource().note, '', 'no note without a change');

  component.state.port = true;
  const source = component.barSource();
  assert.equal(source.note, window.I18n.t('homeassistant.effect.restart'));
  assert.equal(source.changes.length, 1);
  assert.equal(source.changes[0].key, 'companion_port');
});

test('save with a metric change sends one POST to node-settings without simulation_active', async () => {
  const { component, calls } = createPage();
  await component.init();
  component.toggleMetric('ram');
  await component.save();

  const sent = writes(calls);
  assert.equal(sent.length, 1, 'only the metric changed');
  assert.equal(sent[0].method, 'POST');
  assert.equal(sent[0].url, '/api/v1/mqtt/node-settings');
  assert.equal(Object.hasOwn(sent[0].body, 'simulation_active'), false, 'the page never sends simulation_active');
  assert.equal(sent[0].body.metrics.ram, true);
  assert.deepEqual(clone(component.changes()), [], 'saved, nothing open');
});

test('save with a port change reads the config right before the PUT and keeps a foreign field', async () => {
  const { component, calls, server } = createPage();
  await component.init();
  component.state.port = true;
  // Another client changes the port after the page loaded.
  server.config.config.dashboard.port = 9000;
  await component.save();

  const put = calls.findIndex((call) => call.method === 'PUT' && call.url === '/api/v1/system/config');
  assert.ok(put > 0, 'the config is written');
  assert.equal(calls[put - 1].method, 'GET');
  assert.equal(calls[put - 1].url, '/api/v1/system/config');
  assert.equal(calls[put].body.dashboard.port, 9000, 'the fresh port survives');
  assert.equal(calls[put].body.dashboard.companion_enabled, true);
  assert.equal(calls[put].body.dashboard.node_device_name, 'Energy Node');
  assert.equal(component.base.port, true);
});

test('a failing energy-device save keeps its change open and the earlier companion_http save counts as saved', async () => {
  const server = createServer({ fail: ['PUT /api/v1/mqtt/energy-device'] });
  const { component, stores } = createPage({ server });
  await component.init();
  component.state.httpActions = true;
  component.state.energyDevice = false;
  await component.save();

  assert.equal(server.info.companion_http, true, 'the first step went through');
  assert.equal(component.base.httpActions, true, 'counted as saved');
  assert.equal(component.base.energyDevice, true, 'the failed step keeps its old base');
  assert.deepEqual(clone(component.changes().map((c) => c.key)), ['energy_device']);
  assert.equal(component.barSource().changes.length, 1, 'the bar still shows the change');
  assert.equal(stores.toasts.criticals.length, 1);
});

test('a change made while saving stays open afterwards', async () => {
  let toggled = false;
  const server = createServer({
    hook: (call, page) => {
      if (!toggled && call.url === '/api/v1/mqtt/node-settings') {
        toggled = true;
        page.toggleSensor('wallbox');
      }
    },
  });
  const { component } = createPage({ server });
  await component.init();
  component.toggleMetric('ram');
  await component.save();

  assert.equal(toggled, true, 'the change happened during the request');
  assert.deepEqual(clone(component.changes().map((c) => c.key)), ['sensor:wallbox']);
});

test('the add-on saves presets to homeassistant/roles, the Pi to users/ha-roles', async () => {
  const pi = createPage();
  await pi.component.init();
  pi.component.toggleRole('admin', 'ha_extra');
  await pi.component.save();
  assert.equal(writes(pi.calls).at(-1).url, '/api/v1/users/ha-roles');
  assert.deepEqual(pi.server.info.ha_roles.admin, ['ha_admin', 'ha_extra', 'ha_owner']);

  const addon = createPage({ server: createServer({ form: 'addon' }) });
  await addon.component.init();
  assert.equal(addon.component.isAddon(), true);
  addon.component.toggleRole('user', 'ha_guest');
  await addon.component.save();
  const sent = writes(addon.calls).at(-1);
  assert.equal(sent.url, '/api/v1/homeassistant/roles');
  assert.deepEqual(sent.body, { admin: ['ha_admin', 'ha_owner'], user: ['ha_guest', 'ha_user'] });
});

test('pairing code counts down and disappears once paired', async () => {
  const { component, server, timers, stores, window } = createPage();
  await component.init();
  assert.equal(component.pairingStage(), 'none');

  assert.equal(await component.createPairingCode(), true);
  assert.equal(component.pairingStage(), 'code');
  assert.equal(component.pairingCode, 'K7MQ2XWP9HDT');
  assert.ok(component.pairingRemaining >= 599 && component.pairingRemaining <= 600, 'ten minutes');
  assert.deepEqual(timers.running, [1000]);

  const before = component.pairingRemaining;
  timers.tick();
  assert.equal(component.pairingRemaining, before - 1, 'one second per tick');

  server.info.companion = { paired: true };
  await component.load();
  assert.equal(component.pairingCode, '', 'the code is used up');
  assert.equal(component.pairingStage(), 'paired');
  assert.deepEqual(timers.running, [], 'the countdown stops');
  assert.equal(stores.toasts.last(), window.I18n.t('users.ha.paired_toast'));
});

test('re-pairing keeps the code until a new paired_at arrives', async () => {
  const server = createServer();
  server.info.companion = { paired: true, paired_at: '2026-10-12T08:00:00Z' };
  const { component, stores, window } = createPage({ server });
  await component.init();
  assert.equal(component.pairingStage(), 'paired');

  assert.equal(await component.createPairingCode(), true);
  assert.equal(component.pairingStage(), 'code');

  await component.load();
  assert.equal(component.pairingCode, 'K7MQ2XWP9HDT', 'same paired_at keeps the code');
  assert.equal(component.pairingStage(), 'code');
  assert.notEqual(stores.toasts.last(), window.I18n.t('users.ha.paired_toast'));

  server.info.companion = { paired: true, paired_at: '2026-10-26T09:00:00Z' };
  await component.load();
  assert.equal(component.pairingCode, '', 'new paired_at means the pairing is done');
  assert.equal(component.pairingStage(), 'paired');
  assert.equal(stores.toasts.last(), window.I18n.t('users.ha.paired_toast'));
});

test('pairing code expires', async () => {
  const server = createServer();
  server.pairingMs = 3000;
  const { component, timers, stores, window } = createPage({ server });
  await component.init();
  await component.createPairingCode();
  assert.equal(component.pairingStage(), 'code');

  for (let tick = 0; tick < 10 && timers.running.length > 0; tick += 1) timers.tick();
  assert.equal(component.pairingStage(), 'none');
  assert.equal(component.pairingCode, '');
  assert.deepEqual(timers.running, []);
  assert.equal(stores.toasts.last(), window.I18n.t('users.ha.code_expired'));
});

test('a reload takes new saved values for fields the user did not change', async () => {
  const { component, server } = createPage();
  await component.init();
  component.toggleMetric('ram');
  server.info.companion_http = true;
  await component.load();
  assert.deepEqual(clone(component.changes().map((c) => c.key)), ['metric:ram'], 'only the metric is the user change');
  assert.equal(component.state.httpActions, true, 'the untouched switch follows the server');
});

test('a failed fetch during load keeps the previous saved state', async () => {
  const { component, server } = createPage();
  await component.init();
  const before = clone({ base: component.base, stored: component.stored });
  server.fail.add('GET /api/v1/mqtt');
  await component.load();
  assert.deepEqual(clone({ base: component.base, stored: component.stored }), before);
});

test('a load that resolves after a save does not revert it', async () => {
  let release;
  const gate = new Promise((resolve) => { release = resolve; });
  const { component, server } = createPage();
  await component.init();
  server.hook = async (call) => {
    if (call.method === 'GET' && call.url === '/api/v1/homeassistant') await gate;
  };
  component.toggleMetric('ram');
  const loading = component.load();
  await new Promise((resolve) => setImmediate(resolve));
  await component.save();
  release();
  await loading;
  assert.deepEqual(clone(component.changes()), [], 'the saved metric stays saved');
});

test('accountRoles takes the preset of the account when it has no own roles', async () => {
  const { component } = createPage();
  await component.init();
  assert.deepEqual(clone(component.accountRoles({ ha_admin: true, roles_custom: false })), ['ha_admin', 'ha_owner']);
  assert.deepEqual(clone(component.accountRoles({ ha_admin: false, roles_custom: false })), ['ha_user']);
});

test('accountRoles returns the own roles sorted when the account has custom roles', async () => {
  const { component } = createPage();
  await component.init();
  const roles = component.accountRoles({ ha_admin: true, roles_custom: true, roles: ['view_stats', 'ha_user'] });
  assert.deepEqual(clone(roles), ['ha_user', 'view_stats']);
});

test('accountRoles is empty without ha_roles', async () => {
  const server = createServer({ info: { form: 'addon', companion: { paired: false }, ha_accounts: [] } });
  const { component } = createPage({ server });
  await component.init();
  assert.deepEqual(clone(component.accountRoles({ ha_admin: true, roles_custom: false })), []);
});

test('toggleAccountRole saves the toggled roles of the account at once and reloads', async () => {
  const server = createServer({ form: 'addon' });
  server.info.ha_accounts = [{ ha_user_id: 'u 1', ha_admin: false, roles_custom: false, disabled: false, roles: [] }];
  const { component, calls } = createPage({ server });
  await component.init();
  const account = clone(server.info.ha_accounts[0]);
  await component.toggleAccountRole(account, 'ha_admin');
  const put = calls.find((c) => c.method === 'PUT');
  assert.equal(put.url, '/api/v1/homeassistant/accounts/u%201');
  assert.deepEqual(clone(put.body), { roles: ['ha_admin', 'ha_user'], disabled: false, roles_custom: true });
  assert.deepEqual(clone(server.info.ha_accounts[0].roles), ['ha_admin', 'ha_user']);
  assert.deepEqual(clone(component.changes()), [], 'an account right is not part of the save bar');
});

test('toggleAccountRole removes a role the account already has', async () => {
  const server = createServer({ form: 'addon' });
  server.info.ha_accounts = [{ ha_user_id: 'u1', ha_admin: true, roles_custom: false, disabled: true }];
  const { component, calls } = createPage({ server });
  await component.init();
  await component.toggleAccountRole(clone(server.info.ha_accounts[0]), 'ha_owner');
  const put = calls.find((c) => c.method === 'PUT');
  assert.deepEqual(clone(put.body), { roles: ['ha_admin'], disabled: true, roles_custom: true });
});

test('toggleAccountRole does nothing without mayPresets', async () => {
  const server = createServer({ info: { form: 'addon', companion: { paired: false }, ha_accounts: [] } });
  const { component, calls } = createPage({ server });
  await component.init();
  const before = calls.length;
  assert.equal(await component.toggleAccountRole({ ha_user_id: 'u1', roles_custom: false, ha_admin: false }, 'ha_user'), false);
  assert.equal(calls.length, before);
});

test('sensorLabel() uses the role label, or the custom label for categories', () => {
  const { component } = createPage();
  assert.equal(component.sensorLabel({key: 'wallbox', role: 'wallbox'}), 'Wallbox');
  assert.equal(component.sensorLabel({key: 'custom_sauna', label: 'Sauna'}), 'Sauna');
});

test('sensorLabel() names heat pumps by role and falls back to the ID of a label-less custom option', () => {
  const { component } = createPage();
  const catalogDe = catalog('de');
  assert.equal(component.sensorLabel({key: 'heat_pump', role: 'heat_pump'}), catalogDe['energy.role_label.heat_pump']);
  assert.equal(component.sensorLabel({key: 'custom_garage'}), 'garage');
  assert.equal(component.sensorLabel({key: 'custom_sauna', label: 'Sauna'}), 'Sauna');
});


test('codeGroup() returns the three groups of the whole pairing code, dashes removed', async () => {
  const { component } = createPage();
  await component.init();
  component.pairingCode = 'ABCD-EFGH-IJKL';
  assert.equal(component.codeGroup(0), 'ABCD');
  assert.equal(component.codeGroup(1), 'EFGH');
  assert.equal(component.codeGroup(2), 'IJKL');
  assert.equal(component.pairingCode, 'ABCD-EFGH-IJKL', 'the copied code keeps its dashes');
});

test('seesPresets() is true when the answer has ha_roles, even null, and false when the key is absent', async () => {
  const { component } = createPage();
  await component.init();
  component.info = { ha_roles: null };
  assert.equal(component.seesPresets(), true);
  component.info = {};
  assert.equal(component.seesPresets(), false);
  component.info = null;
  assert.equal(component.seesPresets(), false);
});
