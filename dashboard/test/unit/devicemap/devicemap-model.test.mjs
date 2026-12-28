import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';
import { JSDOM } from 'jsdom';
import { installI18n } from '../../helpers/i18n.mjs';
import { jsPath } from '../../helpers/paths.mjs';


function loadModel() {
  const dom = new JSDOM('<!doctype html><html><head></head><body></body></html>', { runScripts: 'outside-only' });
  installI18n(dom.window);
  const context = dom.getInternalVMContext();
  for (const name of ['devicemap-model.js', 'devicemap-wiring.js']) {
    vm.runInContext(fs.readFileSync(jsPath(name), 'utf8'), context);
  }
  return dom.window.DeviceMapModel;
}
const plain = value => JSON.parse(JSON.stringify(value));
const entity = (device_id, entity_id, role, value, source = 'override', unit = 'W') => ({ device_id, entity_id, value, unit, role: { role, source } });

test('deviceEnergy groups roles per device and signs power toward the device', () => {
  const model = loadModel();
  const energy = model.deviceEnergy({ entities: [
    entity('pv', 'pv1', 'pv', 1300), entity('pv', 'pv2', 'pv', 1100),
    entity('bat', 'bat_p', 'battery', -400),
    entity('soc', 'soc_1', 'battery_soc', 64, 'override', '%'),
    entity('bkw', 'bkw_p', 'pv', 600, 'heuristic'),
  ] });
  assert.deepEqual(plain(energy.get('pv')), { roles: ['pv'], heuristic: false, power: -2400, soc: null, byRole: { pv: 2400 }, primaryRole: 'pv', meta: { pv: { color: 'flow-pv', icon: 'cat:energy-node:sun' } } });
  assert.equal(energy.get('bat').power, -400, 'discharging battery pushes power away from the device');
  assert.equal(energy.get('soc').power, null, 'battery_soc is not a power role');
  assert.equal(energy.get('soc').soc, 64);
  assert.equal(energy.get('soc').primaryRole, 'battery_soc');
  assert.equal(energy.get('bkw').heuristic, true);
});

test('deviceEnergy ignores entities without a known role and tolerates a missing snapshot', () => {
  const model = loadModel();
  assert.equal(model.deviceEnergy(null).size, 0);
  assert.equal(model.deviceEnergy({ entities: [entity('x', 'x1', '', 5), entity('y', 'y1', 'nonsense', 5)] }).size, 0);
});

test('primaryRole is the power role with the largest magnitude', () => {
  const model = loadModel();
  const energy = model.deviceEnergy({ entities: [entity('d', 'a', 'load', 100), entity('d', 'b', 'wallbox', 1100), entity('d', 'c', 'battery_soc', 50, 'override', '%')] });
  assert.equal(energy.get('d').primaryRole, 'wallbox');
  assert.deepEqual(plain(energy.get('d').roles), ['load', 'wallbox', 'battery_soc']);
});

test('nodeValueText follows the draft wording per role', () => {
  const model = loadModel();
  const one = (role, value, unit = 'W') => model.deviceEnergy({ entities: [entity('d', 'e', role, value, 'override', unit)] }).get('d');
  assert.equal(model.nodeValueText({}, one('pv', 2400)), '2,4 kW');
  assert.equal(model.nodeValueText({}, one('load', 800)), '800 W');
  assert.equal(model.nodeValueText({}, one('grid', 1000)), '1,0 kW Bezug');
  assert.equal(model.nodeValueText({}, one('grid', -300)), '300 W Einspeisung');
  assert.equal(model.nodeValueText({}, one('battery', 757)), '757 W lädt');
  assert.equal(model.nodeValueText({}, one('battery', -200)), '200 W entlädt');
  assert.equal(model.nodeValueText({}, one('battery_soc', 64, '%')), '64 %');
});

test('nodeValueText falls back to the first numeric reading, then to "keine Messwerte"', () => {
  const model = loadModel();
  const device = { entities: [{ value: 'on' }, { value: '52.8', unit_of_measurement: 'V' }] };
  assert.equal(model.nodeValueText(device, undefined), '52,8 V');
  assert.equal(model.nodeValueText({ entities: [] }, undefined), 'keine Messwerte');
});

test('deviceHealth counts only entities that publish availability', () => {
  const model = loadModel();
  assert.equal(model.deviceHealth({ entities: [{ has_availability: false }] }), 'unknown');
  assert.equal(model.deviceHealth({ entities: [{ has_availability: true, available: true }, { has_availability: false }] }), 'ok');
  assert.equal(model.deviceHealth({ entities: [{ has_availability: true, available: true }, { has_availability: true, available: false }] }), 'degraded');
  assert.equal(model.deviceHealth({ entities: [{ has_availability: true, available: false }] }), 'down');
});

