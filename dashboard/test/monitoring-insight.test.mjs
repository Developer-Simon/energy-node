// Tests for the monitoring forecast and year components (window.MonitoringInsight drives the numbers).
// Alpine is a stub that only captures the factories, fetch is faked, storage can be made to throw.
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
const modelSource = fs.readFileSync(path.join(jsDir, 'monitoring-insight-model.js'), 'utf8');
const componentSource = fs.readFileSync(path.join(jsDir, 'monitoring-insight.js'), 'utf8');

const FORECAST_PATH = '/api/v1/monitoring/forecast';

function response(body) {
  return { ok: true, status: 200, json: async () => JSON.parse(JSON.stringify(body)) };
}

function create({ forecast = { needed: 14, days: [], readers: [] }, season = null, fail = false, throwStorage = false } = {}) {
  const dom = new JSDOM('<!doctype html><html><body></body></html>', { runScripts: 'outside-only', url: 'http://localhost/' });
  const context = dom.getInternalVMContext();
  installI18n(dom.window);
  if (throwStorage) {
    Object.defineProperty(dom.window, 'localStorage', { configurable: true, get() { throw new Error('storage denied'); } });
  }
  const factories = {};
  dom.window.Alpine = { data: (name, fn) => { factories[name] = fn; } };
  const calls = [];
  dom.window.fetch = async (url, options) => {
    calls.push({ url, options });
    if (fail) return { ok: false, status: 500, json: async () => ({}) };
    return response({ forecast, season });
  };
  vm.runInContext(modelSource, context);
  vm.runInContext(componentSource, context);
  return { dom, factories, calls };
}

function forecastComponent(options) {
  const { dom, factories, calls } = create(options);
  const component = factories.monitoringForecast();
  component.$refs = {};
  return { component, calls, dom };
}

test('monitoringForecast loads once', async () => {
  const { component, calls } = forecastComponent();
  await component.load();
  await component.load();
  assert.equal(calls.length, 1);
  assert.equal(calls[0].url, FORECAST_PATH);
  assert.equal(component.loaded, true);
});

test('monitoringForecast shows the learning status for a fresh node', async () => {
  const { component } = forecastComponent({ forecast: { needed: 14, days: [], readers: [] } });
  await component.load();
  assert.equal(component.status.kind, 'learning');
  assert.equal(component.learning, true);
  assert.ok(component.status.text.includes('14'), component.status.text);
});

test('monitoringForecast lists the readers and says so when there are none', async () => {
  const readers = [{ id: 'a', name: 'Garage Speicher' }, { id: 'b', name: 'Warmwasser' }];
  const withReaders = forecastComponent({ forecast: { needed: 14, days: [], readers } });
  await withReaders.component.load();
  assert.ok(withReaders.component.useText.includes('Garage Speicher'));
  assert.ok(withReaders.component.useText.includes('Warmwasser'));

  const none = forecastComponent({ forecast: { needed: 14, days: [], readers: [] } });
  await none.component.load();
  assert.equal(none.component.useText, none.dom.window.I18n.t('monitoring.forecast.use_none'));
});

test('monitoringForecast reports a load error', async () => {
  const { component } = forecastComponent({ fail: true });
  await component.load();
  assert.equal(component.failed, true);
  assert.equal(component.loaded, false);
  assert.ok(component.failedText.length > 0);
});

test('monitoringYear keeps the metric in storage', () => {
  const { dom, factories } = create();
  const component = factories.monitoringYear(() => null);
  component.$refs = {};
  component.setMetric('base');
  assert.equal(component.metric, 'base');
  assert.equal(dom.window.localStorage.getItem('monitoring.season.metric'), 'base');
});

test('monitoringYear works with a throwing storage', () => {
  const { factories } = create({ throwStorage: true });
  const component = factories.monitoringYear(() => null);
  component.$refs = {};
  assert.equal(component.metric, 'pv');
  assert.doesNotThrow(() => component.setMetric('base'));
  assert.equal(component.metric, 'base');
});

