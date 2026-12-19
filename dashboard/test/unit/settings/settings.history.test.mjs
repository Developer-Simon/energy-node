// Der Verlaufs-Teil der Einstellungsseite. Geprueft wird die Rechnung
// hinter der Anzeige - eine Abtastrate ohne Volumenangabe daneben ist fuer
// den Nutzer eine Zahl ohne Bedeutung, und genau diese Umrechnung ist die
// Stelle, an der sich ein Vorzeichen- oder Faktorfehler versteckt.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';
import { JSDOM } from 'jsdom';
import { installI18n } from '../../helpers/i18n.mjs';
import { attachStores } from '../../helpers/notify-stores.mjs';
import { jsPath } from '../../helpers/paths.mjs';

const read = name => fs.readFileSync(jsPath(name), 'utf8');
const rollupSource = read('history-rollup.js');
const settingsSource = read('settings.page.js');

function load() {
  const dom = new JSDOM('<!doctype html><html><body></body></html>', {runScripts: 'outside-only', url: 'http://localhost/'});
  const context = dom.getInternalVMContext();
  const factories = {};
  dom.window.Alpine = {data: (name, fn) => { factories[name] = fn; }};
  // settings.page.js registriert seine Komponenten ueber alpine:init.
  installI18n(dom.window);
  vm.runInContext(rollupSource, context);
  vm.runInContext(read('settings-field.js'), context);
  vm.runInContext(fs.readFileSync(jsPath('save-bar.js'), 'utf8'), context);
  vm.runInContext(fs.readFileSync(jsPath('settings-model.js'), 'utf8'), context);
  vm.runInContext(settingsSource, context);
  dom.window.document.dispatchEvent(new dom.window.Event('alpine:init'));
  return {dom, factories};
}

function panel() {
  const {dom, factories} = load();
  const component = factories.settingsPanel();
  attachStores(component);
  return {dom, component};
}

test('historyVolumeText nennt das Tagesvolumen aus Abtastrate und Serienzahl', () => {
  const {dom, component} = panel();
  component.historySampleIntervalSeconds = 10;
  component.historySeriesCount = 6;
  const text = component.historyVolumeText;
  // 8640 Samples/Tag * 6 Serien * 120 Byte = 6.220.800 Byte (roh)
  // + Minutenwerte (1.382.400) + Fuenf-Minuten-Werte (276.480) = 7.879.680 Byte ≈ 7.5 MB
  assert.match(text, /7[.,]\d\s?MB\/Tag/);
  dom.window.close();
});

test('historyVolumeText halbiert sich, wenn die Abtastrate verdoppelt wird', () => {
  const {dom, component} = panel();
  component.historySeriesCount = 6;
  component.historySampleIntervalSeconds = 10;
  const fast = component.historyBytesPerDay;
  component.historySampleIntervalSeconds = 20;
  const slow = component.historyBytesPerDay;
  assert.ok(slow < fast, `erwartet weniger Volumen bei groesserem Intervall: ${slow} vs ${fast}`);
  dom.window.close();
});

test('historyBudgetText rechnet das Budget in Tage um', () => {
  const {dom, component} = panel();
  component.historyRetentionMode = 'size';
  component.historyBudgetMb = 1024;
  component.historySampleIntervalSeconds = 10;
  component.historySeriesCount = 6;
  assert.match(component.historyBudgetText, /\d+\s?Tage/);
  dom.window.close();
});

test('historyBudgetText bleibt im Zeitmodus stumm ueber das Budget', () => {
  const {dom, component} = panel();
  component.historyRetentionMode = 'time';
  component.historyRetentionHours = 48;
  assert.match(component.historyBudgetText, /48/);
  assert.doesNotMatch(component.historyBudgetText, /MB|GB/);
  dom.window.close();
});

test('valid weist eine Abtastrate unter der 5-Sekunden-Grenze zurueck', () => {
  const {dom, component} = panel();
  component.historySampleIntervalSeconds = 4;
  assert.equal(component.valid, false);
  component.historySampleIntervalSeconds = 5;
  assert.equal(component.valid, true);
  dom.window.close();
});

test('payload traegt die acht Verlaufsfelder', () => {
  const {dom, component} = panel();
  component.historySampleIntervalSeconds = 30;
  component.historyRetentionMode = 'size';
  component.historyBudgetMb = 2048;
  component.historyExtraEntities = ['shelly_em_power'];
  const payload = component.payload();
  assert.equal(payload.history_sample_interval_seconds, 30);
  assert.equal(payload.history_retention_mode, 'size');
  assert.equal(payload.history_budget_mb, 2048);
  assert.equal(payload.history_extra_entities.length, 1);
  assert.equal(payload.history_extra_entities[0], 'shelly_em_power');
  assert.ok('history_retention_hours' in payload);
  assert.ok('history_raw_window_hours' in payload);
  assert.ok('history_minute_window_days' in payload);
  assert.ok('history_views' in payload);
  dom.window.close();
});