test('ringSpec describes segments, dashing and icon like draft variant C', () => {
  const model = loadModel();
  const energy = model.deviceEnergy({ entities: [entity('d', 'a', 'battery', 800), entity('d', 'b', 'battery_soc', 60, 'heuristic', '%')] });
  assert.deepEqual(plain(model.ringSpec(energy.get('d'), 'ok', true)), { segments: ['flow-battery', 'flow-battery'], dashed: true, icon: 'cat:energy-node:battery', iconColor: 'flow-battery', health: 'ok', iconMarkup: '' });
  assert.deepEqual(plain(model.ringSpec(undefined, 'unknown', true)), { segments: [], dashed: false, icon: 'cat:energy-node:sensor', iconColor: 'text-muted', health: 'unknown', iconMarkup: '' });
  assert.equal(model.ringSpec(undefined, 'unknown', false).icon, 'box');
});

test('role icons come from the device icon catalogue', () => {
  const model = loadModel();
  const markup = {'energy-node:sun': '<circle r="4"/>', 'energy-node:battery-level': '<rect/>'};
  const pv = model.ringSpec({primaryRole: 'pv', roles: ['pv'], meta: {pv: model.roleMeta('pv')}}, 'ok', true, markup);
  assert.equal(pv.icon, 'cat:energy-node:sun');
  assert.equal(pv.iconMarkup, '<circle r="4"/>');
  const soc = model.ringSpec({primaryRole: 'battery_soc', roles: ['battery_soc'], meta: {battery_soc: model.roleMeta('battery_soc')}}, 'ok', true, markup);
  assert.equal(soc.iconMarkup, '<rect/>');
  const bare = model.ringSpec(null, 'ok', false, markup);
  assert.equal(bare.icon, 'box');
});

test('relatedIds returns the node with its direct parents and children', () => {
  const model = loadModel();
  const pairs = [{ parent: 'netz', child: 'uv' }, { parent: 'uv', child: 'wallbox' }, { parent: 'netz', child: 'pv' }];
  assert.deepEqual([...model.relatedIds('uv', pairs)].sort(), ['netz', 'uv', 'wallbox']);
});

test('edgeFlow uses the child measurement, otherwise the signed subtree sum', () => {
  const model = loadModel();
  const energy = model.deviceEnergy({ entities: [
    entity('wallbox', 'w', 'wallbox', 1100), entity('bkw', 'b', 'pv', 600), entity('bat', 'p', 'battery', -300),
  ] });
  const children = model.childrenIndex([{ parent: 'netz', child: 'uv' }, { parent: 'uv', child: 'wallbox' }, { parent: 'uv', child: 'bkw' }, { parent: 'netz', child: 'bat' }]);
  assert.deepEqual(plain(model.edgeFlow('wallbox', energy, children)), { value: 1100, sum: false });
  assert.deepEqual(plain(model.edgeFlow('uv', energy, children)), { value: 500, sum: true });
  assert.deepEqual(plain(model.edgeFlow('bat', energy, children)), { value: -300, sum: false });
  assert.equal(model.edgeFlow('bms', energy, children), null, 'no data, no flow');
});

test('edgeFlow terminates on relation cycles and ignores flows below one watt', () => {
  const model = loadModel();
  const energy = model.deviceEnergy({ entities: [entity('c', 'x', 'load', 0.4)] });
  const children = model.childrenIndex([{ parent: 'a', child: 'b' }, { parent: 'b', child: 'a' }, { parent: 'b', child: 'c' }]);
  assert.equal(model.edgeFlow('a', energy, children), null);
});

test('edgeFlow applies the direction of each energy edge, also inside a subtree sum', () => {
  const model = loadModel();
  const energy = new Map([['a', { power: 100 }], ['b', { power: 50 }]]);
  const children = model.childrenIndex([{ parent: 'uv', child: 'a' }, { parent: 'uv', child: 'b' }]);
  const dirOf = (parent, child) => (child === 'b' ? 'reversed' : 'auto');
  assert.deepEqual(plain(model.edgeFlow('uv', energy, children, { dirOf })), { value: 50, sum: true });
  assert.deepEqual(plain(model.edgeFlow('b', energy, children, { dirOf, parentId: 'uv' })), { value: -50, sum: false });
  assert.deepEqual(plain(model.edgeFlow('uv', energy, children)), { value: 150, sum: true });
});

test('speed buckets, widths, labels and colours follow the draft', () => {
  const model = loadModel();
  assert.equal(model.speedBucket(299), 'slow');
  assert.equal(model.speedBucket(300), 'mid');
  assert.equal(model.speedBucket(1199), 'mid');
  assert.equal(model.speedBucket(1200), 'fast');
  assert.equal(model.flowWidth(5000, false), 2.6);
  assert.equal(model.flowWidth(0, true), 1.8);
  assert.equal(model.flowWidth(2500, true), 5.4);
  assert.equal(model.flowLabel({ value: 1100, sum: false }), '↓ 1,1 kW');
  assert.equal(model.flowLabel({ value: -532, sum: true }), 'Σ ↑ 532 W');
  const energy = model.deviceEnergy({ entities: [entity('pv', 'p', 'pv', 100)] });
  assert.equal(model.flowColorToken({ value: -100, sum: false }, energy.get('pv')), 'flow-pv');
  assert.equal(model.flowColorToken({ value: 100, sum: true }, undefined), 'flow-rest');
});

