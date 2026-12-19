// Orte der Einrichtungsschritte in onboarding-steps.js. Jeder Schritt des
// Servers (internal/onboarding/steps.go) hat genau einen Ort, und umgekehrt.
// Run with `npm test` from dashboard/.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';
import { JSDOM } from 'jsdom';
import { jsPath, dashboardPath } from '../../helpers/paths.mjs';

const source = fs.readFileSync(
  jsPath('onboarding-steps.js'),
  'utf8',
);
const goSource = fs.readFileSync(
  dashboardPath('internal', 'onboarding', 'steps.go'),
  'utf8',
);

// Die Katalog-IDs stehen in steps.go als Step{ID: "…"}.
const CATALOG_IDS = [...goSource.matchAll(/\{ID: "([a-z]+)"/g)].map((m) => m[1]);

function load() {
  const dom = new JSDOM('<!doctype html><html><body></body></html>', { runScripts: 'outside-only', url: 'http://localhost/' });
  vm.runInContext(source, dom.getInternalVMContext());
  return dom.window.obSteps;
}

test('the Go catalog IDs are read from steps.go', () => {
  assert.equal(CATALOG_IDS.length, 18);
});

test('every setup step has a place and the server catalog IDs match', () => {
  const { setup } = load();
  const ids = setup.map((s) => s.id);
  assert.equal(new Set(ids).size, ids.length, 'IDs are unique');
  assert.deepEqual([...ids].sort(), [...CATALOG_IDS].sort());
});

test('each setup place has panel, optional page and prepare, and a target', () => {
  const { setup } = load();
  for (const step of setup) {
    assert.equal(typeof step.panel, 'string', `${step.id}: panel`);
    assert.ok(step.panel.length > 0, `${step.id}: panel is not empty`);
    if (step.page !== undefined) assert.equal(typeof step.page, 'string', `${step.id}: page`);
    if (step.prepare !== undefined) assert.equal(typeof step.prepare, 'function', `${step.id}: prepare`);
    assert.equal(typeof step.target, 'string', `${step.id}: target`);
    assert.ok(['change', 'leave'].includes(step.check), `${step.id}: check`);
  }
});

test('configservice opens the service picker through prepare', () => {
  const { setup } = load();
  const step = setup.find((s) => s.id === 'configservice');
  assert.equal(step.panel, 'config-panel');
  assert.equal(typeof step.prepare, 'function');
  assert.equal(step.target, '[data-tour="configservice"]');
});

test('example sits before configservice and points at its note through data-tour', () => {
  const { setup } = load();
  const ids = setup.map((s) => s.id);
  const step = setup.find((s) => s.id === 'example');
  assert.equal(step.panel, 'overview-panel');
  assert.equal(step.page, undefined);
  assert.equal(step.target, '[data-tour="example"]');
  assert.equal(step.check, 'leave');
  assert.equal(step.need, undefined);
  assert.ok(ids.indexOf('example') < ids.indexOf('configservice'));
});

test('every setup target uses data-tour', () => {
  const { setup } = load();
  for (const step of setup) {
    assert.equal(step.target, `[data-tour="${step.id}"]`, step.id);
  }
});

// Orte dürfen keine übersetzten Beschriftungen suchen, sonst greifen sie in
// der anderen Sprache ins Leere (Reiter Konten im Englischen).
test('places do not look up elements by German label text', () => {
  assert.doesNotMatch(source, /textContent\.trim\(\) === '[A-ZÄÖÜ][a-zäöüß]+'/);
});

test('the Home Assistant and metrics steps live on the homeassistant page', () => {
  const { setup } = load();
  for (const id of ['companion', 'metrics']) {
    const step = setup.find((s) => s.id === id);
    assert.equal(step.page, 'homeassistant', id);
    assert.equal(step.prepare, undefined, id);
  }
});
