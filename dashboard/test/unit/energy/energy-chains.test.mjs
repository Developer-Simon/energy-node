import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';
import { JSDOM } from 'jsdom';
import { installI18n } from '../../helpers/i18n.mjs';
import { jsPath } from '../../helpers/paths.mjs';


function loadWindow() {
  const dom = new JSDOM('<!doctype html><html><body></body></html>', { runScripts: 'outside-only' });
  installI18n(dom.window);
  const context = dom.getInternalVMContext();
  for (const name of ['devicemap-model.js', 'energy-chains.js']) {
    vm.runInContext(fs.readFileSync(jsPath(name), 'utf8'), context);
  }
  return dom.window;
}
function load() {
  return loadWindow().EnergyChains;
}
const plain = value => JSON.parse(JSON.stringify(value));

const labels = {
  'plug_balkon_power': 'Plug Balkon',
  'storage_ac_power': 'Speicher AC',
  'storage_dc_power': 'DC',
  'meter_power': 'Hausanschluss',
};
const labelOf = id => labels[id] || '';

test('insertPoint places the entity at the index and keeps the counting point', () => {
  const ec = load();
  const chain = {label: 'x', points: ['a', 'c'], counting: 'a'};
  assert.deepEqual(plain(ec.insertPoint(chain, 1, 'b')), {label: 'x', points: ['a', 'b', 'c'], counting: 'a'});
  assert.deepEqual(plain(ec.insertPoint(chain, 2, 'd')), {label: 'x', points: ['a', 'c', 'd'], counting: 'a'});
  assert.deepEqual(plain(ec.insertPoint(chain, 0, 'z')), {label: 'x', points: ['z', 'a', 'c'], counting: 'a'});
  assert.deepEqual(plain(chain), {label: 'x', points: ['a', 'c'], counting: 'a'}, 'the input stays untouched');
});

test('removePoint hands counting on and refuses to go below two points', () => {
  const ec = load();
  const chain = {label: 'x', points: ['a', 'b', 'c'], counting: 'a'};
  assert.deepEqual(plain(ec.removePoint(chain, 'a')), {label: 'x', points: ['b', 'c'], counting: 'b'});
  assert.equal(ec.removePoint({label: 'x', points: ['a', 'b'], counting: 'a'}, 'b'), null);
  assert.deepEqual(plain(ec.removePoint(chain, 'c')), {label: 'x', points: ['a', 'b'], counting: 'a'}, 'a non counting point keeps counting');
  assert.deepEqual(plain(chain), {label: 'x', points: ['a', 'b', 'c'], counting: 'a'}, 'the input stays untouched');
});

test('setCounting changes the counting point only among the points', () => {
  const ec = load();
  const chain = {label: 'x', points: ['a', 'b'], counting: 'a'};
  assert.deepEqual(plain(ec.setCounting(chain, 'b')), {label: 'x', points: ['a', 'b'], counting: 'b'});
  assert.deepEqual(plain(ec.setCounting(chain, 'elsewhere')), {label: 'x', points: ['a', 'b'], counting: 'a'});
  assert.deepEqual(plain(chain), {label: 'x', points: ['a', 'b'], counting: 'a'}, 'the input stays untouched');
});

test('chainOf returns the chain that lists the entity or null', () => {
  const ec = load();
  const chains = {
    second: {label: 'B', points: ['c', 'd'], counting: 'c'},
    first: {label: 'A', points: ['a', 'b'], counting: 'a'},
  };
  assert.deepEqual(plain(ec.chainOf(chains, 'b')), {id: 'first', chain: {label: 'A', points: ['a', 'b'], counting: 'a'}});
  assert.deepEqual(plain(ec.chainOf(chains, 'd')), {id: 'second', chain: {label: 'B', points: ['c', 'd'], counting: 'c'}});
  assert.equal(ec.chainOf(chains, 'nope'), null);
  assert.equal(ec.chainOf({}, 'a'), null);
  assert.equal(ec.chainOf(null, 'a'), null);
});

test('isReference is true only for measuring points that do not count', () => {
  const ec = load();
  const chains = {main: {label: 'A', points: ['a', 'b'], counting: 'a'}};
  assert.equal(ec.isReference(chains, 'a'), false, 'the counting point is not a reference');
  assert.equal(ec.isReference(chains, 'b'), true);
  assert.equal(ec.isReference(chains, 'other'), false);
  assert.equal(ec.isReference({}, 'b'), false);
  assert.equal(ec.isReference(null, 'b'), false);
});

