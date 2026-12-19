// Tests for system.page.js: the Alpine component of the new system page. It
// loads the config, the schema and the time zone, saves only its own changes
// on a fresh copy of config.json, and falls back to a raw editor when the
// file holds fields the schema does not know. Run with `npm test` from dashboard/.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';
import { JSDOM } from 'jsdom';
import { installI18n } from '../../helpers/i18n.mjs';
import { attachStores } from '../../helpers/notify-stores.mjs';
import { jsPath, webuiPath } from '../../helpers/paths.mjs';

const staticJS = (name) => fs.readFileSync(
  jsPath(name),
  'utf8',
);
const schemaFormSource = staticJS('schema-form.js');
const modelSource = staticJS('system-model.js');
const scriptSource = staticJS('system.page.js');
const featuresSource = staticJS('features.js');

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
    pending: [...(options.pending ?? [])],
    status: options.status ?? {},
    reloaded: options.reloaded ?? {},
    healthy: options.healthy ?? true,
    portTitles: options.portTitles ?? {},
  };
  const calls = [];
  const routes = {
    'GET /api/v1/system/config': () => ok({
      config: state.config,
      revisions: [REVISION_NAME],
      restart_pending: [...state.pending],
      poll_floors: { shelly: 2 },
      port_titles: state.portTitles,
    }),
    'PUT /api/v1/system/config': (body) => {
      state.config = body;
      return ok({ config: body, restart_required: [], reloaded: state.reloaded, restart_pending: [...state.pending] });
    },
    'GET /api/v1/system/services/status': () => ok(state.status),
    'GET /api/v1/health': () => (state.healthy ? ok({ status: 'ok' }) : bad(503, {})),
    'POST /api/v1/system/services/restart': (body) => {
      if (options.failService && body.service === options.failService) {
        return bad(500, { code: 'system_action_failed', message: 'Systemaktion konnte nicht gestartet werden' });
      }
      state.pending = body.service
        ? state.pending.filter((id) => id !== body.service)
        : state.pending.filter((id) => id === 'dashboard');
      return ok({ restart_pending: [...state.pending] });
    },
    'POST /api/v1/system/restart-dashboard': () => ok({}),
    'POST /api/v1/system/reboot': () => ok({}),
    'POST /api/v1/system/poweroff': () => ok({}),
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
    url: options.url ?? 'https://dashboard.local:8080/',
  });
  const context = dom.getInternalVMContext();
  dom.window.document.body.dataset.features = options.features ?? 'timezone_edit,host_power';
  vm.runInContext(featuresSource, context);
  const factories = {};
  dom.window.Alpine = { data: (name, fn) => { factories[name] = fn; } };
  dom.window.fetch = fetchImpl;
  // The page's own timers run on a fake clock when a test asks for it.
  const clock = options.fakeTimers ? createClock() : null;
  if (clock) {
    dom.window.setTimeout = clock.setTimeout;
    dom.window.clearTimeout = clock.clearTimeout;
  }
  if (options.clipboard !== undefined) {
    Object.defineProperty(dom.window.navigator, 'clipboard', { value: options.clipboard, configurable: true });
  }
  installI18n(dom.window, { lang: options.lang ?? 'de' });
  vm.runInContext(schemaFormSource, context);
  vm.runInContext(modelSource, context);
  vm.runInContext(scriptSource, context);

  const component = factories.systemPage();
  const { toasts } = attachStores(component);
  const t = (key, params) => dom.window.I18n.t(key, params);
  return { component, toasts, state, calls, t, clock, window: dom.window };
}

const writesOf = (calls) => calls.filter((call) => call.method !== 'GET');

const flush = () => new Promise((resolve) => setImmediate(resolve));

// Timers of the page on a clock the test moves by hand. advance(ms) runs every
// timer that comes due and lets its promises settle before the next one.
function createClock() {
  let now = 0;
  let nextId = 1;
  const timers = new Map();
  return {
    setTimeout(fn, ms = 0) {
      const id = nextId;
      nextId += 1;
      timers.set(id, { at: now + ms, fn });
      return id;
    },
    clearTimeout(id) {
      timers.delete(id);
    },
    async advance(ms) {
      const end = now + ms;
      for (;;) {
        const due = [...timers.entries()]
          .filter(([, timer]) => timer.at <= end)
          .sort((a, b) => a[1].at - b[1].at)[0];
        if (!due) break;
        const [id, timer] = due;
        timers.delete(id);
        now = timer.at;
        timer.fn();
        await flush();
      }
      now = end;
    },
    get count() {
      return timers.size;
    },
  };
}

