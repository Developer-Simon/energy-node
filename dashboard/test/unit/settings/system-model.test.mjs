// Pure model of the system page: conversion between config.json and the form,
// the change set, the installation list and the path and program rows.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';
import { jsPath, dashboardPath } from '../../helpers/paths.mjs';

const base = dashboardPath('internal', 'appconfig', 'energy-node.config.json');

function loadModel() {
  const context = { window: {} };
  vm.createContext(context);
  vm.runInContext(fs.readFileSync(jsPath('system-model.js'), 'utf8'), context);
  return context.window.SystemModel;
}

// Results come from the vm realm, so they are copied into this realm before
// deepStrictEqual compares them.
const RAW = loadModel();
const copyOf = (value) => (value === undefined ? undefined : JSON.parse(JSON.stringify(value)));
const M = Object.fromEntries(Object.entries(RAW).map(([name, fn]) => [name, (...args) => copyOf(fn(...args))]));
const TZ = 'Europe/Berlin';

// The demo config plus the cases the conversion must keep: an HA service,
// a runtime dir, a 25 s poll, a factor of 7 and a 2.5 s timeout.
function fixture() {
  const config = JSON.parse(fs.readFileSync(base, 'utf8'));
  config.services.ha_nina = { service_id: 'ha_nina', poll_interval_s: 25, diagnostic_poll_multiplier: 7, http_timeout_s: 2.5 };
  config.paths.runtime_dir = '/var/lib/energy-node/runtime';
  config.installed_services = { shelly: true, trucki: false, tailscale: true };
  return config;
}

const cloneOf = (value) => JSON.parse(JSON.stringify(value));

test('duration picks the largest even unit and splits the rest', () => {
  assert.deepEqual(M.duration(20), [{ value: 20, unit: 's' }]);
  assert.deepEqual(M.duration(60), [{ value: 1, unit: 'min' }]);
  assert.deepEqual(M.duration(450), [{ value: 7, unit: 'min' }, { value: 30, unit: 's' }]);
  assert.deepEqual(M.duration(3600), [{ value: 1, unit: 'h' }]);
  assert.deepEqual(M.duration(2.5), [{ value: 2.5, unit: 's' }]);
});

test('toForm flattens the config into flat keys with the defaults named', () => {
  const config = fixture();
  const form = M.toForm(config, TZ);
  assert.equal(form['system.timezone'], TZ);
  assert.equal(form['logging.level'], 'INFO');
  assert.equal(form['dashboard.bind_address'], '0.0.0.0');
  assert.equal(form['dashboard.port'], '8080');
  assert.equal(form['dashboard.companion_enabled'], true);
  assert.equal(form['dashboard.https'], false);
  assert.equal(form['dashboard.tls.cert_file'], '');
  assert.equal(form['dashboard.node_device_name'], 'Energy Node');
  assert.equal(form['node.poll'], 60);
  assert.equal(form['node.diag'], 10);
  assert.equal(form['shelly.poll'], 20);
  assert.equal(form['shelly.diag'], 15);
  assert.equal(form['shelly.timeout'], 5);
  assert.equal(form['ha_nina.poll'], 25);
  assert.equal(form['ha_nina.diag'], 7);
  assert.equal(form['ha_nina.timeout'], 2.5);
  assert.equal(form['battery_soc.save'], 300);
  assert.equal(form['shelly.webhook'], false);
  assert.equal(form['shelly.webhook_port'], '8082');
  assert.equal('automation.poll' in form, false);
  assert.equal('dashboard.companion' in form, false);
});

test('toForm reads an explicit companion switch and HTTPS from the paths', () => {
  const config = fixture();
  config.dashboard.companion_enabled = false;
  config.dashboard.tls = { cert_file: '/etc/c.pem', key_file: '/etc/k.pem' };
  config.services.battery_soc.state_save_interval_s = 900;
  config.services.shelly.webhook_enabled = true;
  config.services.shelly.webhook_port = 9000;
  const form = M.toForm(config, TZ);
  assert.equal(form['dashboard.companion_enabled'], false);
  assert.equal(form['dashboard.https'], true);
  assert.equal(form['dashboard.tls.cert_file'], '/etc/c.pem');
  assert.equal(form['battery_soc.save'], 900);
  assert.equal(form['shelly.webhook'], true);
  assert.equal(form['shelly.webhook_port'], '9000');
});