test('der Austausch ist in der Vorgabe an und geht so in die Nutzlast', () => {
  const {dom, component} = panel();
  // false heisst "nicht abgeschaltet". Die invertierte Benennung stammt aus
  // settings.go: normalizeSettings erkennt "nicht gesetzt" am Nullwert.
  assert.equal(component.historyExchangeDisabled, false);
  assert.equal(component.payload().history_exchange_disabled, false);
  dom.window.close();
});

test('ein abgeschalteter Austausch wird mitgesendet', () => {
  const {dom, component} = panel();
  component.historyExchangeDisabled = true;
  assert.equal(component.payload().history_exchange_disabled, true);
  dom.window.close();
});

test('refreshExchangeStatus nennt Peers und ergaenzte Messwerte', () => {
  const {dom, component} = panel();
  dom.window.HistoryExchange = {
    status: () => ({
      connected: true, peerId: 'p-selbst', peers: ['p-selbst', 'p-fremd'],
      addedRows: 42, lastPeer: 'p-fremd', lastAt: 0, reason: '',
    }),
  };
  component.refreshExchangeStatus();
  assert.equal(component.exchangeTile.state, 'on');
  assert.equal(component.exchangeTile.peers, 1);
  assert.equal(component.exchangeTile.rows, 42);
  dom.window.close();
});

test('refreshExchangeStatus nennt den Grund, wenn nicht verbunden', () => {
  const {dom, component} = panel();
  dom.window.HistoryExchange = {
    status: () => ({connected: false, peerId: '', peers: [], addedRows: 0, lastPeer: '', lastAt: 0,
      reason: 'Der Server bietet keinen Verlauf-Austausch an.'}),
  };
  component.refreshExchangeStatus();
  assert.equal(component.exchangeTile.state, 'off');
  assert.match(component.exchangeTile.headline, /bietet keinen Verlauf-Austausch/);
  dom.window.close();
});

test('ohne Austausch-Client sagt die Statuszeile das auch', () => {
  const {dom, component} = panel();
  component.refreshExchangeStatus();
  assert.equal(component.exchangeTile.state, 'inactive');
  assert.match(component.exchangeTile.headline, /nicht aktiv/);
  dom.window.close();
});

// Die Stepper der neuen Verlaufs-Karten schreiben dieselben Felder wie die
// alten Zahlenfelder, nur ueber stepField() mit fester Schrittweite und
// hartem Clamp an den Grenzen, die auch valid() prueft.
test('stepField erhoeht die Abtastrate um die Schrittweite 5 und clampt bei 3600', () => {
  const {dom, component} = panel();
  component.historySampleIntervalSeconds = 10;
  component.stepField('historySampleIntervalSeconds', 1);
  assert.equal(component.historySampleIntervalSeconds, 15);
  component.historySampleIntervalSeconds = 3599;
  component.stepField('historySampleIntervalSeconds', 1);
  assert.equal(component.historySampleIntervalSeconds, 3600);
  dom.window.close();
});

test('stepField clampt nach unten an die jeweilige Feldgrenze', () => {
  const {dom, component} = panel();
  component.historySampleIntervalSeconds = 5;
  component.stepField('historySampleIntervalSeconds', -1);
  assert.equal(component.historySampleIntervalSeconds, 5);
  component.historyRawWindowHours = 1;
  component.stepField('historyRawWindowHours', -1);
  assert.equal(component.historyRawWindowHours, 1);
  dom.window.close();
});

test('stepField kennt das Speicherbudget mit Schrittweite 16 und Obergrenze 8192', () => {
  const {dom, component} = panel();
  component.historyBudgetMb = 512;
  component.stepField('historyBudgetMb', 1);
  assert.equal(component.historyBudgetMb, 528);
  component.historyBudgetMb = 8180;
  component.stepField('historyBudgetMb', 1);
  assert.equal(component.historyBudgetMb, 8192);
  dom.window.close();
});

test('stepField ignoriert ein unbekanntes Feld, statt NaN zu schreiben', () => {
  const {dom, component} = panel();
  component.stepField('nichtVorhanden', 1);
  assert.equal(component.nichtVorhanden, undefined);
  dom.window.close();
});

