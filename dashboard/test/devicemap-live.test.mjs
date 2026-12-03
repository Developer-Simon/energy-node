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
const files = ['theme.js', 'devicemap-model.js', 'devicemap-graph.js', 'devicemap-wiring.js', 'devicemap-subdevices.js', 'devicemap-dataflow.js', 'devicemap-node-svg.js', 'devicemap-labels.js', 'devicemap-live.js'];

function routes(table) {
  return async url => {
    const key = Object.keys(table).find(prefix => String(url).endsWith(prefix));
    if (!key) return { ok: false, status: 404, json: async () => ({}) };
    return { ok: true, status: 200, json: async () => JSON.parse(JSON.stringify(table[key])) };
  };
}

// Builds the shared core with its own config, the way a card or the plant
// view does. The component is not wrapped in Alpine here.
function createLive(table, config) {
  const dom = new JSDOM('<!doctype html><html><body></body></html>', { runScripts: 'outside-only', pretendToBeVisual: true, url: 'http://localhost/' });
  dom.window.fetch = routes(table);
  installI18n(dom.window);
  const context = dom.getInternalVMContext();
  for (const name of files) vm.runInContext(fs.readFileSync(path.join(jsDir, name), 'utf8'), context);
  const component = dom.window.DeviceMapLive.create({ ...CONFIG, ...config });
  component.$refs = {};
  return { component, window: dom.window };
}

// Inactive by default, so no animation loop runs during the tests.
const CONFIG = {
  layers: () => ({ wiring: false, energy: true, balance: true, data: false }),
  roleEdges: () => false,
  automationLinks: () => undefined,
  edgeStyle: () => '',
  widthByPower: () => '',
  isActive: () => false,
  onNodeTap: () => {},
};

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
};

const FLOWS = {
  nodes: [{ virtual_id: 'rule:r1', kind: 'rule', label: 'R1' }],
  edges: [{ id: 'e1', cat: 'trigger', from: { device_id: 'pv' }, to: { virtual_id: 'rule:r1' } }],
  unresolved: [{ id: 'u1', target: { device_id: 'wb' }, direction: 'output' }],
};

const ids = component => component.elements().map(element => element.data.id);

test('layers come from the config', async () => {
  const { component } = createLive(TABLE, { layers: () => ({ wiring: false, energy: false, balance: false, data: false }) });
  await component.load();
  const elements = component.elements();
  assert.ok(!elements.some(element => element.classes && element.classes.includes('devicemap-flow')), 'no energy flow without the energy layer');
  assert.ok(!ids(component).includes('balance'), 'no balance node');
  assert.ok(!ids(component).some(id => id.startsWith('data-')), 'no data edge');
});

test('data layer loads flows and adds rule nodes, data edges and stubs', async () => {
  const calls = [];
  const { component, window } = createLive({ ...TABLE, '/api/v1/device/map/flows': FLOWS }, { layers: () => ({ wiring: false, energy: true, balance: false, data: true }) });
  window.fetch = async url => { calls.push(String(url)); return routes({ ...TABLE, '/api/v1/device/map/flows': FLOWS })(url); };
  await component.load();
  assert.ok(calls.some(url => url.endsWith('/api/v1/device/map/flows')), 'flows are fetched');
  const list = ids(component);
  assert.ok(list.includes('rule:r1'));
  assert.ok(list.includes('data-e1'));
  assert.ok(list.some(id => id.startsWith(window.DeviceMapDataflow.STUB_PREFIX)), 'a stub node');
});

test('without the data layer the flows are not fetched and nothing data related is drawn', async () => {
  const calls = [];
  const { component, window } = createLive({ ...TABLE, '/api/v1/device/map/flows': FLOWS }, { layers: () => ({ wiring: false, energy: true, balance: true, data: false }) });
  window.fetch = async url => { calls.push(String(url)); return routes({ ...TABLE, '/api/v1/device/map/flows': FLOWS })(url); };
  await component.load();
  assert.ok(!calls.some(url => url.endsWith('/api/v1/device/map/flows')));
  const list = ids(component);
  assert.ok(!list.includes('rule:r1'));
  assert.ok(!list.includes('data-e1'));
  assert.ok(!list.some(id => id.startsWith(window.DeviceMapDataflow.STUB_PREFIX)));
});

test('role edges need the balance or data layer', async () => {
  const off = createLive(TABLE, { roleEdges: () => true, layers: () => ({ wiring: false, energy: true, balance: false, data: false }) });
  await off.component.load();
  assert.ok(!ids(off.component).some(id => id.startsWith('data-role:')), 'energy alone shows no role edge');

  const on = createLive(TABLE, { roleEdges: () => true, layers: () => ({ wiring: false, energy: true, balance: true, data: false }) });
  await on.component.load();
  assert.ok(ids(on.component).includes('data-role:pv'), 'the balance layer shows the role edge');
});

test('role edges also show with the data layer on, not only with balance', async () => {
  const { component } = createLive(TABLE, { roleEdges: () => true, layers: () => ({ wiring: false, energy: true, balance: false, data: true }) });
  await component.load();
  assert.ok(ids(component).some(id => id.startsWith('data-role:')), 'the role edge ends at the balance node, which the data layer shows');
});

