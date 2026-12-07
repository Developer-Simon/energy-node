// The title-row status chip: runtimeStatusPanel turns the /api/v1/health
// issue list into the chip label, the chip level and the detail rows. The
// texts come from the catalog, so the stub returns the key (plus params) and
// the assertions check which key was asked for.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';
import { fileURLToPath } from 'node:url';
import path from 'node:path';
import { JSDOM } from 'jsdom';

const here = path.dirname(fileURLToPath(import.meta.url));
const source = fs.readFileSync(
  path.join(here, '..', 'internal', 'webui', 'static', 'js', 'dashboard.js'),
  'utf8',
);

const stubI18n = {
  t: (key, params) => (params ? `${key}|${JSON.stringify(params)}` : key),
  tn: (key, n) => `${key}#${n}`,
  formatNumber: (value, digits) => value.toFixed(digits).replace('.', ','),
};

function createPanel() {
  const dom = new JSDOM('<!doctype html><html><body></body></html>', {
    runScripts: 'outside-only',
    url: 'http://localhost/',
  });
  const factories = {};
  dom.window.Alpine = { data: (name, fn) => { factories[name] = fn; }, directive() {} };
  dom.window.setInterval = () => 0;
  dom.window.I18n = stubI18n;
  vm.runInContext(source, dom.getInternalVMContext());
  dom.window.document.dispatchEvent(new dom.window.Event('alpine:init'));
  return factories.runtimeStatusPanel();
}

test('chip is calm when the level is ok', () => {
  const panel = createPanel();
  panel.status = { level: 'ok', issues: [], mqtt: { connected: true }, version: 'v1' };
  assert.equal(panel.level, 'ok');
  assert.equal(panel.chipLabel, 'status.ok');
  assert.equal(panel.chipShort, 'status.ready_short');
  assert.equal(panel.rows[0].key, 'mqtt');
  assert.equal(panel.rows[0].value, 'status.mqtt.connected');
});

test('chip names a single issue and its row is left out', () => {
  const panel = createPanel();
  panel.status = {
    level: 'warn',
    issues: [{ key: 'undervoltage', level: 'warn' }],
    node: { telemetry: { undervoltage_now: true } },
    version: 'v1',
  };
  assert.equal(panel.level, 'warn');
  assert.equal(panel.chipLabel, 'status.issue.undervoltage.chip');
  assert.equal(panel.chipShort, 'status.issue.undervoltage.chip');
  assert.equal(panel.issues[0].label, 'status.issue.undervoltage.label');
  assert.equal(panel.issues[0].value, 'status.issue.undervoltage.value');
  assert.equal(panel.rows.some(row => row.key === 'undervoltage'), false);
});

test('chip counts several issues, bad ones first', () => {
  const panel = createPanel();
  panel.status = {
    level: 'bad',
    issues: [
      { key: 'service_down', level: 'warn', params: { service: 'tuya' } },
      { key: 'mqtt_disconnected', level: 'bad' },
    ],
    mqtt: { connected: false },
  };
  assert.equal(panel.level, 'bad');
  assert.equal(panel.chipLabel, 'status.count.bad#2');
  assert.deepEqual(panel.issues.map(issue => issue.key), ['mqtt_disconnected', 'service_down']);
  assert.equal(panel.issues[1].chip, 'status.issue.service_down.chip|{"service":"tuya"}');
  assert.equal(panel.rows.some(row => row.key === 'mqtt'), false);
});

test('two services that are down keep separate list keys', () => {
  const panel = createPanel();
  panel.status = {
    level: 'warn',
    issues: [
      { key: 'service_down', level: 'warn', params: { service: 'automation' } },
      { key: 'service_down', level: 'warn', params: { service: 'battery_soc' } },
    ],
  };
  const ids = panel.issues.map(issue => issue.id);
  assert.deepEqual(ids, ['service_down:automation', 'service_down:battery_soc']);
});

test('chip counts only warnings when no issue is bad', () => {
  const panel = createPanel();
  panel.status = {
    level: 'warn',
    issues: [
      { key: 'cpu_hot', level: 'warn', params: { value: 81.2 } },
      { key: 'ram_full', level: 'warn', params: { value: 93 } },
    ],
    node: { telemetry: { cpu_temp_c: 81.2, ram_used_pct: 93 } },
  };
  assert.equal(panel.chipLabel, 'status.count.warn#2');
});

test('chip shows unavailable when health fails', () => {
  const panel = createPanel();
  panel.error = 'HTTP 502';
  panel.status = null;
  assert.equal(panel.level, 'bad');
  assert.equal(panel.chipLabel, 'status.unavailable');
  assert.equal(panel.rows.length, 0);
});

test('chip is loading before the first answer', () => {
  const panel = createPanel();
  assert.equal(panel.level, 'loading');
  assert.equal(panel.chipLabel, 'status.loading');
});

