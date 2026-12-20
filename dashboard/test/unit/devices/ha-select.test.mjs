// Tests fuer den Dialog zur Geraeteauswahl aus Home Assistant (ha-select.js).
// jsdom kennt kein Layout, geprueft werden Laden, Haken und Leiste, Speichern
// und Rueckgaengig. fetch ist eine Attrappe, die den Katalog und die Antworten
// liefert. Die Regeln selbst stecken im Modell und sind in ha-select-model.test.mjs
// geprueft.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';
import { JSDOM } from 'jsdom';
import { installI18n } from '../../helpers/i18n.mjs';
import { jsPath } from '../../helpers/paths.mjs';

const modelSource = fs.readFileSync(jsPath('ha-select-model.js'), 'utf8');
const dialogSource = fs.readFileSync(jsPath('ha-select.js'), 'utf8');

const sensor = (id, name, deviceClass, taken) => ({
  id, entity_id: `sensor.${id}`, name, domain: 'sensor', device_class: deviceClass, unit: '', value: '', taken, usage: [],
});

// Katalog wie GET /api/v1/homeassistant/devices: ein Stromzaehler, teilweise
// uebernommen, eine Lampe, die noch ignoriert ist.
function catalogResponse(restarting = false) {
  return {
    status: { connected: true, restarting, since: '2026-12-20T10:00:00Z' },
    may_edit: true,
    catalog: {
      initialized: true,
      hidden_devices: 0,
      devices: [
        {
          key: 'd:meter', name: 'Stromzähler', area: 'Keller', integration: 'Tasmota', icon: 'energy-node:meter-electric',
          suggested: true, group: false, state: 'taken',
          entities: [sensor('e1', 'Leistung', 'power', true), sensor('e2', 'Strom L1', 'current', false)],
        },
        {
          key: 'd:lamp', name: 'Lampe Flur', area: 'Flur', integration: 'Hue', icon: 'device-generic',
          suggested: false, group: false, state: 'ignored',
          entities: [{ id: 'e5', entity_id: 'light.flur', name: 'Licht', domain: 'light', taken: false, usage: [] }],
        },
      ],
    },
  };
}

// Startet den Dialog in einem leeren Fenster. fetch antwortet mit dem Katalog,
// der Sitzung mit einem CSRF-Token und einer PUT-Anfrage mit einer leeren Zusammenfassung.
function mountDialog({ restarting = false } = {}) {
  const dom = new JSDOM('<!doctype html><html><body></body></html>', {
    runScripts: 'outside-only',
    url: 'http://localhost/',
  });
  const calls = [];
  dom.window.fetch = async (url, options = {}) => {
    calls.push({ url, options });
    let body;
    if (url.endsWith('/api/v1/auth/session')) body = { csrf_token: 'csrf-test-token' };
    else if (options.method === 'PUT') body = { summary: {}, disabled_rules: [], reenabled_rules: [] };
    else body = catalogResponse(restarting);
    return { ok: true, status: 200, json: async () => body };
  };
  // Die Speicherleiste meldet mit Zeitgebern. Im Test laufen sie nicht, sonst
  // bleibt der Testprozess offen.
  dom.window.setTimeout = () => 0;
  dom.window.clearTimeout = () => {};
  dom.window.setInterval = () => 0;
  dom.window.clearInterval = () => {};
  const factories = {};
  dom.window.Alpine = { data: (name, fn) => { factories[name] = fn; }, magic() {}, directive() {} };
  installI18n(dom.window);
  const context = dom.getInternalVMContext();
  vm.runInContext(modelSource, context);
  vm.runInContext(dialogSource, context);
  dom.window.document.dispatchEvent(new dom.window.Event('alpine:init'));
  return { dialog: factories.haSelectDialog(), calls };
}

const deviceByKey = (dialog, key) => dialog.catalog.devices.find(d => d.key === key);

test('der Katalog wird aus der API geladen', async () => {
  const { dialog } = mountDialog();
  await dialog.load();
  assert.equal(dialog.loaded, true);
  assert.equal(dialog.mayEdit, true);
  assert.equal(dialog.catalog.devices.length, 2);
  assert.equal(dialog.isOn(deviceByKey(dialog, 'd:meter')), true);
  assert.equal(dialog.isOn(deviceByKey(dialog, 'd:lamp')), false);
});

test('ein Haken zeigt die Leiste mit der Zusammenfassung', async () => {
  const { dialog } = mountDialog();
  await dialog.load();
  assert.equal(dialog.bar(), false);
  dialog.toggleDevice(deviceByKey(dialog, 'd:lamp'), true);
  assert.equal(dialog.bar(), true);
  assert.equal(dialog.summaryText(), '1 übernehmen');
});

test('Übernehmen sendet PUT mit dem CSRF-Kopf', async () => {
  const { dialog, calls } = mountDialog();
  await dialog.load();
  dialog.toggleDevice(deviceByKey(dialog, 'd:lamp'), true);
  await dialog.apply();
  const put = calls.find(call => call.options.method === 'PUT');
  assert.ok(put, 'ein PUT wurde geschickt');
  assert.equal(put.url, '/api/v1/homeassistant/devices');
  assert.equal(put.options.headers['X-CSRF-Token'], 'csrf-test-token');
  const body = JSON.parse(put.options.body);
  assert.deepEqual(body.devices['d:lamp'], { state: 'taken', off: [] });
});

test('Rückgängig sendet den Stand von vor dem Speichern', async () => {
  const { dialog, calls } = mountDialog();
  await dialog.load();
  dialog.toggleDevice(deviceByKey(dialog, 'd:lamp'), true);
  await dialog.apply();
  const saved = calls.filter(call => call.options.method === 'PUT').pop();
  const expected = JSON.parse(saved.options.body);
  assert.ok(dialog.undoBody, 'der Rückgängig-Stand liegt bereit');
  await dialog.undo();
  const undo = calls.filter(call => call.options.method === 'PUT').pop();
  const body = JSON.parse(undo.options.body);
  assert.deepEqual(body.devices['d:lamp'], { state: 'ignored' });
  assert.deepEqual(body.devices['d:meter'], { state: 'taken', off: ['e2'] });
  assert.notDeepEqual(body, expected);
});

test('während HA neu startet ist die Leiste gesperrt', async () => {
  const { dialog } = mountDialog({ restarting: true });
  await dialog.load();
  dialog.toggleDevice(deviceByKey(dialog, 'd:lamp'), true);
  assert.equal(dialog.canEdit(), false);
  assert.equal(dialog.bar(), false);
  assert.match(dialog.restartText(), /startet neu, seit/);
});