test('baseAssignment prefers the saved override, then the heuristic, then none', () => {
  const model = loadModel();
  const snapshot = {entities: [{entity_id: 'h', device_id: 'd', value: 5, role: {role: 'pv', scale: 1, source: 'heuristic'}}]};
  assert.equal(model.baseAssignment('o', {o: {role: 'load', scale: 2}}, snapshot).source, 'override');
  assert.equal(model.baseAssignment('o', {o: {role: 'load', scale: 2}}, snapshot).scale, 2);
  assert.equal(model.baseAssignment('h', {}, snapshot).role, 'pv');
  assert.equal(model.baseAssignment('h', {}, snapshot).source, 'heuristic');
  const none = model.baseAssignment('x', {x: {role: ''}}, snapshot);
  assert.equal(none.role, '');
  assert.equal(none.source, 'override');
  assert.equal(model.baseAssignment('y', {}, snapshot).source, 'none');
});

test('panelRows splits eligible entities from the rest and marks drafts and pins', () => {
  const model = loadModel();
  const device = {id: 'bkw', entities: [
    {unique_id: 'p', name: 'Leistung', unit_of_measurement: 'W', value: '600'},
    {unique_id: 'v', name: 'Spannung', unit_of_measurement: 'V', value: '230'},
  ]};
  const snapshot = {entities: [{entity_id: 'p', device_id: 'bkw', value: 600, role: {role: 'pv', scale: 1, source: 'heuristic'}}]};
  let view = model.panelRows({device, snapshot, saved: {}, drafts: {}});
  assert.equal(view.rows.length, 1);
  assert.equal(view.rows[0].source, 'heuristic');
  assert.equal(view.rows[0].canPin, true);
  assert.equal(view.others.length, 1);
  view = model.panelRows({device, snapshot, saved: {}, drafts: {p: {role: 'pv', scale: 1, invert: false, capacity_kwh: 0, pin: true}}});
  assert.equal(view.rows[0].source, 'draft');
  assert.equal(view.rows[0].dirty, true);
});

test('panelRows drops hidden rows without an effective role and keeps the rest', () => {
  const model = loadModel();
  const device = {id: 'bkw', entities: [
    {unique_id: 'p', name: 'Leistung', unit_of_measurement: 'W', value: '0'},
    {unique_id: 'q', name: 'Erzeugung', unit_of_measurement: 'W', value: '600'},
    {unique_id: 's', name: 'Schalter', unit_of_measurement: '', value: 'off'},
    {unique_id: 'v', name: 'Spannung', unit_of_measurement: 'V', value: '230'},
  ]};
  const snapshot = {entities: [{entity_id: 'q', device_id: 'bkw', value: 600, role: {role: 'pv', scale: 1, source: 'heuristic'}}]};
  const switchInfo = new Map([['s', {state: 'off', heuristic: false, channels: 1}]]);
  const saved = {p: {role: ''}, s: {role: ''}};
  const hidden = new Set(['p', 'q', 's', 'v']);
  const view = model.panelRows({device, snapshot, saved, drafts: {}, switchInfo, hidden});
  assert.deepEqual(plain(view.rows.map(row => row.id)), ['q'], 'p and s are hidden, q has the heuristic role');
  assert.equal(view.rows[0].source, 'heuristic');
  assert.deepEqual(plain(view.others.map(item => item.id)), ['v'], 'others are never filtered');
  const unhidden = model.panelRows({device, snapshot, saved, drafts: {}, switchInfo});
  assert.deepEqual(plain(unhidden.rows.map(row => row.id)), ['p', 'q', 's'], 'without hidden nothing is dropped');
});

test('panelRows keeps a hidden row once its draft gives it a role', () => {
  const model = loadModel();
  const device = {id: 'bkw', entities: [{unique_id: 'p', name: 'Leistung', unit_of_measurement: 'W', value: '0'}]};
  const hidden = new Set(['p']);
  const saved = {p: {role: ''}};
  assert.equal(model.panelRows({device, snapshot: {entities: []}, saved, drafts: {}, hidden}).rows.length, 0);
  const view = model.panelRows({device, snapshot: {entities: []}, saved, hidden,
    drafts: {p: {role: 'load', scale: 1, invert: false, capacity_kwh: 0}}});
  assert.equal(view.rows.length, 1);
  assert.equal(view.rows[0].source, 'draft');
  assert.equal(view.rows[0].assignment.role, 'load');
});

