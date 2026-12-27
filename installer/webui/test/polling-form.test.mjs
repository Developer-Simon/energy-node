import { test } from 'node:test';
import assert from 'node:assert/strict';
import { loadScripts } from './helpers/load.mjs';
import { realCatalog } from './helpers/mount.mjs';

function plain(value) {
  return JSON.parse(JSON.stringify(value));
}

function load() {
  const { window } = loadScripts(['i18n.js', 'polling-form.js']);
  window.I18n.catalog = realCatalog('de');
  return window.PollingForm;
}

const HINT = {
  coordinators: [{ name: 'LiveCoordinator', interval_s: 300 }, { name: 'FirmwareCoordinator', interval_s: null }],
  keys: [{ key: 'scan_interval', where: 'options', default: 5 }],
  suggestion: {
    interval: { target: 'coordinator:LiveCoordinator', default_s: 300 },
    diagnostic: { target: 'coordinator:FirmwareCoordinator', default_multiplier: 12 },
  },
};

function form(interval, diagnostic = { target: '', unit: '', factor: '' }) {
  return { interval, diagnostic, replaced: false };
}

test('der Vorschlag ergibt Live 300 s und Firmware mal 12', () => {
  const PF = load();
  const f = PF.initial(HINT, null);
  assert.equal(f.replaced, false);
  assert.deepEqual(plain(PF.toPolling(f)), {
    interval: { default_s: 300, targets: ['coordinator:LiveCoordinator'] },
    diagnostic: { default_multiplier: 12, targets: ['coordinator:FirmwareCoordinator'] },
  });
});

test('ein Schluessel ohne Einheit ist ein Problem, mit min sind es 300 s', () => {
  const PF = load();
  const f = form({ target: 'options:scan_interval', unit: '', seconds: '' });
  assert.equal(PF.problem(f), 'unit');
  PF.withUnit(HINT, f, 'interval', 'min');
  assert.equal(f.interval.seconds, 300);
  assert.equal(PF.problem(f), '');
  assert.equal(PF.toPolling(f).interval.targets[0], 'options:scan_interval:min');
});

test('alle Abfragen mit Diagnose ergibt all_with_diagnostic', () => {
  const PF = load();
  const f = form({ target: 'coordinator:*', unit: '', seconds: 300 }, { target: 'coordinator:LiveCoordinator', unit: '', factor: 12 });
  assert.equal(PF.problem(f), 'all_with_diagnostic');
});

test('dieselbe Klasse in beiden Zeilen ergibt duplicate', () => {
  const PF = load();
  const f = form({ target: 'coordinator:LiveCoordinator', unit: '', seconds: 300 }, { target: 'coordinator:LiveCoordinator', unit: '', factor: 12 });
  assert.equal(PF.problem(f), 'duplicate');
});

test('59 Sekunden ergeben floor, Faktor 0,5 ergibt factor', () => {
  const PF = load();
  assert.equal(PF.problem(form({ target: 'coordinator:LiveCoordinator', unit: '', seconds: 59 })), 'floor');
  const f = form({ target: 'coordinator:LiveCoordinator', unit: '', seconds: 300 }, { target: 'coordinator:FirmwareCoordinator', unit: '', factor: 0.5 });
  assert.equal(PF.problem(f), 'factor');
});

test('nicht lesbare Sekunden ergeben seconds', () => {
  const PF = load();
  assert.equal(PF.problem(form({ target: 'coordinator:LiveCoordinator', unit: '', seconds: '' })), 'seconds');
});

test('beide Zeilen leer ist kein Problem und ergibt null', () => {
  const PF = load();
  const f = form({ target: '', unit: '', seconds: '' });
  assert.equal(PF.problem(f), '');
  assert.equal(PF.toPolling(f), null);
});

test('Diagnose ohne normale Abfrage ergibt interval_missing', () => {
  const PF = load();
  const f = form({ target: '', unit: '', seconds: '' }, { target: 'coordinator:FirmwareCoordinator', unit: '', factor: 12 });
  assert.equal(PF.problem(f), 'interval_missing');
});

test('der gespeicherte Block kommt unveraendert zurueck', () => {
  const PF = load();
  const saved = {
    interval: { default_s: 300, targets: ['coordinator:LiveCoordinator'] },
    diagnostic: { default_multiplier: 12, targets: ['coordinator:FirmwareCoordinator'] },
  };
  const f = PF.initial(HINT, saved);
  assert.equal(f.replaced, false);
  assert.deepEqual(plain(PF.toPolling(f)), saved);
});

test('ein gespeicherter Schluessel mit Einheit kommt unveraendert zurueck', () => {
  const PF = load();
  const saved = { interval: { default_s: 300, targets: ['options:scan_interval:min'] } };
  const f = PF.initial(HINT, saved);
  assert.equal(f.interval.unit, 'min');
  assert.deepEqual(plain(PF.toPolling(f)), saved);
});

test('eine unbekannte Klasse im gespeicherten Block setzt replaced und gilt der Vorschlag', () => {
  const PF = load();
  const saved = { interval: { default_s: 120, targets: ['coordinator:Gone'] } };
  const f = PF.initial(HINT, saved);
  assert.equal(f.replaced, true);
  assert.deepEqual(plain(PF.toPolling(f)), plain(PF.toPolling(PF.initial(HINT, null))));
});

test('options: keine, alle, Klassen, Schluessel in dieser Reihenfolge', () => {
  const PF = load();
  const list = PF.options(HINT);
  assert.deepEqual(plain(list.map((o) => [o.value, o.label, o.kind])), [
    ['', 'Keine', 'none'],
    ['coordinator:*', 'Alle Abfragen', 'all'],
    ['coordinator:LiveCoordinator', 'LiveCoordinator', 'coordinator'],
    ['coordinator:FirmwareCoordinator', 'FirmwareCoordinator', 'coordinator'],
    ['options:scan_interval', 'scan_interval', 'key'],
  ]);
});

test('options ohne Klassen laesst Alle Abfragen weg', () => {
  const PF = load();
  const list = PF.options({ coordinators: [], keys: HINT.keys, suggestion: {} });
  assert.deepEqual(plain(list.map((o) => o.value)), ['', 'options:scan_interval']);
});
