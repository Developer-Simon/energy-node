// The change model of the energy page (energy-changes.js). changes() lists
// what differs from the saved state for the save bar, merge() keeps local
// edits that the server has not changed since the page loaded. Pure data work.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';
import { JSDOM } from 'jsdom';
import { installI18n } from '../../helpers/i18n.mjs';
import { jsPath } from '../../helpers/paths.mjs';

const saveBarSource = fs.readFileSync(jsPath('save-bar.js'), 'utf8');
const modelSource = fs.readFileSync(jsPath('energy-changes.js'), 'utf8');

function loadModel() {
  const dom = new JSDOM('<!doctype html><html><body></body></html>', { runScripts: 'outside-only', url: 'http://localhost/' });
  installI18n(dom.window);
  const context = dom.getInternalVMContext();
  vm.runInContext(saveBarSource, context);
  vm.runInContext(modelSource, context);
  // Results come from the vm realm, so copy them into this realm for deepEqual.
  const plain = (value) => JSON.parse(JSON.stringify(value));
  const model = dom.window.EnergyChanges;
  return {
    snapshot: (state) => plain(model.snapshot(state)),
    changes: (saved, current, names) => plain(model.changes(saved, current, names)),
    merge: (saved, draft, fresh) => plain(model.merge(saved, draft, fresh)),
  };
}

const ROLE_NAMES = { pv: 'PV', battery_soc: 'Speicher', battery: 'Akku', switch: 'Schalter', load: 'Hausverbrauch' };
const names = {
  entity: (id) => `Gerät ${id}`,
  role: (value) => ROLE_NAMES[value] || value,
  member: (kind, id) => `${kind === 'group' ? 'Gruppe' : 'Gerät'} ${id}`,
  isSwitch: (id) => id.startsWith('sw'),
};

const row = (over = {}) => ({ role: '', scale: 1, invert: false, capacity_kwh: 0, channel: 1, ...over });

const interpretation = (over = {}) => ({
  gap_mode: 'unknown_consumer',
  load_mode: 'auto',
  gap_tolerance_mode: 'absolute',
  gap_tolerance_w: 25,
  gap_tolerance_percent: 2,
  surplus_threshold_w: 800,
  import_threshold_w: 1500,
  battery_reserve_percent: 10,
  ...over,
});

const state = (over = {}) => ({
  assignments: {},
  interpretation: interpretation(),
  categories: {},
  groups: {},
  ...over,
});

test('gleicher Stand ergibt keine Änderung', () => {
  const { changes } = loadModel();
  const saved = state({ assignments: { pv1: row({ role: 'pv' }) } });
  assert.deepEqual(changes(saved, state({ assignments: { pv1: row({ role: 'pv' }) } }), names), []);
  assert.deepEqual(changes(null, saved, names), []);
});

test('Schwelle als Text oder Zahl und leeres Feld gegen 0 sind keine Änderung', () => {
  const { changes } = loadModel();
  const saved = state();
  assert.deepEqual(changes(saved, state({ interpretation: interpretation({ surplus_threshold_w: '800' }) }), names), []);
  const withZero = state({ interpretation: interpretation({ battery_reserve_percent: 0 }) });
  assert.deepEqual(changes(withZero, state({ interpretation: interpretation({ battery_reserve_percent: '' }) }), names), []);
});

test('Rolle von leer auf pv zeigt Keine Rolle zu PV', () => {
  const { changes } = loadModel();
  const saved = state({ assignments: { pv1: row() } });
  const current = state({ assignments: { pv1: row({ role: 'pv' }) } });
  assert.deepEqual(changes(saved, current, names), [
    { key: 'entity:pv1', label: 'Gerät pv1', from: 'Keine Rolle', to: 'PV' },
  ]);
});

test('nur invertiert zeigt PV zu PV, invertieren', () => {
  const { changes } = loadModel();
  const saved = state({ assignments: { pv1: row({ role: 'pv' }) } });
  const current = state({ assignments: { pv1: row({ role: 'pv', invert: true }) } });
  assert.deepEqual(changes(saved, current, names), [
    { key: 'entity:pv1', label: 'Gerät pv1', from: 'PV', to: 'PV, invertieren' },
  ]);
});