test('shortPath joins the labels of the points with arrows', () => {
  const ec = load();
  const chain = {label: 'x', points: ['plug_balkon_power', 'storage_ac_power', 'storage_dc_power'], counting: 'plug_balkon_power'};
  assert.equal(ec.shortPath(chain, labelOf), 'Plug Balkon → Speicher AC → DC');
  assert.equal(ec.shortPath({label: 'x', points: ['meter_power'], counting: 'meter_power'}, labelOf), 'Hausanschluss');
  assert.equal(ec.shortPath({label: 'x', points: ['unknown_power', 'meter_power'], counting: 'unknown_power'}, labelOf), 'unknown_power → Hausanschluss', 'an empty label falls back to the entity ID');
});

test('lossText shows the loss with the efficiency, without it or as a dash', () => {
  const ec = load();
  assert.equal(ec.lossText({available: true, loss_w: 9, efficiency: 0.97}), '−9 W · 97 %');
  assert.equal(ec.lossText({available: true, loss_w: 9}), '−9 W');
  assert.equal(ec.lossText({available: true, loss_w: 1500, efficiency: 0.5}), '−1,5 kW · 50 %');
  assert.equal(ec.lossText({available: true, loss_w: 0}), '0 W');
  assert.equal(ec.lossText({available: true, loss_w: -9}), '+9 W', 'a negative loss reads as a gain');
  assert.equal(ec.lossText({available: false}), '–');
  assert.equal(ec.lossText(null), '–');
});

test('pickerItems leaves out chain members and non power rows', () => {
  const ec = load();
  const entities = [
    {id: 'plug_balkon_power', name: 'Plug Balkon', section: 'Shelly', valueText: '12 W', iconMarkup: '<i></i>', unit_of_measurement: 'W'},
    {id: 'storage_ac_power', name: 'Speicher AC', section: 'Hersteller', valueText: '', iconMarkup: '', unit_of_measurement: 'kW'},
    {id: 'meter_power', name: 'Hausanschluss', section: '', valueText: '', iconMarkup: '', unit_of_measurement: 'W'},
    {id: 'plug_balkon_energy', name: 'Energie', section: 'Shelly', valueText: '', iconMarkup: '', unit_of_measurement: 'kWh'},
    {id: 'plug_balkon_voltage', name: 'Spannung', section: 'Shelly', valueText: '', iconMarkup: '', unit_of_measurement: 'V'},
    {id: 'bare_power', name: 'Ohne Einheit', section: '', valueText: ''},
  ];
  const chains = {main: {label: 'A', points: ['plug_balkon_power', 'storage_ac_power'], counting: 'plug_balkon_power'}};
  assert.deepEqual(plain(ec.pickerItems(entities, chains)), [
    {id: 'meter_power', kind: 'device', name: 'Hausanschluss', section: '', valueText: '', iconMarkup: '', memberOf: ''},
  ]);
  assert.deepEqual(plain(ec.pickerItems(entities, {})).map(item => item.id), ['plug_balkon_power', 'storage_ac_power', 'meter_power']);
  assert.deepEqual(plain(ec.pickerItems([], {})), []);
});

test('edgeChange creates a chain when both ends are free', () => {
  const ec = load();
  const result = ec.edgeChange({chains: {}, upstream: 'up', downstream: 'down', label: 'Neue Kette'});
  assert.deepEqual(plain(result), {action: 'create', body: {label: 'Neue Kette', points: ['up', 'down'], counting: 'up'}});
});

test('edgeChange adds a free downstream point right behind an upstream point in a chain', () => {
  const ec = load();
  const chains = {main: {label: 'A', points: ['up', 'other'], counting: 'up', direction: 'reversed'}};
  const result = ec.edgeChange({chains, upstream: 'up', downstream: 'down', label: 'x'});
  assert.deepEqual(plain(result), {
    action: 'update',
    id: 'main',
    body: {label: 'A', points: ['up', 'down', 'other'], counting: 'up', direction: 'reversed'},
  });
});

