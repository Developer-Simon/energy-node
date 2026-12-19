// The shared save bar (save-bar.js): the Alpine component that mirrors a
// page's barSource() contract. Same vm + jsdom technique as update-bar.test.mjs.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';
import { JSDOM } from 'jsdom';
import { installI18n } from '../../helpers/i18n.mjs';
import { jsPath } from '../../helpers/paths.mjs';

const source = fs.readFileSync(jsPath('save-bar.js'), 'utf8');

function load(pageSource, { dispatch = true } = {}) {
  const dom = new JSDOM('<!doctype html><html><body></body></html>', { runScripts: 'outside-only', url: 'http://localhost/' });
  installI18n(dom.window);
  const factories = {};
  dom.window.Alpine = {
    data: (name, fn) => { factories[name] = fn; },
    $data: () => pageSource,
    magic: () => {},
  };
  vm.runInContext(source, dom.getInternalVMContext());
  if (dispatch) dom.window.document.dispatchEvent(new dom.window.Event('alpine:init'));
  return { factories, window: dom.window };
}

const change = (key) => ({ key, label: key, from: 'a', to: 'b' });

test('registers the component when Alpine already runs and no alpine:init follows', () => {
  const { factories } = load(null, { dispatch: false });
  assert.equal(typeof factories.saveBar, 'function');
});

test('two changes open the bar with the count and the default note', () => {
  const bar = load().factories.saveBar();
  bar.sync({ changes: [change('x'), change('y')] });
  assert.equal(bar.open, true);
  assert.equal(bar.heading, '2 Änderungen');
  assert.equal(bar.note, 'Wirkt sofort');
  assert.equal(bar.hasList, true);
  assert.equal(bar.shown.length, 2);
});

test('one change uses the singular', () => {
  const bar = load().factories.saveBar();
  bar.sync({ changes: [change('x')] });
  assert.equal(bar.heading, '1 Änderung');
});

test('an emptied list closes the bar but keeps the last texts', () => {
  const bar = load().factories.saveBar();
  bar.sync({ changes: [change('x'), change('y')], note: 'Neustart nötig' });
  bar.sync({ changes: [] });
  assert.equal(bar.open, false);
  assert.equal(bar.listOpen, false);
  assert.equal(bar.hasList, false);
  assert.equal(bar.shown.length, 2);
  assert.equal(bar.heading, '2 Änderungen');
  assert.equal(bar.note, 'Neustart nötig');
});

test('a title replaces the count and keeps the bar open without a list', () => {
  const bar = load().factories.saveBar();
  bar.sync({ changes: [], title: 'Editor geändert' });
  assert.equal(bar.open, true);
  assert.equal(bar.heading, 'Editor geändert');
  assert.equal(bar.hasList, false);
});

test('a title with changes keeps the list closed', () => {
  const bar = load().factories.saveBar();
  bar.sync({ changes: [change('x')], title: 'Editor geändert' });
  assert.equal(bar.heading, 'Editor geändert');
  assert.equal(bar.hasList, false);
});

test('an error note, blocked, busy and hidden are passed through', () => {
  const bar = load().factories.saveBar();
  bar.sync({ changes: [change('x')], note: 'Fehler', bad: true, blocked: true, busy: true, hidden: true });
  assert.equal(bar.note, 'Fehler');
  assert.equal(bar.bad, true);
  assert.equal(bar.blocked, true);
  assert.equal(bar.busy, true);
  assert.equal(bar.hidden, true);
});

test('valueText maps empty, booleans and other values', () => {
  const { window } = load();
  assert.equal(window.SaveBar.valueText(undefined), 'leer');
  assert.equal(window.SaveBar.valueText(null), 'leer');
  assert.equal(window.SaveBar.valueText(''), 'leer');
  assert.equal(window.SaveBar.valueText(true), 'An');
  assert.equal(window.SaveBar.valueText(false), 'Aus');
  assert.equal(window.SaveBar.valueText(42), '42');
});

test('listText joins names with a comma and maps an empty list', () => {
  const { window } = load();
  assert.equal(window.SaveBar.listText(['a', 'b']), 'a, b');
  assert.equal(window.SaveBar.listText([]), 'leer');
});

test('source() reads the page contract from the parent element', () => {
  const page = { barSource: () => ({ changes: [change('x')] }) };
  const bar = load(page).factories.saveBar();
  bar.$root = { parentElement: {} };
  bar.sync(bar.source());
  assert.equal(bar.open, true);
  assert.equal(bar.heading, '1 Änderung');
});