test('Skalierung und Kapazität erscheinen nur bei Abweichung vom Normalfall', () => {
  const { changes } = loadModel();
  const saved = state({ assignments: { pv1: row({ role: 'pv' }), soc: row({ role: 'battery_soc', capacity_kwh: 5 }) } });
  const current = state({ assignments: { pv1: row({ role: 'pv', scale: 0.5 }), soc: row({ role: 'battery_soc', capacity_kwh: 8 }) } });
  assert.deepEqual(changes(saved, current, names), [
    { key: 'entity:pv1', label: 'Gerät pv1', from: 'PV', to: 'PV, ×0,5' },
    { key: 'entity:soc', label: 'Gerät soc', from: 'Speicher, 5 kWh', to: 'Speicher, 8 kWh' },
  ]);
});

test('Kanal an einer Zeile ohne Rolle switch ist keine Änderung', () => {
  const { changes } = loadModel();
  const saved = state({ assignments: { sw1: row({ channel: 1 }) } });
  const current = state({ assignments: { sw1: row({ channel: 2 }) } });
  assert.deepEqual(changes(saved, current, names), []);
});

test('Kanal bei Rolle switch zeigt den Kanal', () => {
  const { changes } = loadModel();
  const saved = state({ assignments: { sw1: row({ role: 'switch' }) } });
  const current = state({ assignments: { sw1: row({ role: 'switch', channel: 2 }) } });
  assert.deepEqual(changes(saved, current, names), [
    { key: 'entity:sw1', label: 'Gerät sw1', from: 'Schalter', to: 'Schalter, Kanal 2' },
  ]);
});

test('Interpretation nennt Beschriftung, Wert und Einheit', () => {
  const { changes } = loadModel();
  const saved = state();
  const current = state({
    interpretation: interpretation({
      gap_mode: 'diagnostic',
      load_mode: 'measured',
      gap_tolerance_mode: 'percent',
      surplus_threshold_w: 900,
      battery_reserve_percent: 20,
    }),
  });
  assert.deepEqual(changes(saved, current, names), [
    { key: 'gap_mode', label: 'Bilanzlücke in Hausverbrauch einrechnen', from: 'An', to: 'Aus' },
    { key: 'load_mode', label: 'Hausverbrauch', from: 'Automatisch (Standard)', to: 'Gemessen' },
    { key: 'gap_tolerance_mode', label: 'Toleranzschwelle', from: 'Watt', to: 'Prozent' },
    { key: 'surplus_threshold_w', label: 'Überschuss ab', from: '800 W', to: '900 W' },
    { key: 'battery_reserve_percent', label: 'Speicher-Reserve', from: '10 %', to: '20 %' },
  ]);
});

test('Kategorie neu, umbenannt, Farbe geändert und entfernt', () => {
  const { changes } = loadModel();
  const cat = (label, color = 'cat_1') => ({ label, base: 'consumer', color, icon: 'bolt' });
  const saved = state({ categories: { a: cat('Alt'), b: cat('Pumpe'), c: cat('Weg') } });
  const current = state({ categories: { a: cat('Neu'), b: cat('Pumpe', 'cat_3'), d: cat('Frisch') } });
  assert.deepEqual(changes(saved, current, names), [
    { key: 'category:a', label: 'Neu', from: 'Alt', to: 'Neu' },
    { key: 'category:b', label: 'Pumpe', to: 'geändert' },
    { key: 'category:c', label: 'Weg', to: 'entfernt' },
    { key: 'category:d', label: 'Frisch', to: 'neu' },
  ]);
});

test('Gruppe mit neuem Mitglied zeigt Namen statt IDs', () => {
  const { changes } = loadModel();
  const saved = state({ groups: { g1: { label: 'Keller', members: { devices: ['d1'], groups: [] } } } });
  const current = state({ groups: { g1: { label: 'Keller', members: { devices: ['d1', 'd2'], groups: ['g2'] } } } });
  assert.deepEqual(changes(saved, current, names), [
    { key: 'group:g1', label: 'Keller', from: 'Gerät d1', to: 'Gerät d1, Gerät d2, Gruppe g2' },
  ]);
});

