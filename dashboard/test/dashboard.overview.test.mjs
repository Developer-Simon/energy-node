// A1: das Uebersichts-Fragment hat genau einen Besitzer. Vorher luden
// publishRegistryUpdate() *und* der registry-updated-Zuhoerer in
// devicesPanel() dasselbe Fragment - gemessen 15 Paare in 96,6 s, kein
// einziger Einzelabruf. Zusaetzlich: die Re-Entry-Waechter, damit ein
// zweiter init()-Aufruf keinen zweiten Zuhoerer und kein zweites Intervall
// hinterlaesst.
//
// dashboard.js registriert seine Komponenten erst im alpine:init-Event.
// Der Test stellt ein Alpine-Doppel bereit und loest das Event aus; so
// braucht der Produktivcode keine Test-Naht (gleiche Technik wie
// dashboard.nav.test.mjs und automations.page.test.mjs).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';
import { fileURLToPath } from 'node:url';
import path from 'node:path';
import { JSDOM } from 'jsdom';
import { attachStores } from './helpers/notify-stores.mjs';
import { installI18n } from './helpers/i18n.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const read = name => fs.readFileSync(path.join(here, '..', 'internal', 'webui', 'static', 'js', name), 'utf8');
const entitySource = read('entity-values.js');
const tileSource = read('device-tile.js');
const valuesSource = read('overview-values.js');
const tileValuesSource = read('device-tile-values.js');
const compactValuesSource = read('compact-card-values.js');
const source = read('dashboard.js');

function load({ html = '<div id="overview-panel" class="panel active"></div>' } = {}) {
  const dom = new JSDOM(`<!doctype html><html><body>${html}</body></html>`, { runScripts: 'outside-only', url: 'http://localhost/' });
  const context = dom.getInternalVMContext();
  const factories = {};
  dom.window.Alpine = { data: (name, fn) => { factories[name] = fn; }, directive: () => {} };
  // dashboard.js startet beim Laden ein Modul-Level-setInterval (die
  // Zeitstempel-Aktualisierung) - ein echtes window.setInterval wuerde den
  // Testprozess sonst am Leben halten, gleiche Loesung wie in
  // dashboard.nav.test.mjs.
  const intervals = [];
  dom.window.setInterval = () => intervals.push(1);
  dom.window.fetch = async () => ({ ok: true, status: 200, json: async () => ({}) });
  // Set visibilityState to 'visible' so guards in components like refreshLiveFragment
  // don't return early during testing.
  Object.defineProperty(dom.window.document, 'visibilityState', { value: 'visible', writable: true });
  installI18n(dom.window);
  vm.runInContext(entitySource, context);
  vm.runInContext(tileSource, context);
  vm.runInContext(valuesSource, context);
  vm.runInContext(tileValuesSource, context);
  vm.runInContext(compactValuesSource, context);
  vm.runInContext(read('device-structure.js'), context);
  vm.runInContext(source, context);
  vm.runInContext(read('device-modal.js'), context);
  dom.window.document.dispatchEvent(new dom.window.Event('alpine:init'));
  return { factories, window: dom.window, intervals };
}

test('publishRegistryUpdate verschickt registry-updated', () => {
  const { factories, window } = load();
  const shell = factories.dashboardShell();
  shell.activePanel = 'overview-panel';
  let received = null;
  window.addEventListener('registry-updated', event => { received = event.detail; });
  shell.publishRegistryUpdate({ source: 'event-stream' });
  assert.deepEqual(received, { source: 'event-stream' });
});

test('publishRegistryUpdate laedt das Fragment nicht selbst', () => {
  const { factories, window } = load();
  const calls = [];
  window.htmx = { ajax: (...args) => { calls.push(args); return Promise.resolve(); } };
  const shell = factories.dashboardShell();
  shell.activePanel = 'overview-panel';
  shell.publishRegistryUpdate({});
  assert.deepEqual(calls, []);
});

test('refreshLivePanel gibt es nicht mehr', () => {
  const { factories } = load();
  assert.equal(factories.dashboardShell().refreshLivePanel, undefined);
});

test('ein zweiter init() auf runtimeStatusPanel legt kein zweites Intervall an', () => {
  const { factories, window } = load({ html: '<div id="runtime-status" data-runtime-status-enabled="true"></div>' });
  const panel = factories.runtimeStatusPanel();
  panel.$root = window.document.getElementById('runtime-status');
  attachStores(panel);
  let started = 0;
  window.setInterval = () => { started += 1; return started; };
  panel.init();
  panel.init();
  assert.equal(started, 1);
});