test('automation links follow the config', async () => {
  const map = { ...TABLE['/api/v1/device/map'], edges: [{ id: 'relation-1', parent_id: 'automation', child_id: 'pv', kind: 'via_device', created_at: '' }] };
  const table = { ...TABLE, '/api/v1/devices': [...DEVICES, { id: 'automation', name: 'Automation', entities: [] }], '/api/v1/device/map': map };
  const hidden = createLive(table, { automationLinks: () => false });
  await hidden.component.load();
  const touches = element => element.data.source === 'automation' || element.data.target === 'automation';
  assert.ok(!hidden.component.elements().some(touches), 'hidden when the config says so');

  const shown = createLive(table, { automationLinks: () => true });
  await shown.component.load();
  assert.ok(shown.component.elements().some(touches), 'shown when the config says so');
});

test('edge style and width fall back to the map view', async () => {
  const table = { ...TABLE, '/api/v1/device/map': { ...TABLE['/api/v1/device/map'], view: { edge_style: 'straight', width_by_power: true } } };
  const stored = createLive(table, { edgeStyle: () => '', widthByPower: () => '' });
  await stored.component.load();
  assert.equal(stored.component.view.edge_style, 'straight');
  assert.equal(stored.component.view.width_by_power, true);

  const forced = createLive(table, { edgeStyle: () => 'curved', widthByPower: () => 'off' });
  await forced.component.load();
  assert.equal(forced.component.view.edge_style, 'curved');
  assert.equal(forced.component.view.width_by_power, false);
});

test('an empty map shows the empty state and renders without a canvas', async () => {
  const { component, window } = createLive({ ...TABLE, '/api/v1/devices': [] });
  const own = window.DeviceMapModel.OWN_ENERGY_DEVICE_ID;
  const { component: ownOnly } = createLive({ ...TABLE, '/api/v1/devices': [{ id: own, name: 'Energy Node', entities: [] }] });
  await ownOnly.load();
  assert.equal(ownOnly.empty, true);
  assert.doesNotThrow(() => ownOnly.render());
  await component.load();
  assert.equal(component.empty, true);
});

test('the focus set of a device holds its trigger edge, so dimming leaves it', async () => {
  const { component, window } = createLive({ ...TABLE, '/api/v1/device/map/flows': FLOWS }, { layers: () => ({ wiring: false, energy: true, balance: false, data: true }) });
  window.fetch = routes({ ...TABLE, '/api/v1/device/map/flows': FLOWS });
  await component.load();
  const data = component.dataEdges();
  const related = window.DeviceMapDataflow.relatedFocus('pv', { wiringPairs: [], dataEdges: data, layers: component.view.layers });
  assert.ok(related.edges.has('e1'), 'the trigger edge belongs to the focus');
  assert.ok(related.nodes.has('rule:r1'));
  assert.doesNotThrow(() => component.setFocus('pv'));
  assert.equal(component.focusId, 'pv');
});

test('destroy clears the pending refresh, so no energy fetch follows', async () => {
  const energyCalls = [];
  const { component, window } = createLive(TABLE, { isActive: () => true });
  window.fetch = async url => { if (String(url).endsWith('/api/v1/energy')) energyCalls.push(String(url)); return routes(TABLE)(url); };
  await component.load();
  const loaded = energyCalls.length;
  const cleared = [];
  const realClear = window.clearTimeout;
  window.clearTimeout = id => { cleared.push(id); realClear(id); };
  component.onRegistryUpdated();
  const pendingTimer = component._timer;
  assert.ok(pendingTimer, 'the refresh window is armed');
  assert.equal(energyCalls.length, loaded + 1, 'the first update fetches energy at once');
  component.onRegistryUpdated();
  assert.equal(component._pending, true, 'a second update inside the window is pending');
  component.destroy();
  assert.ok(cleared.includes(pendingTimer), 'destroy clears the armed refresh timer');
  assert.equal(component._timer, null);
  assert.equal(component._pending, false, 'destroy drops the pending update');
  // Real timer: the refresh window is 1000 ms, wait past it.
  await new Promise(resolve => setTimeout(resolve, 1100));
  assert.equal(energyCalls.length, loaded + 1, 'the cleared timer does not fetch energy again');
});

test('returning to the overview refreshes energy, while inactive registry updates are skipped', async () => {
  const energyCalls = [];
  let active = false;
  const { component, window } = createLive(TABLE, { isActive: () => active });
  window.fetch = async url => { if (String(url).endsWith('/api/v1/energy')) energyCalls.push(String(url)); return routes(TABLE)(url); };
  await component.load();
  try {
    const loaded = energyCalls.length;
    window.dispatchEvent(new window.Event('registry-updated'));
    assert.equal(energyCalls.length, loaded, 'an inactive card skips the registry update');
    active = true;
    window.dispatchEvent(new window.Event('dashboard-panel-changed'));
    await new Promise(resolve => setTimeout(resolve, 20));
    assert.equal(energyCalls.length, loaded + 1, 'waking the active card fetches energy once');
  } finally {
    component.destroy();
  }
});