test('merge: Entwurf bleibt, wenn der Server unverändert ist', () => {
  const { merge } = loadModel();
  const saved = state({ assignments: { pv1: row() } });
  const draft = state({ assignments: { pv1: row({ role: 'pv' }) } });
  const fresh = state({ assignments: { pv1: row() } });
  assert.equal(merge(saved, draft, fresh).assignments.pv1.role, 'pv');
});

test('merge: Serverwert gewinnt bei beidseitiger Änderung', () => {
  const { merge } = loadModel();
  const saved = state({ assignments: { pv1: row() } });
  const draft = state({ assignments: { pv1: row({ role: 'pv' }) } });
  const fresh = state({ assignments: { pv1: row({ role: 'battery' }) } });
  assert.equal(merge(saved, draft, fresh).assignments.pv1.role, 'battery');
});

test('merge: unberührte Zeilen folgen dem Server', () => {
  const { merge } = loadModel();
  const saved = state({ assignments: { pv1: row({ role: 'pv' }) } });
  const draft = state({ assignments: { pv1: row({ role: 'pv' }) } });
  const fresh = state({ assignments: { pv1: row({ role: 'battery' }) } });
  assert.equal(merge(saved, draft, fresh).assignments.pv1.role, 'battery');
});

test('merge: eine verschwundene Zeile entfällt', () => {
  const { merge } = loadModel();
  const saved = state({ assignments: { pv1: row({ role: 'pv' }), pv2: row({ role: 'pv' }) } });
  const draft = state({ assignments: { pv1: row({ role: 'pv', invert: true }), pv2: row({ role: 'pv' }) } });
  const fresh = state({ assignments: { pv1: row({ role: 'pv' }) } });
  assert.deepEqual(Object.keys(merge(saved, draft, fresh).assignments), ['pv1']);
});

test('merge: eine auf dem Server neue Gruppe erscheint, eine lokal neue bleibt', () => {
  const { merge } = loadModel();
  const group = (label) => ({ label, members: { devices: [], groups: [] } });
  const saved = state({ groups: {} });
  const draft = state({ groups: { local: group('Lokal') } });
  const fresh = state({ groups: { remote: group('Server') } });
  const result = merge(saved, draft, fresh);
  assert.deepEqual(Object.keys(result.groups).sort(), ['local', 'remote']);
});

test('merge: eine lokal gelöschte Gruppe bleibt gelöscht', () => {
  const { merge } = loadModel();
  const group = { label: 'Keller', members: { devices: [], groups: [] } };
  const saved = state({ groups: { g1: group } });
  const draft = state({ groups: {} });
  const fresh = state({ groups: { g1: group } });
  assert.deepEqual(merge(saved, draft, fresh).groups, {});
});

test('merge: Felder der Interpretation folgen derselben Regel', () => {
  const { merge } = loadModel();
  const saved = state();
  const draft = state({ interpretation: interpretation({ surplus_threshold_w: 900 }) });
  const fresh = state({ interpretation: interpretation({ import_threshold_w: 2000 }) });
  const result = merge(saved, draft, fresh);
  assert.equal(result.interpretation.surplus_threshold_w, 900);
  assert.equal(result.interpretation.import_threshold_w, 2000);
});

test('eine leere Gruppenrolle ist keine Änderung', () => {
  const { changes } = loadModel();
  const members = { devices: [], groups: [] };
  const saved = state({ groups: { g1: { label: 'Keller', members } } });
  const current = state({ groups: { g1: { label: 'Keller', members, role: '' } } });
  assert.deepEqual(changes(saved, current, names), []);
});

test('merge: ein Entwurf, der sich nur durch eine leere Gruppenrolle unterscheidet, folgt dem Server', () => {
  const { merge } = loadModel();
  const members = { devices: [], groups: [] };
  const saved = state({ groups: { g1: { label: 'Keller', members } } });
  const draft = state({ groups: { g1: { label: 'Keller', members, role: '' } } });
  const fresh = state({ groups: { g1: { label: 'Keller', members } } });
  assert.deepEqual(merge(saved, draft, fresh).groups, { g1: { label: 'Keller', members } });
});
