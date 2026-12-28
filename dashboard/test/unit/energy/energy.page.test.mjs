// Regression tests for energy.page.js: the energy-roles panel now also
// loads/saves the balance Interpretation (Teil A of
// knowhow/dashboard/energie-interpretation.md) alongside the role
// assignments it already handled - a body that dropped "interpretation"
// used to reset it server-side, so save() must always send both.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';
import { JSDOM } from 'jsdom';
import { attachStores } from '../../helpers/notify-stores.mjs';
import { installI18n } from '../../helpers/i18n.mjs';
import { jsPath, webuiPath } from '../../helpers/paths.mjs';

const scriptSource = fs.readFileSync(
  jsPath('energy.page.js'),
  'utf8',
);
const pickerSource = fs.readFileSync(
  jsPath('device-picker.js'),
  'utf8',
);
const switchSource = fs.readFileSync(
  jsPath('devicemap-switch.js'),
  'utf8',
);
const modelSource = fs.readFileSync(
  jsPath('devicemap-model.js'),
  'utf8',
);
const chainSuggestSource = fs.readFileSync(
  jsPath('energy-chain-suggest.js'),
  'utf8',
);
const chainsSource = fs.readFileSync(
  jsPath('energy-chains.js'),
  'utf8',
);
const saveBarSource = fs.readFileSync(
  jsPath('save-bar.js'),
  'utf8',
);
const energyChangesSource = fs.readFileSync(
  jsPath('energy-changes.js'),
  'utf8',
);

function createEnergyPanel({ fetchImpl, basePath, url } = {}) {
  // A real origin gives jsdom a localStorage; the default about:blank has none.
  const dom = new JSDOM('<!doctype html><html><body></body></html>', { runScripts: 'outside-only', ...(url ? { url } : {}) });
  const context = dom.getInternalVMContext();
  const factories = {};
  dom.window.Alpine = { data: (name, fn) => { factories[name] = fn; } };
  dom.window.fetch = fetchImpl || (async () => { throw new Error('fetch should not be called'); });
  if (basePath !== undefined) dom.window.__DASHBOARD_BASE_PATH__ = basePath;
  installI18n(dom.window);
  vm.runInContext(pickerSource, context);
  vm.runInContext(switchSource, context);
  vm.runInContext(modelSource, context);
  vm.runInContext(chainsSource, context);
  vm.runInContext(chainSuggestSource, context);
  vm.runInContext(subDevicesSource, context);
  vm.runInContext(saveBarSource, context);
  vm.runInContext(energyChangesSource, context);
  vm.runInContext(scriptSource, context);
  const component = factories.energyRolesPanel();
  const stores = attachStores(component);
  // No real timers in the tests: the suggestion timer is stubbed, a test that
  // checks it replaces the stubs itself.
  component._setInterval = () => 0;
  component._clearInterval = () => {};
  component.$refs = {};
  return { component, window: dom.window, stores };
}

const jsonResponse = (body, ok = true) => ({ ok, status: ok ? 200 : 400, json: async () => body });

const devicesResponse = [{
  name: 'Wechselrichter',
  entities: [
    { unique_id: 'pv_power', name: 'PV Leistung', object_id: 'pv_power', unit_of_measurement: 'W' },
    { unique_id: 'socket_power', name: 'Steckdose', object_id: 'socket_power', unit_of_measurement: 'W' },
  ],
}];

const rolesResponse = {
  assignments: { pv_power: { role: 'pv', scale: 1, invert: false } },
  interpretation: {
    gap_mode: 'diagnostic', load_mode: 'measured', gap_tolerance_mode: 'percent',
    gap_tolerance_w: 25, gap_tolerance_percent: 3,
    surplus_threshold_w: 600, import_threshold_w: 1200,
    battery_reserve_percent: 10,
  },
};

const energyResponse = {
  entities: [{ entity_id: 'pv_power', role: { role: 'pv' } }],
  balance: { total: 4000 },
  unassigned: [{ device_id: 'inverter', entity_id: 'socket_power', name: 'Steckdose', value: 340, unit: 'W' }],
  unassigned_count: 1,
};

function stubFetch({ roles = rolesResponse } = {}) {
  return async (url) => {
    if (url === '/api/v1/devices') return jsonResponse(devicesResponse);
    if (url === '/api/v1/energy/roles') return jsonResponse(roles);
    if (url === '/api/v1/energy') return jsonResponse(energyResponse);
    throw new Error(`unexpected fetch ${url}`);
  };
}

test('entity label drops a redundant device-name prefix that the entity name repeats', async () => {
  const devices = [{
    name: 'Trucki T2MG',
    entities: [
      { unique_id: 'a', name: 'Trucki T2MG DC Power', object_id: 'dc_power', unit_of_measurement: 'W' },
      { unique_id: 'b', name: 'PV Leistung', object_id: 'pv', unit_of_measurement: 'W' },
      { unique_id: 'c', name: 'Trucki T2MG', object_id: 'self', unit_of_measurement: 'W' },
    ],
  }];
  const fetchImpl = async (url) => {
    if (url === '/api/v1/devices') return jsonResponse(devices);
    if (url === '/api/v1/energy/roles') return jsonResponse({ assignments: {}, interpretation: {} });
    if (url === '/api/v1/energy') return jsonResponse({ entities: [], balance: { total: 0 }, unassigned: [], unassigned_count: 0 });
    throw new Error(`unexpected fetch ${url}`);
  };
  const { component } = createEnergyPanel({ fetchImpl });
  await component.load();
  const labels = Object.fromEntries(component.entities.map(e => [e.id, e.label]));
  assert.equal(labels.a, 'Trucki T2MG / DC Power', 'wiederholter Gerätename wird aus dem Entitätstext entfernt');
  assert.equal(labels.b, 'Trucki T2MG / PV Leistung', 'ohne Präfix bleibt der Text unverändert');
  assert.equal(labels.c, 'Trucki T2MG', 'deckt der Entitätsname genau den Gerätenamen, bleibt nur der Gerätename');
});

test('the dashboard\'s own republished HA energy device is not offered as an assignable row', async () => {
  const devices = [
    {
      id: 'energy_node',
      name: 'Energy Node',
      entities: [
        { unique_id: 'energy_node_pv_power', name: 'PV-Leistung', object_id: 'pv_power', unit_of_measurement: 'W' },
        { unique_id: 'energy_node_grid_import', name: 'Netzbezug', object_id: 'grid_import', unit_of_measurement: 'W' },
      ],
    },
    {
      id: 'inverter',
      name: 'Wechselrichter',
      entities: [
        { unique_id: 'pv_power', name: 'PV Leistung', object_id: 'pv_power', unit_of_measurement: 'W' },
      ],
    },
  ];
  const fetchImpl = async (url) => {
    if (url === '/api/v1/devices') return jsonResponse(devices);
    if (url === '/api/v1/energy/roles') return jsonResponse({ assignments: {}, interpretation: {} });
    if (url === '/api/v1/energy') return jsonResponse({ entities: [], balance: { total: 0 }, unassigned: [], unassigned_count: 0 });
    throw new Error(`unexpected fetch ${url}`);
  };
  const { component } = createEnergyPanel({ fetchImpl });
  await component.load();
  assert.deepEqual(component.entities.map(e => e.id), ['pv_power'], 'nur die Fremd-Entität bleibt zuweisbar');
});

test('load() fetches devices/roles/energy and hydrates assignments, interpretation and unassigned', async () => {
  const { component } = createEnergyPanel({ fetchImpl: stubFetch() });
  await component.load();
  assert.equal(component.assignments.pv_power.role, 'pv');
  // JSON round-trip: component.interpretation was built inside the vm
  // context's realm, so a direct deepEqual against the outer-realm fixture
  // object below would spuriously fail on prototype identity, not content.
  assert.deepEqual(JSON.parse(JSON.stringify(component.interpretation)), rolesResponse.interpretation);
  assert.equal(component.unassignedCount, 1);
  assert.equal(component.unassigned[0].entity_id, 'socket_power');
  assert.equal(component.balanceTotal, 4000);
});

test('save() sends both assignments and interpretation together', async () => {
  let sentBody = null;
  const fetchImpl = async (url, options) => {
    if (url === '/api/v1/devices') return jsonResponse(devicesResponse);
    if (url === '/api/v1/energy/roles' && (!options || options.method === undefined)) return jsonResponse(rolesResponse);
    if (url === '/api/v1/energy') return jsonResponse(energyResponse);
    if (url === '/api/v1/energy/roles' && options && options.method === 'PUT') {
      sentBody = JSON.parse(options.body);
      return jsonResponse(rolesResponse);
    }
    throw new Error(`unexpected fetch ${url}`);
  };
  const { component, stores } = createEnergyPanel({ fetchImpl });
  await component.load();
  await component.save();
  assert.ok(sentBody.assignments);
  assert.ok(sentBody.interpretation);
  assert.equal(sentBody.interpretation.gap_mode, 'diagnostic');
  assert.equal(sentBody.interpretation.gap_tolerance_percent, 3);
  assert.equal(sentBody.interpretation.surplus_threshold_w, 600);
  assert.equal(sentBody.interpretation.import_threshold_w, 1200);
  assert.equal(stores.toasts.last(), 'Energie-Rollen und Interpretation gespeichert.');
});

test('showMeasuredWarning fires only when load_mode is measured without a "load" role assigned', async () => {
  const { component } = createEnergyPanel({ fetchImpl: stubFetch() });
  await component.load();
  assert.equal(component.interpretation.load_mode, 'measured');
  assert.equal(component.showMeasuredWarning, true);
  component.assignments.pv_power.role = 'load';
  assert.equal(component.showMeasuredWarning, false);
});

test('loadModeNote explains the calculation for calculated and for auto, the same text with or without a load role', async () => {
  const { component, window } = createEnergyPanel({ fetchImpl: stubFetch() });
  await component.load();
  const t = (key) => window.I18n.t(key);
  component.interpretation.load_mode = 'calculated';
  assert.match(component.loadModeNote, /PV \+ Netzbezug/);
  assert.equal(component.loadModeNote, t('energy.page.load_mode_note.calculated'));
  component.interpretation.load_mode = 'auto';
  assert.equal(component.loadModeNote, t('energy.page.load_mode_note.auto')); // no "load" role assigned in the fixture
  component.assignments.pv_power.role = 'load';
  assert.equal(component.loadModeNote, t('energy.page.load_mode_note.auto'));
});

test('toleranceWEquivalent converts a percent tolerance using the live balance total', async () => {
  const { component } = createEnergyPanel({ fetchImpl: stubFetch() });
  await component.load();
  // percent mode, 3% of 4000 W = 120 W
  assert.equal(component.toleranceWEquivalent, 120);
  component.interpretation.gap_tolerance_mode = 'absolute';
  component.interpretation.gap_tolerance_w = 25;
  assert.equal(component.toleranceWEquivalent, 25);
});

test('gapModeIncludesInLoad mirrors gap_mode for the Bilanzlücke toggle', async () => {
  const { component } = createEnergyPanel({ fetchImpl: stubFetch() });
  await component.load();
  assert.equal(component.interpretation.gap_mode, 'diagnostic');
  assert.equal(component.gapModeIncludesInLoad, false);
  component.gapModeIncludesInLoad = true;
  assert.equal(component.interpretation.gap_mode, 'unknown_consumer');
  component.gapModeIncludesInLoad = false;
  assert.equal(component.interpretation.gap_mode, 'diagnostic');
});

const batteryDevicesResponse = [{
  name: 'BMS',
  entities: [
    { unique_id: 'pv_power', name: 'PV Leistung', object_id: 'pv_power', unit_of_measurement: 'W' },
    { unique_id: 'bank_a_soc', name: 'Bank A Füllstand', object_id: 'bank_a_soc', unit_of_measurement: '%' },
  ],
}];

function stubBatteryFetch({ assignments = {}, withoutCapacity = 0 } = {}) {
  return async (url) => {
    if (url === '/api/v1/devices') return jsonResponse(batteryDevicesResponse);
    if (url === '/api/v1/energy/roles') return jsonResponse({ assignments, interpretation: {} });
    if (url === '/api/v1/energy') return jsonResponse({
      entities: [], balance: { total: 0 }, unassigned: [], unassigned_count: 0,
      battery_soc_without_capacity: withoutCapacity,
    });
    throw new Error(`unexpected fetch ${url}`);
  };
}

test('load() nimmt Prozent-Entitäten auf und hydratisiert capacity_kwh', async () => {
  const { component } = createEnergyPanel({
    fetchImpl: stubBatteryFetch({ assignments: { bank_a_soc: { role: 'battery_soc', capacity_kwh: 12.8 } } }),
  });
  await component.load();
  assert.equal(component.entities.length, 2, 'die %-Entität muss in der Liste stehen');
  assert.equal(component.assignments.bank_a_soc.role, 'battery_soc');
  assert.equal(component.assignments.bank_a_soc.capacity_kwh, 12.8);
});

test('roleOptionsFor bietet je Einheit nur die passenden Rollen an', async () => {
  const { component } = createEnergyPanel({ fetchImpl: stubBatteryFetch() });
  await component.load();
  // Array.from with the outer Array constructor sidesteps the same
  // cross-realm identity issue as the JSON round-trip above.
  const socValues = Array.from(component.roleOptionsFor('%'), o => o.value);
  const powerValues = Array.from(component.roleOptionsFor('W'), o => o.value);
  assert.deepEqual(socValues, ['battery_soc']);
  assert.ok(powerValues.includes('pv') && powerValues.includes('heat_pump'));
  assert.ok(!powerValues.includes('battery_soc'), 'die SoC-Rolle darf in W-Zeilen nicht auftauchen');
});

test('save() schickt capacity_kwh für SoC-Zeilen und scale/invert für Leistungszeilen', async () => {
  let sentBody = null;
  const base = stubBatteryFetch({ assignments: { bank_a_soc: { role: 'battery_soc', capacity_kwh: 12.8 } } });
  const { component } = createEnergyPanel({
    fetchImpl: async (url, options) => {
      if (options && options.method === 'PUT') {
        sentBody = JSON.parse(options.body);
        return jsonResponse({});
      }
      return base(url);
    },
  });
  await component.load();
  component.assignments.pv_power.role = 'pv';
  component.assignments.pv_power.scale = 2;
  await component.save();

  assert.deepEqual(sentBody.assignments.bank_a_soc, { role: 'battery_soc', capacity_kwh: 12.8 });
  assert.deepEqual(sentBody.assignments.pv_power, { role: 'pv', scale: 2, invert: false });
});

