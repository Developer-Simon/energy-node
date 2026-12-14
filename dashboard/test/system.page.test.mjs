// Tests for system.page.js: the Alpine component of the new system page. It
// loads the config, the schema and the time zone, saves only its own changes
// on a fresh copy of config.json, and falls back to a raw editor when the
// file holds fields the schema does not know. Run with `npm test` from dashboard/.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';
import { fileURLToPath } from 'node:url';
import path from 'node:path';
import { JSDOM } from 'jsdom';
import { installI18n } from './helpers/i18n.mjs';
import { attachStores } from './helpers/notify-stores.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const staticJS = (name) => fs.readFileSync(
  path.join(here, '..', 'internal', 'webui', 'static', 'js', name),
  'utf8',
);
const schemaFormSource = staticJS('schema-form.js');
const modelSource = staticJS('system-model.js');
const scriptSource = staticJS('system.page.js');

const clone = (value) => JSON.parse(JSON.stringify(value));
// Values from the jsdom realm are copied before deepStrictEqual compares them.
const plain = (value) => clone(value);

const SCHEMA = {
  type: 'object',
  additionalProperties: false,
  properties: {
    schema_version: { type: 'object' },
    logging: { type: 'object' },
    dashboard: { type: 'object' },
    mqtt: { type: 'object' },
    paths: { type: 'object' },
    services: { type: 'object' },
    installed_services: { type: 'object' },
  },
};

const CONFIG = {
  schema_version: 1,
  logging: { level: 'INFO' },
  dashboard: {
    bind_address: '0.0.0.0',
    port: 8080,
    companion_enabled: true,
    node_device_name: 'Energy Node',
    admin_username: 'admin',
    node_poll_interval_s: 60,
    node_diagnostic_poll_multiplier: 10,
    tls: {},
  },
  mqtt: { host: 'localhost', port: 1883 },
  paths: { devices_dir: '/home/energynode/devices', data_dir: '/home/energynode/dashboard/data' },
  services: {
    shelly: { poll_interval_s: 5, diagnostic_poll_multiplier: 2, webhook_enabled: false, webhook_port: 8082 },
    battery_soc: { poll_interval_s: 10, state_save_interval_s: 300 },
  },
  installed_services: { shelly: true, battery_soc: true },
};

const SESSION = { csrf_token: 'tok-1', system_actions: true, trusted: true };
const REVISION_NAME = '2026-01-01T00:00:00.000Z.json';

const ok = (body) => ({ status: 200, body });
const bad = (status, body) => ({ status, body });

// A fake server: routes answer with { status, body }, state can be changed by
// the test in between (a foreign edit of config.json, for example).
function createPanel(options = {}) {
  const state = {
    config: clone(options.config ?? CONFIG),
    timezone: options.timezone === undefined ? 'Europe/Berlin' : options.timezone,
    session: options.session ?? SESSION,
    schema: options.schema === undefined ? SCHEMA : options.schema,
    revision: options.revision ?? clone(CONFIG),
  };
  const calls = [];
  const routes = {
    'GET /api/v1/system/config': () => ok({
      config: state.config,
      revisions: [REVISION_NAME],
      restart_pending: [],
      poll_floors: { shelly: 2 },
    }),
    'PUT /api/v1/system/config': (body) => {
      state.config = body;
      return ok({ config: body, restart_required: [], reloaded: {}, restart_pending: [] });
    },
    'GET /api/v1/system/config/schema': () => ok(state.schema),
    'GET /api/v1/auth/session': () => ok(state.session),
    'GET /api/v1/system/timezone': () => ok({ timezone: state.timezone }),
    'PUT /api/v1/system/timezone': (body) => ok({ timezone: body.timezone, restart_pending: [] }),
    [`GET /api/v1/system/config/revisions/${encodeURIComponent(REVISION_NAME)}`]: () => ok({ config: state.revision }),
    ...(options.routes || {}),
  };
  const fetchImpl = async (url, init = {}) => {
    const method = init.method || 'GET';
    const route = routes[`${method} ${url}`];
    const parsed = init.body === undefined ? undefined : JSON.parse(init.body);
    calls.push({ method, url, body: parsed, raw: init.body, headers: init.headers });
    const result = route ? route(parsed) : bad(404, { message: 'no route' });
    return { ok: result.status < 400, status: result.status, json: async () => result.body };
  };

  const dom = new JSDOM('<!doctype html><html><body></body></html>', {
    runScripts: 'outside-only',
    url: 'https://dashboard.local/',
  });
  const context = dom.getInternalVMContext();
  const factories = {};
  dom.window.Alpine = { data: (name, fn) => { factories[name] = fn; } };
  dom.window.fetch = fetchImpl;
  if (options.clipboard !== undefined) {
    Object.defineProperty(dom.window.navigator, 'clipboard', { value: options.clipboard, configurable: true });
  }
  installI18n(dom.window);
  vm.runInContext(schemaFormSource, context);
  vm.runInContext(modelSource, context);
  vm.runInContext(scriptSource, context);

  const component = factories.systemPage();
  const { toasts } = attachStores(component);
  const t = (key, params) => dom.window.I18n.t(key, params);
  return { component, toasts, state, calls, t };
}

