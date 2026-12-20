// Der Punkt am Reiter Geraete: sichtbar, solange Home Assistant noch keine Auswahl
// hat oder neue Geraete da sind, und aus waehrend HA neu startet. Die Logik steckt in
// dashboardShell(), der Test laeuft ohne Layout wie dashboard.monitoring-dot.test.mjs.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';
import { JSDOM } from 'jsdom';
import { jsPath } from '../../helpers/paths.mjs';

const source = fs.readFileSync(jsPath('dashboard.js'), 'utf8');

function createShell(store) {
  const dom = new JSDOM(
    '<!doctype html><html><body><div class="nav-shell"><nav id="dashboard-tabs">'
      + '<button id="tab-devices" class="tab" role="tab" aria-controls="devices-panel">Geraete</button>'
      + '</nav></div><section id="devices-panel" class="panel"></section></body></html>',
    { runScripts: 'outside-only', url: 'http://localhost/' },
  );
  const context = dom.getInternalVMContext();
  const factories = {};
  dom.window.Alpine = { data: (name, fn) => { factories[name] = fn; }, directive: () => {} };
  dom.window.setInterval = () => 0;
  vm.runInContext(source, context);
  dom.window.document.dispatchEvent(new dom.window.Event('alpine:init'));
  const component = factories.dashboardShell();
  component.$store = { haSelection: store };
  return component;
}

const ready = (summary, status = { restarting: false, since: null }) => ({ loaded: true, summary, status });

test('ohne Auswahl in Home Assistant zeigt der Reiter Geraete den Punkt', () => {
  const component = createShell(ready({ initialized: false, new: 0 }));
  assert.equal(component.tabHasDot('tab-devices'), true);
});

test('neue Geraete zeigen den Punkt, eine ruhige Auswahl nicht', () => {
  assert.equal(createShell(ready({ initialized: true, new: 2 })).tabHasDot('tab-devices'), true);
  assert.equal(createShell(ready({ initialized: true, new: 0 })).tabHasDot('tab-devices'), false);
});

test('waehrend HA neu startet ist der Punkt aus', () => {
  const component = createShell(ready({ initialized: false, new: 3 }, { restarting: true, since: '2026-12-20T10:00:00Z' }));
  assert.equal(component.tabHasDot('tab-devices'), false);
});

test('ohne geladene Summe ist der Punkt aus', () => {
  assert.equal(createShell({ loaded: false, summary: null, status: {} }).tabHasDot('tab-devices'), false);
});

test('der Punkt folgt einer neuen Summe aus dem Store', () => {
  const store = ready({ initialized: true, new: 0 });
  const component = createShell(store);
  assert.equal(component.tabHasDot('tab-devices'), false);
  store.summary = { initialized: true, new: 1 };
  assert.equal(component.tabHasDot('tab-devices'), true);
});