function seasonWith(weeks, year = 2026, week = 3) {
  return { year, week, weeks };
}

test('monitoringYear shows the statistics legend only when a shown week comes from the statistics', () => {
  const withStats = seasonWith([
    { key: '2025-W01', pv_kwh: 10, source: 'stats' },
    { key: '2026-W01', pv_kwh: 12, source: 'live' },
  ]);
  const { factories } = create();
  const stats = factories.monitoringYear(() => withStats);
  stats.$refs = {};
  assert.equal(stats.hasStats, true);

  const plain = factories.monitoringYear(() => seasonWith([
    { key: '2025-W01', pv_kwh: 10, source: 'live' },
    { key: '2026-W01', pv_kwh: 12, source: 'live' },
  ]));
  plain.$refs = {};
  assert.equal(plain.hasStats, false);
});

test('monitoringYear shows the gap legend only when the current year misses a week before the current one', () => {
  const { factories } = create();
  const gappy = factories.monitoringYear(() => seasonWith([
    { key: '2026-W01', pv_kwh: 5, source: 'live' },
    { key: '2026-W03', pv_kwh: 7, source: 'live' },
  ]));
  gappy.$refs = {};
  assert.equal(gappy.hasGaps, true);

  const full = factories.monitoringYear(() => seasonWith([
    { key: '2026-W01', pv_kwh: 5, source: 'live' },
    { key: '2026-W02', pv_kwh: 6, source: 'live' },
    { key: '2026-W03', pv_kwh: 7, source: 'live' },
  ]));
  full.$refs = {};
  assert.equal(full.hasGaps, false);
});

// monitoringDay: getValues and getFocus stand in for learned.values and learnedFocus.
function dayComponent(values, initialFocus = '') {
  const { dom, factories } = create();
  let focus = initialFocus;
  const component = factories.monitoringDay(() => values, () => focus);
  component.$refs = {};
  return { component, dom, setFocus: (value) => { focus = value; } };
}

const PLUG_VALUES = [
  { key: 'device/plug/usual_on', value: '16:45', n: 12, device_name: 'Steckdose' },
  { key: 'device/plug/usual_off', value: '22:30', n: 12, device_name: 'Steckdose' },
];

test('monitoringDay opens the device row for a focused key', () => {
  const { component, setFocus } = dayComponent(PLUG_VALUES);
  setFocus('device/plug/usual_off');
  component.follow();
  assert.equal(component.open, 'plug');
});

test('monitoringDay opens the house row for site keys', () => {
  const values = [
    { key: 'site/night_rest', value: '23:15', n: 12 },
    { key: 'site/day_start', value: '06:30', n: 12 },
  ];
  const { component, setFocus } = dayComponent(values);
  setFocus('site/day_start');
  component.follow();
  assert.equal(component.open, 'house');
});

test('monitoringDay ignores a click after a swipe', () => {
  const { component } = dayComponent(PLUG_VALUES);
  component.moved = true;
  component.toggle('plug');
  assert.equal(component.open, '');
  component.toggle('plug');
  assert.equal(component.open, 'plug');
});

test('monitoringDay reads the window at the picked time', () => {
  const { component } = dayComponent(PLUG_VALUES);
  component.t = 17 * 60;
  assert.equal(component.readTime, '17:00');
  assert.equal(component.readText, 'Üblich an: Steckdose');
});

test('monitoringDay links only the surplus tile to the forecast', () => {
  const values = [
    { key: 'site/pv_reserve_w', value: 1200, n: 12 },
    { key: 'site/surplus_left_wh', value: 4200, n: 12 },
  ];
  const { component } = dayComponent(values);
  const reserve = component.site.find((tile) => tile.id === 'r');
  const surplus = component.site.find((tile) => tile.id === 's');
  assert.equal(reserve.link, undefined);
  assert.equal(surplus.link, true);
});