test('runtimeStatusPanel hoert nicht mehr auf die entfernte Statusfeld-Auswahl', () => {
  const { factories, window } = load({ html: '<div id="runtime-status" data-runtime-status-enabled="true"></div>' });
  const panel = factories.runtimeStatusPanel();
  panel.$root = window.document.getElementById('runtime-status');
  attachStores(panel);
  const listened = [];
  const addEventListener = window.document.addEventListener.bind(window.document);
  window.document.addEventListener = (type, handler, options) => {
    listened.push(type);
    return addEventListener(type, handler, options);
  };
  window.setInterval = () => 1;
  panel.init();
  assert.equal(listened.includes('status-bar-items-changed'), false);
  assert.equal(listened.includes('runtime-status-setting-changed'), true);
});

test('ein zweiter init() auf devicesPanel registriert keinen zweiten Zuhoerer', () => {
  const { factories, window } = load({ html: '<div id="overview-panel" class="panel active" data-device-view-mode="control"></div>' });
  const panel = factories.devicesPanel();
  panel.$root = window.document.getElementById('overview-panel');
  panel.$refs = {};
  attachStores(panel);
  let registryListeners = 0;
  const addEventListener = window.addEventListener.bind(window);
  window.addEventListener = (type, handler, options) => {
    if (type === 'registry-updated') registryListeners += 1;
    return addEventListener(type, handler, options);
  };
  panel.init();
  panel.init();
  assert.equal(registryListeners, 1);
});

const overviewHtml = '<div id="overview-panel" class="panel active"></div><div id="overview-live"></div>';

// Die Karten in #overview-live bekommen ihre Hoehe erst per JavaScript.
// Waehrend des outerHTML-Tausches ist das Dokument darum kurz rund 880px
// flacher (gemessen 4344px -> 3461px), der Browser klemmt scrollTop auf das
// kleinere Maximum, und die Scrollposition ist weg. Der Panelknoten bleibt
// beim Tausch stehen - haelt er seine Hoehe, gibt es nichts zu klemmen.
test('refreshLiveFragment haelt die Hoehe des Panels ueber den Tausch fest', async () => {
  const { factories, window } = load({ html: overviewHtml });
  const panel = factories.devicesPanel();
  const root = window.document.getElementById('overview-panel');
  panel.$root = root;
  root.getBoundingClientRect = () => ({ height: 4344 });
  let pinnedDuringSwap = null;
  window.htmx = { ajax: async () => { pinnedDuringSwap = root.style.minHeight; } };
  await panel.refreshLiveFragment();
  assert.equal(pinnedDuringSwap, '4344px');
  assert.equal(root.style.minHeight, '');
});

// Bleibt die Stuetze nach einem Fehler stehen, waechst die Seite bei jedem
// weiteren Versuch weiter und laesst sich nie wieder verkleinern.
test('refreshLiveFragment gibt die Hoehe auch frei, wenn der Tausch scheitert', async () => {
  const { factories, window } = load({ html: overviewHtml });
  const panel = factories.devicesPanel();
  const root = window.document.getElementById('overview-panel');
  panel.$root = root;
  root.getBoundingClientRect = () => ({ height: 4344 });
  window.htmx = { ajax: async () => { throw new Error('Netzwerk weg'); } };
  await assert.rejects(() => panel.refreshLiveFragment(), /Netzwerk weg/);
  assert.equal(root.style.minHeight, '');
});

// Die Uebersicht rendert genau eine Layout-Seite (activePage in webui.go).
// Ohne page= in der Anfrage laeuft jede Auffrischung auf die erste Seite
// zurueck - ein Klick auf einen Seiten-Tab zeigte dann weiter dieselbe Seite.
test('refreshLiveFragment fragt die aktive Layout-Seite mit an', async () => {
  const { factories, window } = load({ html: overviewHtml });
  const panel = factories.devicesPanel();
  const root = window.document.getElementById('overview-panel');
  panel.$root = root;
  root.getBoundingClientRect = () => ({ height: 100 });
  window.__dashboardShell__ = { activePage: 'Werkstatt & Hof' };
  let requested = '';
  window.htmx = { ajax: async (_method, url) => { requested = url; } };
  await panel.refreshLiveFragment();
  assert.match(requested, /[?&]page=Werkstatt%20%26%20Hof/);
  window.__dashboardShell__ = { activePage: '' };
  await panel.refreshLiveFragment();
  assert.doesNotMatch(requested, /page=/);
});