test('save() sendet eine explizit auf "Keine Rolle" gesetzte Zuweisung statt sie wegzufiltern', async () => {
  // Regression: eine Entity, die der Backend-Heuristik zufolge (z.B. ein
  // ApSystems-Wechselrichter mit "pv" im Namen) bereits als "pv" aufgeloest
  // ist, wird im Formular auf "Keine Rolle" gestellt. Ohne diese Zuweisung
  // im PUT-Body faellt der Server beim naechsten Laden zurueck auf
  // inferRole() und weist wieder "pv" zu - see energy.go inferRole().
  let sentBody = null;
  const { component } = createEnergyPanel({
    fetchImpl: async (url, options) => {
      if (options && options.method === 'PUT') {
        sentBody = JSON.parse(options.body);
        return jsonResponse({});
      }
      return stubFetch()(url, options);
    },
  });
  await component.load();
  assert.equal(component.assignments.pv_power.role, 'pv');
  component.assignments.pv_power.role = '';
  await component.save();

  assert.ok(
    Object.prototype.hasOwnProperty.call(sentBody.assignments, 'pv_power'),
    'eine explizit geleerte Rolle muss als Override gespeichert werden, sonst greift wieder die Heuristik',
  );
  assert.equal(sentBody.assignments.pv_power.role, '');
});

test('showSocCapacityWarning folgt battery_soc_without_capacity aus dem Snapshot', async () => {
  const { component } = createEnergyPanel({ fetchImpl: stubBatteryFetch({ withoutCapacity: 2 }) });
  await component.load();
  assert.equal(component.socWithoutCapacity, 2);
  assert.equal(component.showSocCapacityWarning, true);

  const { component: quiet } = createEnergyPanel({ fetchImpl: stubBatteryFetch({ withoutCapacity: 0 }) });
  await quiet.load();
  assert.equal(quiet.showSocCapacityWarning, false);
});

test('payload trägt die Batterie-Reserve mit', () => {
  const { component } = createEnergyPanel();
  component.interpretation.battery_reserve_percent = 15;
  assert.equal(component.payload().interpretation.battery_reserve_percent, 15);
});

// 0 ist das Abschalten und muss als 0 im Payload landen - nicht als
// fehlendes Feld, sonst setzt der Server die Vorgabe zurueck.
test('payload schickt eine abgeschaltete Reserve als ausdrückliche 0', () => {
  const { component } = createEnergyPanel();
  component.interpretation.battery_reserve_percent = 0;
  assert.equal(component.payload().interpretation.battery_reserve_percent, 0);
  assert.ok('battery_reserve_percent' in component.payload().interpretation);
});

test('save sends the CSRF token from the session and the page is read only without edit_energy', async () => {
  const calls = [];
  const fetchImpl = async (url, options = {}) => {
    calls.push({url, options});
    if (url.endsWith('/api/v1/auth/session')) return jsonResponse({csrf_token: 'tok', edit_energy: true});
    if (url.endsWith('/api/v1/devices')) return jsonResponse(devicesResponse);
    if (url.endsWith('/api/v1/energy/roles')) return jsonResponse(rolesResponse);
    if (url.endsWith('/api/v1/energy')) return jsonResponse(energyResponse);
    throw new Error(`unexpected ${url}`);
  };
  const {component} = createEnergyPanel({fetchImpl});
  await component.load();
  assert.equal(component.canEdit, true);
  await component.save();
  const put = calls.find(call => call.options.method === 'PUT');
  assert.equal(put.options.headers['X-CSRF-Token'], 'tok');

  const readOnly = createEnergyPanel({fetchImpl: async url => (url.endsWith('/api/v1/auth/session')
    ? jsonResponse({csrf_token: 'tok', edit_energy: false}) : fetchImpl(url))});
  await readOnly.component.load();
  assert.equal(readOnly.component.canEdit, false);
});

test('without a session API the page stays editable', async () => {
  const fetchImpl = async url => {
    if (url.endsWith('/api/v1/auth/session')) return jsonResponse({}, false);
    if (url.endsWith('/api/v1/devices')) return jsonResponse(devicesResponse);
    if (url.endsWith('/api/v1/energy/roles')) return jsonResponse(rolesResponse);
    return jsonResponse(energyResponse);
  };
  const {component} = createEnergyPanel({fetchImpl});
  await component.load();
  assert.equal(component.canEdit, true);
  assert.equal(component.csrfToken, '');
});

test('energy-roles-changed reloads the page and focusRows flashes and unhides rows', async (t) => {
  t.mock.timers.enable({apis: ['setTimeout']});
  let loads = 0;
  const fetchImpl = async url => {
    if (url.endsWith('/api/v1/devices')) loads += 1;
    if (url.endsWith('/api/v1/auth/session')) return jsonResponse({edit_energy: true});
    if (url.endsWith('/api/v1/devices')) return jsonResponse(devicesResponse);
    if (url.endsWith('/api/v1/energy/roles')) return jsonResponse(rolesResponse);
    return jsonResponse(energyResponse);
  };
  const {component, window} = createEnergyPanel({fetchImpl});
  component.$nextTick = fn => fn();
  component.init();
  await component.load();
  window.dispatchEvent(new window.CustomEvent('energy-roles-changed'));
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(loads, 2);
  component.hiddenIds = {socket_power: true};
  component.focusRows(['socket_power']);
  assert.equal(component.hiddenExpanded, true);
  assert.equal(component.flash.socket_power, true);
  component._setTimeout = (fn, ms) => setTimeout(fn, ms);
  component.focusRows(['socket_power']);
  t.mock.timers.tick(1600);
  assert.equal(component.flash.socket_power, undefined);
});

// Hidden rows: the set lives in energy.json, shared by every browser.
function hiddenFetch({ roles = rolesResponse, edit = true, patchOk = true, calls = [] } = {}) {
  return async (url, options = {}) => {
    calls.push({ url, options });
    if (url.endsWith('/api/v1/auth/session')) return jsonResponse({ edit_energy: edit, csrf_token: 't' });
    if (url.endsWith('/api/v1/devices')) return jsonResponse(devicesResponse);
    if (url.endsWith('/api/v1/energy/roles') && options.method === 'PATCH') {
      return jsonResponse(patchOk ? {} : { message: 'forbidden' }, patchOk);
    }
    if (url.endsWith('/api/v1/energy/roles')) return jsonResponse(roles);
    return jsonResponse(energyResponse);
  };
}

test('load() takes the hidden ids from energy.json', async () => {
  const { component } = createEnergyPanel({ fetchImpl: hiddenFetch({ roles: { ...rolesResponse, hidden: ['socket_power'] } }) });
  await component.load();
  assert.equal(component.isHidden('socket_power'), true);
  assert.deepEqual(component.hiddenEntities.map(entity => entity.id), ['socket_power']);
});

test('a row with a role is never hidden and offers no hide button', async () => {
  const { component } = createEnergyPanel({ fetchImpl: hiddenFetch() });
  await component.load();
  component.hiddenIds = { pv_power: true };
  assert.equal(component.isHidden('pv_power'), false);
  assert.equal(component.canHide('pv_power'), false);
  assert.equal(component.canHide('socket_power'), true);
});

test('toggleHidden saves through PATCH and tells the other pages', async () => {
  const calls = [];
  const { component, window } = createEnergyPanel({ fetchImpl: hiddenFetch({ calls }) });
  let changed = 0;
  window.addEventListener('energy-roles-changed', () => { changed += 1; });
  await component.load();
  await component.toggleHidden('socket_power');
  const [first] = calls.filter(call => call.options.method === 'PATCH');
  assert.equal(first.url, '/api/v1/energy/roles');
  assert.deepEqual(JSON.parse(first.options.body), { hidden: { socket_power: true } });
  assert.equal(first.options.headers['X-CSRF-Token'], 't');
  assert.equal(component.isHidden('socket_power'), true);
  assert.equal(changed, 1);
  await component.toggleHidden('socket_power');
  const patches = calls.filter(call => call.options.method === 'PATCH');
  assert.deepEqual(JSON.parse(patches[1].options.body), { hidden: { socket_power: false } });
  assert.equal(component.isHidden('socket_power'), false);
});

test('toggleHidden reverts and shows a toast when the server refuses', async () => {
  const { component, stores } = createEnergyPanel({ fetchImpl: hiddenFetch({ patchOk: false }) });
  await component.load();
  await component.toggleHidden('socket_power');
  assert.equal(component.isHidden('socket_power'), false);
  assert.equal(stores.toasts.criticals.length, 1);
});

test('load() moves legacy localStorage ids to energy.json once and drops assigned ones', async () => {
  const calls = [];
  const { component, window } = createEnergyPanel({ fetchImpl: hiddenFetch({ calls }), url: 'http://localhost/' });
  window.localStorage.setItem('energy-roles-hidden-ids', JSON.stringify({ socket_power: true, pv_power: true }));
  await component.load();
  const patches = calls.filter(call => call.options.method === 'PATCH');
  assert.equal(patches.length, 1);
  assert.deepEqual(JSON.parse(patches[0].options.body), { hidden: { socket_power: true } });
  assert.equal(window.localStorage.getItem('energy-roles-hidden-ids'), null);
  assert.equal(component.isHidden('socket_power'), true);
  assert.equal(component.isHidden('pv_power'), false);
});

test('without edit rights the legacy list is ignored, neither sent nor deleted', async () => {
  const calls = [];
  const { component, window } = createEnergyPanel({ fetchImpl: hiddenFetch({ calls, edit: false }), url: 'http://localhost/' });
  window.localStorage.setItem('energy-roles-hidden-ids', JSON.stringify({ socket_power: true }));
  await component.load();
  assert.equal(calls.some(call => call.options.method === 'PATCH'), false);
  assert.notEqual(window.localStorage.getItem('energy-roles-hidden-ids'), null);
  assert.equal(component.isHidden('socket_power'), false);
  assert.equal(component.canHide('socket_power'), false);
});

test('load() sends an unhide for a server id that now carries a role', async () => {
  const calls = [];
  const { component } = createEnergyPanel({ fetchImpl: hiddenFetch({ calls, roles: { ...rolesResponse, hidden: ['pv_power'] } }) });
  await component.load();
  const [patch] = calls.filter(call => call.options.method === 'PATCH');
  assert.deepEqual(JSON.parse(patch.options.body), { hidden: { pv_power: false } });
  assert.equal(component.isHidden('pv_power'), false);
});

test('the page loads categories and groups, offers custom roles and saves both', async () => {
  const calls = [];
  const devices = [{...devicesResponse[0], id: 'inverter'}];
  const roles = {...rolesResponse,
    categories: {werkstatt: {label: 'Werkstatt', base: 'consumer', color: 'cat_1', icon: 'mdi:home'}},
    groups: {garage: {label: 'Garage', members: {devices: ['inverter'], groups: []}}}};
  const fetchImpl = async (url, options = {}) => {
    calls.push({url, options});
    if (url.endsWith('/api/v1/auth/session')) return jsonResponse({edit_energy: true, csrf_token: 't'});
    if (url.endsWith('/api/v1/device/icons')) return jsonResponse([{name: 'mdi:home', labelKey: 'device_icon.home'}]);
    if (url.endsWith('/api/v1/devices')) return jsonResponse(devices);
    if (url.endsWith('/api/v1/energy/roles')) return jsonResponse(roles);
    return jsonResponse(energyResponse);
  };
  const {component} = createEnergyPanel({fetchImpl});
  await component.load();
  assert.deepEqual(JSON.parse(JSON.stringify(component.customRoleOptions().map(option => option.value))), ['custom:werkstatt']);
  component.addGroup();
  const newId = Object.keys(component.groups).find(id => id !== 'garage');
  component.groups[newId].label = 'Werkstatt Nord';
  await component.save();
  const body = JSON.parse(calls.find(call => call.options.method === 'PUT').options.body);
  assert.ok(body.categories.werkstatt);
  assert.ok(body.groups.garage);
  assert.equal(Object.keys(body.groups).length, 2);
});

test('saving after removing a used category shows the server error', async () => {
  const fetchImpl = async (url, options = {}) => {
    if (options.method === 'PUT') return jsonResponse({code: 'energy_roles_rejected', message: 'x', message_key: 'error.energy_roles_rejected.category_unknown', params: {category: 'werkstatt'}}, false);
    if (url.endsWith('/api/v1/auth/session')) return jsonResponse({edit_energy: true});
    if (url.endsWith('/api/v1/device/icons')) return jsonResponse([]);
    if (url.endsWith('/api/v1/devices')) return jsonResponse(devicesResponse);
    if (url.endsWith('/api/v1/energy/roles')) return jsonResponse({...rolesResponse, categories: {werkstatt: {label: 'Werkstatt', base: 'consumer', color: 'cat_1', icon: 'mdi:home'}}});
    return jsonResponse(energyResponse);
  };
  const {component, stores} = createEnergyPanel({fetchImpl});
  await component.load();
  component.removeCategory('werkstatt');
  await component.save();
  assert.equal(stores.toasts.criticals.length, 1);
});

const categoryRemovalFetch = referencesResponse => async (url, options = {}) => {
  if (url.includes('/api/v1/energy/category-references')) return referencesResponse(url);
  if (url.endsWith('/api/v1/auth/session')) return jsonResponse({edit_energy: true});
  if (url.endsWith('/api/v1/device/icons')) return jsonResponse([]);
  if (url.endsWith('/api/v1/devices')) return jsonResponse(devicesResponse);
  if (url.endsWith('/api/v1/energy/roles')) return jsonResponse({...rolesResponse, categories: {werkstatt: {label: 'Werkstatt', base: 'consumer', color: 'cat_1', icon: 'mdi:home'}}});
  return jsonResponse(energyResponse);
};

test('removing a category lists the automations that use it before it is removed', async () => {
  const urls = [];
  const fetchImpl = categoryRemovalFetch(url => {
    urls.push(url);
    return jsonResponse({rules: [{id: 'r1', name: 'Sauna on'}]});
  });
  const {component} = createEnergyPanel({fetchImpl});
  component.$refs = {};
  await component.load();
  await component.askRemoveCategory('werkstatt');
  assert.deepEqual(urls, ['/api/v1/energy/category-references?id=werkstatt']);
  assert.equal(component.categoryRemoval.loading, false);
  assert.deepEqual(JSON.parse(JSON.stringify(component.categoryRemoval.rules)), [{id: 'r1', name: 'Sauna on'}]);
  assert.ok(component.categories.werkstatt, 'category stays until confirmed');
  component.confirmRemoveCategory();
  assert.equal(component.categories.werkstatt, undefined);
  assert.equal(component.categoryRemoval, null);
});

test('a failing category reference check shows an error and still allows removal', async () => {
  const fetchImpl = categoryRemovalFetch(() => jsonResponse({}, false));
  const {component} = createEnergyPanel({fetchImpl});
  component.$refs = {};
  await component.load();
  await component.askRemoveCategory('werkstatt');
  assert.equal(component.categoryRemoval.error, true);
  assert.equal(component.categoryRemoval.loading, false);
  component.confirmRemoveCategory();
  assert.equal(component.categories.werkstatt, undefined);
});