test('monitoringDay shows the window as a label', () => {
  const { component } = dayComponent(PLUG_VALUES);
  const plug = component.rows.find((row) => row.id === 'plug');
  assert.equal(plug.label, '16:45 bis 22:30');
});

test('monitoringDay clears a swipe after the click that follows pointerup', async () => {
  const { component, dom } = dayComponent(PLUG_VALUES);
  const rows = dom.window.document.createElement('div');
  component.$refs = { rows };
  component.$watch = () => {};
  component.init();
  component.moved = true;
  rows.dispatchEvent(new dom.window.Event('pointerup'));
  assert.equal(component.moved, true, 'still set in the same task, so the click is ignored');
  await new Promise((resolve) => setTimeout(resolve, 5));
  assert.equal(component.moved, false);
  component.toggle('plug');
  assert.equal(component.open, 'plug');
});

test('monitoringDay reads the rows once for the same values array', () => {
  const { component, dom } = dayComponent(PLUG_VALUES);
  const M = dom.window.MonitoringInsight;
  const original = M.dayRows;
  let calls = 0;
  M.dayRows = (...args) => { calls += 1; return original(...args); };
  component.rows;
  component.rows;
  component.readText;
  assert.equal(calls, 1);
});

// Fake observer and listener spies, to see what destroy() releases.
function fakeResizeObserver(dom) {
  const log = { disconnects: 0 };
  dom.window.ResizeObserver = class {
    observe() {}
    disconnect() { log.disconnects += 1; }
  };
  return log;
}
function spyListeners(el) {
  const log = { added: 0, removed: 0 };
  const add = el.addEventListener.bind(el);
  const remove = el.removeEventListener.bind(el);
  el.addEventListener = (type, fn, opts) => { log.added += 1; add(type, fn, opts); };
  el.removeEventListener = (type, fn, opts) => { log.removed += 1; remove(type, fn, opts); };
  return log;
}

test('monitoringDay destroy disconnects the observer and removes its listeners', () => {
  const { component, dom } = dayComponent(PLUG_VALUES);
  const observer = fakeResizeObserver(dom);
  const rows = dom.window.document.createElement('div');
  const listeners = spyListeners(rows);
  component.$refs = { rows };
  component.$watch = () => {};
  component.init();
  assert.equal(listeners.added, 4);
  component.destroy();
  assert.equal(observer.disconnects, 1);
  assert.equal(listeners.removed, 4);
});

test('monitoringForecast destroy disconnects the observer and removes its listeners', () => {
  const { component, dom } = forecastComponent();
  const observer = fakeResizeObserver(dom);
  const plot = dom.window.document.createElement('div');
  const listeners = spyListeners(plot);
  component.$refs = { plot };
  component.$watch = () => {};
  component.init();
  assert.equal(listeners.added, 4);
  component.destroy();
  assert.equal(observer.disconnects, 1);
  assert.equal(listeners.removed, 4);
});

test('monitoringDay shows only the date of the last change', () => {
  const changed = Math.floor(Date.now() / 1000) - 3 * 86400;
  const values = [
    { key: 'device/plug/usual_on', value: '16:45', n: 12, device_name: 'Steckdose', changed_at: changed },
    { key: 'device/plug/usual_off', value: '22:30', n: 12, device_name: 'Steckdose', changed_at: changed },
  ];
  const { component, dom } = dayComponent(values);
  const label = dom.window.I18n.t('monitoring.day.fact.changed');
  const fact = component.rows.find((row) => row.id === 'plug').facts.find(([name]) => name === label);
  assert.ok(fact, 'the changed fact is listed');
  assert.equal(fact[1].includes('vor'), false, fact[1]);
});

test('monitoringDay has no runs, site tiles or house count without values', () => {
  const { component } = dayComponent([]);
  assert.equal(component.runs.length, 0);
  assert.equal(component.site.length, 0);
  assert.equal(component.house.n, 0);
});