test('toForm and applyChanges without a change give a deeply equal document', () => {
  const config = fixture();
  const form = M.toForm(config, TZ);
  assert.deepEqual(M.applyChanges(config, form, cloneOf(form)), config);
});

test('applyChanges without a change does not add the missing battery default', () => {
  const config = fixture();
  delete config.services.battery_soc.state_save_interval_s;
  const form = M.toForm(config, TZ);
  assert.equal(form['battery_soc.save'], 300);
  const next = M.applyChanges(config, form, cloneOf(form));
  assert.deepEqual(next, config);
  assert.equal('state_save_interval_s' in next.services.battery_soc, false);
});

test('applyChanges writes only the changed fields and numbers as numbers', () => {
  const config = fixture();
  const saved = M.toForm(config, TZ);
  const form = { ...saved, 'dashboard.port': '8090', 'node.poll': 120, 'ha_nina.timeout': 3, 'logging.level': 'DEBUG', 'system.timezone': 'Asia/Tokyo' };
  const next = M.applyChanges(config, saved, form);
  assert.equal(next.dashboard.port, 8090);
  assert.equal(typeof next.dashboard.port, 'number');
  assert.equal(next.dashboard.node_poll_interval_s, 120);
  assert.equal(next.services.ha_nina.http_timeout_s, 3);
  assert.equal(next.logging.level, 'DEBUG');
  assert.equal('system' in next, false, 'the timezone is not written to config.json');
  assert.equal(next.dashboard.node_diagnostic_poll_multiplier, 10);
  assert.equal(config.dashboard.port, 8080, 'the input is not mutated');
});

test('a port as "8080" against 8080 is no change', () => {
  const config = fixture();
  const saved = M.toForm(config, TZ);
  assert.deepEqual(M.applyChanges(config, saved, { ...saved, 'dashboard.port': '8080' }), config);
  assert.deepEqual(M.applyChanges(config, saved, { ...saved, 'dashboard.port': 8080 }), config);
});

test('own bind address stays as it is', () => {
  const config = fixture();
  config.dashboard.bind_address = '192.168.1.5';
  const form = M.toForm(config, TZ);
  assert.equal(form['dashboard.bind_address'], '192.168.1.5');
  const next = M.applyChanges(config, form, cloneOf(form));
  assert.equal(next.dashboard.bind_address, '192.168.1.5');
});

test('withHttps empties both paths when off and restores the saved paths when on', () => {
  const config = fixture();
  config.dashboard.tls = { cert_file: '/etc/c.pem', key_file: '/etc/k.pem' };
  const saved = M.toForm(config, TZ);
  const off = M.withHttps({ ...saved, 'dashboard.https': true }, saved, false);
  assert.equal(off['dashboard.https'], false);
  assert.equal(off['dashboard.tls.cert_file'], '');
  assert.equal(off['dashboard.tls.key_file'], '');
  const offConfig = M.applyChanges(config, saved, off);
  assert.equal(offConfig.dashboard.tls.cert_file, '');
  assert.equal(offConfig.dashboard.tls.key_file, '');

  const on = M.withHttps(off, saved, true);
  assert.equal(on['dashboard.https'], true);
  assert.equal(on['dashboard.tls.cert_file'], '/etc/c.pem');
  assert.equal(on['dashboard.tls.key_file'], '/etc/k.pem');
  assert.deepEqual(M.applyChanges(config, saved, on), config);
});