test('edgeChange adds a free upstream point right in front of a downstream point in a chain', () => {
  const ec = load();
  const chains = {main: {label: 'A', points: ['other', 'down'], counting: 'other'}};
  const result = ec.edgeChange({chains, upstream: 'up', downstream: 'down', label: 'x'});
  assert.deepEqual(plain(result), {
    action: 'update',
    id: 'main',
    body: {label: 'A', points: ['other', 'up', 'down'], counting: 'other'},
  });
});

test('edgeChange does nothing when both ends are already neighbours in one chain', () => {
  const ec = load();
  const chains = {main: {label: 'A', points: ['up', 'down', 'x'], counting: 'up'}};
  assert.deepEqual(plain(ec.edgeChange({chains, upstream: 'up', downstream: 'down', label: 'x'})), {action: 'none'});
});

test('edgeChange reports a conflict for different chains or points that are not neighbours', () => {
  const ec = load();
  const chains = {
    first: {label: 'A', points: ['up', 'x'], counting: 'up'},
    second: {label: 'B', points: ['down', 'y'], counting: 'down'},
  };
  assert.deepEqual(plain(ec.edgeChange({chains, upstream: 'up', downstream: 'down', label: 'x'})), {action: 'conflict'});

  const apart = {main: {label: 'A', points: ['up', 'x', 'down'], counting: 'up'}};
  assert.deepEqual(plain(ec.edgeChange({chains: apart, upstream: 'up', downstream: 'down', label: 'x'})), {action: 'conflict'});
});

test('linkBetween finds direct neighbours in either order and ignores points further apart', () => {
  const chains = {m: {label: 'Speicher', points: ['plug', 'inverter', 'battery'], counting: 'plug'}};
  const {linkBetween} = load();
  assert.deepEqual({...linkBetween(chains, ['plug'], ['inverter'])}, {id: 'm', label: 'Speicher', upstream: 'plug', downstream: 'inverter'});
  assert.deepEqual({...linkBetween(chains, ['battery'], ['inverter'])}, {id: 'm', label: 'Speicher', upstream: 'inverter', downstream: 'battery'});
  assert.equal(linkBetween(chains, ['plug'], ['battery']), null);
  assert.equal(linkBetween(chains, ['other'], ['inverter']), null);
});

const findingChain = {
  label: 'Balkon',
  points: [
    { entity_id: 'plug_balkon_power', label: 'Plug Balkon', has_value: true, value: 12 },
    { entity_id: 'storage_ac_power', label: 'Speicher AC', has_value: true, value: 40 },
  ],
};
const since = '2026-11-06T10:00:00Z';

test('findingText names chain and points for every kind', () => {
  const window = loadWindow();
  const ec = window.EnergyChains;
  const when = window.I18n.formatDateTime(new Date(since));
  const drift = { kind: 'drift', chain_id: 'm', from: 'plug_balkon_power', to: 'storage_ac_power', since };
  assert.equal(ec.findingText(findingChain, drift), `Balkon: Der Verlust zwischen Plug Balkon und Speicher AC liegt seit ${when} außerhalb des Normalbereichs.`);
  const frozen = { kind: 'frozen', chain_id: 'm', from: 'plug_balkon_power', since };
  assert.equal(ec.findingText(findingChain, frozen), `Balkon: Plug Balkon bleibt seit ${when} unverändert, obwohl sich andere Messpunkte bewegen.`);
  const contradiction = { kind: 'contradiction', chain_id: 'm', from: 'plug_balkon_power', to: 'storage_ac_power', since };
  assert.equal(ec.findingText(findingChain, contradiction), 'Balkon: Plug Balkon meldet Leistung, Speicher AC meldet 0 W oder ist aus.');
  const sign = { kind: 'sign', chain_id: 'm', from: 'plug_balkon_power', to: 'storage_ac_power', since };
  assert.equal(ec.findingText(findingChain, sign), 'Balkon: Plug Balkon und Speicher AC melden entgegengesetzte Vorzeichen.');
  const unit = { kind: 'unit', chain_id: 'm', from: 'plug_balkon_power', to: 'storage_ac_power', since };
  assert.equal(ec.findingText(findingChain, unit), 'Balkon: Plug Balkon und Speicher AC liegen um den Faktor 1000 auseinander.');
});

