// The change model of the MQTT page (mqtt-changes.js): broker() and bridge()
// list what differs from the saved state for the save bar. A password only
// shows that it changed, never its text. Pure data work, no DOM.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';
import { JSDOM } from 'jsdom';
import { installI18n } from '../../helpers/i18n.mjs';
import { jsPath } from '../../helpers/paths.mjs';

const saveBarSource = fs.readFileSync(jsPath('save-bar.js'), 'utf8');
const modelSource = fs.readFileSync(jsPath('mqtt-changes.js'), 'utf8');

function loadModel() {
  const dom = new JSDOM('<!doctype html><html><body></body></html>', { runScripts: 'outside-only', url: 'http://localhost/' });
  installI18n(dom.window);
  const context = dom.getInternalVMContext();
  vm.runInContext(saveBarSource, context);
  vm.runInContext(modelSource, context);
  // Results come from the vm realm, so copy them into this realm for deepEqual.
  const plain = (value) => JSON.parse(JSON.stringify(value));
  const model = dom.window.MqttChanges;
  return {
    broker: (saved, form) => plain(model.broker(saved, form)),
    bridge: (saved, form, password) => plain(model.bridge(saved, form, password)),
  };
}

const SAVED_BROKER = { host: 'broker.local', port: 1883, username: 'user', password_configured: true };
const brokerForm = (over = {}) => ({ host: 'broker.local', port: 1883, username: 'user', password: '', ...over });

const SAVED_BRIDGE = {
  enabled: true, name: 'aussen', address: '100.64.1.2', port: 1883, remote_client_id: 'pi',
  remote_username: 'ha', topics: [{ pattern: 'outstation/#', direction: 'both', qos: 0, comment: '' }],
  try_private: true, start_type_auto: true, restart_timeout: 30, keepalive_seconds: 60, cleansession: false,
};
const bridgeForm = (over = {}) => ({ ...structuredClone(SAVED_BRIDGE), ...over });

test('broker: the same state gives no change, and a port as text equals the number', () => {
  const model = loadModel();
  assert.deepEqual(model.broker(SAVED_BROKER, brokerForm()), []);
  assert.deepEqual(model.broker(SAVED_BROKER, brokerForm({ port: '1883' })), []);
});

test('broker: a changed address lists from and to', () => {
  const model = loadModel();
  assert.deepEqual(model.broker(SAVED_BROKER, brokerForm({ host: 'other.local' })), [
    { key: 'broker.host', label: 'Adresse', from: 'broker.local', to: 'other.local' },
  ]);
});

test('broker: a typed password only says that it changed, without from and without the text', () => {
  const model = loadModel();
  const changes = model.broker(SAVED_BROKER, brokerForm({ password: 'geheim123' }));
  assert.deepEqual(changes, [{ key: 'broker.password', label: 'Passwort', to: 'geändert' }]);
  assert.equal('from' in changes[0], false);
  assert.equal(JSON.stringify(changes).includes('geheim123'), false);
});

test('bridge: the same state gives no change', () => {
  const model = loadModel();
  assert.deepEqual(model.bridge(SAVED_BRIDGE, bridgeForm(), ''), []);
});

test('bridge: a changed field lists the label with from and to, a switch as an/aus', () => {
  const model = loadModel();
  assert.deepEqual(model.bridge(SAVED_BRIDGE, bridgeForm({ name: 'neu' }), ''), [
    { key: 'bridge.name', label: 'Verbindungsname', from: 'aussen', to: 'neu' },
  ]);
  assert.deepEqual(model.bridge(SAVED_BRIDGE, bridgeForm({ cleansession: true }), ''), [
    { key: 'bridge.cleansession', label: 'cleansession', from: 'Aus', to: 'An' },
  ]);
});

test('bridge: topics with another count show the old and the new number', () => {
  const model = loadModel();
  const topics = [...SAVED_BRIDGE.topics, { pattern: 'x/#', direction: 'out', qos: 0, comment: '' }];
  assert.deepEqual(model.bridge(SAVED_BRIDGE, bridgeForm({ topics }), ''), [
    { key: 'bridge.topics', label: 'Bridge-Topics', from: '1', to: '2' },
  ]);
});

test('bridge: a topic with the same count but other content says changed', () => {
  const model = loadModel();
  const topics = [{ pattern: 'other/#', direction: 'both', qos: 0, comment: '' }];
  assert.deepEqual(model.bridge(SAVED_BRIDGE, bridgeForm({ topics }), ''), [
    { key: 'bridge.topics', label: 'Bridge-Topics', to: 'geändert' },
  ]);
});

test('bridge: a typed remote password only says that it changed', () => {
  const model = loadModel();
  const changes = model.bridge(SAVED_BRIDGE, bridgeForm(), 'geheim123');
  assert.deepEqual(changes, [{ key: 'bridge.remote_password', label: 'Remote-Passwort', to: 'geändert' }]);
  assert.equal(JSON.stringify(changes).includes('geheim123'), false);
});