test('isDraftChange ignores an unchanged draft but counts a pin on a heuristic role', () => {
  const model = loadModel();
  const base = {role: 'pv', scale: 1, invert: false, capacity_kwh: 0, source: 'heuristic'};
  assert.equal(model.isDraftChange(base, {role: 'pv', scale: 1, invert: false, capacity_kwh: 0}), false);
  assert.equal(model.isDraftChange(base, {role: 'pv', scale: 1, invert: false, capacity_kwh: 0, pin: true}), true);
  assert.equal(model.isDraftChange(base, {role: 'pv', scale: 2, invert: false, capacity_kwh: 0}), true);
});

test('applyDrafts recomputes from the raw value and follows a live update', () => {
  const model = loadModel();
  const devices = [{id: 'd', entities: [{unique_id: 'p', unit_of_measurement: 'kW', value: '1.5'}]}];
  const live = {entities: [{entity_id: 'p', device_id: 'd', value: 3000, unit: 'W', role: {role: 'load', scale: 2, invert: false, source: 'override'}}]};
  const preview = model.applyDrafts(live, {p: {role: 'wallbox', scale: 1, invert: true, capacity_kwh: 0}}, devices);
  const entityPreview = preview.entities.find(item => item.entity_id === 'p');
  assert.equal(entityPreview.role.role, 'wallbox');
  assert.equal(entityPreview.value, -1500, 'raw = 3000 / 2, then inverted');
  assert.equal(live.entities[0].role.role, 'load', 'the input snapshot is untouched');
  const later = {entities: [{...live.entities[0], value: 4000}]};
  assert.equal(model.applyDrafts(later, {p: {role: 'wallbox', scale: 1, invert: true, capacity_kwh: 0}}, devices).entities[0].value, -2000);
});

test('applyDrafts adds an entity that had no role yet and drops one set to no role', () => {
  const model = loadModel();
  const devices = [{id: 'd', entities: [{unique_id: 'n', unit_of_measurement: 'W', value: '200'}]}];
  const snapshot = {entities: [{entity_id: 'r', device_id: 'd', value: 50, role: {role: 'pv', scale: 1, source: 'heuristic'}}]};
  const preview = model.applyDrafts(snapshot, {n: {role: 'heat_pump', scale: 1, invert: false, capacity_kwh: 0}, r: {role: '', scale: 1, invert: false, capacity_kwh: 0}}, devices);
  assert.deepEqual(preview.entities.map(item => item.entity_id), ['n']);
  assert.equal(preview.entities[0].value, 200);
  assert.equal(preview.entities[0].device_id, 'd');
});

test('assignmentPayload keeps only the fields of the role kind', () => {
  const model = loadModel();
  assert.deepEqual({...model.assignmentPayload({role: 'battery_soc', scale: 3, invert: true, capacity_kwh: 10})}, {role: 'battery_soc', capacity_kwh: 10});
  assert.deepEqual({...model.assignmentPayload({role: '', scale: 3, invert: true, capacity_kwh: 0})}, {role: ''});
  assert.deepEqual({...model.assignmentPayload({role: 'pv', scale: 1.5, invert: true, capacity_kwh: 0, pin: true})}, {role: 'pv', scale: 1.5, invert: true});
});

test('custom categories get their palette colour, icon and the sign of their base', () => {
  const model = loadModel();
  const categories = {werkstatt: {label: 'Werkstatt', base: 'consumer', color: 'cat_3', icon: 'mdi:home'}, bkw: {label: 'BKW', base: 'producer', color: 'cat_1', icon: 'mdi:solar-panel'}};
  assert.equal(model.roleMeta('custom:werkstatt', categories).color, 'flow-cat-3');
  assert.equal(model.roleMeta('custom:bkw', categories).toward(600), -600);
  assert.equal(model.roleMeta('custom:fehlt', categories), null);
  const energy = model.deviceEnergy({categories, entities: [{entity_id: 'w', device_id: 'w', value: 350, role: {role: 'custom:werkstatt', source: 'override'}}]});
  const entry = energy.get('w');
  assert.equal(entry.power, 350);
  const spec = model.ringSpec(entry, 'ok', true, {'mdi:home': '<path d="M1 1"/>'});
  assert.deepEqual([...spec.segments], ['flow-cat-3']);
  assert.equal(spec.iconMarkup, '<path d="M1 1"/>');
});

test('roleOptions lists custom categories after the standard roles, only for power', () => {
  const model = loadModel();
  const categories = {werkstatt: {label: 'Werkstatt', base: 'consumer', color: 'cat_1', icon: 'mdi:home'}};
  const options = model.roleOptions('W', categories);
  assert.equal(options[options.length - 1].value, 'custom:werkstatt');
  assert.equal(options[options.length - 1].group, 'custom');
  assert.equal(model.roleOptions('%', categories).some(option => option.group === 'custom'), false);
});