test('findingTitle joins the chain label and the short kind title', () => {
  const window = loadWindow();
  const drift = { kind: 'drift', chain_id: 'm', from: 'plug_balkon_power', to: 'storage_ac_power', since };
  assert.equal(window.EnergyChains.findingTitle(findingChain, drift), `Balkon · ${window.I18n.t('diagnostics.rule.chain_drift.title')}`);
  const unnamed = { kind: 'sign', chain_id: 'm', chain_label: 'Dach', from: 'a', to: 'b', since };
  assert.equal(window.EnergyChains.findingTitle({}, unnamed), `Dach · ${window.I18n.t('diagnostics.rule.chain_sign.title')}`);
});

test('findingText shows the raw ID for an entity the chain does not name', () => {
  const ec = load();
  const finding = { kind: 'sign', chain_id: 'm', from: 'unknown_power', to: 'storage_ac_power', since };
  const text = ec.findingText(findingChain, finding);
  assert.ok(text.includes('unknown_power und Speicher AC'), text);
  assert.ok(!text.includes('undefined'), text);
});

test('suggestionText names the point for an inversion and formats the factor locally', () => {
  const ec = load();
  const invert = { kind: 'sign', from: 'a', to: 'b', since, suggestion: { entity_id: 'storage_ac_power', invert: true } };
  assert.equal(ec.suggestionText(findingChain, invert), 'Vorschlag: bei Speicher AC das Vorzeichen umkehren.');
  const big = { kind: 'unit', from: 'a', to: 'b', since, suggestion: { entity_id: 'plug_balkon_power', scale_factor: 1000 } };
  assert.equal(ec.suggestionText(findingChain, big), 'Vorschlag: bei Plug Balkon den Faktor mit 1000 multiplizieren.');
  const small = { kind: 'unit', from: 'a', to: 'b', since, suggestion: { entity_id: 'plug_balkon_power', scale_factor: 0.001 } };
  assert.equal(ec.suggestionText(findingChain, small), 'Vorschlag: bei Plug Balkon den Faktor mit 0,001 multiplizieren.');
});

test('suggestionText is empty without a suggestion', () => {
  const ec = load();
  assert.equal(ec.suggestionText(findingChain, { kind: 'frozen', from: 'a', since }), '');
});

test('allFindings flattens the findings in the server order', () => {
  const ec = load();
  const chainStates = {
    b: { id: 'b', label: 'B', findings: [{ kind: 'sign', from: 'x', to: 'y' }] },
    a: {
      id: 'a',
      label: 'A',
      findings: [
        { kind: 'drift', from: 'p', to: 'q' },
        { kind: 'drift', from: 'c', to: 'd' },
        { kind: 'unit', from: 'z', to: 'w' },
        { kind: 'frozen', from: 'p' },
      ],
    },
    c: { id: 'c', label: 'C' },
  };
  const got = plain(ec.allFindings(chainStates).map(({ chain, finding }) => [chain.id, finding.kind, finding.from]));
  assert.deepEqual(got, [
    ['a', 'unit', 'z'],
    ['a', 'frozen', 'p'],
    ['a', 'drift', 'c'],
    ['a', 'drift', 'p'],
    ['b', 'sign', 'x'],
  ]);
  assert.deepEqual(plain(ec.allFindings({})), []);
  assert.deepEqual(plain(ec.allFindings(null)), []);
});

test('groupFindings puts the findings of one chain into one group in the order of first appearance', () => {
  const ec = load();
  const items = [
    { chain: { id: 'b', label: 'B' }, finding: { kind: 'sign', from: 'x', to: 'y' } },
    { chain: { id: 'a', label: 'A' }, finding: { kind: 'unit', from: 'z', to: 'w' } },
    { chain: { id: 'b', label: 'B' }, finding: { kind: 'drift', from: 'p', to: 'q' } },
  ];
  const groups = ec.groupFindings(items);
  assert.deepEqual(plain(groups.map(group => group.key)), ['b', 'a']);
  assert.equal(groups[0].chain.label, 'B');
  assert.deepEqual(plain(groups[0].findings.map(finding => finding.kind)), ['sign', 'drift']);
  assert.deepEqual(plain(groups[1].findings.map(finding => finding.kind)), ['unit']);
  assert.deepEqual(plain(ec.groupFindings([])), []);
  assert.deepEqual(plain(ec.groupFindings(null)), []);
});