// Der frueher noetige Reparaturaufruf darf nicht zurueckkommen: er liess den
// Sprung sichtbar, verwarf jedes Scrollen waehrend der Anfrage und brach auf
// dem Handy den Touch-Schwung ab.
test('refreshLiveFragment fasst die Scrollposition nicht mehr an', async () => {
  const { factories, window } = load({ html: overviewHtml });
  const panel = factories.devicesPanel();
  const root = window.document.getElementById('overview-panel');
  panel.$root = root;
  root.getBoundingClientRect = () => ({ height: 4344 });
  const scrolled = [];
  window.scrollTo = (x, y) => scrolled.push(y);
  window.htmx = { ajax: async () => {} };
  await panel.refreshLiveFragment();
  assert.deepEqual(scrolled, []);
});

// Der Schnappschuss reist im SSE-Ereignis mit. Kommt er an, brauchen die
// Energiekarten dafuer keinen eigenen Abruf und keinen Neuaufbau.
test('registry-updated speist einen mitgelieferten Schnappschuss ein', async () => {
  const { factories, window } = load({ html: overviewHtml });
  const panel = factories.devicesPanel();
  const root = window.document.getElementById('overview-panel');
  panel.$root = root;
  panel.$refs = {};
  root.getBoundingClientRect = () => ({ height: 100 });
  const published = [];
  window.EnergyPresentation = { publish: raw => published.push(raw) };
  window.htmx = { ajax: async () => {} };
  panel.init();

  window.dispatchEvent(new window.CustomEvent('registry-updated', {
    detail: { version: 5, energy: { values: { pv: 1234 } } },
  }));
  await new Promise(resolve => setTimeout(resolve, 0));

  assert.equal(published.length, 1);
  assert.equal(published[0].values.pv, 1234);
});

// Faellt SSE aus, laeuft der 30s-Rueckfall ohne Schnappschuss. Dann darf
// nichts eingespeist werden - sonst stuenden die Karten auf undefined.
test('registry-updated ohne Schnappschuss speist nichts ein', async () => {
  const { factories, window } = load({ html: overviewHtml });
  const panel = factories.devicesPanel();
  const root = window.document.getElementById('overview-panel');
  panel.$root = root;
  panel.$refs = {};
  root.getBoundingClientRect = () => ({ height: 100 });
  const published = [];
  window.EnergyPresentation = { publish: raw => published.push(raw) };
  window.htmx = { ajax: async () => {} };
  panel.init();

  window.dispatchEvent(new window.CustomEvent('registry-updated', {detail: {source: 'fallback'}}));
  await new Promise(resolve => setTimeout(resolve, 0));

  assert.deepEqual(published, []);
});

const energyOnlyHtml = '<div id="overview-panel" class="panel active">'
  + '<div id="overview-live"><div class="layout-grid">'
  + '<div data-layout-item-kind="energy_ring"></div>'
  + '<div data-layout-item-kind="energy_band"></div>'
  + '</div></div></div>';

const mixedHtml = '<div id="overview-panel" class="panel active">'
  + '<div id="overview-live"><div class="layout-grid">'
  + '<div data-layout-item-kind="energy_ring"></div>'
  + '<div data-layout-item-kind="device"></div>'
  + '</div></div></div>';

function armed(html) {
  const { factories, window } = load({ html });
  const panel = factories.devicesPanel();
  const root = window.document.getElementById('overview-panel');
  panel.$root = root;
  panel.$refs = {};
  root.getBoundingClientRect = () => ({ height: 100 });
  const swaps = [];
  window.EnergyPresentation = { publish: () => {} };
  window.htmx = { ajax: async () => { swaps.push(1); } };
  panel.init();
  return { panel, window, swaps };
}

const snapshotEvent = window => new window.CustomEvent('registry-updated', {
  detail: { version: 5, energy: { values: { pv: 1 } } },
});

// Der eigentliche Gewinn: stehen nur Energiekarten im Raster, traegt der
// Push die Aktualisierung allein. Gemessen sind das 62 % der Tab-CPU.
test('kein Fragment-Tausch, wenn nur Energiekarten im Raster stehen', async () => {
  const { window, swaps } = armed(energyOnlyHtml);
  window.dispatchEvent(snapshotEvent(window));
  await new Promise(resolve => setTimeout(resolve, 0));
  assert.deepEqual(swaps, []);
});

// Geraete- und Entitaetskarten holen ihre Zahlen weiter aus dem Server-HTML.
// Fuer sie muss der Tausch bleiben, bis Stufe 3 sie abloest.
test('Fragment-Tausch bleibt, sobald eine Nicht-Energiekarte im Raster steht', async () => {
  const { window, swaps } = armed(mixedHtml);
  window.dispatchEvent(snapshotEvent(window));
  await new Promise(resolve => setTimeout(resolve, 0));
  assert.equal(swaps.length, 1);
});