test('opening a rule from the removal dialog focuses it in the automations panel', async () => {
  const {component, window} = createEnergyPanel({fetchImpl: categoryRemovalFetch(() => jsonResponse({rules: []}))});
  component.$refs = {};
  const events = [];
  window.addEventListener('dashboard-open-panel', event => events.push(JSON.parse(JSON.stringify(event.detail))));
  await component.load();
  await component.askRemoveCategory('werkstatt');
  component.openRemovalRule('r1');
  assert.deepEqual(events, [{panel: 'automations-panel', automationFocus: 'r1'}]);
  assert.equal(component.categoryRemoval, null);
});

test('clicking a role row asks the plant view to highlight its device', async () => {
  const { component, window } = createEnergyPanel({ fetchImpl: stubFetch() });
  const seen = [];
  window.addEventListener('energy-plant-focus', event => seen.push(event.detail.entityId));
  component.onRowClick('pv_power');
  assert.deepEqual(seen, ['pv_power']);
});

test('energy-focus-group flashes the group card', async () => {
  const { component, window } = createEnergyPanel({ fetchImpl: stubFetch() });
  component.init();
  component._setTimeout = () => null;
  window.CSS = { escape: value => value };
  window.dispatchEvent(new window.CustomEvent('energy-focus-group', { detail: { id: 'uv' } }));
  assert.equal(component.flashGroup, 'uv');
});

test('group members are listed as chips, groups with a group: id', () => {
  const { component } = createEnergyPanel();
  component.devicesList = [{ id: 'wb', name: 'Wallbox', manufacturer: '', icon: '' }];
  component.groups = {
    garage: { label: 'Garage', members: { devices: ['wb'], groups: ['keller'] } },
    keller: { label: 'Keller', members: { devices: [], groups: [] } },
  };
  assert.deepEqual(JSON.parse(JSON.stringify(component.groupMembers('garage'))), [
    { id: 'group:keller', kind: 'group', name: 'Keller' },
    { id: 'wb', kind: 'device', name: 'Wallbox' },
  ]);
  component.removeGroupMember('garage', 'group:keller');
  component.removeGroupMember('garage', 'wb');
  assert.deepEqual(JSON.parse(JSON.stringify(component.groups.garage.members)), { devices: [], groups: [] });
});

test('members picked for a group leave the group they were in before', async () => {
  const { component } = createEnergyPanel();
  component.devicesList = [
    { id: 'wb', name: 'Wallbox', manufacturer: 'Shelly', icon: '' },
    { id: 'saw', name: 'Kreissäge', manufacturer: 'Shelly', icon: '' },
  ];
  component.groups = {
    garage: { label: 'Garage', members: { devices: [], groups: [] } },
    keller: { label: 'Keller', members: { devices: ['saw'], groups: [] } },
  };
  const pending = component.addGroupMembers('garage');
  const offered = component.picker.items;
  assert.equal(offered.find(item => item.id === 'saw').memberOf, 'Keller');
  assert.ok(offered.some(item => item.id === 'group:keller'));
  assert.ok(!offered.some(item => item.id === 'group:garage'));
  component.togglePick('saw');
  component.togglePick('group:keller');
  component.closePicker(true);
  await pending;
  assert.deepEqual(JSON.parse(JSON.stringify(component.groups.garage.members)), { devices: ['saw'], groups: ['keller'] });
  assert.deepEqual(JSON.parse(JSON.stringify(component.groups.keller.members.devices)), []);
});

test('the settings accordion keeps exactly one section open', () => {
  const { component } = createEnergyPanel();
  component.$nextTick = fn => fn();
  assert.equal(component.openSection, 'roles', 'roles are open by default');
  component.toggleSection('groups');
  assert.equal(component.isSectionOpen('groups'), true);
  assert.equal(component.isSectionOpen('roles'), false);
  component.toggleSection('groups');
  assert.equal(component.openSection, '', 'a second click closes the open section');
});

test('focusing a group or rows opens the matching section', () => {
  const { component } = createEnergyPanel();
  component.$nextTick = () => {};
  component._setTimeout = () => 0;
  component.toggleSection('interpretation');
  component.focusGroup('garage');
  assert.equal(component.openSection, 'groups');
  component.focusRows(['pv_power']);
  assert.equal(component.openSection, 'roles');
});

test('the switch "count as a whole" picks the first consumer category and clears the role when off', () => {
  const { component } = createEnergyPanel();
  component.categories = {
    werkstatt: { label: 'Werkstatt', base: 'consumer', color: 'cat_2', icon: '' },
    dach: { label: 'Dach', base: 'producer', color: 'cat_1', icon: '' },
  };
  component.groups = { garage: { label: 'Garage', members: { devices: [], groups: [] } } };
  assert.equal(component.groupCountsWhole('garage'), false);
  assert.deepEqual(JSON.parse(JSON.stringify(component.groupRoleOptions().map(option => option.value))), ['custom:werkstatt']);
  component.setGroupWhole('garage', true);
  assert.equal(component.groups.garage.role, 'custom:werkstatt');
  component.setGroupWhole('garage', false);
  assert.equal(component.groups.garage.role, '');
  assert.equal(component.groupCountsWhole('garage'), false);
});

test('without a consumer category the switch stays on and waits for one', () => {
  const { component } = createEnergyPanel();
  component.groups = { garage: { label: 'Garage', members: { devices: [], groups: [] } } };
  component.setGroupWhole('garage', true);
  assert.equal(component.groups.garage.role || '', '');
  assert.equal(component.groupCountsWhole('garage'), true);
});

test('a new category from a group card becomes its role and opens the categories', () => {
  const { component } = createEnergyPanel();
  component.$nextTick = () => {};
  component.groups = { garage: { label: 'Garage', members: { devices: [], groups: [] } } };
  component.addCategoryForGroup('garage');
  const [id] = Object.keys(component.categories);
  assert.equal(component.categories[id].base, 'consumer');
  assert.equal(component.groups.garage.role, `custom:${id}`);
  assert.equal(component.openSection, 'categories');
});

test('save() tells the device map and the plant view, the page skips its own event', async () => {
  let loads = 0;
  const fetchImpl = async (url, options) => {
    if (url.endsWith('/api/v1/auth/session')) return jsonResponse({edit_energy: true});
    if (url === '/api/v1/devices') { loads += 1; return jsonResponse(devicesResponse); }
    if (url === '/api/v1/energy/roles') return jsonResponse(rolesResponse);
    return jsonResponse(energyResponse);
  };
  const {component, window} = createEnergyPanel({fetchImpl});
  const seen = [];
  window.addEventListener('energy-roles-changed', event => seen.push(event.detail && event.detail.source));
  component.init();
  await component.load();
  loads = 0;
  await component.save();
  await new Promise(resolve => setImmediate(resolve));
  assert.deepEqual(seen, ['energy-page']);
  assert.equal(loads, 0, 'no reload after its own save');
});

test('die Statuszeile nennt Quelle, Rueckfall und Zaehlerabweichung', () => {
  const { component, window } = createEnergyPanel();
  const t = (key, params) => window.I18n.t(key, params);
  component.liveBalance = {load_source: 'calculated', load_fallback: '', meter_check: 'deviates', meter_deviation: -212.4};
  assert.equal(component.loadStatus, `${t('energy.page.load_status.calculated')} ${t('energy.page.load_status.meter_deviates', {deviation: '212 W'})}`);
  component.liveBalance = {load_source: 'measured', load_fallback: 'no_grid', meter_check: ''};
  assert.equal(component.loadStatus, t('energy.page.load_status.fallback_no_grid'));
  component.liveBalance = {load_source: 'missing', load_fallback: '', meter_check: ''};
  assert.equal(component.loadStatus, t('energy.page.load_status.missing'));
  component.liveBalance = {load_source: 'calculated', load_fallback: '', meter_check: 'ok', meter_deviation: 4};
  assert.equal(component.loadStatus, `${t('energy.page.load_status.calculated')} ${t('energy.page.load_status.meter_ok')}`);
  component.liveBalance = null;
  assert.equal(component.loadStatus, '');
});

test('das Template bietet nur noch Automatisch, Berechnet und Gemessen an', () => {
  const html = fs.readFileSync(webuiPath('templates', 'energy.html'), 'utf8');
  const modes = [...html.matchAll(/name="load-mode" value="([a-z]+)"/g)].map(m => m[1]);
  assert.deepEqual(modes, ['auto', 'calculated', 'measured']);
  assert.match(html, /x-text="loadStatus"/);
});

// Switch rows of the energy configuration (task 8 of the switch role plan).
const plain = value => JSON.parse(JSON.stringify(value));

const plugDevices = [{
  id: 'plug',
  name: 'Plug',
  entities: [{ unique_id: 'plug_power', name: 'Leistung', object_id: 'power', unit_of_measurement: 'W' }],
}];
const plugSwitches = [{ device_id: 'plug', entity_id: 's', name: 'Plug Steckdose', state: 'on' }];

const multiDevices = [{
  id: 'pm',
  name: 'Mehrfachsteckdose',
  entities: [{ unique_id: 'pm_power', name: 'Leistung', object_id: 'power', unit_of_measurement: 'W' }],
}];
const multiSwitches = [
  { device_id: 'pm', entity_id: 's1', name: 'Mehrfach Kanal 1', state: 'off' },
  { device_id: 'pm', entity_id: 's2', name: 'Mehrfach Kanal 2', state: 'off' },
];

const emptyRoles = { assignments: {}, interpretation: {} };

function switchFetch({ devices, switches = [], roles = emptyRoles, onPut } = {}) {
  return async (url, options) => {
    if (url === '/api/v1/devices') return jsonResponse(devices);
    if (url === '/api/v1/devices/switches') return jsonResponse(switches);
    if (url === '/api/v1/energy/roles' && options && options.method === 'PUT') {
      if (onPut) onPut(JSON.parse(options.body));
      return jsonResponse(roles);
    }
    if (url === '/api/v1/energy/roles') return jsonResponse(roles);
    if (url === '/api/v1/energy') return jsonResponse(energyResponse);
    throw new Error(`unexpected fetch ${url}`);
  };
}

test('switches appear as their own role group with the detected role', async () => {
  const { component } = createEnergyPanel({ fetchImpl: switchFetch({ devices: plugDevices, switches: plugSwitches }) });
  await component.load();
  assert.deepEqual(component.visibleSwitchEntities.map(entity => entity.id), ['s']);
  assert.equal(component.visibleSwitchEntities[0].unit, 'switch');
  assert.equal(component.visibleSwitchEntities[0].label, 'Plug / Steckdose');
  assert.equal(component.assignments.s.role, 'switch');
  assert.equal(component.assignments.s.channel, 1);
  assert.ok(!component.visibleEnergyEntities.some(entity => entity.id === 's'), 'a switch is not an energy value row');
  assert.deepEqual(plain(component.roleOptionsFor('switch')), [{ value: 'switch', label: 'Schaltet' }]);
});

test('saving without touching a detected switch writes nothing for it', async () => {
  let sent = null;
  const { component } = createEnergyPanel({
    fetchImpl: switchFetch({ devices: plugDevices, switches: plugSwitches, onPut: body => { sent = body; } }),
  });
  await component.load();
  assert.equal(component.assignments.s.role, 'switch', 'the switch is detected, so it is shown as a switch');
  await component.save();
  assert.equal(Object.prototype.hasOwnProperty.call(sent.assignments, 's'), false, 'the detected switch stays out of the PUT body');
});

test('saving a changed switch writes the role and the channel above 1', async () => {
  const { component } = createEnergyPanel({ fetchImpl: switchFetch({ devices: multiDevices, switches: multiSwitches }) });
  await component.load();
  component.assignments.s2.role = 'switch';
  component.assignments.s2.channel = 2;
  const { assignments } = component.payload();
  assert.deepEqual(plain(assignments.s2), { role: 'switch', channel: 2 });
  assert.equal(Object.prototype.hasOwnProperty.call(assignments, 's1'), false);
});

test('a switch set back from the detected role to no role is written as an explicit no role', async () => {
  const { component } = createEnergyPanel({ fetchImpl: switchFetch({ devices: plugDevices, switches: plugSwitches }) });
  await component.load();
  component.assignments.s.role = '';
  assert.deepEqual(plain(component.payload().assignments.s), { role: '' });
});

test('a saved switch role is written back unchanged', async () => {
  const roles = { assignments: { s: { role: 'switch' } }, interpretation: {} };
  const { component } = createEnergyPanel({ fetchImpl: switchFetch({ devices: plugDevices, switches: plugSwitches, roles }) });
  await component.load();
  assert.deepEqual(plain(component.payload().assignments.s), { role: 'switch' });
});

test('a saved explicit no role for a switch is kept on every save', async () => {
  const roles = { assignments: { s: { role: '' } }, interpretation: {} };
  const { component } = createEnergyPanel({ fetchImpl: switchFetch({ devices: plugDevices, switches: plugSwitches, roles }) });
  await component.load();
  assert.deepEqual(plain(component.payload().assignments.s), { role: '' });
});

test('the channel field shows only for a device with two switches', async () => {
  const { component } = createEnergyPanel({ fetchImpl: switchFetch({ devices: multiDevices, switches: multiSwitches }) });
  await component.load();
  assert.equal(component.switchChannelCount('s1'), 2);
  assert.equal(component.switchChannelCount('s2'), 2);
  const single = createEnergyPanel({ fetchImpl: switchFetch({ devices: plugDevices, switches: plugSwitches }) });
  await single.component.load();
  assert.equal(single.component.switchChannelCount('s'), 1);
});

test('after a save the next payload is judged against the saved state', async () => {
  let sent = null;
  const { component } = createEnergyPanel({
    fetchImpl: switchFetch({ devices: multiDevices, switches: multiSwitches, onPut: body => { sent = body; } }),
  });
  await component.load();
  component.assignments.s2.role = 'switch';
  component.assignments.s2.channel = 2;
  await component.save();
  assert.deepEqual(plain(sent.assignments.s2), { role: 'switch', channel: 2 });
  component.assignments.s2.role = '';
  assert.deepEqual(plain(component.payload().assignments.s2), { role: '' }, 'the saved switch is cleared, not dropped');
});

test('the energy template offers the switch group and a channel field for multi-switch devices', () => {
  const html = fs.readFileSync(webuiPath('templates', 'energy.html'), 'utf8');
  assert.match(html, /energy\.roles\.section\.switch_values/);
  assert.match(html, /visibleSwitchEntities/);
  assert.match(html, /type="number" min="1" max="16"/);
  assert.match(html, /\{\{t "energy\.page\.channel"\}\}/);
  assert.match(html, /isSwitchRow\(entity\.id\)/);
});

test('a saved switch role without a loaded switch row is written back unchanged', async () => {
  let sent = null;
  const roles = { assignments: { gone: { role: 'switch', channel: 2 } }, interpretation: {} };
  const { component } = createEnergyPanel({
    fetchImpl: switchFetch({ devices: plugDevices, switches: [], roles, onPut: body => { sent = body; } }),
  });
  await component.load();
  await component.save();
  assert.deepEqual(plain(sent.assignments.gone), { role: 'switch', channel: 2 });
});

