// ha-select-model.js: reines Modell des Dialogs zur Geraeteauswahl aus Home
// Assistant. Kein DOM, kein fetch: die Tests laden die Datei in einen leeren
// Kontext und pruefen die Funktionen gegen einen kleinen Katalog.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import { jsPath } from '../../helpers/paths.mjs';

// Die Datei laeuft im Realm des Tests, damit deepEqual auf Arrays und Objekte
// aus dem Modell greift.
function loadModel() {
  const window = {};
  new Function('window', fs.readFileSync(jsPath('ha-select-model.js'), 'utf8'))(window);
  return window.HASelectModel;
}

const M = loadModel();

const ent = (id, name, taken, usage = []) => ({ id, entity_id: `sensor.${id}`, name, domain: 'sensor', taken, usage });

// Gespeicherter Stand: Stromzaehler teilweise, Waermepumpe ganz, Lampe ignoriert,
// zwei neue Geraete. Template ist eine Gruppe ohne Geraet.
function savedCatalog() {
  return {
    initialized: true,
    hidden_devices: 0,
    devices: [
      { key: 'd:meter', name: 'Stromzähler', area: 'Keller', integration: 'Tasmota', suggested: true, group: false, state: 'taken',
        entities: [ent('e1', 'Leistung', true), ent('e2', 'Strom L1', false)] },
      { key: 'd:hp', name: 'Wärmepumpe', area: 'Keller', integration: 'Shelly', suggested: true, group: false, state: 'taken',
        entities: [ent('e3', 'Leistung', true, [{ kind: 'rule', id: 'r1', name: 'Wärmepumpe bei Überschuss' }]), ent('e4', 'Energie', true)] },
      { key: 'd:lamp', name: 'Lampe Flur', area: 'Flur', integration: 'Philips Hue', suggested: false, group: false, state: 'ignored',
        entities: [ent('e5', 'Licht', false)] },
      { key: 'd:balk', name: 'Balkonkraftwerk', area: 'Garten', integration: 'Shelly', suggested: true, group: false, state: 'new',
        entities: [ent('e6', 'Leistung', false)] },
      { key: 'd:bewe', name: 'Bewegungsmelder', area: '', integration: 'Hue', suggested: false, group: false, state: 'new',
        entities: [ent('e7', 'Bewegung', false)] },
      { key: 'p:template', name: 'Template', area: '', integration: 'Template', suggested: false, group: true, state: 'ignored',
        entities: [ent('e8', 'Hausverbrauch', false), ent('e9', 'Überschuss', false)] },
    ],
  };
}

// Erste Einrichtung: nichts entschieden, alle Geraete im Zustand new.
function firstCatalog() {
  const c = savedCatalog();
  c.initialized = false;
  for (const d of c.devices) {
    if (d.group) continue;
    d.state = 'new';
    for (const e of d.entities) e.taken = false;
  }
  return c;
}

test('Ersteinrichtung: Vorschlaege an, Filter suggested, Request mit allen Geraeten', () => {
  const c = firstCatalog();
  assert.equal(M.startFilter(c), 'suggested');
  const work = M.initialWork(c);
  assert.equal(work['d:meter'].on, true);
  assert.equal(work['d:hp'].on, true);
  assert.equal(work['d:balk'].on, true);
  assert.equal(work['d:lamp'].on, false);
  assert.equal(work['d:bewe'].on, false);
  assert.equal(work['p:template'].on, false);
  const body = M.request(c, work, []);
  assert.deepEqual(Object.keys(body.devices).sort(), ['d:balk', 'd:bewe', 'd:hp', 'd:lamp', 'd:meter'].sort());
  assert.deepEqual(body.devices['d:hp'], { state: 'taken', off: [] });
  assert.deepEqual(body.devices['d:lamp'], { state: 'ignored' });
  assert.deepEqual(body.reenable_rules, []);
});

test('Ersteinrichtung: Gruppe nur im Request, wenn angehakt', () => {
  const c = firstCatalog();
  const work = M.initialWork(c);
  assert.equal('p:template' in M.request(c, work, []).devices, false);
  M.toggleDevice(work, c.devices[5], true);
  const body = M.request(c, work, []);
  assert.deepEqual(body.devices['p:template'], { state: 'taken', off: [] });
});

test('neue Geraete: Filter new, Zaehlung, nur neue Schluessel im Request', () => {
  const c = savedCatalog();
  assert.equal(M.startFilter(c), 'new');
  assert.deepEqual(M.counts(c), { new: 2, suggested: 3, taken: 2, ignored: 1, all: 5 });
  const work = M.initialWork(c);
  assert.equal(work['d:balk'].on, true);
  assert.equal(work['d:bewe'].on, false);
  const body = M.request(c, work, []);
  assert.deepEqual(Object.keys(body.devices).sort(), ['d:balk', 'd:bewe']);
  assert.deepEqual(body.devices['d:balk'], { state: 'taken', off: [] });
  assert.deepEqual(body.devices['d:bewe'], { state: 'ignored' });
});