test('rows show a dash for null telemetry and leave out undefined telemetry', () => {
  const panel = createPanel();
  panel.status = { level: 'ok', issues: [], node: { telemetry: { cpu_temp_c: null } } };
  const cpu = panel.rows.find(row => row.key === 'cpu');
  assert.equal(cpu.value, '-');
  assert.equal(panel.rows.some(row => row.key === 'cpu_temp'), false);
  assert.equal(panel.rows.some(row => row.key === 'cpu_load'), false);
  assert.equal(panel.rows.some(row => row.key === 'ram'), false);
});

test('CPU temperature and load share one row', () => {
  const panel = createPanel();
  panel.status = { level: 'ok', issues: [], node: { telemetry: { cpu_temp_c: 52, cpu_load_pct: 12 } } };
  const cpu = panel.rows.find(row => row.key === 'cpu');
  assert.equal(cpu.label, 'status.label.cpu');
  assert.equal(cpu.value, `${panel.formatTemp(52)} · ${panel.formatPct(12)}`);
  assert.equal(panel.rows.filter(row => row.key === 'cpu').length, 1);
});

test('the CPU row is omitted while a CPU temperature issue is shown', () => {
  const panel = createPanel();
  panel.status = {
    level: 'warn',
    issues: [{ key: 'cpu_hot', level: 'warn', params: { value: 81.2 } }],
    node: { telemetry: { cpu_temp_c: 81.2, cpu_load_pct: 12 } },
  };
  assert.equal(panel.rows.some(row => row.key === 'cpu'), false);
});

test('no node means no undervoltage row', () => {
  const panel = createPanel();
  panel.status = { level: 'ok', issues: [], version: 'v1' };
  assert.equal(panel.rows.some(row => row.key === 'undervoltage'), false);
  assert.equal(panel.rows.some(row => row.key === 'cpu'), false);
});

test('rows show the undervoltage state with the voltage keys', () => {
  const panel = createPanel();
  panel.status = { level: 'ok', issues: [], node: { telemetry: { undervoltage_now: false } } };
  const row = panel.rows.find(entry => entry.key === 'undervoltage');
  assert.equal(row.label, 'status.label.voltage');
  assert.equal(row.value, 'status.voltage.ok');
});

test('cpu_hot and ram_full values reach the catalog in the locale number format', () => {
  const panel = createPanel();
  panel.status = {
    level: 'warn',
    issues: [
      { key: 'cpu_hot', level: 'warn', params: { value: 81.2 } },
      { key: 'ram_full', level: 'warn', params: { value: 93 } },
    ],
  };
  assert.equal(panel.issues[0].value, 'status.issue.cpu_hot.value|{"value":"81,2"}');
  assert.equal(panel.issues[1].value, 'status.issue.ram_full.value|{"value":"93"}');
});

test('storage row is left out without a usable report', () => {
  const panel = createPanel();
  panel.status = { level: 'ok', issues: [], storage: { available: false } };
  assert.equal(panel.rows.some(row => row.key === 'storage'), false);
});

test('storage row is left out when the report has no life data', () => {
  const panel = createPanel();
  panel.status = { level: 'ok', issues: [], storage: { available: true } };
  assert.equal(panel.rows.some(row => row.key === 'storage'), false);
});

test('storage row shows the remaining life with localized numbers', () => {
  const panel = createPanel();
  panel.status = {
    level: 'ok',
    issues: [],
    storage: {
      available: true,
      remaining_key: 'storage_health.remaining.years',
      remaining_params: { min: 3.5, max: 5 },
    },
  };
  const row = panel.rows.find(entry => entry.key === 'storage');
  assert.equal(row.label, 'status.label.storage');
  assert.notEqual(row.value, '');
  assert.notEqual(row.value, 'storage_health.remaining.years');
  assert.match(row.value, /"min":"3,5"/);
  assert.match(row.value, /"max":"5"/);
});

test('storage row shows the used endurance range', () => {
  const panel = createPanel();
  panel.status = {
    level: 'ok',
    issues: [],
    storage: {
      available: true,
      life_time_key: 'storage_health.life_time.range',
      life_time_params: { from: 0, to: 10 },
    },
  };
  const row = panel.rows.find(entry => entry.key === 'storage');
  assert.equal(row.value, 'storage_health.life_time.range|{"from":"0","to":"10"}');
});

test('storage row is left out while a worn storage issue is shown', () => {
  const panel = createPanel();
  panel.status = {
    level: 'warn',
    issues: [{ key: 'storage_worn', level: 'warn' }],
    storage: {
      available: true,
      life_time_key: 'storage_health.life_time.exceeded',
      life_time_params: {},
    },
  };
  assert.equal(panel.rows.some(row => row.key === 'storage'), false);
  assert.equal(panel.chipLabel, 'status.issue.storage_worn.chip');
});