// Sub-devices: a power row takes the label of its sub-device from the device map.
const subDevicesSource = fs.readFileSync(
  jsPath('devicemap-subdevices.js'),
  'utf8',
);
const subDeviceMap = {
  sub_devices: [{ id: 'sub:wm', label: 'Waschmaschine', device_id: 'wechselrichter', entity_id: 'socket_power' }],
};
const labelOfRow = (component, id) => component.entities.find(entity => entity.id === id).label;

test('power row is labelled after its sub-device', async () => {
  const fetchImpl = async (url) => {
    if (url === '/api/v1/device/map') return jsonResponse(subDeviceMap);
    if (url === '/api/v1/devices') return jsonResponse(devicesResponse);
    if (url === '/api/v1/energy/roles') return jsonResponse(rolesResponse);
    if (url === '/api/v1/energy') return jsonResponse(energyResponse);
    throw new Error(`unexpected fetch ${url}`);
  };
  const { component } = createEnergyPanel({ fetchImpl });
  await component.load();
  assert.equal(labelOfRow(component, 'socket_power'), 'Wechselrichter · Waschmaschine');
  assert.equal(labelOfRow(component, 'pv_power'), 'Wechselrichter / PV Leistung', 'ohne Untergerät bleibt die alte Beschriftung');
});

test('row label falls back without the device map', async () => {
  const fetchImpl = async (url) => {
    if (url === '/api/v1/device/map') throw new Error('map down');
    if (url === '/api/v1/devices') return jsonResponse(devicesResponse);
    if (url === '/api/v1/energy/roles') return jsonResponse(rolesResponse);
    if (url === '/api/v1/energy') return jsonResponse(energyResponse);
    throw new Error(`unexpected fetch ${url}`);
  };
  const { component } = createEnergyPanel({ fetchImpl });
  await component.load();
  assert.equal(labelOfRow(component, 'socket_power'), 'Wechselrichter / Steckdose');
  assert.equal(component.loading, false);
});

test('device-map-changed reloads the device map and relabels the row', async () => {
  let map = { sub_devices: [] };
  const fetchImpl = async (url) => {
    if (url.endsWith('/api/v1/auth/session')) return jsonResponse({ edit_energy: true });
    if (url === '/api/v1/device/map') return jsonResponse(map);
    if (url === '/api/v1/devices') return jsonResponse(devicesResponse);
    if (url === '/api/v1/energy/roles') return jsonResponse(rolesResponse);
    if (url === '/api/v1/energy') return jsonResponse(energyResponse);
    throw new Error(`unexpected fetch ${url}`);
  };
  const { component, window } = createEnergyPanel({ fetchImpl });
  component.init();
  await component.load();
  assert.equal(labelOfRow(component, 'socket_power'), 'Wechselrichter / Steckdose');
  map = subDeviceMap;
  window.dispatchEvent(new window.CustomEvent('device-map-changed', { detail: { source: 'devicemap' } }));
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(labelOfRow(component, 'socket_power'), 'Wechselrichter · Waschmaschine');
});

test('sub-device row label joins the meter device name and the sub-device label', async () => {
  const devices = [{ id: 'plug', name: 'Plug Entfeuchter', entities: [
    { unique_id: 'socket_power', name: 'Steckdose', object_id: 'socket_power', unit_of_measurement: 'W' },
  ] }];
  const map = { sub_devices: [{ id: 'sub:wm', label: 'Waschmaschine', device_id: 'plug', entity_id: 'socket_power' }] };
  const fetchImpl = async (url) => {
    if (url === '/api/v1/device/map') return jsonResponse(map);
    if (url === '/api/v1/devices') return jsonResponse(devices);
    if (url === '/api/v1/energy/roles') return jsonResponse({ assignments: {}, interpretation: {} });
    if (url === '/api/v1/energy') return jsonResponse({ entities: [], balance: { total: 0 }, unassigned: [], unassigned_count: 0 });
    throw new Error(`unexpected fetch ${url}`);
  };
  const { component } = createEnergyPanel({ fetchImpl });
  await component.load();
  assert.equal(labelOfRow(component, 'socket_power'), 'Plug Entfeuchter · Waschmaschine');
});

// The categories overview lists every sub-device of the device map, read only.
const devicesWithIds = devicesResponse.map(device => ({ ...device, id: 'wechselrichter' }));

test('categories overview lists each sub-device with icon, label and meter device', async () => {
  const map = { sub_devices: [{ id: 'sub:wm', label: 'Waschmaschine', icon: 'plug', device_id: 'wechselrichter', entity_id: 'socket_power' }] };
  const fetchImpl = async (url) => {
    if (url === '/api/v1/device/map') return jsonResponse(map);
    if (url === '/api/v1/device/icons') return jsonResponse([{ name: 'plug', markup: '<path d="M1 1"/>' }]);
    if (url === '/api/v1/devices') return jsonResponse(devicesWithIds);
    if (url === '/api/v1/energy/roles') return jsonResponse(rolesResponse);
    if (url === '/api/v1/energy') return jsonResponse(energyResponse);
    throw new Error(`unexpected fetch ${url}`);
  };
  const { component } = createEnergyPanel({ fetchImpl });
  await component.load();
  assert.deepEqual(plain(component.subDeviceEntries), [
    { id: 'sub:wm', label: 'Waschmaschine', iconMarkup: '<path d="M1 1"/>', meter: 'Wechselrichter' },
  ]);
  assert.deepEqual(plain(component.categories), {}, 'the overview is not part of the user categories');
});

test('categories overview is empty without sub-devices', async () => {
  const { component } = createEnergyPanel({ fetchImpl: stubFetch() });
  await component.load();
  assert.deepEqual(plain(component.subDeviceEntries), []);
});

// Measurement chains: the chain endpoints answer with the saved energy
// config, the page takes chains, role_needed and the roles of the rows the
// chain touched from that answer.
const chainDevices = [{
  name: 'Wechselrichter',
  entities: [
    { unique_id: 'pv_power', name: 'PV Leistung', object_id: 'pv_power', unit_of_measurement: 'W' },
    { unique_id: 'socket_power', name: 'Steckdose', object_id: 'socket_power', unit_of_measurement: 'W' },
    { unique_id: 'extra_power', name: 'Zusatz', object_id: 'extra_power', unit_of_measurement: 'W' },
  ],
}];

const savedAfterAdd = {
  assignments: {
    pv_power: { role: '' },
    socket_power: { role: 'load' },
    extra_power: { role: '' },
  },
  chains: { neue_messkette: { label: 'Neue Messkette', points: ['socket_power', 'pv_power'], counting: 'socket_power' } },
  role_needed: [],
};

function chainFetch({ calls = [], saved = {}, chainOk = true, snapshotChains = [] } = {}) {
  return async (url, options = {}) => {
    calls.push({ url, options });
    if (url.endsWith('/api/v1/auth/session')) return jsonResponse({ edit_energy: true, csrf_token: 't' });
    if (url.endsWith('/api/v1/devices')) return jsonResponse(chainDevices);
    if (url.endsWith('/api/v1/energy/roles') && options.method === 'PATCH') return jsonResponse({});
    if (url.endsWith('/api/v1/energy/roles')) return jsonResponse(rolesResponse);
    if (url.startsWith('/api/v1/energy/chains')) {
      return chainOk ? jsonResponse(saved) : jsonResponse({ message: 'refused' }, false);
    }
    if (url.endsWith('/api/v1/energy')) return jsonResponse({ ...energyResponse, chains: snapshotChains });
    throw new Error(`unexpected fetch ${url}`);
  };
}

const chainWriteCalls = calls => calls.filter(call => ['POST', 'PUT', 'DELETE'].includes(call.options.method));
const plainJSON = value => JSON.parse(JSON.stringify(value));

test('addChain posts the picked points in selection order and takes the saved chains and roles', async () => {
  const calls = [];
  const { component, window } = createEnergyPanel({ fetchImpl: chainFetch({ calls, saved: savedAfterAdd }) });
  component.$nextTick = fn => fn();
  await component.load();
  component.openPicker = async () => ['socket_power', 'pv_power'];
  await component.addChain();
  const post = chainWriteCalls(calls)[0];
  assert.equal(post.options.method, 'POST');
  assert.equal(post.url, '/api/v1/energy/chains');
  assert.equal(post.options.headers['X-CSRF-Token'], 't');
  assert.deepEqual(JSON.parse(post.options.body), {
    label: window.I18n.t('energy.chains.default_name'),
    points: ['socket_power', 'pv_power'],
    counting: 'socket_power',
  });
  assert.deepEqual(plainJSON(component.chains), savedAfterAdd.chains);
  assert.equal(component.assignments.socket_power.role, 'load');
  assert.equal(component.assignments.pv_power.role, '', 'the old role of a point is replaced by the saved one');
});

test('addChain keeps an unsaved draft on another row', async () => {
  const { component } = createEnergyPanel({ fetchImpl: chainFetch({ saved: savedAfterAdd }) });
  component.$nextTick = fn => fn();
  await component.load();
  component.assignments.extra_power.role = 'load';
  component.openPicker = async () => ['socket_power', 'pv_power'];
  await component.addChain();
  assert.equal(component.assignments.extra_power.role, 'load');
});

test('a refused chain call changes nothing and shows a toast', async () => {
  const { component, stores } = createEnergyPanel({ fetchImpl: chainFetch({ chainOk: false }) });
  component.$nextTick = fn => fn();
  await component.load();
  component.openPicker = async () => ['socket_power', 'pv_power'];
  await component.addChain();
  assert.deepEqual(plainJSON(component.chains), {});
  assert.equal(component.assignments.pv_power.role, 'pv');
  assert.equal(stores.toasts.criticals.length, 1);
});

test('addChain does nothing without edit rights or with fewer than two points', async () => {
  const calls = [];
  const { component } = createEnergyPanel({ fetchImpl: chainFetch({ calls, saved: savedAfterAdd }) });
  component.$nextTick = fn => fn();
  await component.load();
  let pickerOpened = 0;
  component.openPicker = async () => { pickerOpened += 1; return ['pv_power']; };
  await component.addChain();
  assert.equal(chainWriteCalls(calls).length, 0);
  component.canEdit = false;
  await component.addChain();
  assert.equal(pickerOpened, 1, 'without edit rights the picker does not open');
});

test('sectionMeta counts the measurement chains', async () => {
  const { component, window } = createEnergyPanel({ fetchImpl: chainFetch() });
  await component.load();
  window.I18n.tn = (key, n, params) => `${key}|${n}|${params.n}`;
  component.chains = { a: {}, b: {} };
  assert.equal(component.sectionMeta('chains'), 'energy.section.chains_meta|2|2');
  component.chains = {};
  assert.equal(component.sectionMeta('chains'), 'energy.section.chains_meta|0|0');
});

test('live chain values load with at least one chain, even with the chains section closed, every five seconds', async () => {
  const calls = [];
  const { component, window } = createEnergyPanel({
    fetchImpl: chainFetch({ calls, snapshotChains: [{ id: 'm', label: 'Balkon', segments: [] }] }),
  });
  component.$nextTick = fn => fn();
  component.init();
  await component.load();
  let now = 100000;
  component._now = () => now;
  const liveLoads = () => calls.filter(call => call.url === '/api/v1/energy').length;
  const fireRegistryUpdated = async () => {
    window.dispatchEvent(new window.CustomEvent('registry-updated', { detail: {} }));
    await new Promise(resolve => setImmediate(resolve));
  };

  component.openSection = 'chains';
  let before = liveLoads();
  await fireRegistryUpdated();
  assert.equal(liveLoads(), before, 'no chains, nothing to load');

  component.chains = { m: { label: 'Balkon', points: ['pv_power', 'socket_power'], counting: 'pv_power' } };
  component.openSection = 'roles';
  before = liveLoads();
  await fireRegistryUpdated();
  assert.equal(liveLoads(), before + 1, 'a closed chains section still loads, its findings belong to the notices');
  assert.deepEqual(Object.keys(component.chainStates), ['m']);

  now += 5000;
  component.openSection = 'chains';
  before = liveLoads();
  await fireRegistryUpdated();
  assert.equal(liveLoads(), before + 1);
  assert.deepEqual(Object.keys(component.chainStates), ['m']);

  now += 1000;
  before = liveLoads();
  await fireRegistryUpdated();
  assert.equal(liveLoads(), before, 'within five seconds nothing loads');

  now += 5000;
  before = liveLoads();
  await fireRegistryUpdated();
  assert.equal(liveLoads(), before + 1);
});

test('removing the last but one point asks first and then deletes the chain', async () => {
  const calls = [];
  const { component, stores } = createEnergyPanel({ fetchImpl: chainFetch({ calls, saved: { assignments: {}, role_needed: [] } }) });
  component.$nextTick = fn => fn();
  await component.load();
  component.chains = { m: { label: 'Balkon', points: ['pv_power', 'socket_power'], counting: 'pv_power' } };

  stores.modal.answer = false;
  await component.removeChainPoint('m', 'socket_power');
  assert.equal(stores.modal.calls.length, 1);
  assert.equal(chainWriteCalls(calls).length, 0, 'a refused question writes nothing');

  stores.modal.answer = true;
  await component.removeChainPoint('m', 'socket_power');
  const del = chainWriteCalls(calls)[0];
  assert.equal(del.options.method, 'DELETE');
  assert.equal(del.url, '/api/v1/energy/chains/m');
  assert.deepEqual(plainJSON(component.chains), {});
});

test('insert, remove, counting and rename save the changed chain with PUT', async () => {
  const calls = [];
  const { component } = createEnergyPanel({ fetchImpl: chainFetch({ calls, saved: { assignments: {}, chains: {}, role_needed: [] } }) });
  component.$nextTick = fn => fn();
  await component.load();

  component.chains = { m: { label: 'Balkon', points: ['pv_power', 'socket_power'], counting: 'pv_power' } };
  component.openPicker = async () => ['extra_power'];
  await component.insertChainPoint('m', 1);

  component.chains = { m: { label: 'Balkon', points: ['pv_power', 'socket_power', 'extra_power'], counting: 'pv_power' } };
  await component.removeChainPoint('m', 'pv_power');

  component.chains = { m: { label: 'Balkon', points: ['pv_power', 'socket_power'], counting: 'pv_power' } };
  await component.setChainCounting('m', 'socket_power');

  component.chains = { m: { label: 'Balkon', points: ['pv_power', 'socket_power'], counting: 'socket_power' } };
  await component.renameChain('m', 'Neuer Name');

  const puts = chainWriteCalls(calls).filter(call => call.options.method === 'PUT');
  assert.equal(puts.length, 4);
  assert.ok(puts.every(call => call.url === '/api/v1/energy/chains/m'));
  assert.deepEqual(JSON.parse(puts[0].options.body), { label: 'Balkon', points: ['pv_power', 'extra_power', 'socket_power'], counting: 'pv_power', direction: '' });
  assert.deepEqual(JSON.parse(puts[1].options.body), { label: 'Balkon', points: ['socket_power', 'extra_power'], counting: 'socket_power', direction: '' });
  assert.equal(JSON.parse(puts[2].options.body).counting, 'socket_power');
  assert.equal(JSON.parse(puts[3].options.body).label, 'Neuer Name');
});