// Ohne Schnappschuss (SSE weg, 30s-Rueckfall) ist der Tausch der einzige Weg.
test('Fragment-Tausch bleibt, wenn das Ereignis keinen Schnappschuss traegt', async () => {
  const { window, swaps } = armed(energyOnlyHtml);
  window.dispatchEvent(new window.CustomEvent('registry-updated', {detail: {source: 'fallback'}}));
  await new Promise(resolve => setTimeout(resolve, 0));
  assert.equal(swaps.length, 1);
});

// Ohne diesen Weg wuerde ein gespeichertes Layout aus lauter Energiekarten
// nie sichtbar: der Tausch, der es frueher beilaeufig mitgebracht hat, faellt
// ja gerade weg.
test('layout-saved erzwingt einen Tausch, auch bei reinem Energieraster', async () => {
  const { window, swaps } = armed(energyOnlyHtml);
  window.dispatchEvent(new window.CustomEvent('layout-saved'));
  await new Promise(resolve => setTimeout(resolve, 0));
  assert.equal(swaps.length, 1);
});

// Ein Raster aus Karten, die der Push bedient, darf nicht mehr getauscht
// werden - das ist die ganze Stufe 3 in einem Test.
const gridHTML = kinds => `<div id="overview-panel" class="panel active"><div id="overview-live"><div class="layout-grid">${
  kinds.map(kind => `<div data-layout-item-kind="${kind}"></div>`).join('')
}</div></div></div>`;

const fullDetail = {
  version: 5,
  energy: { values: {} },
  entities: {},
  diagnostics: { critical: 0, warning: 0, info: 0, status_class: 'ok' },
};

function overviewPanel(kinds, detail = fullDetail) {
  const { factories, window } = load({ html: gridHTML(kinds) });
  const calls = [];
  window.htmx = { ajax: (...args) => { calls.push(args); return Promise.resolve(); } };
  window.EnergyPresentation = { publish: () => {} };
  const panel = factories.devicesPanel();
  panel.$root = window.document.getElementById('overview-panel');
  panel.$refs = {};
  panel.init();
  window.dispatchEvent(new window.CustomEvent('registry-updated', { detail }));
  return { calls, window, panel };
}

test('reine Energiekarten tauschen weiterhin nicht', () => {
  const { calls } = overviewPanel(['energy_ring', 'energy_band']);
  assert.deepEqual(calls, []);
});

test('entity_value, entity_group und diagnostics tauschen jetzt auch nicht mehr', () => {
  const { calls } = overviewPanel(['entity_value', 'entity_group', 'diagnostics']);
  assert.deepEqual(calls, []);
});

test('gemischtes Raster aus Energie und Wertkarten tauscht nicht', () => {
  const { calls } = overviewPanel(['energy_ring', 'entity_value', 'diagnostics']);
  assert.deepEqual(calls, []);
});


// Faellt ein Zweig aus (Marshalling-Fehler im Server), darf die Karte nicht
// mit alten Zahlen stehenbleiben - dann ist der Tausch das Richtige.
test('fehlender diagnostics-Zweig laesst die Diagnose-Karte tauschen', () => {
  const { calls } = overviewPanel(['diagnostics'], { version: 5, entities: {} });
  assert.equal(calls.length, 1);
});

test('fehlender entities-Zweig laesst die Wertkarte tauschen', () => {
  const { calls } = overviewPanel(['entity_value'], { version: 5, energy: { values: {} } });
  assert.equal(calls.length, 1);
});

test('fehlender energy-Zweig laesst die Energiekarte tauschen', () => {
  const { calls } = overviewPanel(['energy_ring'], { version: 5, entities: {} });
  assert.equal(calls.length, 1);
});

test('leeres Raster (Geraete-Panel) tauscht wie bisher', () => {
  const { calls } = overviewPanel([]);
  assert.equal(calls.length, 1);
});