test('installation lists the installed services first, then by id, and marks HA services', () => {
  const config = fixture();
  const info = M.installation(config);
  assert.deepEqual(info.services.map((s) => s.id), ['ha_nina', 'shelly', 'tailscale', 'trucki']);
  assert.deepEqual(info.services.map((s) => s.on), [true, true, true, false]);
  assert.equal(info.services.find((s) => s.id === 'ha_nina').ha, true);
  assert.equal(info.services.find((s) => s.id === 'shelly').ha, false);
  assert.equal(info.recorded, true);
  assert.deepEqual(info.broker, { host: '127.0.0.1', port: 1883, username: 'energynode_client' });
  assert.equal(info.admin, 'admin');
});

test('installation without installed_services counts every service as on', () => {
  const config = fixture();
  delete config.installed_services;
  const info = M.installation(config);
  assert.equal(info.recorded, false);
  assert.ok(info.services.length > 0);
  assert.ok(info.services.every((s) => s.on === true));
  assert.equal(info.services.find((s) => s.id === 'ha_nina').ha, true);
});

test('places group the folders and the password files with copy only for paths', () => {
  const config = fixture();
  const groups = M.places(config);
  assert.deepEqual(groups.map((g) => g.key), ['folders', 'passwords']);
  const folders = groups[0].rows;
  assert.deepEqual(folders[0], { labelKey: 'system.row.devices_dir', value: '/home/energynode/devices', copy: true });
  assert.deepEqual(folders[2], { labelKey: 'system.row.runtime_dir', value: '/var/lib/energy-node/runtime', copy: true });
  assert.equal(groups[1].rows[0].value, '/etc/energy-node/mqtt.pw');
  assert.equal(groups[1].rows[0].copy, true);
});

test('places without runtime_dir show the inside-folders text by key and without copy', () => {
  const config = fixture();
  delete config.paths.runtime_dir;
  const row = M.places(config)[0].rows[2];
  assert.equal(row.labelKey, 'system.row.runtime_dir');
  assert.equal(row.valueKey, 'system.row.runtime_dir_inside');
  assert.equal('value' in row, false);
  assert.equal('copy' in row, false);
});

test('programs carry durations as raw seconds and copy only for paths and ids', () => {
  const config = fixture();
  const groups = M.programs(config);
  assert.deepEqual(groups.map((g) => g.key), ['paths', 'waits', 'mqtt']);
  const waits = groups[1].rows;
  assert.deepEqual(waits, [
    { labelKey: 'system.row.tailscale', seconds: 10 },
    { labelKey: 'system.row.tuya_probe', seconds: 30 },
  ]);
  assert.equal(groups[0].rows[1].copy, true);
  assert.equal(groups[2].rows[0].value, 'energy-node-dashboard');
  assert.equal(groups[2].rows[0].copy, true);
});

const STEPS = [1, 2, 3, 5, 10, 12, 15, 20, 30, 45, 60, 90, 120, 180, 300, 600, 900, 1800, 3600];
const FACTORS = [1, 2, 3, 5, 10, 15, 20, 30, 60];
const TIMEOUTS = [1, 2, 3, 5, 10, 15, 20, 30];
const SAVES = [60, 120, 300, 600, 900, 1800, 3600];
const activeIds = (config) => Object.keys(config.services).filter((id) => config.installed_services[id] !== false);

test('services lists the own services in order, then HA ports by id, node last, without deselected ones', () => {
  const config = fixture();
  config.services.ha_alpha = { service_id: 'ha_alpha', poll_interval_s: 40 };
  const list = M.services(config, {});
  assert.deepEqual(list.map((s) => s.id), ['shelly', 'apsystems', 'tuya', 'battery_soc', 'automation', 'ha_alpha', 'ha_nina', 'node']);
  assert.equal(list.some((s) => s.id === 'trucki'), false, 'trucki is not installed');
});