test('dismissRoleNeeded clears the entry through PATCH', async () => {
  const calls = [];
  const { component } = createEnergyPanel({ fetchImpl: chainFetch({ calls }) });
  await component.load();
  component.roleNeeded = ['socket_power', 'pv_power'];
  await component.dismissRoleNeeded('socket_power');
  const patch = calls.find(call => call.options.method === 'PATCH');
  assert.equal(patch.url, '/api/v1/energy/roles');
  assert.deepEqual(JSON.parse(patch.options.body), { role_needed: { socket_power: false } });
  assert.deepEqual(component.roleNeeded, ['pv_power']);
});

test('chainHintOf names the chain of a point, isChainReference marks the non counting ones, openChain opens the section', async () => {
  const { component } = createEnergyPanel({ fetchImpl: chainFetch() });
  await component.load();
  component.chains = { m: { label: 'Balkon', points: ['pv_power', 'socket_power'], counting: 'pv_power' } };
  assert.deepEqual(plainJSON(component.chainHintOf('socket_power')), { id: 'm', label: 'Balkon', counting: 'pv_power' });
  assert.equal(component.chainHintOf('extra_power'), null);
  assert.equal(component.isChainReference('socket_power'), true);
  assert.equal(component.isChainReference('pv_power'), false);
  component.$nextTick = fn => fn();
  component.openChain('m');
  assert.equal(component.openSection, 'chains');
  assert.equal(component.flashChain, 'm');
});

test('a chain direction change saves with PUT, one picked point gets a message', async () => {
  const calls = [];
  const { component, stores, window } = createEnergyPanel({ fetchImpl: chainFetch({ calls, saved: { assignments: {}, chains: {}, role_needed: [] } }) });
  component.$nextTick = fn => fn();
  await component.load();
  component.chains = { m: { label: 'Balkon', points: ['pv_power', 'socket_power'], counting: 'pv_power' } };
  await component.setChainDirection('m', 'fixed_up');
  const put = chainWriteCalls(calls)[0];
  assert.equal(put.options.method, 'PUT');
  assert.equal(JSON.parse(put.options.body).direction, 'fixed_up');

  component.openPicker = async () => ['extra_power'];
  await component.addChain();
  assert.equal(stores.toasts.last(), window.I18n.t('energy.chains.pick_two'));
});

test('chain path, point value and loss read the labels and the live state', async () => {
  const { component } = createEnergyPanel({ fetchImpl: chainFetch() });
  await component.load();
  component.chains = { m: { label: 'Balkon', points: ['pv_power', 'socket_power'], counting: 'pv_power' } };
  component.chainStates = {
    m: {
      points: [
        { entity_id: 'pv_power', has_value: true, value: 1500 },
        { entity_id: 'socket_power', has_value: false, value: 0 },
      ],
      segments: [{ from: 'socket_power', to: 'pv_power', available: true, loss_w: 9, efficiency: 0.97 }],
    },
  };
  assert.equal(component.chainPathOf(component.chains.m), 'Wechselrichter / PV Leistung → Wechselrichter / Steckdose');
  assert.equal(component.chainLabelOf('pv_power'), 'Wechselrichter / PV Leistung');
  assert.equal(component.chainPointValue('m', 'pv_power'), '1,5 kW');
  assert.equal(component.chainPointValue('m', 'socket_power'), '–');
  assert.equal(component.chainLossText('m', 0), '−9 W · 97 %', 'matched in either flow direction');
  assert.equal(component.chainLossText('m', 1), '–');
});

test('applyChainResponse leaves the role rows alone when the answer has no assignments', async () => {
  const { component } = createEnergyPanel({ fetchImpl: chainFetch() });
  await component.load();
  const chain = { label: 'Balkon', points: ['pv_power', 'socket_power'], counting: 'pv_power' };
  component.applyChainResponse({ chains: { m: chain }, role_needed: [] }, ['pv_power']);
  assert.equal(component.assignments.pv_power.role, 'pv');
  assert.deepEqual(plainJSON(component.chains), { m: chain });
});

test('a refused rename puts the saved label back into the name input', async () => {
  const { component, window } = createEnergyPanel({ fetchImpl: chainFetch({ chainOk: false }) });
  component.$nextTick = fn => fn();
  await component.load();
  component.chains = { m: { label: 'Balkon', points: ['pv_power', 'socket_power'], counting: 'pv_power' } };
  window.document.body.innerHTML = '<div data-chain-id="m"><input class="energy-groups-name" value="Balkon"></div>';
  const input = window.document.querySelector('.energy-groups-name');
  input.value = 'Neuer Name';
  await component.renameChain('m', 'Neuer Name');
  assert.equal(input.value, 'Balkon');
  assert.equal(component.chains.m.label, 'Balkon');
});

test('a refused direction change takes the choice back', async () => {
  const fetchImpl = async url => {
    if (String(url).startsWith('/api/v1/energy/chains')) return { ok: false, status: 409, json: async () => ({ error: 'nein' }) };
    return chainFetch({ calls: [], saved: { assignments: {}, chains: {}, role_needed: [] } })(url);
  };
  const { component } = createEnergyPanel({ fetchImpl });
  component.$nextTick = fn => fn();
  await component.load();
  component.chains = { m: { label: 'Balkon', points: ['pv_power', 'socket_power'], counting: 'pv_power', direction: 'auto' } };
  await component.setChainDirection('m', 'fixed_up');
  assert.equal(component.chains.m.direction, 'auto');
});

test('the chain value helpers give x-roll the raw numbers and dashes keep them empty', async () => {
  const { component } = createEnergyPanel({ fetchImpl: chainFetch({ calls: [], saved: { assignments: {}, chains: {}, role_needed: [] } }) });
  await component.load();
  component.chains = { m: { label: 'B', points: ['a', 'b'], counting: 'a' } };
  component.chainStates = { m: { points: [{ entity_id: 'a', has_value: true, value: 900 }, { entity_id: 'b', has_value: false }], segments: [{ from: 'a', to: 'b', available: true, loss_w: 9, efficiency: 0.97 }] } };
  assert.equal(component.chainPointRaw('m', 'a'), 900);
  assert.equal(component.chainPointRaw('m', 'b'), '');
  assert.equal(component.chainLossRaw('m', 0), 9);
  assert.equal(component.chainLossPowerText('m', 0), '−9 W');
  assert.equal(component.chainEfficiencyText('m', 0), '97 %');
  assert.equal(Math.round(component.chainEfficiencyRaw('m', 0)), 97);
  component.chainStates = {};
  assert.equal(component.chainLossRaw('m', 0), '');
  assert.equal(component.chainEfficiencyText('m', 0), '');
});

test('a chain request from the map opens the chain once the page has loaded', async () => {
  const { component, window } = createEnergyPanel({ fetchImpl: chainFetch({ calls: [], saved: { assignments: {}, chains: {}, role_needed: [] } }) });
  component.$nextTick = fn => fn();
  window.__energyChainRequest__ = 'm';
  await component.load();
  assert.equal(component.flashChain, 'm');
  assert.equal(component.isSectionOpen('chains'), true);
  assert.equal(window.__energyChainRequest__, null);
});

const findingSince = '2026-11-06T10:00:00Z';
const driftFinding = {
  kind: 'drift', chain_id: 'm', chain_label: 'Balkon', since: findingSince, from: 'pv_power', to: 'socket_power',
  suggestion: { entity_id: 'socket_power', invert: true },
};

test('a chain finding is listed in the notices and goes away with the next live state', async () => {
  const { component } = createEnergyPanel({ fetchImpl: chainFetch() });
  component.$nextTick = fn => fn();
  await component.load();
  component.chains = { m: { label: 'Balkon', points: ['pv_power', 'socket_power'], counting: 'pv_power' } };
  component.chainStates = { m: { id: 'm', label: 'Balkon', points: [], segments: [], findings: [driftFinding] } };
  assert.equal(component.findingNotices.length, 1);
  assert.ok(component.findingNotices[0].items[0].text.startsWith('Balkon: Der Verlust'), component.findingNotices[0].text);
  assert.equal(component.findingNotices[0].items[0].canApply, true);
  assert.equal(component.hasEfficiencyTab, false, 'no efficiency tab in this page');

  component.chainStates = { m: { id: 'm', label: 'Balkon', points: [], segments: [], findings: [] } };
  assert.deepEqual(plainJSON(component.findingNotices), []);
});

test('applying a suggestion only fills the draft, focuses the row and saves nothing', async () => {
  const calls = [];
  const { component, stores, window } = createEnergyPanel({ fetchImpl: chainFetch({ calls }) });
  component.$nextTick = fn => fn();
  await component.load();
  component.chains = { m: { label: 'Balkon', points: ['pv_power', 'socket_power'], counting: 'pv_power' } };
  component.chainStates = { m: { id: 'm', label: 'Balkon', points: [], segments: [], findings: [driftFinding] } };
  const before = calls.length;
  component.applyFinding(component.findingNotices[0].items[0]);
  assert.equal(component.assignments.socket_power.invert, true, 'the invert flips');
  assert.equal(component.flash.socket_power, true, 'the row is focused');
  assert.equal(stores.toasts.last(), window.I18n.t('energy.chains.draft_applied'));
  assert.deepEqual(chainWriteCalls(calls.slice(before)), [], 'nothing is written');
  assert.equal(calls.slice(before).filter(call => call.options.method && call.options.method !== 'GET').length, 0);
});

test('applying a scale suggestion multiplies the scale and only with edit rights', async () => {
  const { component } = createEnergyPanel({ fetchImpl: chainFetch() });
  component.$nextTick = fn => fn();
  await component.load();
  const scaleFinding = { kind: 'unit', chain_id: 'm', chain_label: 'Balkon', since: findingSince, from: 'pv_power', to: 'socket_power', suggestion: { entity_id: 'pv_power', scale_factor: 0.001 } };
  component.chains = { m: { label: 'Balkon', points: ['pv_power', 'socket_power'], counting: 'pv_power' } };
  component.chainStates = { m: { id: 'm', label: 'Balkon', points: [], segments: [], findings: [scaleFinding] } };
  component.assignments.pv_power.scale = 1000;
  component.applyFinding({ finding: scaleFinding, canApply: true });
  assert.equal(component.assignments.pv_power.scale, 1);

  component.canEdit = false;
  component.applyFinding({ finding: scaleFinding, canApply: false });
  assert.equal(component.assignments.pv_power.scale, 1, 'without edit rights nothing changes');
});

test('an energy draft from the map is applied once the page has loaded, not saved', async () => {
  const calls = [];
  const { component, window, stores } = createEnergyPanel({ fetchImpl: chainFetch({ calls }) });
  component.$nextTick = fn => fn();
  window.__energyDraftRequest__ = { entity_id: 'socket_power', invert: true };
  await component.load();
  assert.equal(component.assignments.socket_power.invert, true);
  assert.equal(window.__energyDraftRequest__, null);
  assert.equal(stores.toasts.last(), window.I18n.t('energy.chains.draft_applied'));
  assert.deepEqual(chainWriteCalls(calls), []);
});

test('an energy draft event applies to the loaded rows and ignores a draft for an unknown entity', async () => {
  const { component, window } = createEnergyPanel({ fetchImpl: chainFetch() });
  component.$nextTick = fn => fn();
  component.init();
  await component.load();
  window.dispatchEvent(new window.CustomEvent('energy-apply-draft', { detail: { entity_id: 'socket_power', invert: true } }));
  assert.equal(component.assignments.socket_power.invert, true);
  window.dispatchEvent(new window.CustomEvent('energy-apply-draft', { detail: { entity_id: 'missing_power', invert: true } }));
  assert.equal(component.assignments.missing_power, undefined);
});

test('the efficiency link exists only when the efficiency tab is on the page and opens it', async () => {
  const { component, window } = createEnergyPanel({ fetchImpl: chainFetch() });
  await component.load();
  assert.equal(component.hasEfficiencyTab, false);
  window.document.body.innerHTML = '<button role="tab" aria-controls="efficiency-panel"></button>';
  assert.equal(component.hasEfficiencyTab, true);
  const seen = [];
  window.addEventListener('dashboard-open-panel', event => seen.push(event.detail));
  component.openEfficiency();
  assert.deepEqual(plainJSON(seen), [{ panel: 'efficiency-panel' }]);
});

test('a finding tile title is the chain label and the short kind title', async () => {
  const { component, window } = createEnergyPanel({ fetchImpl: chainFetch() });
  component.$nextTick = fn => fn();
  await component.load();
  component.chains = { m: { label: 'Balkon', points: ['pv_power', 'socket_power'], counting: 'pv_power' } };
  component.chainStates = { m: { id: 'm', label: 'Balkon', points: [], segments: [], findings: [driftFinding] } };
  assert.equal(component.findingNotices[0].title, `Balkon · ${window.I18n.t('diagnostics.rule.chain_drift.title')}`);
});

test('finding details are closed by default and the toggle opens and closes them', async () => {
  const { component } = createEnergyPanel({ fetchImpl: chainFetch() });
  component.$nextTick = fn => fn();
  await component.load();
  component.chains = { m: { label: 'Balkon', points: ['pv_power', 'socket_power'], counting: 'pv_power' } };
  component.chainStates = { m: { id: 'm', label: 'Balkon', points: [], segments: [], findings: [driftFinding] } };
  const key = component.findingNotices[0].key;
  assert.equal(component.isFindingOpen(key), false, 'closed by default');
  component.toggleFinding(key);
  assert.equal(component.isFindingOpen(key), true, 'the toggle opens it');
  component.toggleFinding(key);
  assert.equal(component.isFindingOpen(key), false, 'the toggle closes it again');
});

test('an open finding tile stays open after a live refresh with the same key', async () => {
  const { component } = createEnergyPanel({ fetchImpl: chainFetch() });
  component.$nextTick = fn => fn();
  await component.load();
  component.chains = { m: { label: 'Balkon', points: ['pv_power', 'socket_power'], counting: 'pv_power' } };
  component.chainStates = { m: { id: 'm', label: 'Balkon', points: [], segments: [], findings: [driftFinding] } };
  const key = component.findingNotices[0].key;
  component.toggleFinding(key);
  component.chainStates = { m: { id: 'm', label: 'Balkon', points: [], segments: [], findings: [{ ...driftFinding }] } };
  assert.equal(component.findingNotices[0].key, key);
  assert.equal(component.isFindingOpen(key), true, 'the refresh keeps the open state');
});