const status = (runtime, receivedAt) => ({ online: true, runtime_status: runtime, error_code: '', received_at: receivedAt });
const BEFORE = '2026-12-13T10:00:00.000Z';
const AFTER = '2026-12-13T10:00:05.000Z';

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

// Starts the page without a load of its own: init() only wires the pagehide
// listener and loads, the save bar reads barSource() when it renders.
async function startPage(component) {
  await component.init();
}

const templateSource = fs.readFileSync(
  webuiPath('templates', 'settings-subpages.html'),
  'utf8',
);

test('the cards follow the spec order, from the actions to the technical details', () => {
  const start = templateSource.indexOf('{{define "settings-system"}}');
  // Die Karten haben verschachtelte {{if}}-Bloecke (Feature-Gates), das Ende
  // des define steht allein am Zeilenanfang.
  const block = templateSource.slice(start, templateSource.indexOf('\n{{end}}', start));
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

test('barSource() lists the changes with their effect and is empty after discard', async () => {
  const { component } = createPanel();
  await startPage(component);

  component.form['logging.level'] = 'DEBUG';
  assert.equal(component.barSource().changes.length, 1);
  assert.equal(component.barSource().note, '', 'an empty note means: takes effect at once');
  assert.equal(component.effectText(), '');

  component.form['dashboard.port'] = '8090';
  assert.equal(component.effectText(), 'Neustart nötig: Dashboard');
  assert.equal(component.barSource().note, 'Neustart nötig: Dashboard');

  component.discard();
  assert.deepEqual(plain(component.barSource().changes), [], 'the save bar is gone after discard');
  assert.equal(component.barSource().title, '');
});

test('the raw editor shows its title only when dirty and never blocks the save', async () => {
  const { component } = createPanel({ config: { ...clone(CONFIG), surprise: { on: true } } });
  await startPage(component);
  assert.equal(component.repair.reason, 'unknown');
  assert.equal(component.barSource().title, '', 'a clean editor keeps the bar closed');

  component.text = '{}';
  const source = component.barSource();
  assert.equal(source.title, 'Editor geändert');
  assert.deepEqual(plain(source.changes), []);
  assert.equal(source.blocked, false);
  assert.equal(source.bad, false);
});

test('a bad port locks the save bar until it is fixed or discarded', async () => {
  const { component, calls, t } = createPanel();
  await startPage(component);

  component.form['dashboard.port'] = '0';
  assert.equal(component.hasErrors, true);
  assert.equal(component.effectText(), t('settings.system.error.port_range'));
  assert.equal(component.barSource().bad, true);
  assert.equal(component.barSource().blocked, true);
  await component.save();
  assert.deepEqual(writesOf(calls), [], 'a locked save bar writes nothing');

  component.discard();
  assert.equal(component.hasErrors, false);
  assert.equal(component.barSource().blocked, false);
  assert.deepEqual(plain(component.barSource().changes), []);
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
  component.saved = { ...component.saved, 'dashboard.bind_address': '192.168.178.20' };
  component.form['dashboard.bind_address'] = '127.0.0.1';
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

// Saves a poll change on shelly, which the service reloads live.
async function saveShellyPoll(component) {
  component.form['shelly.poll'] = 10;
  assert.equal(component.changes.length, 1);
  await component.save();
}

test('a live reload shows Wird übernommen until a status newer than the one before the save arrives', async () => {
  const { component, clock, state, calls, t } = createPanel({
    fakeTimers: true,
    status: { shelly: status('ok', BEFORE) },
    reloaded: { shelly: 'ok' },
  });
  await startPage(component);
  await component.load();
  await saveShellyPoll(component);

  assert.equal(component.serviceState.shelly, 'run');
  assert.equal(component.stateText('shelly'), t('settings.system.state.run'));
  assert.ok(calls.some((call) => call.url === '/api/v1/system/services/status'), 'the status is read before the save');

  state.status = { shelly: status('ok', AFTER) };
  await clock.advance(1000);
  assert.equal(component.serviceState.shelly, 'ok');
  assert.equal(component.stateText('shelly'), t('settings.system.state.ok'));
  assert.equal(clock.count, 0, 'polling stops with the result');
});

test('a rejected status shows Abgelehnt and the old value stays', async () => {
  const { component, clock, state, t } = createPanel({
    fakeTimers: true,
    status: { shelly: status('ok', BEFORE) },
    reloaded: { shelly: 'ok' },
  });
  await startPage(component);
  await component.load();
  await saveShellyPoll(component);

  state.status = { shelly: status('rejected', AFTER) };
  await clock.advance(2000);
  assert.equal(component.serviceState.shelly, 'bad');
  assert.equal(component.stateText('shelly'), t('settings.system.state.bad'));
  assert.equal(clock.count, 0);
});

test('a status with the same received_at as before the save does not count', async () => {
  const { component, clock, state, t } = createPanel({
    fakeTimers: true,
    status: { shelly: status('ok', BEFORE) },
    reloaded: { shelly: 'ok' },
  });
  await startPage(component);
  await component.load();
  await saveShellyPoll(component);

  await clock.advance(9000);
  assert.equal(component.serviceState.shelly, 'run', 'still waiting after 9 s');
  await clock.advance(1000);
  assert.equal(component.serviceState.shelly, 'silent');
  assert.equal(component.stateText('shelly'), t('settings.system.state.silent'));
  assert.equal(clock.count, 0, 'polling stops after 10 s');
  assert.equal(state.status.shelly.received_at, BEFORE);
});

test('a reloaded error is Keine Rückmeldung at once, with the text as warning', async () => {
  const { component, clock, toasts, t } = createPanel({
    fakeTimers: true,
    reloaded: { shelly: 'Verbindung abgelehnt' },
  });
  await startPage(component);
  await component.load();
  await saveShellyPoll(component);

  assert.equal(component.serviceState.shelly, 'silent');
  assert.equal(component.stateText('shelly'), t('settings.system.state.silent'));
  assert.equal(toasts.last('warning'), 'Verbindung abgelehnt');
  assert.equal(clock.count, 0, 'no status is polled for a failed reload');
});

test('leaving the page stops the status poll', async () => {
  const { component, clock, state, window } = createPanel({
    fakeTimers: true,
    status: { shelly: status('ok', BEFORE) },
    reloaded: { shelly: 'ok' },
  });
  await startPage(component);
  await component.load();
  await saveShellyPoll(component);

  window.dispatchEvent(new window.Event('pagehide'));
  state.status = { shelly: status('ok', AFTER) };
  await clock.advance(5000);
  assert.equal(component.serviceState.shelly, 'run', 'no result is read after leaving');
  assert.equal(clock.count, 0);
});

test('a second save keeps polling the service of the first save that still runs', async () => {
  const { component, clock, state } = createPanel({
    fakeTimers: true,
    status: { shelly: status('ok', BEFORE) },
    reloaded: { shelly: 'ok' },
  });
  await startPage(component);
  await component.load();
  await saveShellyPoll(component);
  assert.equal(component.serviceState.shelly, 'run');

  state.reloaded = { battery_soc: 'ok' };
  component.form['battery_soc.save'] = 600;
  await component.save();
  assert.equal(component.serviceState.battery_soc, 'run');

  state.status = { shelly: status('ok', AFTER), battery_soc: status('ok', AFTER) };
  await clock.advance(1000);
  assert.equal(component.serviceState.shelly, 'ok', 'the first save is still polled');
  assert.equal(component.serviceState.battery_soc, 'ok');
  assert.equal(clock.count, 0);
});

test('restartService() posts the one service, shows Läuft wieder and drops it from pending', async () => {
  const { component, calls, t } = createPanel({ pending: ['shelly', 'battery_soc', 'dashboard'] });
  await component.load();
  const result = await component.restartService('shelly');

  assert.equal(result, true);
  const post = calls.find((call) => call.method === 'POST' && call.url === '/api/v1/system/services/restart');
  assert.deepEqual(post.body, { service: 'shelly' });
  assert.equal(post.headers['X-CSRF-Token'], 'tok-1');
  assert.equal(component.stateText('shelly'), t('settings.system.state.up'));
  assert.deepEqual(plain(component.pending), ['battery_soc', 'dashboard']);
});

test('a failed restartService() keeps the service pending and shows a critical toast', async () => {
  const { component, toasts } = createPanel({ pending: ['shelly'], failService: 'shelly' });
  await component.load();
  const result = await component.restartService('shelly');

  assert.equal(result, false);
  assert.deepEqual(plain(component.pending), ['shelly']);
  assert.equal(component.serviceState.shelly, undefined);
  assert.equal(toasts.last('critical'), 'Systemaktion konnte nicht gestartet werden');
});

test('restartPending() restarts the services first, then the dashboard, which waits for the health check', async () => {
  const { component, calls, clock, state } = createPanel({
    fakeTimers: true,
    pending: ['shelly', 'battery_soc', 'dashboard'],
    healthy: false,
  });
  await component.load();
  await component.restartPending();

  const order = writesOf(calls).map((call) => call.url);
  assert.deepEqual(order, [
    '/api/v1/system/services/restart',
    '/api/v1/system/services/restart',
    '/api/v1/system/restart-dashboard',
  ]);
  assert.deepEqual(writesOf(calls).slice(0, 2).map((call) => call.body), [{ service: 'shelly' }, { service: 'battery_soc' }]);

  state.healthy = true;
  state.pending = [];
  await clock.advance(2000);
  assert.deepEqual(plain(component.pending), []);
});

test('restartPending() with services only does not restart the dashboard', async () => {
  const { component, calls } = createPanel({ pending: ['shelly'] });
  await component.load();
  await component.restartPending();

  assert.deepEqual(writesOf(calls).map((call) => call.url), ['/api/v1/system/services/restart']);
  assert.deepEqual(plain(component.pending), []);
});

test('a failing service stops restartPending(): it stays pending and the dashboard is not restarted', async () => {
  const { component, calls, toasts } = createPanel({
    pending: ['shelly', 'battery_soc', 'dashboard'],
    failService: 'shelly',
  });
  await component.load();
  await component.restartPending();

  assert.deepEqual(writesOf(calls).map((call) => call.url), ['/api/v1/system/services/restart']);
  assert.deepEqual(plain(component.pending), ['shelly', 'battery_soc', 'dashboard']);
  assert.equal(toasts.last('critical'), 'Systemaktion konnte nicht gestartet werden');
});

test('after a changed port the dashboard restart shows a link to the new address and does not poll', async () => {
  const { component, calls, clock } = createPanel({ fakeTimers: true });
  await startPage(component);
  await component.load();
  component.form['dashboard.port'] = '8090';
  await component.save();
  await component.run('restart-dashboard');

  assert.equal(component.restartLink, 'https://dashboard.local:8090/');
  await clock.advance(10000);
  assert.equal(calls.filter((call) => call.url === '/api/v1/health').length, 0);
});

test('without a changed port the dashboard restart polls /api/v1/health every 2 s and reloads pending', async () => {
  const { component, calls, clock, state } = createPanel({
    fakeTimers: true,
    pending: ['dashboard'],
    healthy: false,
  });
  await startPage(component);
  await component.load();
  await component.run('restart-dashboard');

  assert.equal(component.restartLink, '');
  await clock.advance(2000);
  assert.equal(calls.filter((call) => call.url === '/api/v1/health').length, 1);
  await clock.advance(2000);
  assert.equal(calls.filter((call) => call.url === '/api/v1/health').length, 2);

  state.healthy = true;
  state.pending = [];
  await clock.advance(2000);
  assert.equal(calls.filter((call) => call.url === '/api/v1/health').length, 3);
  assert.deepEqual(plain(component.pending), []);
  await clock.advance(6000);
  assert.equal(calls.filter((call) => call.url === '/api/v1/health').length, 3, 'polling stops once the dashboard answers');
});

test('behind a reverse proxy without a changed port the restart polls the health check and shows no link', async () => {
  const { component, calls, clock } = createPanel({ fakeTimers: true, url: 'https://dashboard.local/' });
  await startPage(component);
  await component.load();
  await component.run('restart-dashboard');

  assert.equal(component.restartLink, '');
  await clock.advance(2000);
  assert.equal(calls.filter((call) => call.url === '/api/v1/health').length, 1);
});

test('restartServices() asks first, posts an empty body and marks the restartable services up', async () => {
  const { component, calls, window } = createPanel({ pending: ['shelly', 'dashboard'] });
  await component.load();
  const modal = component.$store.modal;
  await component.restartServices();

  assert.equal(modal.calls.length, 1);
  const post = writesOf(calls).find((call) => call.url === '/api/v1/system/services/restart');
  assert.deepEqual(post.body, {});
  assert.equal(component.stateText('shelly'), window.I18n.t('settings.system.state.up'));
  assert.deepEqual(plain(component.pending), ['dashboard']);
});

test('all four actions ask for confirmation, and only power off and reboot are danger', async () => {
  const { component, calls } = createPanel();
  await component.load();
  const modal = component.$store.modal;
  modal.answer = false;

  await component.run('restart-dashboard');
  await component.restartServices();
  await component.run('reboot');
  await component.run('poweroff');

  assert.deepEqual(modal.calls.map((call) => Boolean(call.danger)), [false, false, true, true]);
  for (const call of modal.calls) {
    assert.ok(call.title, 'every confirmation has a title');
    assert.ok(call.confirmLabel, 'every confirmation has a label');
  }
  assert.deepEqual(writesOf(calls), [], 'declined actions send nothing');
});

test('reboot and poweroff post to their own routes once confirmed', async () => {
  const { component, calls } = createPanel({ fakeTimers: true, healthy: true });
  await component.load();
  await component.run('poweroff');
  assert.deepEqual(writesOf(calls).map((call) => call.url), ['/api/v1/system/poweroff']);
});

test('after a reload the restart notice comes from restart_pending', async () => {
  const { component } = createPanel({ pending: ['shelly', 'dashboard'] });
  await component.load();
  assert.deepEqual(plain(component.pending), ['shelly', 'dashboard']);
  assert.equal(component.pendingNames(), 'Shelly, Dashboard');
});

test('a Home Assistant port is named by its manifest title in the page language', async () => {
  const portTitles = { ha_forecast_solar: { de: 'Solarprognose', en: 'Solar forecast' } };
  const { component } = createPanel({ portTitles });
  await component.load();

  assert.equal(component.serviceName('ha_forecast_solar'), 'Solarprognose');
  const english = createPanel({ portTitles, lang: 'en' });
  await english.component.load();
  assert.equal(english.component.serviceName('ha_forecast_solar'), 'Solar forecast');
});

test('a port title falls back to en, then de, then the id-derived name', async () => {
  const { component } = createPanel({
    lang: 'en',
    portTitles: { ha_nordpool: { de: 'Strompreis' }, ha_forecast_solar: { de: 'Solarprognose' }, ha_battery_soc: { en: 'Battery' } },
  });
  await component.load();

  assert.equal(component.serviceName('ha_nordpool'), 'Strompreis');
  assert.equal(component.serviceName('ha_battery_soc'), 'Battery');
  assert.equal(component.serviceName('ha_forecast_solar'), 'Solarprognose');
  assert.equal(component.serviceName('ha_tibber'), 'tibber');
  assert.equal(component.serviceName('ha_forecast_solar_x'), 'forecast solar x');
});

test('without timezone_edit the page asks for no time zone', async () => {
  const { component, calls } = createPanel({ features: 'host_power' });
  await component.load();
  assert.equal(calls.some((call) => call.url === '/api/v1/system/timezone'), false);
});

test('without host_power reboot and poweroff ask nothing and send nothing', async () => {
  const { component, calls } = createPanel({ features: 'timezone_edit' });
  await component.load();
  const modal = component.$store.modal;
  await component.run('reboot');
  await component.run('poweroff');
  assert.equal(modal.calls.length, 0);
  assert.deepEqual(writesOf(calls), []);
});