test('services gives takt and fields by kind with the steps of the draft', () => {
  const list = M.services(fixture(), {});
  const shelly = list.find((s) => s.id === 'shelly');
  assert.deepEqual(shelly.takt, { key: 'shelly.poll', kind: 'step', steps: STEPS });
  assert.deepEqual(shelly.fields, [
    { key: 'shelly.diag', kind: 'step', steps: FACTORS },
    { key: 'shelly.timeout', kind: 'step', steps: TIMEOUTS },
    { key: 'shelly.webhook', kind: 'switch' },
    { key: 'shelly.webhook_port', kind: 'port', needs: 'shelly.webhook' },
  ]);
  assert.equal(shelly.restart, true);
  const battery = list.find((s) => s.id === 'battery_soc');
  assert.deepEqual(battery.fields, [
    { key: 'battery_soc.diag', kind: 'step', steps: FACTORS },
    { key: 'battery_soc.save', kind: 'step', steps: SAVES },
  ]);
});

test('services takes the poll floor from floors and node starts at 10 s', () => {
  const list = M.services(fixture(), { shelly: 2 });
  assert.equal(list.find((s) => s.id === 'shelly').takt.steps[0], 2);
  assert.equal(list.find((s) => s.id === 'battery_soc').takt.steps[0], 1);
  const node = list.find((s) => s.id === 'node');
  assert.deepEqual(node.takt, { key: 'node.poll', kind: 'step', steps: STEPS.filter((s) => s >= 10) });
  assert.deepEqual(node.fields, [{ key: 'node.diag', kind: 'step', steps: FACTORS }]);
  assert.equal(node.restart, false);
});

test('a HA port takes the port steps from its floor and gets the factors 120 and 288', () => {
  const config = fixture();
  const port = M.services(config, { ha_nina: 900 }).find((s) => s.id === 'ha_nina');
  assert.deepEqual(port.takt, { key: 'ha_nina.poll', kind: 'step', steps: [900, 1800, 3600, 7200, 10800] });
  assert.deepEqual(port.fields[0], { key: 'ha_nina.diag', kind: 'step', steps: [...FACTORS, 120, 288] });
  const shelly = M.services(config, {}).find((s) => s.id === 'shelly');
  assert.deepEqual(shelly.fields[0], { key: 'shelly.diag', kind: 'step', steps: FACTORS }, 'own services keep their factors');
});

test('nextStep finds the next step in the direction, also from a value between two steps', () => {
  assert.equal(M.nextStep([1, 2, 3, 5], 4, 1), 5);
  assert.equal(M.nextStep([1, 2, 3, 5], 4, -1), 3);
  assert.equal(M.nextStep([5, 10, 15], '10', 1), 15);
  assert.equal(M.nextStep([1, 2, 3, 5], 5, 1), undefined);
  assert.equal(M.nextStep([1, 2, 3, 5], 1, -1), undefined);
});

test('errors reports ports outside 1..65535 and the companion port', () => {
  const saved = M.toForm(fixture(), TZ);
  const port = (value) => M.errors({ ...saved, 'dashboard.port': value });
  for (const bad of ['80a', '0', '65536', '']) {
    assert.deepEqual(port(bad), { 'dashboard.port': 'settings.system.error.port_range' }, `port ${bad}`);
  }
  assert.deepEqual(port('8080'), {});
  assert.deepEqual(port('8081'), { 'dashboard.port': 'settings.system.error.port_companion' });
  assert.deepEqual(M.errors({ ...saved, 'dashboard.port': '8081', 'dashboard.companion_enabled': false }), {});
});

test('errors needs certificate and key for HTTPS and a device name', () => {
  const saved = M.toForm(fixture(), TZ);
  assert.deepEqual(M.errors({ ...saved, 'dashboard.https': true }), { 'dashboard.tls': 'settings.system.error.tls' });
  assert.deepEqual(M.errors({ ...saved, 'dashboard.https': true, 'dashboard.tls.cert_file': '/c', 'dashboard.tls.key_file': '/k' }), {});
  assert.deepEqual(M.errors({ ...saved, 'dashboard.node_device_name': '  ' }), { 'dashboard.node_device_name': 'settings.system.error.name_empty' });
});