test('the apply button of a finding tile needs edit rights and a suggestion', async () => {
  const { component } = createEnergyPanel({ fetchImpl: chainFetch() });
  component.$nextTick = fn => fn();
  await component.load();
  component.chains = { m: { label: 'Balkon', points: ['pv_power', 'socket_power'], counting: 'pv_power' } };
  component.chainStates = { m: { id: 'm', label: 'Balkon', points: [], segments: [], findings: [driftFinding] } };
  assert.equal(component.findingNotices[0].items[0].canApply, true);
  component.canEdit = false;
  assert.equal(component.findingNotices[0].items[0].canApply, false, 'without edit rights no apply button');
});

test('several findings of one chain share one tile whose details list each finding with its own apply button', async () => {
  const { component, window } = createEnergyPanel({ fetchImpl: chainFetch() });
  component.$nextTick = fn => fn();
  await component.load();
  const sign = { kind: 'sign', chain_id: 'm', chain_label: 'Balkon', since: findingSince, from: 'pv_power', to: 'socket_power', suggestion: null };
  component.chains = { m: { label: 'Balkon', points: ['pv_power', 'socket_power'], counting: 'pv_power' } };
  component.chainStates = { m: { id: 'm', label: 'Balkon', points: [], segments: [], findings: [driftFinding, sign] } };
  assert.equal(component.findingNotices.length, 1, 'one tile for the chain');
  const [group] = component.findingNotices;
  assert.equal(group.title, window.I18n.t('chains.finding.group_title', { chain: 'Balkon', n: 2 }));
  assert.equal(group.items.length, 2);
  assert.deepEqual(plainJSON(group.items.map(item => item.finding.kind)), ['sign', 'drift'], 'the server order of the kinds');
  assert.equal(group.items[0].canApply, false, 'no suggestion, no apply button');
  assert.equal(group.items[1].canApply, true, 'the drift suggestion has its own apply button');
  component.toggleFinding(group.key);
  assert.equal(component.isFindingOpen(group.key), true);
});

test('findings of two chains give two tiles', async () => {
  const { component } = createEnergyPanel({ fetchImpl: chainFetch() });
  component.$nextTick = fn => fn();
  await component.load();
  component.chainStates = {
    m: { id: 'm', label: 'Balkon', points: [], segments: [], findings: [driftFinding] },
    n: { id: 'n', label: 'Dach', points: [], segments: [], findings: [{ ...driftFinding, chain_id: 'n', chain_label: 'Dach' }] },
  };
  assert.deepEqual(plainJSON(component.findingNotices.map(group => group.key)), ['m', 'n']);
});

test('the energy template shows the monitoring line in place of the notices and the finding tiles', () => {
  const html = fs.readFileSync(webuiPath('templates', 'energy.html'), 'utf8');
  assert.ok(html.includes('class="energy-monitoring-line"'), 'the summary line is rendered');
  assert.ok(html.includes('x-text="monitoringLine.text"'), 'the line reads its text');
  assert.ok(html.includes('x-on:click="openMonitoring()"'), 'the button opens the monitoring page');
  assert.ok(!html.includes('class="energy-notices"'), 'the notices strip is gone');
  assert.ok(!html.includes('class="energy-chain-findings"'), 'the finding tiles are gone');
});

const monitoringFetch = (notices, urls = []) => async url => {
  urls.push(url);
  if (url === '/api/v1/monitoring') return jsonResponse({notices, new_count: 0});
  if (url === '/api/v1/auth/session') return jsonResponse({edit_energy: true});
  if (url === '/api/v1/devices') return jsonResponse(devicesResponse);
  if (url === '/api/v1/energy/roles') return jsonResponse(rolesResponse);
  if (url === '/api/v1/energy') return jsonResponse(energyResponse);
  return jsonResponse({});
};

test('the summary line counts energy and chain notices and the unacknowledged ones as new', async () => {
  const { component, window } = createEnergyPanel({ fetchImpl: monitoringFetch([
    { id: 'a', source: 'energy', ack: null },
    { id: 'b', source: 'chain', ack: null },
    { id: 'c', source: 'energy', ack: '2026-11-20T10:00:00Z' },
    { id: 'd', source: 'learn', ack: null },
  ]) });
  window.document.body.innerHTML = '<button id="tab-monitoring" type="button"></button>';
  component.$nextTick = fn => fn();
  await component.load();
  await new Promise(resolve => setImmediate(resolve));
  const line = component.monitoringLine;
  assert.equal(line.visible, true);
  assert.equal(line.count, 3);
  assert.equal(line.text, '3 Meldungen zur Energie');
  assert.equal(line.newText, '2 neu');
});

test('without energy notices the summary line stays calm with the quiet text', async () => {
  const { component, window } = createEnergyPanel({ fetchImpl: monitoringFetch([{ id: 'x', source: 'learn', ack: null }]) });
  window.document.body.innerHTML = '<button id="tab-monitoring" type="button"></button>';
  component.$nextTick = fn => fn();
  await component.load();
  await new Promise(resolve => setImmediate(resolve));
  const line = component.monitoringLine;
  assert.equal(line.visible, true);
  assert.equal(line.count, 0);
  assert.equal(line.text, 'Keine offenen Meldungen zur Energie');
  assert.equal(line.newText, '');
});

test('without the monitoring tab the summary line stays hidden and nothing is asked', async () => {
  const urls = [];
  const { component, window } = createEnergyPanel({ fetchImpl: monitoringFetch([], urls) });
  window.document.body.innerHTML = '';
  component.$nextTick = fn => fn();
  await component.load();
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(component.monitoringLine.visible, false);
  assert.equal(urls.includes('/api/v1/monitoring'), false);
});

test('monitoring-goto focuses the rows and opens the chain, or keeps the request until the page has loaded', async () => {
  const { component, window } = createEnergyPanel({ fetchImpl: monitoringFetch([]) });
  component.$nextTick = fn => fn();
  component.init();
  await component.load();
  const focused = [];
  const opened = [];
  component.focusRows = ids => focused.push(ids);
  component.openChain = id => opened.push(id);
  window.dispatchEvent(new window.CustomEvent('monitoring-goto', { detail: { panel: 'energy-panel', focus: ['a'], chain: 'm' } }));
  assert.deepEqual(plainJSON(focused), [['a']]);
  assert.deepEqual(plainJSON(opened), ['m']);

  component.loading = true;
  window.dispatchEvent(new window.CustomEvent('monitoring-goto', { detail: { panel: 'energy-panel', focus: ['b'], chain: 'n' } }));
  assert.deepEqual(plainJSON(focused), [['a']], 'a request during the load waits for load()');
  assert.deepEqual(plainJSON(window.__energyFocusRequest__), ['b']);
  assert.equal(window.__energyChainRequest__, 'n');
});

test('a monitoring jump left in the window flags is applied by load() and then cleared', async () => {
  const { component, window } = createEnergyPanel({ fetchImpl: monitoringFetch([]) });
  component.$nextTick = fn => fn();
  const focused = [];
  const opened = [];
  component.focusRows = ids => focused.push(ids);
  component.openChain = id => opened.push(id);
  window.__energyFocusRequest__ = ['a'];
  window.__energyChainRequest__ = 'm';
  await component.load();
  assert.deepEqual(plainJSON(focused), [['a']]);
  assert.deepEqual(plainJSON(opened), ['m']);
  assert.equal(window.__energyFocusRequest__, null);
  assert.equal(window.__energyChainRequest__, null);
});

test('a jump on a mounted page runs once: the event takes the flags, a later load() does not repeat it', async () => {
  const { component, window } = createEnergyPanel({ fetchImpl: monitoringFetch([]) });
  component.$nextTick = fn => fn();
  component.init();
  await component.load();
  const focused = [];
  const opened = [];
  component.focusRows = ids => focused.push(ids);
  component.openChain = id => opened.push(id);
  window.__energyFocusRequest__ = ['a'];
  window.__energyChainRequest__ = 'm';
  window.dispatchEvent(new window.CustomEvent('monitoring-goto', { detail: { panel: 'energy-panel', focus: ['a'], chain: 'm' } }));
  assert.equal(focused.length, 1);
  assert.equal(opened.length, 1);
  assert.equal(window.__energyFocusRequest__, null);
  assert.equal(window.__energyChainRequest__, null);
  await component.load();
  assert.equal(focused.length, 1, 'load() does not run the focus again');
  assert.equal(opened.length, 1, 'load() does not open the chain again');
});

test('monitoring-changed counts the summary line again', async () => {
  const notices = [{ id: 'a', source: 'energy', ack: null }];
  const { component, window } = createEnergyPanel({ fetchImpl: monitoringFetch(notices) });
  window.document.body.innerHTML = '<button id="tab-monitoring" type="button"></button>';
  component.$nextTick = fn => fn();
  component.init();
  await component.load();
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(component.monitoringLine.count, 1);
  notices.push({ id: 'b', source: 'chain', ack: null });
  window.dispatchEvent(new window.CustomEvent('monitoring-changed'));
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(component.monitoringLine.count, 2);
  assert.equal(component.monitoringLine.newText, '2 neu');
});

test('the open button of the summary line sends the monitoring filter for energy', async () => {
  const { component, window } = createEnergyPanel({ fetchImpl: monitoringFetch([]) });
  let detail = null;
  window.addEventListener('monitoring-open', event => { detail = event.detail; });
  component.openMonitoring();
  assert.deepEqual(plainJSON(detail), { filter: 'energy' });
});

test('a collapsed finding tile has no vertical padding in its fold, the open tile gets it', () => {
  const css = fs.readFileSync(webuiPath('static', 'css', 'manager.css'), 'utf8');
  const rule = selector => {
    const start = css.indexOf(`${selector} {`);
    assert.ok(start >= 0, `${selector} exists`);
    return css.slice(start, css.indexOf('}', start));
  };
  const closed = rule('.energy-chain-finding-inner');
  assert.ok(/padding: 0 1rem 0 2\.5rem/.test(closed), closed);
  assert.ok(!/padding-(top|bottom)/.test(closed), 'no vertical padding while closed');
  const open = rule('.energy-chain-finding.is-open .energy-chain-finding-inner');
  assert.ok(/padding-top: \.25rem/.test(open) && /padding-bottom: 1rem/.test(open), open);
});

// Chain suggestions: the server lists pairs of metering points that look like
// one measurement chain. The page shows them above the chain cards, a dismiss
// is stored at once, an accept opens the dialog and saves through the chain
// endpoints only after it is confirmed.
const suggestion = {
  a: 'pv_power', b: 'socket_power', device_a: 'inverter', device_b: 'inverter',
  r: 0.976, days: 5, minutes: 900, mean_a_w: 400, mean_b_w: 380, edge: false,
};
const suggestDevices = chainDevices.map(device => ({ ...device, id: 'inverter' }));
const flush = () => new Promise(resolve => setTimeout(resolve, 0));

function suggestFetch({ calls = [], suggestions = [suggestion], dismissOk = true, saved = { assignments: {}, chains: {}, role_needed: [] } } = {}) {
  const base = chainFetch({ calls, saved });
  return async (url, options = {}) => {
    if (url.startsWith('/api/v1/energy/chain-suggestions')) {
      calls.push({ url, options });
      if (url.endsWith('/dismiss')) return dismissOk ? { ok: true, status: 204, json: async () => ({}) } : jsonResponse({ message: 'refused' }, false);
      return jsonResponse({ suggestions });
    }
    if (url.endsWith('/api/v1/devices')) return jsonResponse(suggestDevices);
    return base(url, options);
  };
}

test('the chains section loads the suggestions on open and the meta counts them', async () => {
  const { component } = createEnergyPanel({ fetchImpl: suggestFetch() });
  await component.load();
  component.setOpenSection('chains');
  await flush();
  assert.equal(component.chainSuggestions.length, 1);
  assert.match(component.sectionMeta('chains'), /· 1 Vorschlag$/);
});

test('a suggestion text names the two points and the evidence rounds the correlation', async () => {
  const { component } = createEnergyPanel({ fetchImpl: suggestFetch() });
  await component.load();
  assert.match(component.chainSuggestionText(suggestion), /misst vermutlich/);
  assert.equal(component.chainSuggestionEvidence(suggestion), '98 % Übereinstimmung an 5 Tagen');
});

test('dismiss posts the pair, removes the suggestion and changes no chain', async () => {
  const calls = [];
  const { component } = createEnergyPanel({ fetchImpl: suggestFetch({ calls }) });
  await component.load();
  component.setOpenSection('chains');
  await flush();
  await component.dismissChainSuggestion(component.chainSuggestions[0]);
  const post = calls.find(call => call.url === '/api/v1/energy/chain-suggestions/dismiss');
  assert.equal(post.options.method, 'POST');
  assert.deepEqual(JSON.parse(post.options.body), { a: 'pv_power', b: 'socket_power' });
  assert.deepEqual(component.chainSuggestions, []);
  assert.deepEqual(chainWriteCalls(calls).filter(call => call.url.startsWith('/api/v1/energy/chains')), []);
});

test('a refused dismiss keeps the suggestion and shows the message', async () => {
  const { component, stores } = createEnergyPanel({ fetchImpl: suggestFetch({ dismissOk: false }) });
  await component.load();
  component.setOpenSection('chains');
  await flush();
  await component.dismissChainSuggestion(component.chainSuggestions[0]);
  assert.equal(component.chainSuggestions.length, 1);
  assert.equal(stores.toasts.last(), 'refused');
});

test('without edit rights a suggestion only shows, dismiss and accept do nothing', async () => {
  const calls = [];
  const { component } = createEnergyPanel({ fetchImpl: suggestFetch({ calls }) });
  await component.load();
  component.setOpenSection('chains');
  await flush();
  component.canEdit = false;
  await component.dismissChainSuggestion(component.chainSuggestions[0]);
  component.acceptChainSuggestion(component.chainSuggestions[0]);
  assert.equal(calls.filter(call => call.url.includes('/dismiss')).length, 0);
  assert.equal(component.chainSuggest, null);
  assert.equal(component.chainSuggestions.length, 1);
});

test('accept opens the dialog with A upstream, the swap flips it and cancel closes it', async () => {
  const { component } = createEnergyPanel({ fetchImpl: suggestFetch() });
  await component.load();
  component.acceptChainSuggestion(suggestion);
  assert.equal(component.chainSuggest.upstream, 'pv_power');
  assert.equal(component.chainSuggest.downstream, 'socket_power');
  assert.equal(component.chainSuggest.label, 'Wechselrichter', 'label is the device name of B');
  component.chainSuggestSwap();
  assert.equal(component.chainSuggest.upstream, 'socket_power');
  component.chainSuggestCancel();
  assert.equal(component.chainSuggest, null);
});