test('die Statustexte landen in commandStates', () => {
  const { factories, window } = load({ html: `<div id="overview-panel" class="panel active"><div class="layout-grid"><div data-layout-item-kind="entity_value"></div><article class="entity-value-card" data-entity-id="e1" data-device-class="" data-unit=""><div class="entity-value-num"><strong>-</strong></div><small class="entity-command-status"></small></article></div></div>` });
  window.htmx = { ajax: () => Promise.resolve() };
  window.EnergyPresentation = { publish: () => {} };
  const panel = factories.devicesPanel();
  panel.$root = window.document.getElementById('overview-panel');
  panel.$refs = {};
  panel.init();

  window.dispatchEvent(new window.CustomEvent('registry-updated', {
    detail: { version: 1, energy: { values: {} }, entities: { e1: { pending: true } }, diagnostics: { status_class: 'ok' } },
  }));

  assert.equal(panel.commandStates.e1, 'Warte auf Bestätigung über MQTT ...');
  assert.equal(window.document.querySelector('.entity-value-card').getAttribute('aria-busy'), null);
});

test('liveGridIsEnergyOnly gibt es nicht mehr', () => {
  const { factories } = load();
  assert.equal(factories.devicesPanel().liveGridIsEnergyOnly, undefined);
});

// Der Geraete-Tab: dasselbe Muster wie im Raster, nur haengt die Struktur
// hier an der Registry statt am Layout. Der Fingerabdruck aus
// registry.StructureFingerprint ist die Auskunft darueber, wann das Fragment
// veraltet ist.
const devicesHTML = (structure, mode = 'control') => {
  const inner = mode === 'compact'
    ? `<div class="device-compact-grid"><button class="compact-card is-online" data-device-id="node">`
      + `<span class="compact-card-rows"><span class="compact-card-row" data-entity-id="e1" data-device-class="power" data-unit="W">`
      + `<span class="compact-card-row-label">Leistung</span><span class="compact-card-row-value">42 W</span>`
      + `</span></span></button></div>`
    : `<div class="device-tile-grid"><article class="device-tile" data-device-id="node">`
      + `<div class="device-tile-entity" data-entity-id="e1" data-component="sensor" data-device-class="power" data-unit="W">`
      + `<span class="device-tile-entity-value">42 W</span><small class="entity-command-status"></small>`
      + `</div></article></div>`;
  return `<div id="devices-panel" class="panel active" data-device-view-mode="${mode}">`
    + `<div id="devices-live" data-structure="${structure}">`
    + inner + `</div></div>`;
};

function devicesPanelWith(html, detail) {
  const { factories, window } = load({ html });
  const calls = [];
  window.htmx = { ajax: (...args) => { calls.push(args); return Promise.resolve(); } };
  window.EnergyPresentation = { publish: () => {} };
  const panel = factories.devicesPanel();
  panel.$root = window.document.getElementById('devices-panel');
  panel.$refs = {};
  panel.$nextTick = fn => fn();
  panel.init();
  window.dispatchEvent(new window.CustomEvent('registry-updated', { detail }));
  return { calls, window, panel };
}

const devicesDetail = (structure, extra = {}) => ({
  version: 5, energy: { values: {} }, entities: { e1: { value: '77', has_value: true } },
  diagnostics: { status_class: 'ok' }, structure, ...extra,
});


test('fehlender entities-Zweig laesst den Geraete-Tab tauschen', () => {
  const { calls } = devicesPanelWith(devicesHTML('abc'), { version: 5, structure: 'abc' });
  assert.equal(calls.length, 1);
});


test('die Statustexte der Kachel landen in commandStates', () => {
  const { panel } = devicesPanelWith(
    devicesHTML('abc'),
    devicesDetail('abc', { entities: { e1: { value: '1', has_value: true, pending: true } } }),
  );
  assert.equal(panel.commandStates.e1, 'Warte auf Bestätigung über MQTT ...');
});

const gridDetail = (structure) => ({ ...fullDetail, structure });

const gridHTMLWithStructure = (kinds, structure) => `<div id="overview-panel" class="panel active"><div id="overview-live" data-structure="${structure}"><div class="layout-grid">${
  kinds.map(kind => `<div data-layout-item-kind="${kind}"></div>`).join('')
}</div></div></div>`;

function overviewPanelWithStructure(kinds, htmlStructure, detail) {
  const { factories, window } = load({ html: gridHTMLWithStructure(kinds, htmlStructure) });
  const calls = [];
  window.htmx = { ajax: (...args) => { calls.push(args); return Promise.resolve(); } };
  window.EnergyPresentation = { publish: () => {} };
  const panel = factories.devicesPanel();
  panel.$root = window.document.getElementById('overview-panel');
  panel.$refs = {};
  panel.init();
  window.dispatchEvent(new window.CustomEvent('registry-updated', { detail }));
  return { calls, window, panel };
}