test('membershipPairs turns groups into parent/child pairs', () => {
  const model = loadModel();
  const pairs = model.membershipPairs({garage: {members: {devices: ['wb'], groups: ['bank']}}, bank: {members: {devices: ['saege'], groups: []}}});
  assert.deepEqual(JSON.parse(JSON.stringify(pairs)).sort((a, b) => a.child.localeCompare(b.child)), [
    {parent: 'group:garage', child: 'group:bank'},
    {parent: 'group:bank', child: 'saege'},
    {parent: 'group:garage', child: 'wb'},
  ]);
});

test('slugId transliterates and avoids collisions', () => {
  const model = loadModel();
  assert.equal(model.slugId('UV Garage', []), 'uv_garage');
  assert.equal(model.slugId('Küche & Bad', []), 'kueche_bad');
  assert.equal(model.slugId('UV Garage', ['uv_garage']), 'uv_garage_2');
  assert.equal(model.slugId('!!!', []), 'gruppe');
});

test('placeGroup centres above its members and moves right when taken', () => {
  const model = loadModel();
  const snap = value => value;
  const members = [{x: 400, y: 400}, {x: 600, y: 420}];
  assert.deepEqual({...model.placeGroup({memberPositions: members, allPositions: members, snap})}, {x: 500, y: 290});
  const taken = [...members, {x: 500, y: 290}];
  assert.deepEqual({...model.placeGroup({memberPositions: members, allPositions: taken, snap})}, {x: 640, y: 290});
  assert.deepEqual({...model.placeGroup({memberPositions: [], allPositions: members, snap})}, {x: 740, y: 400});
});

test('placeGroup treats a whole grid cell as taken, so it never lands beside a neighbour label', () => {
  const model = loadModel();
  const snap = value => value;
  const member = {x: 0, y: 200};
  const neighbour = {x: 90, y: 90};
  assert.deepEqual({...model.placeGroup({memberPositions: [member], allPositions: [member, neighbour], snap})}, {x: 280, y: 90});
});

test('placeDevices fills rows below the arrangement and needs an anchor', () => {
  const model = loadModel();
  const snap = value => value;
  const anchor = [{x: 0, y: 0}, {x: 280, y: 100}];
  assert.deepEqual(model.placeDevices({ids: ['a', 'b', 'c', 'd'], allPositions: anchor, snap}).map(spot => ({...spot})), [
    {id: 'a', x: 0, y: 210}, {id: 'b', x: 140, y: 210}, {id: 'c', x: 280, y: 210}, {id: 'd', x: 0, y: 320},
  ]);
  assert.equal(model.placeDevices({ids: ['a'], allPositions: [], snap}).length, 0);
});

test('helpTipPosition keeps a tooltip inside the panel, below its trigger or above when there is no room', () => {
  const model = loadModel();
  const panel = {left: 1000, top: 100, width: 352, height: 600};
  const tip = {width: 240, height: 60};
  // trigger near the left edge: the tip is pushed right instead of leaving the panel
  assert.deepEqual({...model.helpTipPosition({panel, trigger: {left: 1100, top: 200, width: 22, height: 22}, tip})}, {left: 12, top: 128});
  // trigger near the right edge
  assert.deepEqual({...model.helpTipPosition({panel, trigger: {left: 1320, top: 200, width: 22, height: 22}, tip})}, {left: 100, top: 128});
  // centred when there is room
  assert.deepEqual({...model.helpTipPosition({panel: {...panel, width: 600}, trigger: {left: 1289, top: 200, width: 22, height: 22}, tip})}, {left: 180, top: 128});
  // near the bottom it opens above
  assert.deepEqual({...model.helpTipPosition({panel, trigger: {left: 1100, top: 660, width: 22, height: 22}, tip})}, {left: 12, top: 494});
});

test('balanceValueText shows the house meter, else the house consumption', () => {
  const model = loadModel();
  assert.equal(model.balanceValueText(null), '');
  assert.match(model.balanceValueText({ has_load_meter: true, load_meter: 1200, load_total: 900, grid_import: 5000 }), /1,2 kW|1.2 kW/);
  assert.match(model.balanceValueText({ has_load_meter: false, load_meter: 0, load_total: 450, grid_import: 5000 }), /450 W/);
});

