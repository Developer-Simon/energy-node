import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { JSDOM } from 'jsdom';
import { installI18n } from './helpers/i18n.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const jsDir = path.join(here, '..', 'internal', 'webui', 'static', 'js');
const files = ['theme.js', 'devicemap-model.js', 'devicemap-graph.js', 'devicemap-wiring.js', 'devicemap-subdevices.js', 'devicemap-dataflow.js', 'devicemap-node-svg.js', 'devicemap-labels.js', 'devicemap-live.js', 'devicemap-viewport.js', 'devicemap-card.js'];

// Plain JSON copy, objects from the vm context have another prototype.
const plain = value => JSON.parse(JSON.stringify(value));

function routes(table) {
  return async url => {
    const key = Object.keys(table).find(prefix => String(url).endsWith(prefix));
    if (!key) return { ok: false, status: 404, json: async () => ({}) };
    return { ok: true, status: 200, json: async () => JSON.parse(JSON.stringify(table[key])) };
  };
}

const DEVICES = [
  { id: 'pv', name: 'PV', entities: [{ unique_id: 'pv1', unit_of_measurement: 'W', value: '500' }] },
  { id: 'wb', name: 'Wallbox', entities: [{ unique_id: 'wb1', unit_of_measurement: 'W', value: '300' }] },
];

const TABLE = {
  '/api/v1/devices': DEVICES,
  '/api/v1/device/map': { version: 2, nodes: [{ device_id: 'pv', x: 100, y: 100 }, { device_id: 'wb', x: 300, y: 100 }], edges: [] },
  '/api/v1/energy': { entities: [
    { device_id: 'pv', entity_id: 'pv1', value: 500, unit: 'W', role: { role: 'pv', source: 'override' } },
    { device_id: 'wb', entity_id: 'wb1', value: 300, unit: 'W', role: { role: 'wallbox', source: 'override' } },
  ], balance: { grid_import: 0, grid_export: 200 } },
  '/api/v1/energy/roles': { assignments: {}, groups: {}, categories: {} },
  '/api/v1/device/icons': [],
  '/api/v1/device/map/flows': {
    nodes: [{ virtual_id: 'rule:r1', kind: 'rule', label: 'R1' }],
    edges: [{ id: 'e1', cat: 'trigger', from: { device_id: 'pv' }, to: { virtual_id: 'rule:r1' } }],
    unresolved: [],
  },
};

// The data attributes the template renders (sub-brief 4b). Overrides per test.
const ATTRS = {
  wiring: 'off', energy: 'on', balance: 'on', data: 'off',
  'role-edges': 'off', 'automation-links': 'on', 'edge-style': '', width: '', tap: 'none',
};

// Builds a fresh jsdom with the overview panel and one card section per call.
function createCard(overrides = {}, { table = TABLE, panelActive = true } = {}) {
  const dom = new JSDOM(`<!doctype html><html><body><div id="overview-panel"${panelActive ? ' class="active"' : ''}></div></body></html>`, { runScripts: 'outside-only', pretendToBeVisual: true, url: 'http://localhost/' });
  const window = dom.window;
  window.fetch = routes(table);
  installI18n(window);
  const registry = {};
  const observers = [];
  const scope = { selected: [], selectDevice(id) { this.selected.push(id); } };
  window.Alpine = {
    data: (name, fn) => { registry[name] = fn; },
    store: () => ({}),
    $data: el => (el && el.id === 'overview-panel' ? scope : null),
  };
  window.IntersectionObserver = class {
    constructor(callback) { this.callback = callback; observers.push(this); }
    observe() {}
    disconnect() {}
  };
  window.ResizeObserver = class { observe() {} disconnect() {} };
  const context = dom.getInternalVMContext();
  for (const name of files) vm.runInContext(fs.readFileSync(path.join(jsDir, name), 'utf8'), context);

  const section = window.document.createElement('section');
  section.className = 'device-map-card';
  const attrs = { ...ATTRS, ...overrides };
  for (const [key, value] of Object.entries(attrs)) section.setAttribute(`data-map-${key}`, value);
  window.document.body.append(section);
  const canvas = window.document.createElement('div');
  section.append(canvas);

  const component = registry.deviceMapCard();
  component.$el = section;
  component.$refs = { canvas };
  return { component, window, scope, observers, section };
}

test('options come from the data attributes', async () => {
  const { component } = createCard({ data: 'on', energy: 'off' });
  await component.load();
  const list = component.elements();
  assert.ok(list.some(element => String(element.data.id).startsWith('data-')), 'data edges are drawn');
  assert.ok(!list.some(element => element.classes && element.classes.includes('devicemap-flow')), 'no energy flow edges');
});

test('tap highlight toggles focus', async () => {
  const { component } = createCard({ tap: 'highlight' });
  await component.load();
  component.onNodeTap('pv');
  assert.equal(component.focusId, 'pv');
  component.onNodeTap('pv');
  assert.equal(component.focusId, null);
});

test('tap modal opens only real devices', async () => {
  const { component, scope } = createCard({ tap: 'modal' });
  await component.load();
  component.onNodeTap('pv');
  component.onNodeTap('group:uv');
  component.onNodeTap('balance');
  component.onNodeTap('sub:meter-1');
  component.onNodeTap('rule:r1');
  assert.deepEqual(plain(scope.selected), ['pv']);
});

test('tap none does nothing', async () => {
  const { component, scope } = createCard({ tap: 'none' });
  await component.load();
  component.onNodeTap('pv');
  assert.equal(component.focusId, null);
  assert.deepEqual(plain(scope.selected), []);
});

test('inactive when the overview is hidden or the card is out of view', async () => {
  const hidden = createCard({}, { panelActive: false });
  await hidden.component.start();
  assert.equal(hidden.component.isActive(), false, 'overview panel not active');

  const shown = createCard();
  await shown.component.start();
  assert.equal(shown.component.isActive(), true, 'active and in view');
  shown.observers[0].callback([{ isIntersecting: false }]);
  assert.equal(shown.component.isActive(), false, 'scrolled out of view');
});

test('two cards keep their own options', async () => {
  const dom = createCard({ tap: 'highlight' });
  const second = createCard({ tap: 'modal' });
  await dom.component.load();
  await second.component.load();
  dom.component.onNodeTap('pv');
  second.component.onNodeTap('pv');
  assert.equal(dom.component.focusId, 'pv', 'first card highlights');
  assert.equal(second.component.focusId, null, 'second card does not');
  assert.deepEqual(plain(second.scope.selected), ['pv'], 'second card opens the modal');
  assert.deepEqual(plain(dom.scope.selected), [], 'first card does not open it');
});

test('dimmed opacity is 25 percent', async () => {
  const { component } = createCard();
  const style = plain(component.graphStyle());
  assert.deepEqual(style[style.length - 1], { selector: '.devicemap-dimmed', style: { opacity: 0.25 } });
});