test('groupTitle is the finding title for one finding and the chain with the count for several', () => {
  const window = loadWindow();
  const ec = window.EnergyChains;
  const drift = { kind: 'drift', chain_id: 'm', from: 'plug_balkon_power', to: 'storage_ac_power', since };
  const sign = { kind: 'sign', chain_id: 'm', from: 'plug_balkon_power', to: 'storage_ac_power', since };
  assert.equal(ec.groupTitle({ key: 'm', chain: findingChain, findings: [drift] }), `Balkon · ${window.I18n.t('diagnostics.rule.chain_drift.title')}`);
  const several = ec.groupTitle({ key: 'm', chain: findingChain, findings: [drift, sign] });
  assert.equal(several, window.I18n.t('chains.finding.group_title', { chain: 'Balkon', n: 2 }));
  assert.ok(several.startsWith('Balkon · '), several);
  assert.ok(several.includes('2'), several);
});

test('chainsOf lists every chain that holds the entity, sorted by ID', () => {
  const ec = load();
  const chains = {
    b: {label: 'B', points: ['x', 'p'], counting: 'x'},
    a: {label: 'A', points: ['p', 'y'], counting: 'p'},
    c: {label: 'C', points: ['z', 'w'], counting: 'z'},
  };
  assert.deepEqual(plain(ec.chainsOf(chains, 'p')).map(m => m.id), ['a', 'b']);
  assert.deepEqual(plain(ec.chainsOf(chains, 'z')).map(m => m.id), ['c']);
  assert.deepEqual(plain(ec.chainsOf(chains, 'free')), []);
});

test('canShare offers only an end of one chain that shares nothing yet', () => {
  const ec = load();
  const chains = {
    a: {label: 'A', points: ['p1', 'p2'], counting: 'p1'},
    b: {label: 'B', points: ['s1', 'm', 's2'], counting: 's1'},
  };
  assert.equal(ec.canShare(chains, 'p2').id, 'a', 'the end of a chain is shareable');
  assert.equal(ec.canShare(chains, 's2').id, 'b', 'the other end too');
  assert.equal(ec.canShare(chains, 'm'), null, 'a middle point is not shareable');
  assert.equal(ec.canShare(chains, 'free'), null, 'a free entity is not shareable');
  const shared = {
    a: {label: 'A', points: ['p1', 'p2'], counting: 'p1'},
    b: {label: 'B', points: ['p2', 's1'], counting: 's1'},
  };
  assert.equal(ec.canShare(shared, 'p1'), null, 'a chain that already shares offers no end');
  assert.equal(ec.canShare(shared, 's1'), null, 'the other chain already shares too');
});

test('pickerItems offers shareable ends with the other chain as memberOf when creating a chain', () => {
  const ec = load();
  const entities = [
    {id: 'p2', name: 'Plug', section: '', valueText: '', iconMarkup: '', unit_of_measurement: 'W'},
    {id: 'm', name: 'Mitte', section: '', valueText: '', iconMarkup: '', unit_of_measurement: 'W'},
    {id: 's1', name: 'Speicher', section: '', valueText: '', iconMarkup: '', unit_of_measurement: 'W'},
    {id: 'free', name: 'Frei', section: '', valueText: '', iconMarkup: '', unit_of_measurement: 'W'},
    {id: 'p1', name: 'Plug 1', section: '', valueText: '', iconMarkup: '', unit_of_measurement: 'W'},
  ];
  const chains = {
    a: {label: 'Balkon', points: ['p1', 'p2'], counting: 'p1'},
    b: {label: 'Speicher', points: ['s1', 'm', 's2'], counting: 's1'},
  };
  const items = plain(ec.pickerItems(entities, chains, {}));
  assert.deepEqual(items.map(item => [item.id, item.memberOf]), [
    ['p2', 'Balkon'], ['s1', 'Speicher'], ['free', ''], ['p1', 'Balkon'],
  ]);
  assert.deepEqual(plain(ec.pickerItems(entities, chains)).map(item => item.id), ['free'], 'without a target only free entities, as before');
});

test('pickerItems words the chain of an offered shared end as memberText, other items keep memberOf only', () => {
  const ec = load();
  const entities = [
    {id: 'p2', name: 'Plug', section: '', valueText: '', iconMarkup: '', unit_of_measurement: 'W'},
    {id: 'free', name: 'Frei', section: '', valueText: '', iconMarkup: '', unit_of_measurement: 'W'},
  ];
  const chains = {a: {label: 'Balkon', points: ['p1', 'p2'], counting: 'p1'}};
  const items = plain(ec.pickerItems(entities, chains, {}));
  assert.equal(items.find(item => item.id === 'p2').memberText, 'auch in „Balkon“');
  assert.equal(items.find(item => item.id === 'free').memberText, undefined);
});