test('a detected switch is a role row with source heuristic and its state label', () => {
  const model = loadModel();
  const device = {id: 'plug', entities: [
    {unique_id: 'w', name: 'Leistung', unit_of_measurement: 'W', value: '0'},
    {unique_id: 's', name: 'Schalter', unit_of_measurement: '', value: 'off'},
    {unique_id: 'v', name: 'Spannung', unit_of_measurement: 'V', value: '230'},
  ]};
  const switchInfo = new Map([['s', {state: 'off', heuristic: true, channels: 1}]]);
  const view = model.panelRows({device, snapshot: {entities: []}, saved: {}, drafts: {}, switchInfo});
  const row = view.rows.find(item => item.id === 's');
  assert.ok(row, 'the switch is a row');
  assert.equal(row.unit, 'switch');
  assert.equal(row.assignment.role, 'switch');
  assert.equal(row.assignment.channel, 1);
  assert.equal(row.source, 'heuristic');
  assert.equal(row.valueText, 'Aus');
  assert.equal(row.consequence, '', 'no consequence callback means no text');
  assert.equal(view.others.some(item => item.id === 's'), false, 'the switch is not in others');
  assert.equal(view.others.some(item => item.id === 'v'), true, 'other non-power values stay in others');
});

test('panelRows takes the consequence text of a switch from the page callback', () => {
  const model = loadModel();
  const device = {id: 'plug', entities: [{unique_id: 's', name: 'Schalter', unit_of_measurement: '', value: 'off'}]};
  const switchInfo = new Map([['s', {state: 'off', heuristic: true, channels: 1}]]);
  const consequenceOf = id => (id === 's' ? '1 Gerät ohne Strom' : '');
  const view = model.panelRows({device, snapshot: {entities: []}, saved: {}, drafts: {}, switchInfo, consequenceOf});
  assert.equal(view.rows[0].consequence, '1 Gerät ohne Strom');
});

test('assignmentPayload writes channel only above 1 for the switch role', () => {
  const model = loadModel();
  assert.deepEqual({...model.assignmentPayload({role: 'switch', channel: 1})}, {role: 'switch'});
  assert.deepEqual({...model.assignmentPayload({role: 'switch', channel: 2})}, {role: 'switch', channel: 2});
  assert.deepEqual({...model.normalizeAssignment({role: 'switch'})}, {role: 'switch', scale: 1, invert: false, capacity_kwh: 0, channel: 1});
  assert.equal(model.normalizeAssignment({role: 'pv', channel: 3}).channel, 0, 'channel is 0 for power roles');
});

test('changing the channel of a switch is a draft change', () => {
  const model = loadModel();
  const base = {role: 'switch', scale: 1, invert: false, capacity_kwh: 0, channel: 1, source: 'override'};
  assert.equal(model.isDraftChange(base, {role: 'switch', channel: 1}), false);
  assert.equal(model.isDraftChange(base, {role: 'switch', channel: 2}), true);
});

test('roleOptions for a switch offers no role or the switch role only', () => {
  const model = loadModel();
  assert.deepEqual([...model.roleOptions('switch').map(option => option.value)], ['', 'switch']);
});

test('panel rows carry their sub-device, and only power rows offer one', () => {
  const model = loadModel();
  const device = { id: 'plug_b', name: 'Steckdose B', entities: [
    { unique_id: 'power_1', name: 'Waschmaschine', unit_of_measurement: 'W', value: '300' },
    { unique_id: 'power_2', name: 'Lampe', unit_of_measurement: 'kW', value: '0.2' },
    { unique_id: 'soc', name: 'Akku', unit_of_measurement: '%', value: '80' },
  ] };
  const sub = { id: 'sub:wm', label: 'Waschmaschine', icon: 'plug', device_id: 'plug_b', entity_id: 'power_1' };
  const { rows } = model.panelRows({ device, snapshot: null, saved: {}, drafts: {}, subDevices: [sub] });
  const byId = Object.fromEntries(rows.map(row => [row.id, row]));
  assert.deepEqual(plain(byId.power_1.subDevice), { id: 'sub:wm', label: 'Waschmaschine', icon: 'plug' });
  assert.equal(byId.power_1.canAddSub, true);
  assert.equal(byId.power_2.subDevice, null);
  assert.equal(byId.power_2.canAddSub, true);
  assert.equal(byId.soc.subDevice, null);
  assert.equal(byId.soc.canAddSub, false);
});

// A chain point as the snapshot carries it (ChainPointState), counting false unless set.
const chainPoint = (entity_id, device_id, value, extra = {}) => ({ entity_id, device_id, label: entity_id, value, has_value: true, freshness: 'fresh', counting: false, ...extra });
const chainSnapshot = (role, points, extra = {}) => ({ entities: [entity('A', 'plug', 'battery', 300)], chains: [
  { id: 'balkon', label: 'Balkonspeicher', role, counting: 'plug', direction: 'auto', points, segments: [], ...extra },
] });

test('deviceEnergy shows a reference point as a display value only', () => {
  const model = loadModel();
  const energy = model.deviceEnergy(chainSnapshot('battery', [chainPoint('plug', 'A', 300, { counting: true }), chainPoint('ac', 'B', 290)]));
  assert.equal(energy.get('B').power, 290);
  assert.deepEqual(plain(energy.get('B').roles), []);
  assert.deepEqual(plain(energy.get('B').byRole), {});
  assert.equal(energy.get('B').primaryRole, null);
  assert.equal(energy.get('A').power, 300);
  assert.deepEqual(plain(energy.get('A').roles), ['battery']);
  assert.deepEqual(plain(energy.get('A').byRole), { battery: 300 });
});

