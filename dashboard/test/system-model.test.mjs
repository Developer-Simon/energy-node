// Pure model of the system page: conversion between config.json and the form,
// the change set, the installation list and the path and program rows.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const root = path.join(here, '..', 'internal', 'webui', 'static', 'js');
const base = path.join(here, '..', 'internal', 'appconfig', 'energy-node.config.json');

function loadModel() {
  const context = { window: {} };
  vm.createContext(context);
  vm.runInContext(fs.readFileSync(path.join(root, 'system-model.js'), 'utf8'), context);
  return context.window.SystemModel;
}

// Results come from the vm realm, so they are copied into this realm before
// deepStrictEqual compares them.
const RAW = loadModel();
const M = Object.fromEntries(Object.entries(RAW).map(([name, fn]) => [name, (...args) => JSON.parse(JSON.stringify(fn(...args)))]));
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
