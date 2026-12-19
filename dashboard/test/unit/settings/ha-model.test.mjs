// Change model of the settings page Home Assistant.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';
import { jsPath } from '../../helpers/paths.mjs';

function loadModel() {
  const context = { window: {} };
  vm.createContext(context);
  vm.runInContext(fs.readFileSync(jsPath('ha-model.js'), 'utf8'), context);
  return context.window.HAModel;
}

// Results come from the vm realm, so they are copied into this realm before
// deepStrictEqual compares them.
const RAW = loadModel();
const copyOf = (value) => (value === undefined ? undefined : JSON.parse(JSON.stringify(value)));
const M = Object.fromEntries(Object.entries(RAW).map(([name, fn]) => [name, (...args) => copyOf(fn(...args))]));

const METRICS = Object.fromEntries(RAW.METRIC_KEYS.map((key) => [key, true]));

function state(overrides = {}) {
  return {
    httpActions: false,
    port: true,
    energyDevice: true,
    chains: false,
    sensors: { house_load_measured: true, wallbox: false },
    metrics: { ...METRICS },
    presets: { admin: ['ha_admin', 'ha_owner'], user: ['ha_user'] },
    ...overrides,
  };
}

test('changes is empty without a difference', () => {
  const base = M.snapshot(state());
  assert.deepStrictEqual(M.changes(base, M.snapshot(state())), []);
});

test('changes reports a changed port', () => {
  const base = M.snapshot(state());
  const now = M.snapshot(state({ port: false }));
  assert.deepStrictEqual(M.changes(base, now), [{ key: 'companion_port', from: true, to: false }]);
});

test('changes reports a changed sensor and a changed metric', () => {
  const base = M.snapshot(state());
  const now = M.snapshot(state({
    sensors: { house_load_measured: true, wallbox: true },
    metrics: { ...METRICS, ram: false },
  }));
  const keys = M.changes(base, now).map((c) => c.key);
  assert.deepStrictEqual(keys, ['sensor:wallbox', 'metric:ram']);
});

test('changes ignores a preset that differs only in order', () => {
  const base = M.snapshot(state());
  const now = M.snapshot(state({ presets: { admin: ['ha_owner', 'ha_admin'], user: ['ha_user'] } }));
  assert.deepStrictEqual(M.changes(base, now), []);
});

test('requests for a changed port only asks for companionPort', () => {
  const base = M.snapshot(state());
  const now = M.snapshot(state({ port: false }));
  assert.deepStrictEqual(M.requests(base, now, {}), { companionPort: false });
});

test('requests for a changed sensor sends all three energy fields and keeps unknown stored keys', () => {
  const base = M.snapshot(state());
  const now = M.snapshot(state({ sensors: { house_load_measured: true, wallbox: true } }));
  const stored = { energy_sensors: { house_load_measured: true, wallbox: false, legacy_key: true } };
  const out = M.requests(base, now, stored);
  assert.deepStrictEqual(Object.keys(out), ['energyDevice']);
  assert.deepStrictEqual(out.energyDevice, {
    publish_energy_device: true,
    publish_chain_sensors: false,
    energy_sensors: { house_load_measured: true, wallbox: true, legacy_key: true },
  });
});

test('requests for a changed metric keeps unknown stored keys and never adds simulation_active', () => {
  const base = M.snapshot(state());
  const now = M.snapshot(state({ metrics: { ...METRICS, ram: false } }));
  const stored = { metrics: { ram: true, unknown_metric: true } };
  const out = M.requests(base, now, stored);
  assert.deepStrictEqual(Object.keys(out), ['metrics']);
  assert.equal(out.metrics.unknown_metric, true);
  assert.equal(out.metrics.ram, false);
  assert.equal(Object.prototype.hasOwnProperty.call(out.metrics, 'simulation_active'), false);
});

test('snapshot is a deep copy', () => {
  const source = state();
  const snap = M.snapshot(source);
  snap.sensors.wallbox = true;
  snap.metrics.ram = false;
  snap.presets.admin.push('changed');
  assert.equal(source.sensors.wallbox, false);
  assert.equal(source.metrics.ram, true);
  assert.deepStrictEqual(source.presets.admin, ['ha_admin', 'ha_owner']);
});
