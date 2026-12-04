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

// Builds one jsdom with the overview panel and one card section per entry of
// the list. All cards share the window, the panel scope and the observers.
function createCards(overridesList, { table = TABLE, panelActive = true } = {}) {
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

  const components = overridesList.map(overrides => {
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
    return component;
  });
  return { components, window, scope, observers };
}

// One card in its own window, the common case for the tests below.
function createCard(overrides = {}, opts) {
  const page = createCards([overrides], opts);
  return { ...page, component: page.components[0] };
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
  const { components, scope } = createCards([{ tap: 'highlight' }, { tap: 'modal' }]);
  const [highlight, modal] = components;
  await highlight.load();
  await modal.load();
  highlight.onNodeTap('pv');
  modal.onNodeTap('pv');
  assert.equal(highlight.focusId, 'pv', 'the highlight card focuses');
  assert.equal(modal.focusId, null, 'the modal card does not focus');
  assert.deepEqual(plain(scope.selected), ['pv'], 'only the modal card opens the device');
  highlight.onNodeTap('wb');
  assert.equal(highlight.focusId, 'wb', 'the highlight card keeps its own focus');
  assert.equal(modal.focusId, null, 'the modal card keeps no focus');
});

// Captures setTimeout and clearTimeout of the card's window, so the hint
// timer runs only when the test fires it.
function fakeTimers(window) {
  const pending = new Map();
  let now = 0;
  let nextId = 1;
  window.setTimeout = (fn, ms) => { const id = nextId++; pending.set(id, { fn, due: now + ms }); return id; };
  window.clearTimeout = id => { pending.delete(id); };
  return {
    pending,
    advance(ms) {
      now += ms;
      for (const [id, timer] of [...pending]) {
        if (timer.due <= now) { pending.delete(id); timer.fn(); }
      }
    },
  };
}

test('hint shows the two finger text and hides after 1500 ms', async () => {
  const { component, window } = createCard();
  const timers = fakeTimers(window);
  component.showHint('two_fingers');
  assert.equal(component.hintShown, true);
  assert.equal(component.hintText, window.I18n.t('device_map.hint.two_fingers'));
  timers.advance(1499);
  assert.equal(component.hintShown, true, 'still shown before 1500 ms');
  timers.advance(1);
  assert.equal(component.hintShown, false, 'hidden after 1500 ms');
});

test('wheel hint uses the Mac text on a Mac and the Ctrl text elsewhere', async () => {
  const mac = createCard();
  Object.defineProperty(mac.window.navigator, 'platform', { value: 'MacIntel', configurable: true });
  fakeTimers(mac.window);
  mac.component.showHint('wheel');
  assert.equal(mac.component.hintText, mac.window.I18n.t('device_map.hint.wheel_mac'));

  const linux = createCard();
  Object.defineProperty(linux.window.navigator, 'platform', { value: 'Linux x86_64', configurable: true });
  fakeTimers(linux.window);
  linux.component.showHint('wheel');
  assert.equal(linux.component.hintText, linux.window.I18n.t('device_map.hint.wheel'));
  assert.notEqual(linux.component.hintText, mac.component.hintText);
});

test('dimmed opacity is 25 percent', async () => {
  const { component } = createCard();
  const style = plain(component.graphStyle());
  assert.deepEqual(style[style.length - 1], { selector: '.devicemap-dimmed', style: { opacity: 0.25 } });
});