test('pickerItems offers shared ends only at the start or the end of the target chain', () => {
  const ec = load();
  const entities = [
    {id: 'p2', name: 'Plug', section: '', valueText: '', iconMarkup: '', unit_of_measurement: 'W'},
    {id: 's1', name: 'Speicher', section: '', valueText: '', iconMarkup: '', unit_of_measurement: 'W'},
    {id: 'free', name: 'Frei', section: '', valueText: '', iconMarkup: '', unit_of_measurement: 'W'},
    {id: 'p1', name: 'Plug 1', section: '', valueText: '', iconMarkup: '', unit_of_measurement: 'W'},
  ];
  const chains = {
    a: {label: 'Balkon', points: ['p1', 'p2'], counting: 'p1'},
    b: {label: 'Speicher', points: ['s1', 'm', 's2'], counting: 's1'},
    c: {label: 'Neu', points: ['x', 'y'], counting: 'x'},
  };
  const ids = target => plain(ec.pickerItems(entities, chains, target)).map(item => item.id);
  assert.deepEqual(ids({id: 'c', index: 0}), ['p2', 's1', 'free', 'p1'], 'position 0 offers the ends');
  assert.deepEqual(ids({id: 'c', index: 2}), ['p2', 's1', 'free', 'p1'], 'the end offers the ends');
  assert.deepEqual(ids({id: 'c', index: 1}), ['free'], 'the middle offers no shared end');
  assert.deepEqual(ids({id: 'a', index: 0}), ['s1', 'free'], 'the points of the own chain are left out');
});

test('pickerItems offers no shared end when the target chain already shares', () => {
  const ec = load();
  const entities = [
    {id: 'p2', name: 'Plug', section: '', valueText: '', iconMarkup: '', unit_of_measurement: 'W'},
    {id: 's1', name: 'Speicher', section: '', valueText: '', iconMarkup: '', unit_of_measurement: 'W'},
    {id: 'free', name: 'Frei', section: '', valueText: '', iconMarkup: '', unit_of_measurement: 'W'},
  ];
  const chains = {
    a: {label: 'Balkon', points: ['p1', 'p2'], counting: 'p1'},
    b: {label: 'Speicher', points: ['s1', 'm'], counting: 's1'},
    d: {label: 'Neu', points: ['x', 's1'], counting: 'x'},
  };
  assert.deepEqual(plain(ec.pickerItems(entities, chains, {id: 'd', index: 0})).map(item => item.id), ['free']);
});

test('joinDirection reverses an end on the same side and keeps the direction otherwise', () => {
  const ec = load();
  const chains = {
    a: {label: 'A', points: ['p1', 'p2'], counting: 'p1'},
    b: {label: 'B', points: ['s1', 'm', 's2'], counting: 's1'},
  };
  assert.equal(ec.joinDirection(chains, undefined, {points: ['x', 's2'], direction: ''}), 'reversed', 'end to end');
  assert.equal(ec.joinDirection(chains, undefined, {points: ['s1', 'x'], direction: 'auto'}), 'reversed', 'start to start');
  assert.equal(ec.joinDirection(chains, undefined, {points: ['x', 's1'], direction: 'auto'}), 'auto', 'end to start keeps the direction');
  assert.equal(ec.joinDirection(chains, undefined, {points: ['x', 's2'], direction: 'fixed_down'}), 'fixed_down', 'a set direction is kept');
  assert.equal(ec.joinDirection(chains, 'c', {points: ['x', 's2']}), 'reversed', 'an edited chain without direction reverses too');
});

test('shareText shows the distributed share with an approximation sign', () => {
  const ec = load();
  assert.equal(ec.shareText({value: 469, share: 'distributed'}), '≈ 469 W');
  assert.equal(ec.shareText({value: -469, share: 'distributed'}), '≈ 469 W', 'the sign does not show');
  assert.equal(ec.shareText({value: 469, share: 'exact'}), '');
  assert.equal(ec.shareText({value: 469}), '');
});