test('a chain point finds the icon of its device, without a device the icon stays empty', async () => {
  const { component } = createEnergyPanel({ fetchImpl: suggestFetch() });
  await component.load();
  assert.equal(component.entities.find(row => row.id === 'pv_power').deviceId, 'inverter');
  component.iconCatalogue = [{ name: 'other', markup: '<path d="other"/>' }, { name: 'pv', markup: '<path d="pv"/>' }];
  component.devicesList = component.devicesList.map(device => ({ ...device, icon: 'pv' }));
  assert.equal(component.chainSuggestIcon('pv_power'), '<path d="pv"/>');
  component.devicesList = component.devicesList.map(device => ({ ...device, icon: '' }));
  assert.equal(component.chainSuggestIcon('pv_power'), '', 'no icon name gives no catalogue fallback');
  assert.equal(component.chainSuggestIcon('nowhere'), '');
});

test('confirming a pair of free points posts a new chain and closes the dialog', async () => {
  const calls = [];
  const { component } = createEnergyPanel({ fetchImpl: suggestFetch({ calls }) });
  await component.load();
  component.acceptChainSuggestion(suggestion);
  component.chainSuggest.label = 'Balkon';
  await component.chainSuggestSave();
  const post = chainWriteCalls(calls)[0];
  assert.equal(post.url, '/api/v1/energy/chains');
  assert.equal(post.options.method, 'POST');
  assert.deepEqual(JSON.parse(post.options.body), { label: 'Balkon', points: ['pv_power', 'socket_power'], counting: 'pv_power' });
  assert.equal(component.chainSuggest, null);
});

test('an empty name falls back to the default chain name', async () => {
  const calls = [];
  const { component, window } = createEnergyPanel({ fetchImpl: suggestFetch({ calls }) });
  await component.load();
  component.acceptChainSuggestion(suggestion);
  component.chainSuggest.label = '  ';
  await component.chainSuggestSave();
  assert.equal(JSON.parse(chainWriteCalls(calls)[0].options.body).label, window.I18n.t('energy.chains.default_name'));
});

test('a suggestion for a point of a chain extends that chain with a PUT', async () => {
  const calls = [];
  const { component } = createEnergyPanel({ fetchImpl: suggestFetch({ calls }) });
  await component.load();
  component.chains = { k1: { label: 'Balkon', points: ['pv_power', 'extra_power'], counting: 'pv_power' } };
  component.acceptChainSuggestion({ ...suggestion, chain_id: 'k1' });
  assert.equal(component.chainSuggest.chainId, 'k1');
  await component.chainSuggestSave();
  const put = chainWriteCalls(calls)[0];
  assert.equal(put.options.method, 'PUT');
  assert.equal(put.url, '/api/v1/energy/chains/k1');
  assert.deepEqual(JSON.parse(put.options.body).points, ['pv_power', 'socket_power', 'extra_power']);
});

test('two points in different chains give the conflict toast and send nothing', async () => {
  const calls = [];
  const { component, stores, window } = createEnergyPanel({ fetchImpl: suggestFetch({ calls }) });
  await component.load();
  component.chains = {
    k1: { label: 'A', points: ['pv_power', 'extra_power'], counting: 'pv_power' },
    k2: { label: 'B', points: ['socket_power', 'extra_power'], counting: 'socket_power' },
  };
  component.acceptChainSuggestion(suggestion);
  await component.chainSuggestSave();
  assert.equal(chainWriteCalls(calls).length, 0);
  assert.equal(stores.toasts.last(), window.I18n.t('energy.chains.map_conflict'));
  assert.equal(component.chainSuggest, null);
});

test('the suggestions refresh every five minutes while the chains section is open', async () => {
  const { component } = createEnergyPanel({ fetchImpl: suggestFetch() });
  await component.load();
  const timers = [];
  const cleared = [];
  component._setInterval = (fn, ms) => { timers.push(ms); return 7; };
  component._clearInterval = id => cleared.push(id);
  component.setOpenSection('chains');
  assert.deepEqual(timers, [5 * 60 * 1000]);
  component.setOpenSection('roles');
  assert.ok(cleared.includes(7), 'closing the section stops the timer');
});

test('the template shows the suggestions only with a list, the buttons only with edit rights, and mounts the shared dialog', () => {
  const html = fs.readFileSync(webuiPath('templates', 'energy.html'), 'utf8');
  assert.ok(html.includes('<template x-if="chainSuggestions.length">'));
  assert.ok(html.includes('data-tour="energy-chain-suggest"'));
  assert.ok(html.includes('<template x-if="canEdit">'), 'accept and dismiss need edit rights');
  assert.ok(html.includes('{{template "chain-suggest-dialog"}}'));
  assert.ok(html.includes('{{define "chain-suggest-dialog"}}'));
  assert.ok(html.includes('x-ref="chainSuggestDialog"'));
  assert.ok(html.includes('chainSuggestSaving'), 'the confirm buttons are disabled while a save runs');
});

test('destroy clears the suggestion timer', async () => {
  const { component } = createEnergyPanel({ fetchImpl: suggestFetch() });
  await component.load();
  const cleared = [];
  component._setInterval = () => 9;
  component._clearInterval = id => cleared.push(id);
  component.setOpenSection('chains');
  component.destroy();
  assert.deepEqual(cleared.slice(-1), [9]);
  assert.equal(component._chainSuggestTimer, null);
});

test('the suggestion timer reads only while the energy tab is shown', async () => {
  const calls = [];
  const { component } = createEnergyPanel({ fetchImpl: suggestFetch({ calls }) });
  await component.load();
  let tick = null;
  component._setInterval = (fn) => { tick = fn; return 3; };
  component.setOpenSection('chains');
  await flush();
  const readsBefore = calls.filter(call => call.url.startsWith('/api/v1/energy/chain-suggestions')).length;
  component.$el = { classList: { contains: () => false } };
  tick();
  await flush();
  assert.equal(calls.filter(call => call.url.startsWith('/api/v1/energy/chain-suggestions')).length, readsBefore, 'hidden tab: no read');
  component.$el = { classList: { contains: name => name === 'active' } };
  tick();
  await flush();
  assert.equal(calls.filter(call => call.url.startsWith('/api/v1/energy/chain-suggestions')).length, readsBefore + 1, 'shown tab: one read');
});

test('a second confirm while a save runs sends one request only', async () => {
  const calls = [];
  const { component } = createEnergyPanel({ fetchImpl: suggestFetch({ calls }) });
  await component.load();
  component.acceptChainSuggestion(suggestion);
  component.chainSuggest.label = 'Balkon';
  await Promise.all([component.chainSuggestSave(), component.chainSuggestSave()]);
  assert.equal(chainWriteCalls(calls).length, 1);
  assert.equal(component.chainSuggestSaving, false);
});

// The Energie tab dot follows the open suggestions: accept and dismiss announce it.
test('dismissing a suggestion announces the change to the energy tab dot', async () => {
  const { component, window } = createEnergyPanel({ fetchImpl: suggestFetch() });
  await component.load();
  component.setOpenSection('chains');
  await flush();
  let announced = 0;
  window.addEventListener('energy-chain-suggestions-changed', () => { announced += 1; });
  await component.dismissChainSuggestion(component.chainSuggestions[0]);
  assert.equal(announced, 1);
});

test('a refused dismiss does not announce a change', async () => {
  const { component, window } = createEnergyPanel({ fetchImpl: suggestFetch({ dismissOk: false }) });
  await component.load();
  component.setOpenSection('chains');
  await flush();
  let announced = 0;
  window.addEventListener('energy-chain-suggestions-changed', () => { announced += 1; });
  await component.dismissChainSuggestion(component.chainSuggestions[0]);
  assert.equal(announced, 0);
});

test('confirming an accepted suggestion announces the change to the energy tab dot', async () => {
  const { component, window } = createEnergyPanel({ fetchImpl: suggestFetch() });
  await component.load();
  component.setOpenSection('chains');
  await flush();
  let announced = 0;
  window.addEventListener('energy-chain-suggestions-changed', () => { announced += 1; });
  component.acceptChainSuggestion(suggestion);
  component.chainSuggest.label = 'Balkon';
  await component.chainSuggestSave();
  assert.equal(announced, 1);
});

test('the suggestions load on init while the chains section is closed and the change event reloads them', async () => {
  const calls = [];
  const { component, window } = createEnergyPanel({ fetchImpl: suggestFetch({ calls }) });
  await component.load();
  assert.equal(component.isSectionOpen('chains'), false);
  component.init();
  await flush();
  assert.equal(component.chainSuggestions.length, 1);
  const before = calls.filter(call => call.url.startsWith('/api/v1/energy/chain-suggestions')).length;
  window.dispatchEvent(new window.CustomEvent('energy-chain-suggestions-changed'));
  await flush();
  const after = calls.filter(call => call.url.startsWith('/api/v1/energy/chain-suggestions')).length;
  assert.equal(after, before + 1, 'the event triggers one reload');
});

test('the chains heading shows the suggestion dot', () => {
  const html = fs.readFileSync(webuiPath('templates', 'energy.html'), 'utf8');
  const headingStart = html.indexOf('id="energy-acc-chains-toggle"');
  const headingEnd = html.indexOf('</button>', headingStart);
  const heading = html.slice(headingStart, headingEnd);
  assert.ok(heading.includes('class="efficiency-tab-dot"') && heading.includes('x-show="chainSuggestions.length > 0"'), 'dot shows with open suggestions');
  assert.ok(heading.includes('{{t "nav.suggestions_open"}}'), 'the dot has a visually hidden label');
});

// The save bar: the page compares its state with the saved state. Fields that
// save at once (chains, hidden rows) never count.
const detectedFetch = (serverRoles = { assignments: {}, interpretation: {} }) => async (url, options) => {
  if (url === '/api/v1/energy/roles' && (!options || options.method === undefined)) return jsonResponse(serverRoles);
  if (url === '/api/v1/energy') return jsonResponse({ ...energyResponse, entities: [{ entity_id: 'socket_power', role: { role: 'load' } }] });
  return stubFetch({ roles: serverRoles })(url, options);
};

test('the bar shows nothing after load() with a detected but unsaved role', async () => {
  const { component } = createEnergyPanel({ fetchImpl: detectedFetch() });
  await component.load();
  assert.equal(component.assignments.socket_power.role, 'load');
  assert.deepEqual(plain(component.barSource().changes), []);
});

test('the bar shows nothing after load() with a detected but unsaved switch', async () => {
  const { component } = createEnergyPanel({ fetchImpl: switchFetch({ devices: plugDevices, switches: plugSwitches }) });
  await component.load();
  assert.equal(component.assignments.s.role, 'switch');
  assert.deepEqual(plain(component.barSource().changes), []);
});

test('save() sends the same body as before and clears the bar, a change made during the request stays', async () => {
  let sent = null;
  let release;
  const gate = new Promise(resolve => { release = resolve; });
  const fetchImpl = async (url, options) => {
    if (url === '/api/v1/energy/roles' && options && options.method === 'PUT') {
      sent = JSON.parse(options.body);
      await gate;
      return jsonResponse(rolesResponse);
    }
    return stubFetch()(url, options);
  };
  const { component } = createEnergyPanel({ fetchImpl });
  await component.load();
  component.assignments.pv_power.role = 'grid';
  const expected = plain(component.payload());
  const pending = component.save();
  component.interpretation.surplus_threshold_w = 900;
  release();
  await pending;
  assert.deepEqual(sent, expected);
  const keys = plain(component.barSource().changes).map(change => change.key);
  assert.deepEqual(keys, ['surplus_threshold_w']);
});

test('a refused save keeps the bar list', async () => {
  const fetchImpl = async (url, options) => {
    if (url === '/api/v1/energy/roles' && options && options.method === 'PUT') return jsonResponse({ error: 'nein' }, false);
    return stubFetch()(url, options);
  };
  const { component } = createEnergyPanel({ fetchImpl });
  await component.load();
  component.assignments.pv_power.role = 'grid';
  await component.save();
  assert.deepEqual(plain(component.barSource().changes).map(change => change.key), ['entity:pv_power']);
});

test('discard() restores rows, interpretation, categories, groups and groupWhole, and leaves chains and hidden rows alone', async () => {
  const { component } = createEnergyPanel({ fetchImpl: stubFetch() });
  await component.load();
  component.assignments.pv_power.role = 'grid';
  component.interpretation.surplus_threshold_w = 900;
  component.categories = { extra: { label: 'Extra', base: 'consumer' } };
  component.groups = { g1: { label: 'Gruppe', members: { devices: [], groups: [] } } };
  component.groupWhole = { g1: true };
  component.chains = { c1: { label: 'Kette', points: ['pv_power', 'socket_power'] } };
  component.hiddenIds = { socket_power: true };
  component.discard();
  assert.equal(component.assignments.pv_power.role, 'pv');
  assert.equal(component.interpretation.surplus_threshold_w, 600);
  assert.deepEqual(plain(component.categories), {});
  assert.deepEqual(plain(component.groups), {});
  assert.deepEqual(plain(component.groupWhole), {});
  assert.deepEqual(plain(component.barSource().changes), []);
  assert.deepEqual(plain(component.chains), { c1: { label: 'Kette', points: ['pv_power', 'socket_power'] } });
  assert.deepEqual(plain(component.hiddenIds), { socket_power: true });
});

test('applyChainResponse with a new role for a leaves only b in the bar when b is a draft', async () => {
  const { component } = createEnergyPanel({ fetchImpl: stubFetch() });
  await component.load();
  component.assignments.socket_power.role = 'load';
  component.applyChainResponse({ assignments: { pv_power: { role: 'battery' } }, chains: {}, role_needed: [] }, ['pv_power']);
  assert.equal(component.assignments.pv_power.role, 'battery');
  assert.deepEqual(plain(component.barSource().changes).map(change => change.key), ['entity:socket_power']);
});

test('applyDraft from the efficiency tab makes a change', async () => {
  const { component } = createEnergyPanel({ fetchImpl: stubFetch() });
  component.$nextTick = fn => fn();
  await component.load();
  assert.equal(component.applyDraft({ entity_id: 'pv_power', invert: true }), true);
  assert.deepEqual(plain(component.barSource().changes).map(change => change.key), ['entity:pv_power']);
});

test('a reload from the device map keeps an open draft and takes a new group from the server', async () => {
  let serverRoles = { assignments: {}, interpretation: {} };
  const fetchImpl = async (url, options) => {
    if (url === '/api/v1/energy/roles' && (!options || options.method === undefined)) return jsonResponse(serverRoles);
    return stubFetch()(url, options);
  };
  const { component } = createEnergyPanel({ fetchImpl });
  await component.load();
  component.assignments.pv_power.role = 'grid';
  serverRoles = { ...rolesResponse, groups: { g1: { label: 'Neu', members: { devices: [], groups: [] } } } };
  await component.load({ keepDrafts: true });
  assert.equal(component.assignments.pv_power.role, 'grid');
  assert.equal(component.groups.g1.label, 'Neu');
  assert.deepEqual(plain(component.barSource().changes).map(change => change.key), ['entity:pv_power']);
});