// Der Rueckfall fuer jeden Kartentyp, den branchForKind nicht kennt: lieber
// tauschen als eine Karte stehen lassen, die der Push nicht bedient. Bis 2026-09
// war 'entity' der Dauergast in diesem Zweig - der Typ ist abgeschafft, die
// Regel bleibt.
test('ein unbekannter Kartentyp im Raster erzwingt den Tausch', () => {
  const { calls } = overviewPanelWithStructure(['entity_value', 'kuenftige_karte'], 'abc', gridDetail('abc'));
  assert.equal(calls.length, 1);
});

test('liveGridPushCovers treats history_view as covered, it needs no push data', () => {
  const { panel } = overviewPanel(['energy_day', 'history_view']);
  assert.equal(panel.liveGridPushCovers({energy: {}}), true);
});

test('liveGridPushCovers treats device_map as covered, the card listens to registry-updated itself', () => {
  const { panel } = overviewPanel(['device_map', 'energy_flow']);
  assert.equal(panel.liveGridPushCovers({energy: {}}), true);
});

test('liveGridPushCovers still swaps when only history_view is present but another kind is uncovered', () => {
  const { panel } = overviewPanel(['diagnostics', 'history_view']);
  assert.equal(panel.liveGridPushCovers({energy: {}}), false);
});

test('ein entities_delta fasst nur die genannte Karte an und tauscht nicht', () => {
  const html = `<div id="overview-panel" class="panel active"><div id="overview-live" data-structure="fp1">
    <div class="layout-grid"><div data-layout-item-kind="entity_value"></div></div>
    <article class="entity-value-card" data-entity-id="e1" data-device-class="" data-unit="W"><div class="entity-value-num"><strong>1</strong></div></article>
    <article class="entity-value-card" data-entity-id="e2" data-device-class="" data-unit="W"><div class="entity-value-num"><strong>2</strong></div></article>
  </div></div>`;
  const { factories, window } = load({ html });
  const calls = [];
  window.htmx = { ajax: (...a) => { calls.push(a); return Promise.resolve(); } };
  window.EnergyPresentation = { publish: () => {} };
  const panel = factories.devicesPanel();
  panel.$root = window.document.getElementById('overview-panel');
  panel.$refs = {};
  panel.init();

  window.dispatchEvent(new window.CustomEvent('registry-updated', {
    detail: {
      version: 6, structure: 'fp1', entities_delta: true,
      energy: { values: {} }, diagnostics: { status_class: 'ok' },
      entities: { e1: { value: '9', has_value: true, available: true, has_availability: true } },
    },
  }));

  assert.equal(window.document.querySelector('[data-entity-id="e1"] strong').textContent, '9');
  assert.equal(window.document.querySelector('[data-entity-id="e2"] strong').textContent, '2'); // unangetastet
  assert.deepEqual(calls, []); // kein Fragment-Tausch
});

test('bei offenem Geraete-Modal ruht das Nachziehen des Rasters', async () => {
  const { calls, window, panel } = overviewPanel(['entity_value', 'device'], {
    version: 7, devices: {}, energy: { values: {} }, entities: {}, diagnostics: { status_class: 'ok' },
  });
  // overviewPanel hat schon ein Ereignis geschickt; ['entity_value','device']
  // ohne passenden Fingerabdruck wuerde sonst tauschen.
  calls.length = 0;

  panel.installDeviceModal();
  panel.selectedDeviceId = 'dev-1';
  panel.$refs.deviceModalDialog = { open: true, close() { this.open = false; } };

  window.dispatchEvent(new window.CustomEvent('registry-updated', {
    detail: { version: 8, devices: {}, entities_delta: true, energy: { values: {} }, entities: {}, diagnostics: { status_class: 'ok' } },
  }));
  assert.deepEqual(calls, [], 'kein Tausch, solange das Modal offen ist');
  assert.equal(panel.livePatchStale, true);

  panel.closeDeviceDetail();
  // Ein Makrotask statt eines einzelnen Microtasks: der Aufbau dieses Tests
  // hat schon einen Fragment-Tausch angestossen, und refreshLiveFragment()
  // reiht seit 2026-09 hintereinander ein, statt zwei GETs nebeneinander
  // laufen zu lassen (wessen Antwort zuletzt kam, entschied sonst die Seite).
  // Der Nachhol-Refresh startet also erst, wenn der erste durch ist.
  await new Promise(resolve => setTimeout(resolve, 0));
  assert.equal(calls.length, 1, 'ein Nachhol-Refresh beim Schliessen');
  assert.equal(panel.livePatchStale, false);
});

test('Statistik-Kachel mit Zweig energy_stats tauscht nicht', () => {
  const { calls } = overviewPanel(['energy_stats', 'energy_ring'], { ...fullDetail, energy_stats: { rev: 1 } });
  assert.deepEqual(calls, []);
});