test('Teilauswahl: tri mixed und off-Liste im Request', () => {
  const c = savedCatalog();
  const work = M.initialWork(c);
  assert.equal(M.tri(work, c.devices[1]), 'on');
  M.toggleEntity(work, c.devices[1], 'e4', false);
  assert.equal(M.tri(work, c.devices[1]), 'mixed');
  const body = M.request(c, work, []);
  assert.deepEqual(body.devices['d:hp'], { state: 'taken', off: ['e4'] });
  const hp = M.changes(c, work).find(x => x.key === 'd:hp');
  assert.equal(hp.partial, true);
});

test('letzte Entitaet abwaehlen schaltet das Geraet aus', () => {
  const c = savedCatalog();
  const work = M.initialWork(c);
  M.toggleEntity(work, c.devices[1], 'e3', false);
  M.toggleEntity(work, c.devices[1], 'e4', false);
  assert.equal(work['d:hp'].on, false);
  assert.deepEqual(work['d:hp'].off, []);
  assert.equal(M.tri(work, c.devices[1]), 'off');
  assert.deepEqual(M.request(c, work, []).devices['d:hp'], { state: 'ignored' });
});

test('Suche findet Umlaute und Entitaetsnamen ohne Gross und Klein', () => {
  const c = savedCatalog();
  const names = (list) => list.map(d => d.key);
  assert.ok(names(M.filterDevices(c, 'all', 'warme')).includes('d:hp'));
  assert.ok(names(M.filterDevices(c, 'all', 'WÄRME')).includes('d:hp'));
  assert.deepEqual(names(M.filterDevices(c, 'all', 'strom l1')), ['d:meter']);
  assert.deepEqual(names(M.filterDevices(c, 'all', 'Überschuss')), ['p:template']);
  assert.deepEqual(names(M.filterDevices(c, 'all', 'uberschuss')), ['p:template']);
  assert.deepEqual(names(M.filterDevices(c, 'all', 'garten')), ['d:balk']);
});

test('Filter springt beim Abwaehlen nicht (Zaehlung nach gespeichertem Stand)', () => {
  const c = savedCatalog();
  const work = M.initialWork(c);
  M.toggleDevice(work, c.devices[1], false);
  assert.ok(M.filterDevices(c, 'taken', '').some(d => d.key === 'd:hp'));
  assert.equal(M.counts(c).taken, 2);
});

test('warn bei abgewaehltem Geraet mit Regel', () => {
  const c = savedCatalog();
  const work = M.initialWork(c);
  M.toggleDevice(work, c.devices[1], false);
  const ch = M.changes(c, work);
  const hp = ch.find(x => x.key === 'd:hp');
  assert.deepEqual({ from: hp.from, to: hp.to, warn: hp.warn }, { from: 'taken', to: 'ignored', warn: true });
  assert.deepEqual(M.summaryText(ch, c, work), { take: 1, ignore: 2, partial: 0 });
});

test('nur echte Unterschiede in changes', () => {
  const c = savedCatalog();
  const work = M.initialWork(c);
  // Der vorgeschlagene neue Balkon ist angehakt, also ein echter Unterschied zum Stand.
  assert.deepEqual(M.changes(c, work).map(x => [x.key, x.from, x.to]), [['d:balk', 'ignored', 'taken']]);
  M.bulk(work, [c.devices[2], c.devices[3]], true);
  const ch = M.changes(c, work);
  assert.deepEqual(ch.map(x => [x.key, x.from, x.to]), [['d:lamp', 'ignored', 'taken'], ['d:balk', 'ignored', 'taken']]);
  assert.deepEqual(M.summaryText(ch, c, work), { take: 2, ignore: 1, partial: 0 });
  M.bulk(work, c.devices, false);
  assert.equal(work['d:lamp'].on, false);
  assert.deepEqual(work['d:lamp'].off, []);
});

test('Ersteinrichtung: nicht angehakte Geraete zaehlen in der Zusammenfassung als ignoriert', () => {
  const c = firstCatalog();
  const work = M.initialWork(c);
  // Vorschlaege an: Stromzaehler, Waermepumpe, Balkonkraftwerk. Lampe und Bewegungsmelder aus.
  assert.deepEqual(M.summaryText(M.changes(c, work), c, work), { take: 3, ignore: 2, partial: 0 });
  // Gruppen zaehlen nur, wenn sie angehakt sind.
  M.toggleDevice(work, c.devices[5], true);
  assert.deepEqual(M.summaryText(M.changes(c, work), c, work), { take: 4, ignore: 2, partial: 0 });
});

test('undoRequest stellt den Stand vor dem PUT her und schaltet Regeln wieder ein', () => {
  const c = savedCatalog();
  const response = { disabled_rules: [{ id: 'r1', name: 'Wärmepumpe bei Überschuss' }] };
  const body = M.undoRequest(c, response);
  assert.deepEqual(body.devices['d:meter'], { state: 'taken', off: ['e2'] });
  assert.deepEqual(body.devices['d:hp'], { state: 'taken', off: [] });
  assert.deepEqual(body.devices['d:lamp'], { state: 'ignored' });
  assert.deepEqual(body.reenable_rules, ['r1']);
});