const writesOf = (calls) => calls.filter((call) => call.method !== 'GET');

test('load() reads the config, schema, revisions, restart state and time zone with the takt collapsed', async () => {
  const { component, calls, state } = createPanel();
  await component.load();

  assert.equal(component.form['logging.level'], 'INFO');
  assert.equal(component.form['system.timezone'], 'Europe/Berlin');
  assert.equal(component.form['dashboard.port'], '8080');
  assert.deepEqual(plain(component.revisions), [REVISION_NAME]);
  assert.deepEqual(plain(component.pending), []);
  assert.equal(component.repair, null);
  assert.equal(component.taktOpen, '');
  assert.equal(component.may, true);
  assert.deepEqual(plain(component.changes), []);
  assert.ok(component.services.some((service) => service.id === 'shelly'));
  assert.deepEqual(writesOf(calls), [], 'loading writes nothing');
  assert.equal(state.config.logging.level, 'INFO');
});

test('save() fetches the config fresh and writes only its own changes', async () => {
  const { component, state, calls } = createPanel();
  await component.load();

  component.form['dashboard.port'] = '8090';
  // A foreign edit lands on the file between load and save.
  state.config.logging.level = 'WARNING';

  await component.save();

  const put = writesOf(calls).find((call) => call.url === '/api/v1/system/config');
  assert.ok(put, 'the config is written');
  assert.equal(put.method, 'PUT');
  assert.equal(put.headers['X-CSRF-Token'], 'tok-1');
  assert.equal(put.body.dashboard.port, 8090);
  assert.equal(put.body.logging.level, 'WARNING', 'the foreign change survives');
  assert.equal(component.saved['dashboard.port'], '8090');
  assert.equal(component.form['logging.level'], 'WARNING');
});

test('a time zone change alone calls PUT /system/timezone and no config PUT', async () => {
  const { component, calls } = createPanel();
  await component.load();

  component.form['system.timezone'] = 'Europe/Paris';
  await component.save();

  const writes = writesOf(calls);
  assert.deepEqual(writes.map((call) => call.url), ['/api/v1/system/timezone']);
  assert.deepEqual(writes[0].body, { timezone: 'Europe/Paris' });
  assert.equal(writes[0].headers['X-CSRF-Token'], 'tok-1');
  assert.deepEqual(plain(component.changes), []);
});

test('the config is written before the time zone, and a failing time zone stays as the only change', async () => {
  const { component, calls, toasts, t } = createPanel({
    routes: {
      'PUT /api/v1/system/timezone': () => bad(500, { code: 'timezone_failed', message: 'kaputt' }),
    },
  });
  await component.load();

  component.form['system.timezone'] = 'Europe/Paris';
  component.form['logging.level'] = 'DEBUG';
  await component.save();

  const writes = writesOf(calls).map((call) => call.url);
  assert.deepEqual(writes, ['/api/v1/system/config', '/api/v1/system/timezone']);
  assert.equal(component.saved['logging.level'], 'DEBUG');
  assert.equal(component.saved['system.timezone'], 'Europe/Berlin');
  assert.deepEqual(plain(component.changes.map((change) => change.key)), ['system.timezone']);
  assert.deepEqual(toasts.criticals, ['kaputt']);
});

test('bringBack() fills the form as an unsaved change and writes nothing', async () => {
  const revision = clone(CONFIG);
  revision.dashboard.port = 8070;
  const { component, calls } = createPanel({ revision });
  await component.load();

  await component.bringBack(REVISION_NAME);

  assert.equal(component.form['dashboard.port'], '8070');
  assert.deepEqual(plain(component.changes.map((change) => change.key)), ['dashboard.port']);
  assert.deepEqual(writesOf(calls), [], 'nothing is written');
});