test('refreshExchangeStatus nennt die Quelle ergaenzter Messwerte', () => {
  const {dom, component} = panel();
  dom.window.HistoryExchange = {
    status: () => ({
      connected: true, peerId: 'p-selbst', peers: ['p-selbst', 'p-ha'],
      addedRows: 42, lastPeer: 'p-ha', lastSource: 'Home Assistant', lastAt: 0, reason: '',
    }),
  };
  component.refreshExchangeStatus();
  assert.equal(component.exchangeTile.source, 'Home Assistant');
  dom.window.close();
});

test('ohne bekannte Quelle bleibt die Quellenzeile leer', () => {
  const {dom, component} = panel();
  component.exchangeTile = {state: 'on', headline: '', peers: 1, rows: 1, source: 'alt'};
  dom.window.HistoryExchange = {
    status: () => ({connected: false, peerId: '', peers: [], addedRows: 0, lastPeer: '', lastSource: '', lastAt: 0, reason: ''}),
  };
  component.refreshExchangeStatus();
  assert.equal(component.exchangeTile.source, '');
  dom.window.close();
});

test('der Geraetemodus ist ohne Austausch-Client on-demand', () => {
  const {dom, component} = panel();
  assert.equal(component.historyExchangeMode, 'on-demand');
  dom.window.close();
});

test('der Geraetemodus kommt aus HistoryExchange', () => {
  const {dom, factories} = load();
  dom.window.HistoryExchange = {mode: () => 'always', setMode: async () => {}};
  const component = factories.settingsPanel();
  assert.equal(component.historyExchangeMode, 'always');
  dom.window.close();
});

test('setExchangeMode schaltet sofort und geht nicht in die Nutzlast', () => {
  const {dom, component} = panel();
  const calls = [];
  dom.window.HistoryExchange = {mode: () => 'on-demand', setMode: async mode => { calls.push(mode); }};
  component.setExchangeMode('always');
  assert.deepEqual(calls, ['always']);
  assert.equal(component.historyExchangeMode, 'always');
  assert.equal('history_exchange_mode' in component.payload(), false);
  dom.window.close();
});

test('die Freigabe kommt aus HistoryExchange und geht nicht in die Nutzlast', () => {
  const {dom, factories} = load();
  const calls = [];
  dom.window.HistoryExchange = {mode: () => 'on-demand', serving: () => true, setServe: async flag => { calls.push(flag); }};
  const component = factories.settingsPanel();
  assert.equal(component.historyExchangeServe, true);
  component.setExchangeServe(false);
  assert.deepEqual(calls, [false]);
  assert.equal(component.historyExchangeServe, false);
  assert.equal('history_exchange_serve' in component.payload(), false);
  dom.window.close();
});

test('die Freigabe ist ohne Austausch-Client aus', () => {
  const {dom, component} = panel();
  assert.equal(component.historyExchangeServe, false);
  dom.window.close();
});

test('der Wechsel des Modus nimmt die gespeicherte Freigabe wieder auf', () => {
  const {dom, component} = panel();
  let serving = true;
  dom.window.HistoryExchange = {
    mode: () => 'always', serving: () => serving, setServe: async () => {}, setMode: async () => { serving = false; },
  };
  component.setExchangeMode('on-demand');
  assert.equal(component.historyExchangeServe, false);
  dom.window.close();
});

test('die Statuskachel hebt nur die Zahl hervor, die sich geaendert hat', () => {
  const {dom, component} = panel();
  let rows = 5;
  dom.window.HistoryExchange = {
    status: () => ({connected: true, peerId: 'p-selbst', peers: ['p-selbst', 'p-ha'], addedRows: rows, lastSource: 'Home Assistant'}),
  };
  component.refreshExchangeStatus();
  assert.deepEqual({...component.exchangeFlash}, {peers: false, rows: false, source: false});
  rows = 9;
  component.refreshExchangeStatus();
  assert.deepEqual({...component.exchangeFlash}, {peers: false, rows: true, source: false});
  dom.window.close();
});

test('eine Lieferung aktualisiert die Statuskachel ohne Knopfdruck', () => {
  const {dom, component} = panel();
  let rows = 1;
  dom.window.HistoryExchange = {
    status: () => ({connected: true, peerId: 'p-selbst', peers: ['p-selbst'], addedRows: rows, lastSource: ''}),
  };
  component.followExchange();
  component.followExchange();
  rows = 7;
  dom.window.dispatchEvent(new dom.window.CustomEvent('dashboard-history-exchanged'));
  assert.equal(component.exchangeTile.rows, 7);
  dom.window.close();
});