test('Statistik-Kachel ohne Zweig energy_stats tauscht', () => {
  const { calls } = overviewPanel(['energy_stats', 'energy_ring'], fullDetail);
  assert.equal(calls.length, 1);
});

test('registry-updated reicht energy_stats an die Kachel weiter', () => {
  const { factories, window } = load({ html: gridHTML(['energy_stats']) });
  window.htmx = { ajax: () => Promise.resolve() };
  window.EnergyPresentation = { publish: () => {} };
  const forwarded = [];
  window.energyStatsCards = { applyRevision: (root, branch) => forwarded.push(branch) };
  const panel = factories.devicesPanel();
  panel.$root = window.document.getElementById('overview-panel');
  panel.$refs = {};
  panel.init();
  window.dispatchEvent(new window.CustomEvent('registry-updated', { detail: { version: 1, energy_stats: { rev: 5 } } }));
  assert.deepEqual(JSON.parse(JSON.stringify(forwarded)), [{ rev: 5 }]);
});

const deviceGrid = (structure = 's1') => '<div id="overview-panel" class="panel active"><div id="overview-live">'
  + '<template data-compact-row><span class="compact-card-row" data-entity-id="" data-device-class="" data-unit=""><span class="compact-card-row-label"></span><span class="compact-card-row-value">–</span></span></template>'
  + `<div class="layout-grid-item" data-layout-item-id="i1" data-layout-item-kind="device" data-layout-item-ref="a" data-structure="${structure}">`
  + `<article class="device-tile" data-device-id="a" data-structure="${structure}"><span class="device-tile-dot device-tile-dot-ok"></span></article>`
  + '</div></div></div>';

function deviceOverview(html = deviceGrid()) {
  const { factories, window } = load({ html });
  const calls = [];
  window.htmx = { ajax: (...args) => { calls.push(args); return Promise.resolve(); } };
  window.EnergyPresentation = { publish: () => {} };
  window.__dashboardShell__ = { activePage: 'p1' };
  const panel = factories.devicesPanel();
  panel.$root = window.document.getElementById('overview-panel');
  panel.$refs = {};
  panel.init();
  const send = detail => window.dispatchEvent(new window.CustomEvent('registry-updated', { detail }));
  return { calls, window, panel, send };
}

const deviceEntry = (over = {}) => ({ structure: 's1', availability: 'online', status: { class: 'ok', rail: '', offline: 0 }, ...over });

test('Geraetekachel: Ampelwechsel tauscht nichts und holt nichts', () => {
  const { calls, window, send } = deviceOverview();
  send({ ...fullDetail, devices: { a: deviceEntry({ status: { class: 'bad', rail: 'is-offline', offline: 1 } }) }, devices_delta: true });
  assert.deepEqual(calls, []);
  assert.ok(window.document.querySelector('.device-tile').classList.contains('is-offline'));
});

test('Geraetekachel: Strukturwechsel holt genau ein layout-item-Fragment', async () => {
  const { calls, window, send } = deviceOverview();
  // Wie htmx: der Traeger wird nach der Antwort durch das neue Fragment
  // ersetzt (hier asynchron, damit beide send() vor dem Tausch laufen).
  window.htmx.ajax = (...args) => {
    calls.push(args);
    return Promise.resolve().then(() => {
      const fresh = window.document.createElement('div');
      fresh.innerHTML = deviceGrid('s2');
      args[2].target.replaceWith(fresh.querySelector('.layout-grid-item'));
    });
  };
  send({ ...fullDetail, devices: { a: deviceEntry({ structure: 's2' }) }, devices_delta: true });
  send({ ...fullDetail, devices: { a: deviceEntry({ structure: 's2' }) }, devices_delta: true });
  await new Promise(resolve => setTimeout(resolve, 0));
  send({ ...fullDetail, devices: { a: deviceEntry({ structure: 's2' }) }, devices_delta: true });
  await new Promise(resolve => setTimeout(resolve, 0));
  assert.equal(calls.length, 1);
  assert.equal(calls[0][1], '/?fragment=layout-item&page=p1&item=i1');
  assert.equal(calls[0][2].swap, 'outerHTML');
});

test('Geraetekachel: scheitert das Fragment, tauscht das Raster', async () => {
  const { calls, send } = deviceOverview();
  // htmx.ajax loest auf, ersetzt aber nichts (404): der Traeger haengt noch.
  send({ ...fullDetail, devices: { a: deviceEntry({ structure: 's2' }) }, devices_delta: true });
  await new Promise(resolve => setTimeout(resolve, 0));
  await new Promise(resolve => setTimeout(resolve, 0));
  assert.equal(calls.length, 2);
  assert.match(calls[1][1], /fragment=overview-live/);
});