test('deviceEnergy does not add two points of a chain on one device', () => {
  const model = loadModel();
  const twoOnB = model.deviceEnergy(chainSnapshot('battery', [
    chainPoint('plug', 'A', 300, { counting: true }), chainPoint('ac', 'B', 290), chainPoint('dc', 'B', 260),
  ]));
  assert.equal(twoOnB.get('B').power, 290, 'the point nearer to the counting point wins');
  const sameDevice = model.deviceEnergy(chainSnapshot('battery', [
    chainPoint('plug', 'A', 300, { counting: true }), chainPoint('other', 'A', 280),
  ]));
  assert.equal(sameDevice.get('A').power, 300, 'the counting device keeps the value from the entities');
});

test('deviceEnergy skips stale or valueless reference points', () => {
  const model = loadModel();
  const energy = model.deviceEnergy(chainSnapshot('battery', [
    chainPoint('plug', 'A', 300, { counting: true }),
    chainPoint('old', 'B', 290, { freshness: 'stale' }),
    chainPoint('empty', 'C', 0, { has_value: false, freshness: 'missing' }),
  ]));
  assert.equal(energy.has('B'), false);
  assert.equal(energy.has('C'), false);
});

test('deviceEnergy keeps a device value when a chain has no role', () => {
  const model = loadModel();
  const energy = model.deviceEnergy(chainSnapshot('', [chainPoint('plug', 'A', 300, { counting: true }), chainPoint('ac', 'B', 290)]));
  assert.equal(energy.get('B').power, 290, 'without a role the value counts as toward the device');
  assert.deepEqual(plain(energy.get('B').roles), []);
});

test('panelRows marks a chain reference', () => {
  const model = loadModel();
  const device = {id: 'B', entities: [
    {unique_id: 'ac', name: 'Speicher AC', unit_of_measurement: 'W', value: '290'},
    {unique_id: 'x', name: 'Sonstiges', unit_of_measurement: 'W', value: '1'},
  ]};
  const chains = [{ id: 'balkon', label: 'Balkonspeicher', role: 'battery', counting: 'plug', direction: 'auto', segments: [],
    points: [chainPoint('plug', 'A', 300, { counting: true }), chainPoint('ac', 'B', 290)] }];
  const view = model.panelRows({device, snapshot: {entities: []}, saved: {}, drafts: {}, chains});
  const reference = view.rows.find(row => row.id === 'ac');
  assert.equal(reference.chainReference, 'Balkonspeicher');
  assert.equal(reference.name, 'Speicher AC');
  assert.equal(reference.valueText, '290 W');
  assert.equal(reference.assignment.role, '');
  assert.equal(view.rows.find(row => row.id === 'x').chainReference, '');
});

test('a substituted counting point is marked on the node and on its edge, its reference point stays live', () => {
  const model = loadModel();
  const snapshot = {
    entities: [{ entity_id: 'plug_p', device_id: 'plug', value: 412, unit: 'W', role: { role: 'battery', source: 'override' } }],
    chains: [{ substitute_from: 'inv_p', role: 'battery', points: [
      { entity_id: 'plug_p', device_id: 'plug', counting: true, has_value: true, value: 425, freshness: 'stale' },
      { entity_id: 'inv_p', device_id: 'inv', counting: false, has_value: true, value: 412, freshness: 'fresh' },
    ] }],
  };
  const energy = model.deviceEnergy(snapshot);
  const plug = energy.get('plug');
  assert.ok(model.nodeValueText({}, plug).startsWith('≈ '));
  assert.ok(model.substituteNote(plug, id => `Gerät ${id}`).includes('Gerät inv'));
  const spec = model.ringSpec(plug, 'down', true);
  assert.deepEqual([...spec.segments], ['flow-substitute']);
  assert.equal(spec.dashed, true);
  const flow = model.edgeFlow('plug', energy, new Map());
  assert.equal(flow.substitute, true);
  assert.equal(model.flowLabel(flow).includes('≈'), true);
  assert.equal(model.flowColorToken(flow, plug), 'flow-substitute');
  assert.equal(model.nodeValueText({ entities: [{ value: 1, unit_of_measurement: 'W' }] }, energy.get('inv')), model.formatPower(412), 'live, not the device list');
  assert.equal(model.substituteNote(energy.get('inv'), id => id), '');
});