test('sections in Katalogreihenfolge mit Gruppe am Ende', () => {
  const c = savedCatalog();
  const secs = M.sections(c.devices);
  assert.deepEqual(secs.map(s => [s.title, s.group]), [['Keller', false], ['Flur', false], ['Garten', false], [null, false], [null, true]]);
  assert.deepEqual(secs[0].devices.map(d => d.key), ['d:meter', 'd:hp']);
});

test('nach dem Rückgängig der Ersteinrichtung startet der Filter bei den Vorschlägen', () => {
  const c = savedCatalog();
  for (const d of c.devices) {
    if (d.group) continue;
    d.state = 'ignored';
    for (const e of d.entities) e.taken = false;
  }
  assert.equal(M.startFilter(c), 'suggested');
});

// ---- Wechsel zu Home Assistant (Modus switch) ----

test('switchSteps: fünf Schritte in Reihenfolge', () => {
  assert.deepEqual(M.switchSteps().map(s => s.key), ['backup', 'rewrite', 'source', 'read', 'values']);
  assert.equal(M.switchSteps()[3].label, 'ha_switch.run.read');
});

test('switchStepIndex: Job-Phasen auf den laufenden Schritt, done hinter dem letzten', () => {
  assert.equal(M.switchStepIndex('backup'), 0);
  assert.equal(M.switchStepIndex('source'), 2);
  assert.equal(M.switchStepIndex('restart'), 3);
  assert.equal(M.switchStepIndex('values'), 4);
  assert.equal(M.switchStepIndex('done'), 5);
  assert.equal(M.switchStepIndex('unbekannt'), 0);
});

test('switchRunStates: erledigt, laufend, wartend', () => {
  assert.deepEqual(M.switchRunStates(3), ['done', 'done', 'done', 'run', 'wait']);
  assert.deepEqual(M.switchRunStates(5), ['done', 'done', 'done', 'done', 'done']);
});

test('previewAreas: Reihenfolge roles, map_layout, chains, rules, favorites, history', () => {
  const report = {
    areas: {
      history: { ok: 2, total: 2 },
      favorites: { ok: 1, total: 1 },
      rules: { ok: 3, total: 5 },
      chains: { ok: 1, total: 1 },
      map_layout: { ok: 7, total: 9 },
      roles: { ok: 3, total: 5 },
    },
    lines: [
      { area: 'roles', old: 'Netz', ok: true },
      { area: 'rules', old: 'Pumpe nachts', ok: false, reason: 'payload' },
      { area: 'roles', old: 'Schalter', ok: false, reason: 'not_in_ha' },
    ],
    disabled_rules: [],
  };
  const areas = M.previewAreas(report);
  assert.deepEqual(areas.map(a => a.key), ['roles', 'map_layout', 'chains', 'rules', 'favorites', 'history']);
  const roles = areas[0];
  assert.deepEqual([roles.label, roles.ok, roles.total, roles.warn], ['ha_switch.preview.area.roles', 3, 5, true]);
  assert.deepEqual(roles.lines.map(l => l.old), ['Netz', 'Schalter']);
  assert.equal(areas[2].warn, false);
  assert.equal(areas[3].warn, true);
});

test('previewAreas: leere Bereiche fallen weg, roles und rules bleiben auch leer', () => {
  const areas = M.previewAreas({ areas: {}, lines: [] });
  assert.deepEqual(areas.map(a => a.key), ['roles', 'rules']);
  assert.deepEqual([areas[0].ok, areas[0].total, areas[0].warn], [0, 0, false]);
  const withChain = M.previewAreas({ areas: { chains: { ok: 0, total: 0 } }, lines: [] });
  assert.equal(withChain.some(a => a.key === 'chains'), false);
});

test('previewAreas: ohne Bericht leere Liste der Bereiche mit roles und rules', () => {
  assert.deepEqual(M.previewAreas(null).map(a => a.key), ['roles', 'rules']);
});

test('filterDevices: Filter previous trifft die Geräte, die per MQTT kamen', () => {
  const c = savedCatalog();
  c.devices[0].previous = true;
  c.devices[3].previous = true;
  assert.deepEqual(M.filterDevices(c, 'previous', '').map(d => d.key), ['d:meter', 'd:balk']);
  assert.deepEqual(M.filterDevices(c, 'previous', 'balkon').map(d => d.key), ['d:balk']);
});

test('switchWork liest die Vorauswahl, switchDecisions schickt den Stand', () => {
  const c = savedCatalog();
  const selection = {
    'd:meter': { state: 'taken', off: ['e2'] },
    'd:lamp': { state: 'ignored' },
  };
  const work = M.switchWork(selection, c);
  assert.deepEqual(work['d:meter'], { on: true, off: ['e2'] });
  assert.deepEqual(work['d:lamp'], { on: false, off: [] });
  assert.deepEqual(work['d:bewe'], { on: false, off: [] });
  const body = M.switchDecisions(c, work);
  assert.deepEqual(body.devices['d:meter'], { state: 'taken', off: ['e2'] });
  assert.deepEqual(body.devices['d:lamp'], { state: 'ignored' });
  assert.deepEqual(body.devices['d:hp'], { state: 'ignored' });
});