test('bringBack() of the current state shows a toast and leaves the form alone', async () => {
  const { component, toasts, t } = createPanel();
  await component.load();

  await component.bringBack(REVISION_NAME);

  assert.deepEqual(plain(component.changes), []);
  assert.equal(toasts.last(), t('settings.system.revision.same'));
});

test('unknown fields switch to repair mode and save() sends the raw text', async () => {
  const { component, calls, state } = createPanel({ config: { ...clone(CONFIG), surprise: { on: true } }, schema: SCHEMA });
  await component.load();

  assert.equal(component.repair.reason, 'unknown');
  assert.deepEqual(plain(component.repair.keys), ['surprise']);

  const edited = { ...clone(CONFIG), surprise: { on: false }, logging: { level: 'ERROR' } };
  component.text = JSON.stringify(edited, null, 2);
  await component.save();

  const put = writesOf(calls).find((call) => call.url === '/api/v1/system/config');
  assert.deepEqual(put.body, edited);
  assert.deepEqual(state.config, edited);
});

test('broken JSON in repair mode gives an error and sends nothing', async () => {
  const { component, calls, toasts } = createPanel({ config: { ...clone(CONFIG), surprise: 1 } });
  await component.load();

  component.text = '{ "logging": ';
  await component.save();

  assert.deepEqual(writesOf(calls), []);
  assert.equal(toasts.criticals.length, 1);
});

test('a missing schema switches to repair mode with the reason schema', async () => {
  const { component } = createPanel({ schema: null });
  await component.load();

  assert.equal(component.repair.reason, 'schema');
  assert.deepEqual(plain(component.repair.keys), []);
});

test('may is false without system_actions or HTTPS, and save() does nothing', async () => {
  for (const session of [
    { csrf_token: 'tok-1', system_actions: false, trusted: true },
    { csrf_token: 'tok-1', system_actions: true, trusted: false },
  ]) {
    const { component, calls } = createPanel({ session });
    await component.load();
    assert.equal(component.may, false);

    component.form['dashboard.port'] = '8090';
    await component.save();
    assert.deepEqual(writesOf(calls), []);
  }
});

test('technical details keep at most one row open, independent of the service card', async () => {
  const { component } = createPanel();
  await component.load();

  component.toggle('shelly');
  component.toggleTech('paths');
  assert.equal(component.open, 'shelly');
  assert.equal(component.techOpen, 'paths');

  component.toggleTech('mqtt');
  assert.equal(component.techOpen, 'mqtt');
  assert.equal(component.open, 'shelly');

  component.toggleTech('mqtt');
  assert.equal(component.techOpen, '');

  assert.equal(component.places[0].key, 'folders');
  assert.equal(component.installation.admin, 'admin');
  assert.ok(component.json.includes('"logging"'));
  assert.deepEqual(plain(component.revisions), [REVISION_NAME]);
});

test('copy() writes to the clipboard and marks the row for 1.6 seconds', async () => {
  const written = [];
  const { component } = createPanel({ clipboard: { writeText: async (text) => { written.push(text); } } });
  await component.load();

  assert.equal(component.canCopy, true);
  await component.copy({ labelKey: 'system.row.data_dir', value: '/home/energynode/dashboard/data' });

  assert.deepEqual(written, ['/home/energynode/dashboard/data']);
  assert.equal(component.copied, 'system.row.data_dir');

  await new Promise((resolve) => setTimeout(resolve, 1700));
  assert.equal(component.copied, '');
});

test('without navigator.clipboard canCopy is false and copy() warns', async () => {
  const { component, toasts, t } = createPanel();
  await component.load();

  assert.equal(component.canCopy, false);
  await component.copy({ labelKey: 'system.row.data_dir', value: '/x' });

  assert.equal(component.copied, '');
  assert.equal(toasts.last('warning'), t('settings.system.error.copy_failed'));
});

test('step() moves to the next step in the direction and keeps the ends', async () => {
  const { component } = createPanel();
  await component.load();

  const field = { key: 'node.poll', steps: [10, 30, 60, 120] };
  component.form['node.poll'] = 45;
  assert.equal(component.nextStep(field, 1), 60);
  assert.equal(component.nextStep(field, -1), 30);

  component.form['node.poll'] = 120;
  component.step(field, 1);
  assert.equal(component.form['node.poll'], 120);
  assert.equal(component.atEnd(field, 1), true);
});