test('segmentLosses adds the segments of one device pair', () => {
  const model = loadModel();
  const chains = [
    { id: 'balkon', label: 'Balkon', points: [chainPoint('pa1', 'A', 0, { counting: true }), chainPoint('pb1', 'B', 0)], segments: [{ from: 'pa1', to: 'pb1', available: true, loss_w: 9 }] },
    // Direction does not matter: the second chain runs from B to A.
    { id: 'speicher', label: 'Speicher', points: [chainPoint('pb2', 'B', 0, { counting: true }), chainPoint('pa2', 'A', 0)], segments: [{ from: 'pb2', to: 'pa2', available: true, loss_w: 3 }] },
  ];
  assert.deepEqual(plain(model.segmentLosses(chains)), [{ a: 'A', b: 'B', lossW: 12 }]);
});

test('segmentLosses skips segments inside a device and unavailable ones', () => {
  const model = loadModel();
  const chains = [
    { id: 'x', label: 'X', points: [chainPoint('c1', 'C', 0, { counting: true }), chainPoint('c2', 'C', 0), chainPoint('d1', 'D', 0)], segments: [
      { from: 'c1', to: 'c2', available: true, loss_w: 5 },
      { from: 'c2', to: 'd1', available: false, loss_w: 0 },
    ] },
  ];
  assert.deepEqual(plain(model.segmentLosses(chains)), []);
});

test('segmentLosses tolerates a snapshot without chains', () => {
  const model = loadModel();
  assert.deepEqual(plain(model.segmentLosses(undefined)), []);
});

const finding = (kind, from, to) => ({ kind, chain_id: 'c', chain_label: 'C', since: '2026-11-01T00:00:00Z', from, ...(to ? { to } : {}) });

test('chainFindings marks all involved devices once', () => {
  const model = loadModel();
  const drift = { id: 'balkon', label: 'Balkon', segments: [], points: [chainPoint('pa', 'A', 0), chainPoint('pb', 'B', 0)], findings: [finding('drift', 'pa', 'pb')] };
  const result = model.chainFindings([drift]);
  assert.deepEqual([...result.byDevice.keys()].sort(), ['A', 'B']);
  assert.equal(result.byDevice.get('A')[0].finding.kind, 'drift');
  assert.equal(result.byDevice.get('B')[0].chain.id, 'balkon');
  assert.deepEqual(plain(result.pairs), [{ a: 'A', b: 'B' }]);
});

test('chainFindings names one device and no pair for a frozen value or a section inside a device', () => {
  const model = loadModel();
  const frozen = { id: 'pv', label: 'PV', segments: [], points: [chainPoint('p1', 'A', 0)], findings: [finding('frozen', 'p1')] };
  const inside = { id: 'x', label: 'X', segments: [], points: [chainPoint('c1', 'C', 0), chainPoint('c2', 'C', 0)], findings: [finding('drift', 'c1', 'c2')] };
  const result = model.chainFindings([frozen, inside]);
  assert.deepEqual([...result.byDevice.keys()], ['A', 'C']);
  assert.deepEqual(plain(result.pairs), []);
});

test('chainFindings keeps every finding of one device and one pair once', () => {
  const model = loadModel();
  const chain = { id: 'b', label: 'B', segments: [], points: [chainPoint('pa', 'A', 0), chainPoint('pb', 'B', 0)], findings: [finding('drift', 'pa', 'pb'), finding('sign', 'pb', 'pa')] };
  const other = { id: 'o', label: 'O', segments: [], points: [chainPoint('qa', 'B', 0), chainPoint('qb', 'A', 0)], findings: [finding('frozen', 'qa')] };
  const result = model.chainFindings([chain, other]);
  assert.equal(result.byDevice.get('A').length, 2);
  assert.equal(result.byDevice.get('B').length, 3);
  assert.deepEqual(plain(result.pairs), [{ a: 'A', b: 'B' }]);
});

test('chainFindings is empty without chains or findings', () => {
  const model = loadModel();
  for (const chains of [undefined, [], [{ id: 'x', points: [chainPoint('p', 'A', 0)] }]]) {
    const result = model.chainFindings(chains);
    assert.equal(result.byDevice.size, 0);
    assert.deepEqual(plain(result.pairs), []);
  }
});

test('deviceEnergy shows the measured reading of a shared point, not its share, and counts it once', () => {
  const model = loadModel();
  const shared = chainPoint('bat', 'B', 100, { shared_with: 'other', share: 'distributed', measured_w: 300 });
  const chains = [
    { id: 'c1', label: 'Ladung', role: '', counting: 'plug', direction: 'auto', segments: [], points: [chainPoint('plug', 'A', 300, { counting: true }), shared] },
    { id: 'c2', label: 'Entladung', role: '', counting: 'inv', direction: 'auto', segments: [], points: [chainPoint('inv', 'C', 280, { counting: true }), chainPoint('bat', 'B', 100, { shared_with: 'plug', share: 'distributed', measured_w: 300 })] },
  ];
  const energy = model.deviceEnergy({ entities: [entity('A', 'plug', 'battery', 300)], chains });
  assert.equal(energy.get('B').power, 300, 'the reading, once, not the share');
});