test('monitoringYear starts at the last week with data in the current year', () => {
  const { factories } = create();
  const year = factories.monitoringYear(() => ({
    year: 2026, week: 5,
    weeks: [
      { key: '2026-W01', pv_kwh: 5, source: 'live' },
      { key: '2026-W03', pv_kwh: 7, source: 'live' },
    ],
  }));
  year.$refs = {};
  assert.equal(year.selWeek, 3);
});

test('monitoringYear falls back to the current week without data', () => {
  const { factories } = create();
  const year = factories.monitoringYear(() => ({ year: 2026, week: 5, weeks: [] }));
  year.$refs = {};
  assert.equal(year.selWeek, 5);
});

test('monitoringForecast shows warmup progress without promising a forecast', async () => {
  const days = [{ day: '2026-12-06', actual_wh: 100, forecast_wh: 0, season_wh: 0, warmup: true }];
  const { component, dom } = forecastComponent({ forecast: { needed: 14, min_compared: 11, days, readers: [] } });
  await component.load();
  const t = (key, params) => dom.window.I18n.t(key, params);
  assert.equal(component.status.text, t('monitoring.forecast.status.learning.text_start', { needed: 14, left: 13 }));
  assert.equal(component.progress, t('monitoring.forecast.progress', { have: 1, needed: 14 }));
  assert.equal(component.readVerdict, t('monitoring.forecast.verdict.warmup'));
});

test('monitoringForecast selects the open forecast of today', async () => {
  const today = { day: '2026-12-09', forecast_wh: 300 };
  const { component, dom } = forecastComponent({ forecast: { needed: 14, min_compared: 11, days: [], readers: [], today } });
  await component.load();
  assert.equal(component.selDay.pending, true);
  assert.equal(component.readVerdict, dom.window.I18n.t('monitoring.forecast.verdict.pending'));
  assert.equal(component.days.length, 0);
});

test('monitoringForecast has no free slot for today when all 14 days are finished', async () => {
  const days = Array.from({ length: 14 }, (_, i) => ({
    day: '2026-11-' + String(i + 1).padStart(2, '0'), forecast_wh: 100, actual_wh: 100, season_wh: 100,
  }));
  const today = { day: '2026-12-09', forecast_wh: 300 };
  const { component } = forecastComponent({ forecast: { needed: 14, min_compared: 11, days, readers: [], today } });
  await component.load();
  assert.equal(component.columns.length, 14);
  assert.equal(component.selDay.day, '2026-11-14');
});

test('monitoringDay marks a window row without a year course as empty', () => {
  const { component } = dayComponent(PLUG_VALUES);
  const plug = component.rows.find((row) => row.id === 'plug');
  assert.equal(plug.yr, null);
  assert.equal(plug.yrEmpty, true);
});

test('monitoringDay never marks point, free or an incomplete house row as empty', () => {
  const { component } = dayComponent([
    { key: 'device/a/usual_on', value: '07:00', n: 12, device_name: 'A' },
    { key: 'device/b/usual_runtime_s', value: 1800, n: 12, device_name: 'B' },
    { key: 'site/night_rest', value: '23:00', n: 12 },
  ]);
  for (const id of ['a', 'b', 'house']) {
    assert.equal(component.rows.find((row) => row.id === id).yrEmpty, false, id);
  }
});

test('monitoringDay does not mark a window row with a year course', () => {
  const year = (v) => [1, 2, 3, 4].map((w) => ({ week: `2026-W0${w}`, value: v }));
  const { component } = dayComponent([
    { ...PLUG_VALUES[0], year: year('16:45') },
    { ...PLUG_VALUES[1], year: year('22:30') },
  ]);
  const plug = component.rows.find((row) => row.id === 'plug');
  assert.ok(plug.yr);
  assert.equal(plug.yrEmpty, false);
});