test('the reload events keep drafts and the template is wired to it', () => {
  const source = fs.readFileSync(jsPath('energy.page.js'), 'utf8');
  assert.match(source, /energy-roles-changed[\s\S]{0,200}this\.load\(\{keepDrafts: true\}\)/);
  assert.match(source, /device-map-changed', \(\) => this\.load\(\{keepDrafts: true\}\)\)/);
});

test('a plain load() after a revision restore drops the drafts', async () => {
  const { component } = createEnergyPanel({ fetchImpl: stubFetch() });
  await component.load();
  component.assignments.pv_power.role = 'grid';
  await component.load();
  assert.equal(component.assignments.pv_power.role, 'pv');
  assert.deepEqual(plain(component.barSource().changes), []);
});

test('without edit rights the bar is blocked and the read only note is on the page', async () => {
  const fetchImpl = async (url, options) => (url.endsWith('/api/v1/auth/session')
    ? jsonResponse({ csrf_token: 'tok', edit_energy: false })
    : stubFetch()(url, options));
  const { component } = createEnergyPanel({ fetchImpl });
  await component.load();
  assert.equal(component.barSource().blocked, true);
  const html = fs.readFileSync(webuiPath('templates', 'energy.html'), 'utf8');
  assert.ok(html.includes('{{t "energy.page.read_only"}}'));
  assert.ok(html.includes('x-show="!canEdit"'));
});

test('two device-map-changed loads overlapping keep the draft while reconcileHidden is slow', async () => {
  const fetchImpl = async (url) => {
    if (url.endsWith('/api/v1/auth/session')) return jsonResponse({ edit_energy: true, csrf_token: 't' });
    if (url === '/api/v1/device/map') return jsonResponse({ sub_devices: [] });
    if (url === '/api/v1/devices') return jsonResponse(devicesResponse);
    if (url === '/api/v1/energy/roles') return jsonResponse(rolesResponse);
    if (url === '/api/v1/energy') return jsonResponse(energyResponse);
    throw new Error(`unexpected fetch ${url}`);
  };
  const { component, window } = createEnergyPanel({ fetchImpl });
  component.init();
  await component.load();
  component.assignments = {
    ...component.assignments,
    socket_power: { ...component.assignments.socket_power, role: 'load' },
  };
  let release;
  const gate = new Promise(resolve => { release = resolve; });
  const reconcile = component.reconcileHidden;
  const seenWhileSlow = [];
  component.reconcileHidden = async (serverHidden) => {
    // The draft is already back in the rows while the slow step runs.
    seenWhileSlow.push(component.assignments.socket_power.role);
    await gate;
    return reconcile.call(component, serverHidden);
  };
  window.dispatchEvent(new window.CustomEvent('device-map-changed', { detail: { source: 'devicemap' } }));
  window.dispatchEvent(new window.CustomEvent('device-map-changed', { detail: { source: 'devicemap' } }));
  await new Promise(resolve => setImmediate(resolve));
  release();
  await new Promise(resolve => setImmediate(resolve));
  await new Promise(resolve => setImmediate(resolve));
  assert.deepEqual(seenWhileSlow, ['load', 'load']);
  assert.equal(component.assignments.socket_power.role, 'load');
  assert.equal(component.loading, false);
});

test('loading stays true until the last queued load has finished', async () => {
  const fetchImpl = async (url) => {
    if (url.endsWith('/api/v1/auth/session')) return jsonResponse({ edit_energy: true, csrf_token: 't' });
    if (url === '/api/v1/device/map') return jsonResponse({ sub_devices: [] });
    if (url === '/api/v1/devices') return jsonResponse(devicesResponse);
    if (url === '/api/v1/energy/roles') return jsonResponse(rolesResponse);
    if (url === '/api/v1/energy') return jsonResponse(energyResponse);
    throw new Error(`unexpected fetch ${url}`);
  };
  const { component } = createEnergyPanel({ fetchImpl });
  component.init();
  let release;
  const gate = new Promise(resolve => { release = resolve; });
  const reconcile = component.reconcileHidden;
  component.reconcileHidden = async (serverHidden) => {
    await gate;
    return reconcile.call(component, serverHidden);
  };
  const first = component.load();
  const second = component.load({ keepDrafts: true });
  release();
  await first;
  assert.equal(component.loading, true);
  await second;
  assert.equal(component.loading, false);
});

// Chains that share the point socket_power: Balkon ends with it, Speicher starts with it.
const sharedChains = () => ({
  a: { label: 'Balkon', points: ['pv_power', 'socket_power'], counting: 'pv_power', direction: 'auto' },
  b: { label: 'Speicher', points: ['socket_power', 'extra_power'], counting: 'extra_power', direction: 'auto' },
});

test('joining a shared end sends the joined direction and says so once', async () => {
  const calls = [];
  const { component, stores, window } = createEnergyPanel({ fetchImpl: chainFetch({ calls, saved: savedAfterAdd }) });
  component.$nextTick = fn => fn();
  await component.load();
  component.chains = { a: { label: 'Balkon', points: ['pv_power', 'socket_power'], counting: 'pv_power', direction: 'auto' } };
  component.openPicker = async () => ['pv_power', 'extra_power'];
  await component.addChain();
  const post = chainWriteCalls(calls)[0];
  assert.equal(JSON.parse(post.options.body).direction, 'reversed');
  assert.equal(stores.toasts.last('info'), window.I18n.t('energy.chains.shared.reversed_toast'));
});

test('a shared end that does not sit at the same side keeps the direction and says nothing', async () => {
  const calls = [];
  const { component, stores } = createEnergyPanel({ fetchImpl: chainFetch({ calls, saved: savedAfterAdd }) });
  component.$nextTick = fn => fn();
  await component.load();
  component.chains = { a: { label: 'Balkon', points: ['pv_power', 'socket_power'], counting: 'pv_power', direction: 'auto' } };
  component.openPicker = async () => ['socket_power', 'extra_power'];
  await component.addChain();
  assert.equal(JSON.parse(chainWriteCalls(calls)[0].options.body).direction, undefined);
  assert.deepEqual(stores.toasts.messages, []);
});

test('a change at a shared point hands the roles of both chains to the answer', async () => {
  const calls = [];
  const { component, stores } = createEnergyPanel({ fetchImpl: chainFetch({ calls, saved: { assignments: {}, chains: {}, role_needed: [] } }) });
  component.$nextTick = fn => fn();
  await component.load();
  component.chains = sharedChains();
  const touched = [];
  const apply = component.applyChainResponse.bind(component);
  component.applyChainResponse = (saved, ids = []) => { touched.push(...ids); return apply(saved, ids); };
  stores.modal.answer = true;
  await component.setChainCounting('a', 'socket_power');
  assert.ok(touched.includes('extra_power'), 'the other chain of the shared point is touched too');
  assert.ok(touched.includes('pv_power'));

  touched.length = 0;
  component.chains = sharedChains();
  await component.removeChainPoint('b', 'extra_power');
  assert.ok(touched.includes('socket_power'), 'the shared point of the other chain counts as touched');
  assert.ok(touched.includes('pv_power'));
});

test('switching the counting point to or from a shared point asks first and sends nothing on cancel', async () => {
  const calls = [];
  const { component, stores, window } = createEnergyPanel({ fetchImpl: chainFetch({ calls, saved: { assignments: {}, chains: {}, role_needed: [] } }) });
  component.$nextTick = fn => fn();
  await component.load();
  component.chains = sharedChains();
  window.document.body.innerHTML = '<input type="radio" name="chain-count-a" value="pv_power" checked><input type="radio" name="chain-count-a" value="socket_power">';
  const [oldRadio, newRadio] = window.document.querySelectorAll('input[name="chain-count-a"]');
  newRadio.checked = true;

  stores.modal.answer = false;
  await component.setChainCounting('a', 'socket_power');
  assert.equal(stores.modal.calls.length, 1);
  const asked = stores.modal.calls[0];
  assert.equal(asked.title, window.I18n.t('energy.chains.shared.counting_title'));
  assert.equal(asked.body, window.I18n.t('energy.chains.shared.counting_body', { chain: 'Balkon', other: 'Speicher', point: 'Wechselrichter / Steckdose' }));
  assert.notEqual(asked.danger, true);
  assert.equal(chainWriteCalls(calls).length, 0, 'a cancelled question writes nothing');
  assert.equal(component.chains.a.counting, 'pv_power');
  assert.equal(oldRadio.checked, true, 'the old choice shows again');
  assert.equal(newRadio.checked, false);

  stores.modal.answer = true;
  await component.setChainCounting('a', 'socket_power');
  assert.equal(chainWriteCalls(calls)[0].options.method, 'PUT');
});

test('a counting change that touches no shared point does not ask', async () => {
  const calls = [];
  const { component, stores } = createEnergyPanel({ fetchImpl: chainFetch({ calls, saved: { assignments: {}, chains: {}, role_needed: [] } }) });
  component.$nextTick = fn => fn();
  await component.load();
  component.chains = { m: { label: 'Balkon', points: ['pv_power', 'socket_power'], counting: 'pv_power' } };
  await component.setChainCounting('m', 'socket_power');
  assert.equal(stores.modal.calls.length, 0);
  assert.equal(chainWriteCalls(calls).length, 1);
});

test('the shared point helpers name the other chain and the live share of a point', async () => {
  const { component, window } = createEnergyPanel({ fetchImpl: chainFetch() });
  await component.load();
  component.chains = sharedChains();
  component.chainStates = {
    a: { points: [{ entity_id: 'socket_power', has_value: true, value: 469, share: 'distributed', shared_with: 'b', measured_w: 938 }] },
    b: { points: [{ entity_id: 'socket_power', has_value: false, value: 0, share: 'paused', shared_with: 'a' }] },
  };
  assert.deepEqual(plainJSON(component.chainSharedWith('a', 'socket_power')), { id: 'b', label: 'Speicher' });
  assert.equal(component.chainSharedWith('a', 'pv_power'), null);
  assert.equal(component.chainPointShare('a', 'socket_power'), 'distributed');
  assert.equal(component.chainPointShare('a', 'extra_power'), '');
  assert.equal(component.chainMeasuredText('a', 'socket_power'), window.I18n.t('energy.chains.shared.measured', { value: '938 W' }));
  assert.equal(component.chainMeasuredText('b', 'socket_power'), window.I18n.t('energy.chains.shared.measured', { value: '0 W' }), 'a missing measured_w counts as 0');
  assert.equal(component.chainPausedText('b', 'socket_power'), window.I18n.t('energy.chains.shared.paused_hint', { chain: 'Balkon' }));
  assert.equal(component.chainPausedText('a', 'socket_power'), '');
  assert.equal(component.chainHasDistributed('a'), true);
  assert.equal(component.chainHasDistributed('b'), false);
});

test('a distributed point shows its share, a paused point a dash, and neither feeds x-roll', async () => {
  const { component } = createEnergyPanel({ fetchImpl: chainFetch() });
  await component.load();
  component.chains = sharedChains();
  component.chainStates = {
    a: { points: [{ entity_id: 'socket_power', has_value: true, value: 469, share: 'distributed', shared_with: 'b', measured_w: 938 }] },
    b: { points: [{ entity_id: 'socket_power', has_value: false, value: 0, share: 'paused', shared_with: 'a' }] },
  };
  assert.equal(component.chainPointValue('a', 'socket_power'), '≈ 469 W');
  assert.equal(component.chainPointRaw('a', 'socket_power'), '');
  assert.equal(component.chainPointValue('b', 'socket_power'), '–');
  assert.equal(component.chainPointRaw('b', 'socket_power'), '');
});

test('a counting change confirmed after the chain changed uses the chain as it is now', async () => {
  const calls = [];
  const { component, stores } = createEnergyPanel({ fetchImpl: chainFetch({ calls, saved: { assignments: {}, chains: {}, role_needed: [] } }) });
  component.$nextTick = fn => fn();
  await component.load();
  component.chains = sharedChains();
  stores.modal.confirm = async () => {
    // The chain changes while the question is open: a point is added and the counting point is removed.
    component.chains = { ...component.chains, a: { label: 'Balkon', points: ['pv_power', 'socket_power', 'extra_power'], counting: 'pv_power', direction: 'auto' } };
    return true;
  };
  await component.setChainCounting('a', 'socket_power');
  const put = chainWriteCalls(calls)[0];
  assert.equal(JSON.parse(put.options.body).points.length, 3, 'the body carries the points as they are after the change');
  assert.equal(JSON.parse(put.options.body).counting, 'socket_power');
});

test('a counting change whose chain is gone while the question is open sends nothing', async () => {
  const calls = [];
  const { component, stores } = createEnergyPanel({ fetchImpl: chainFetch({ calls, saved: { assignments: {}, chains: {}, role_needed: [] } }) });
  component.$nextTick = fn => fn();
  await component.load();
  component.chains = sharedChains();
  stores.modal.confirm = async () => { component.chains = {}; return true; };
  await component.setChainCounting('a', 'socket_power');
  assert.equal(chainWriteCalls(calls).length, 0);
});

test('a counting change to a point the chain no longer has, or already counts, sends nothing', async () => {
  const calls = [];
  const { component, stores } = createEnergyPanel({ fetchImpl: chainFetch({ calls, saved: { assignments: {}, chains: {}, role_needed: [] } }) });
  component.$nextTick = fn => fn();
  await component.load();
  component.chains = sharedChains();
  stores.modal.confirm = async () => { component.chains = { ...sharedChains(), a: { ...sharedChains().a, points: ['pv_power', 'extra_power'] } }; return true; };
  await component.setChainCounting('a', 'socket_power');
  assert.equal(chainWriteCalls(calls).length, 0);

  stores.modal.confirm = async () => { component.chains = { ...sharedChains(), a: { ...sharedChains().a, counting: 'socket_power' } }; return true; };
  component.chains = sharedChains();
  await component.setChainCounting('a', 'socket_power');
  assert.equal(chainWriteCalls(calls).length, 0);
});

test('insert of a shared end at the same side sends direction reversed and pushes the reversed toast', async () => {
  const calls = [];
  const { component, stores, window } = createEnergyPanel({ fetchImpl: chainFetch({ calls, saved: { assignments: {}, chains: {}, role_needed: [] } }) });
  component.$nextTick = fn => fn();
  await component.load();
  // The picked extra_power starts chain b and joins at the start of a: the same side in both chains.
  component.chains = {
    a: { label: 'Balkon', points: ['pv_power', 'socket_power'], counting: 'pv_power', direction: 'auto' },
    b: { label: 'Speicher', points: ['extra_power', 'ghost_power'], counting: 'extra_power', direction: 'auto' },
  };
  component.openPicker = async () => ['extra_power'];
  await component.insertChainPoint('a', 0);
  const put = chainWriteCalls(calls)[0];
  assert.equal(put.options.method, 'PUT');
  assert.equal(JSON.parse(put.options.body).direction, 'reversed');
  assert.equal(stores.toasts.last('info'), window.I18n.t('energy.chains.shared.reversed_toast'));
});