test('edgeModes offers extend and share for a free end next to a chain end', () => {
  const ec = load();
  const chains = {a: {label: 'A', points: ['p1', 'p2'], counting: 'p1', direction: 'auto'}};
  assert.deepEqual(plain(ec.edgeModes({chains, upstream: 'p1', downstream: 'free'})), ['extend', 'share']);
  assert.deepEqual(plain(ec.edgeModes({chains, upstream: 'free', downstream: 'p2'})), ['extend', 'share']);
});

test('edgeModes offers only extend for a point in the middle of a chain', () => {
  const ec = load();
  const chains = {a: {label: 'A', points: ['p1', 'm', 'p2'], counting: 'p1', direction: 'auto'}};
  assert.deepEqual(plain(ec.edgeModes({chains, upstream: 'm', downstream: 'free'})), ['extend']);
});

test('edgeModes offers nothing for a shared point or two free points', () => {
  const ec = load();
  const chains = {
    a: {label: 'A', points: ['p1', 'p2'], counting: 'p1', direction: 'auto'},
    b: {label: 'B', points: ['p2', 'q'], counting: 'p2', direction: 'auto'},
  };
  assert.deepEqual(plain(ec.edgeModes({chains, upstream: 'p2', downstream: 'free'})), []);
  assert.deepEqual(plain(ec.edgeModes({chains, upstream: 'x', downstream: 'y'})), []);
});

test('edgeChange share adds the free end as a second chain on the chain end', () => {
  const ec = load();
  const chains = {a: {label: 'Balkon', points: ['p1', 'p2'], counting: 'p1', direction: 'auto'}};
  assert.deepEqual(plain(ec.edgeChange({chains, upstream: 'p1', downstream: 'x', label: 'Zweite', mode: 'share'})), {
    action: 'create',
    body: {label: 'Zweite', points: ['p1', 'x'], counting: 'p1', direction: 'reversed'},
  });
  assert.deepEqual(plain(ec.edgeChange({chains, upstream: 'x', downstream: 'p2', label: 'Zweite', mode: 'share'})), {
    action: 'create',
    body: {label: 'Zweite', points: ['x', 'p2'], counting: 'x', direction: 'reversed'},
  });
});

test('edgeChange share keeps the direction of the chain when the ends do not face the same side', () => {
  const ec = load();
  const chains = {a: {label: 'Balkon', points: ['p1', 'p2'], counting: 'p1', direction: 'auto'}};
  const body = ec.edgeChange({chains, upstream: 'p2', downstream: 'x', label: 'Zweite', mode: 'share'}).body;
  assert.deepEqual(plain(body), {label: 'Zweite', points: ['p2', 'x'], counting: 'p2'});
  assert.equal('direction' in body, false);
});

test('edgeChange share reports a conflict without a chain end to share', () => {
  const ec = load();
  const chains = {
    a: {label: 'A', points: ['p1', 'm', 'p2'], counting: 'p1', direction: 'auto'},
    b: {label: 'B', points: ['q1', 'q2'], counting: 'q1', direction: 'auto'},
  };
  assert.deepEqual(plain(ec.edgeChange({chains, upstream: 'm', downstream: 'x', label: 'x', mode: 'share'})), {action: 'conflict'});
  assert.deepEqual(plain(ec.edgeChange({chains, upstream: 'x', downstream: 'y', label: 'x', mode: 'share'})), {action: 'conflict'});
  assert.deepEqual(plain(ec.edgeChange({chains, upstream: 'p1', downstream: 'q1', label: 'x', mode: 'share'})), {action: 'conflict'});
});

test('modeOf takes the chosen mode, else the first one the pair offers', () => {
  const ec = load();
  const chains = { k1: { label: 'Balkon', points: ['p1', 'p2'], counting: 'p1', direction: 'auto' } };
  assert.equal(ec.modeOf({ chains, upstream: 'p1', downstream: 'free' }), 'extend');
  assert.equal(ec.modeOf({ chains, upstream: 'p1', downstream: 'free', mode: 'share' }), 'share');
  assert.equal(ec.modeOf({ chains, upstream: 'p1', downstream: 'p2' }), '');
  assert.equal(ec.modeOf({ chains, upstream: 'free', downstream: 'free2' }), '');
  const middle = { k1: { label: 'Balkon', points: ['a', 'p1', 'b'], counting: 'a', direction: 'auto' } };
  assert.equal(ec.modeOf({ chains: middle, upstream: 'p1', downstream: 'free' }), 'extend');
});