// Stubs Alpine's $watch for the component: init() registers the changes
// watcher, and the returned sync() fires it when the change set moved.
async function startPage(component) {
  const watch = { callback: null, last: '[]' };
  component.$watch = (name, callback) => { if (name === 'changes') watch.callback = callback; };
  await component.init();
  return () => {
    const key = JSON.stringify(plain(component.changes));
    if (key !== watch.last) {
      watch.last = key;
      watch.callback(component.changes);
    }
  };
}

const templateSource = fs.readFileSync(
  path.join(here, '..', 'internal', 'webui', 'templates', 'settings-subpages.html'),
  'utf8',
);

test('the cards follow the spec order, from the actions to the technical details', () => {
  const start = templateSource.indexOf('{{define "settings-system"}}');
  const block = templateSource.slice(start, templateSource.indexOf('{{end}}', start));
  const headings = [...block.matchAll(/<h3 class="setting-card-title"[^>]*>\{\{t "([^"]+)"\}\}<\/h3>/g)].map((m) => m[1]);
  assert.deepEqual(headings, [
    'settings.system.card.actions',
    'settings.system.card.access',
    'settings.system.card.log',
    'settings.system.card.name',
    'settings.system.card.timezone',
    'settings.system.card.services',
    'settings.system.card.details',
  ]);
});

test('init() shows the first change with its effect and keeps the text after discard', async () => {
  const { component } = createPanel();
  const sync = await startPage(component);

  component.form['logging.level'] = 'DEBUG';
  sync();
  assert.equal(component.shown.length, 1);
  assert.equal(component.effectText(), 'Wirkt sofort');

  component.form['dashboard.port'] = '8090';
  sync();
  assert.equal(component.effectText(), 'Neustart nötig: Dashboard');

  component.discard();
  sync();
  assert.deepEqual(plain(component.changes), [], 'the save bar is gone after discard');
  assert.equal(component.shown.length, 2, 'the last change set stays for the fade out');
});

test('a bad port locks the save bar until it is fixed or discarded', async () => {
  const { component, calls, t } = createPanel();
  const sync = await startPage(component);

  component.form['dashboard.port'] = '0';
  sync();
  assert.equal(component.hasErrors, true);
  assert.equal(component.effectText(), t('settings.system.error.port_range'));
  await component.save();
  assert.deepEqual(writesOf(calls), [], 'a locked save bar writes nothing');

  component.discard();
  sync();
  assert.equal(component.hasErrors, false);
  assert.deepEqual(plain(component.changes), []);
});

test('a service that is not installed counts out of the total and carries its tag', async () => {
  const config = clone(CONFIG);
  config.services = {
    shelly: { poll_interval_s: 5 },
    apsystems: { poll_interval_s: 12 },
    trucki: { poll_interval_s: 2 },
    tuya: { poll_interval_s: 10 },
    battery_soc: { poll_interval_s: 10 },
    automation: {},
  };
  config.installed_services = { shelly: true, apsystems: true, trucki: false, tuya: true, battery_soc: true, automation: true, tailscale: true };
  const { component, t } = createPanel({ config });
  await component.load();

  assert.equal(component.instSummary(), '6 von 7 Diensten');
  assert.equal(component.installTag({ id: 'trucki', on: false }), 'Nicht installiert');
  assert.equal(component.installTag({ id: 'shelly', on: true }), '');
  assert.equal(t('settings.system.inst.not_installed'), 'Nicht installiert');
});

test('without installed_services every service counts as installed and the page says so', async () => {
  const config = clone(CONFIG);
  delete config.installed_services;
  const { component } = createPanel({ config });
  await component.load();

  assert.equal(component.installation.recorded, false);
  assert.equal(component.installNote(), 'Nicht erfasst, alles gilt als installiert');
  assert.equal(component.instSummary(), '2 Dienste');
});

test('an address other than the two presets adds the own address choice', async () => {
  const { component } = createPanel();
  await component.load();

  assert.equal(component.customBind(), false);
  component.form['dashboard.bind_address'] = '192.168.178.20';
  assert.equal(component.customBind(), true);
});

test('switching HTTPS off empties the certificate paths and on restores them', async () => {
  const config = clone(CONFIG);
  config.dashboard.tls = { cert_file: '/etc/cert.pem', key_file: '/etc/key.pem' };
  const { component } = createPanel({ config });
  await component.load();

  component.setHttps(false);
  assert.equal(component.form['dashboard.https'], false);
  assert.equal(component.form['dashboard.tls.cert_file'], '');
  component.setHttps(true);
  assert.equal(component.form['dashboard.tls.cert_file'], '/etc/cert.pem');
});