test('Geraetekachel ohne Zweig devices tauscht das Raster', () => {
  const { calls, send } = deviceOverview();
  send(fullDetail);
  assert.equal(calls.length, 1);
  assert.match(calls[0][1], /fragment=overview-live/);
});

test('der Wert-Cache sammelt volle und Delta-Werte', () => {
  const { panel, send } = deviceOverview();
  send({ ...fullDetail, entities: { x: { value: '1' } }, devices: {} });
  send({ ...fullDetail, entities: { y: { value: '2' } }, entities_delta: true, devices: {}, devices_delta: true });
  assert.deepEqual(JSON.parse(JSON.stringify(panel.liveValues)), { x: { value: '1' }, y: { value: '2' } });
  send({ ...fullDetail, entities: { z: { value: '3' } }, devices: {} });
  assert.deepEqual(JSON.parse(JSON.stringify(panel.liveValues)), { z: { value: '3' } });
});

// Ein zweiter Strukturwechsel, waehrend die Kachel noch geholt wird, darf
// nicht verloren gehen: er wird nach dem Ende der ersten Anfrage einmal
// nachgeholt, und hoechstens eine Anfrage laeuft je Kachel.
test('Geraetekachel: Strukturwechsel waehrend einer Anfrage wird nach deren Ende nachgeholt', async () => {
  const { calls, window, send } = deviceOverview();
  const responders = [];
  window.htmx.ajax = (...args) => {
    calls.push(args);
    return new Promise(resolve => responders.push(structure => {
      const fresh = window.document.createElement('div');
      fresh.innerHTML = deviceGrid(structure);
      args[2].target.replaceWith(fresh.querySelector('.layout-grid-item'));
      resolve();
    }));
  };
  send({ ...fullDetail, devices: { a: deviceEntry({ structure: 's2' }) }, devices_delta: true });
  send({ ...fullDetail, devices: { a: deviceEntry({ structure: 's3' }) }, devices_delta: true });
  assert.equal(calls.length, 1, 'die zweite Anfrage wartet auf die erste');
  responders.shift()('s2');
  await new Promise(resolve => setTimeout(resolve, 0));
  await new Promise(resolve => setTimeout(resolve, 0));
  assert.equal(calls.length, 2, 'der Wunsch s3 wird einmal nachgeholt');
  assert.equal(calls[1][1], '/?fragment=layout-item&page=p1&item=i1');
  responders.shift()('s3');
  await new Promise(resolve => setTimeout(resolve, 0));
  await new Promise(resolve => setTimeout(resolve, 0));
  assert.equal(calls.length, 2, 'nach s3 ist nichts mehr offen');
  assert.equal(window.document.querySelector('.layout-grid-item').dataset.structure, 's3');
});

test('Geraetekachel: derselbe Strukturwechsel zweimal waehrend einer Anfrage holt nur einmal', async () => {
  const { calls, window, send } = deviceOverview();
  const responders = [];
  window.htmx.ajax = (...args) => {
    calls.push(args);
    return new Promise(resolve => responders.push(() => {
      const fresh = window.document.createElement('div');
      fresh.innerHTML = deviceGrid('s2');
      args[2].target.replaceWith(fresh.querySelector('.layout-grid-item'));
      resolve();
    }));
  };
  send({ ...fullDetail, devices: { a: deviceEntry({ structure: 's2' }) }, devices_delta: true });
  send({ ...fullDetail, devices: { a: deviceEntry({ structure: 's2' }) }, devices_delta: true });
  responders.shift()();
  await new Promise(resolve => setTimeout(resolve, 0));
  await new Promise(resolve => setTimeout(resolve, 0));
  assert.equal(calls.length, 1);
});

// Bei offenem Modal ruht das Raster, der Wert-Cache aber nicht: die Zeile,
// die nach dem Schliessen neu gebaut wird, braucht den Wert aus dieser Zeit.
test('bei offenem Geraete-Modal bleibt der Wert-Cache aktuell', () => {
  const { panel, send } = deviceOverview();
  panel.selectedDeviceId = 'dev-1';
  panel.$refs.deviceModalDialog = { open: true, close() { this.open = false; } };
  send({ ...fullDetail, entities: { e9: { value: '9', has_value: true } }, entities_delta: true, devices: {} });
  assert.equal(panel.liveValues.e9.value, '9');
});