test('errors checks the webhook port against the dashboard port and 8081 only while the webhook is on', () => {
  const saved = M.toForm(fixture(), TZ);
  const hook = (over) => M.errors({ ...saved, 'shelly.webhook': true, ...over });
  assert.deepEqual(hook({ 'shelly.webhook_port': '80a' }), { 'shelly.webhook_port': 'settings.system.error.port_range' });
  assert.deepEqual(hook({ 'shelly.webhook_port': '8080' }), { 'shelly.webhook_port': 'settings.system.error.port_same' });
  assert.deepEqual(hook({ 'shelly.webhook_port': '8081', 'dashboard.companion_enabled': false }), { 'shelly.webhook_port': 'settings.system.error.port_companion' });
  assert.deepEqual(hook({ 'shelly.webhook_port': '9000' }), {});
  assert.deepEqual(M.errors({ ...saved, 'shelly.webhook_port': '8080' }), {}, 'off webhook is not checked');
});

test('changes lists the changed keys with raw values and the restart targets', () => {
  const config = fixture();
  const saved = M.toForm(config, TZ);
  const ids = activeIds(config);
  assert.deepEqual(M.changes(saved, { ...saved, 'dashboard.port': '8080' }, ids), [], 'the same number as text is no change');
  const port = M.changes(saved, { ...saved, 'dashboard.port': '8090' }, ids);
  assert.deepEqual(port, [{ key: 'dashboard.port', service: '', restart: ['dashboard'], from: '8080', to: '8090' }]);
  const poll = M.changes(saved, { ...saved, 'node.poll': 120 }, ids);
  assert.deepEqual(poll, [{ key: 'node.poll', service: 'node', restart: [], from: 60, to: 120 }]);
  const webhook = M.changes(saved, { ...saved, 'shelly.webhook': true }, ids);
  assert.deepEqual(webhook.map((c) => [c.key, c.restart]), [['shelly.webhook', ['shelly']]]);
  assert.deepEqual(M.changes(saved, { ...saved, 'shelly.webhook': true }, ['tuya']).map((c) => c.restart), [[]], 'a deselected service is not restarted');
});

test('changes sends the timezone to dashboard and all services, logging to HA ports only', () => {
  const config = fixture();
  const saved = M.toForm(config, TZ);
  const ids = activeIds(config);
  const zone = M.changes(saved, { ...saved, 'system.timezone': 'Asia/Tokyo' }, ids);
  assert.deepEqual(zone, [{ key: 'system.timezone', service: '', restart: ['apsystems', 'automation', 'battery_soc', 'dashboard', 'ha_nina', 'shelly', 'tuya'], from: TZ, to: 'Asia/Tokyo' }]);
  const level = M.changes(saved, { ...saved, 'logging.level': 'DEBUG' }, ids);
  assert.deepEqual(level.map((c) => [c.key, c.restart]), [['logging.level', ['ha_nina']]]);
});

test('changes keeps the HTTPS switch out of the list, its paths carry the change', () => {
  const config = fixture();
  const saved = M.toForm(config, TZ);
  const off = M.changes(saved, { ...saved, 'dashboard.https': true, 'dashboard.tls.cert_file': '/c', 'dashboard.tls.key_file': '/k' }, activeIds(config));
  assert.deepEqual(off.map((c) => c.key), ['dashboard.tls.cert_file', 'dashboard.tls.key_file']);
});

test('the change fixture gives the same restart targets as the server', () => {
  const fixtures = JSON.parse(fs.readFileSync(dashboardPath('test', 'fixtures', 'config-impact.json'), 'utf8'));
  const config = fixture();
  const saved = M.toForm(config, TZ);
  const ids = activeIds(config);
  const covered = new Set(fixtures.map((row) => row.field));
  for (const key of Object.keys(saved)) {
    if (key === 'system.timezone' || key === 'dashboard.https') continue;
    assert.ok(covered.has(key), `${key} is missing in config-impact.json`);
  }
  for (const row of fixtures) {
    const entry = M.changes(saved, { ...saved, [row.field]: row.value }, ids).find((c) => c.key === row.field);
    assert.ok(entry, `${row.field} is listed as a change`);
    assert.deepEqual(entry.restart, row.targets, row.field);
  }
});
