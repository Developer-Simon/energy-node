// Tests for the learned-suggestions band: pure selection and texts, no DOM. The catalogs
// must carry every text the band can show, in German and English.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { JSDOM } from 'jsdom';

const here = path.dirname(fileURLToPath(import.meta.url));
const webui = path.join(here, '..', 'internal', 'webui');
const jsDir = path.join(webui, 'static', 'js');
const autolearnDir = path.join(here, '..', 'internal', 'autolearn');
const suggestionsSource = fs.readFileSync(path.join(jsDir, 'automation-suggestions.js'), 'utf8');
const evidenceSource = fs.readFileSync(path.join(jsDir, 'automation-evidence.js'), 'utf8');
const catalogs = {
  de: JSON.parse(fs.readFileSync(path.join(webui, 'catalogs', 'de.json'), 'utf8')),
  en: JSON.parse(fs.readFileSync(path.join(webui, 'catalogs', 'en.json'), 'utf8')),
};

// Summary codes the new detectors emit (11a scope). switch_time gets its direction suffix at runtime.
const SUMMARY_CODES = [
  'switch_time.on', 'switch_time.off', 'runtime.forgotten', 'coupling.follow',
  'check.flapping', 'check.no_effect', 'check.overridden', 'check.offline_window', 'temperature.limit',
];
const LEGEND_SHAPES = ['day', 'events', 'scale'];
const FACT_CODES = ['window_s', 'direction_share', 'spread_min', 'hit_rate', 'overnight', 'cause', 'limit_s', 'feature', 'min_runtime', 'per_hour_max', 'season_months', 'knee'];
const CAUSE_VALUES = ['offline_window', 'clustered', 'scattered'];
const FIX_CODES = ['min_runtime', 'repeat', 'open_rule', 'add_condition', 'shift_time', 'move_before'];
const BUTTONS = ['open_assistant', 'later', 'never', 'undo'];
const BAND_KEYS = ['title', 'count_one', 'count_many', 'learning', 'more', 'less'];
const GROUPS = ['habit', 'check', 'reliability', 'energy'];
const EFFECT_CODES = ['effect.ok', 'effect.not_measurable', 'effect.waiting', 'effect.no_baseline'];
const SEASON_CODES = ['season_shift.switch_time', 'season_shift.away_standby', 'season_shift.surplus_window', 'season_shift.generic'];
const PARAM_CODES = ['time', 'start', 'window_quarters', 'on_w', 'kwh_day', 'gain', 'deadband_w', 'max_change_w'];

// Every catalog key the band needs, for one language.
function requiredKeys() {
  const keys = [];
  SUMMARY_CODES.forEach((code) => keys.push(`automations.learn.${code}.title`, `automations.learn.${code}.line`));
  // Die Regelmarke zeigt den Befund mit .text, deshalb braucht jede Zuverlässigkeitsprüfung auch diesen Text.
  SUMMARY_CODES.filter((code) => code.startsWith('check.')).forEach((code) => keys.push(`automations.learn.${code}.text`));
  LEGEND_SHAPES.forEach((shape) => keys.push(`automations.learn.legend.${shape}`));
  FACT_CODES.forEach((code) => keys.push(`automations.learn.fact.${code}`));
  CAUSE_VALUES.forEach((value) => keys.push(`automations.learn.fact.cause.${value}`));
  FIX_CODES.forEach((code) => keys.push(`automations.learn.fix.${code}`));
  BUTTONS.forEach((name) => keys.push(`automations.learn.button.${name}`));
  BAND_KEYS.forEach((name) => keys.push(`automations.learn.band.${name}`));
  GROUPS.forEach((name) => keys.push(`automations.learn.group.${name}`));
  keys.push('automations.learn.hint.dismissed', 'automations.learn.lane.ist', 'automations.learn.lane.soll');
  keys.push('automations.learn.drop_failed');
  keys.push('automations.learn.season.heating', 'automations.learn.unit.kwh_week');
  // Wirkung: Befunde der Regelwirkung, Spurmarken, Einheiten, Parameter und Befunde zur Jahreszeit.
  keys.push('automations.learn.group.feedback', 'automations.learn.lane.before', 'automations.learn.lane.since');
  keys.push('automations.learn.legend.before_since', 'automations.learn.unit.actions_week');
  keys.push('automations.learn.button.open_rule', 'automations.learn.button.hide');
  EFFECT_CODES.forEach((code) => ['title', 'line', 'text'].forEach((part) => keys.push(`automations.learn.${code}.${part}`)));
  SEASON_CODES.forEach((code) => ['title', 'line', 'text'].forEach((part) => keys.push(`automations.learn.${code}.${part}`)));
  PARAM_CODES.forEach((name) => keys.push(`automations.learn.param.${name}`));
  return keys;
}

function load(i18n) {
  const dom = new JSDOM('<!doctype html><html><body></body></html>', { runScripts: 'outside-only' });
  if (i18n) dom.window.I18n = i18n;
  vm.runInContext(suggestionsSource, dom.getInternalVMContext());
  vm.runInContext(evidenceSource, dom.getInternalVMContext());
  return { api: dom.window.AutomationSuggestions, evidence: dom.window.AutomationEvidence, document: dom.window.document };
}

// Number format of the page: decimal comma, like I18n.formatNumber in German.
const germanI18n = {
  formatNumber: (value, decimals = 0) => Number(value).toFixed(decimals).replace('.', ','),
};

// Translation stub: returns the key and remembers the calls so params can be checked.
function recorder() {
  const calls = [];
  const t = (key, params) => {
    calls.push({ key, params });
    return key;
  };
  return { t, calls };
}

function suggestion(code, params, shape = 'day') {
  return {
    id: code + ':x',
    group: 'habit',
    device: 'Werkstatt',
    summary: { code, params },
    evidence: { shape, from: 0, to: 1440, ist: [], soll: [] },
    facts: [],
    apply: [],
  };
}

test('arrange with 6 suggestions and max 3 shows 3 and counts 3 more', () => {
  const { api } = load();
  const list = [1, 2, 3, 4, 5, 6].map((n) => ({ id: 'id' + n }));
  const { visible, rest } = api.arrange(list, 3);
  assert.deepEqual(visible.map((s) => s.id), ['id1', 'id2', 'id3']);
  assert.equal(rest, 3);
});

test('arrange keeps the list order and reports no rest when the list fits', () => {
  const { api } = load();
  const list = [{ id: 'a' }, { id: 'b' }];
  const { visible, rest } = api.arrange(list, 3);
  assert.deepEqual(visible, list);
  assert.equal(rest, 0);
});

test('arrange with max 0 or a missing list shows nothing', () => {
  const { api } = load();
  const zero = api.arrange([{ id: 'a' }, { id: 'b' }], 0);
  assert.equal(zero.visible.length, 0);
  assert.equal(zero.rest, 2);
  const none = api.arrange(undefined, 3);
  assert.equal(none.visible.length, 0);
  assert.equal(none.rest, 0);
});

test('title and line use the summary code as catalog key and pass the params', () => {
  const { api } = load();
  const { t, calls } = recorder();
  api.title(suggestion('switch_time.off', { device: 'Leiste', time: '22:30', hits: 12, days: 14 }), t);
  api.line(suggestion('switch_time.off', { device: 'Leiste', time: '22:30', hits: 12, days: 14 }), t);
  assert.deepEqual(calls.map((c) => c.key), ['automations.learn.switch_time.off.title', 'automations.learn.switch_time.off.line']);
  assert.equal(calls[0].params.time, '22:30');
  assert.equal(calls[1].params.hits, 12);
});

test('offline window minutes become clock times and the no effect share becomes percent', () => {
  const { api } = load();
  const { t, calls } = recorder();
  api.title(suggestion('check.offline_window', { rule: 'Nacht', device: 'NAS', window_from: 1350, window_to: 360 }), t);
  assert.equal(calls[0].params.window_from, '22:30');
  assert.equal(calls[0].params.window_to, '06:00');
  api.line(suggestion('check.no_effect', { rule: 'R', device: 'D', failures: 9, share: 0.38 }), t);
  assert.equal(calls[1].params.share, 38);
});

test('legend follows the evidence shape and is empty for an unknown shape', () => {
  const { api } = load();
  const { t, calls } = recorder();
  api.legend(suggestion('switch_time.on', {}, 'day'), t);
  api.legend(suggestion('switch_time.on', {}, 'curve'), t);
  assert.equal(calls[0].key, 'automations.learn.legend.day');
  assert.equal(calls.length, 1, 'unknown shape asks for no text');
});

test('every band summary code has title and line in both languages', () => {
  const missing = [];
  ['de', 'en'].forEach((lang) => {
    requiredKeys().forEach((key) => {
      const value = catalogs[lang][key];
      if (typeof value !== 'string' || value.trim() === '') missing.push(`${lang}: ${key}`);
    });
  });
  assert.deepEqual(missing, []);
});

test('band texts have no semicolons and no joining dashes', () => {
  const bad = [];
  ['de', 'en'].forEach((lang) => {
    requiredKeys().forEach((key) => {
      const value = catalogs[lang][key];
      if (/;|–|—| - /.test(value)) bad.push(`${lang}: ${key}`);
    });
  });
  assert.deepEqual(bad, []);
});

test('the summary codes of the backend are the ones the band covers', () => {
  // Scans the Text{Code: "..."} literals of the detectors (not tests). A dotted prefix such as
  // "switch_time." gets its direction suffix, which the detector takes from on and off.
  const found = new Set();
  fs.readdirSync(autolearnDir)
    .filter((name) => name.endsWith('.go') && !name.endsWith('_test.go'))
    .forEach((name) => {
      const src = fs.readFileSync(path.join(autolearnDir, name), 'utf8');
      for (const match of src.matchAll(/Text\{Code: "([a-z_.]+)"/g)) {
        const code = match[1];
        if (code.endsWith('.')) {
          found.add(code + 'on');
          found.add(code + 'off');
        } else if (/^(switch_time|runtime|coupling|check|temperature)\./.test(code)) {
          found.add(code);
        }
      }
    });
  SUMMARY_CODES.forEach((code) => assert.ok(found.has(code), `backend emits ${code}`));
});

test('the Go fact and fix codes the band shows have catalog keys in both languages', () => {
  const keys = [];
  FACT_CODES.forEach((code) => keys.push(`automations.learn.fact.${code}`));
  FIX_CODES.forEach((code) => keys.push(`automations.learn.fix.${code}`));
  ['de', 'en'].forEach((lang) => {
    keys.forEach((key) => assert.ok(catalogs[lang][key], `${lang}: ${key}`));
  });
});

test('a day suggestion draws its marks on both edges of the axis through the band', () => {
  const { api, evidence, document } = load();
  const { t } = recorder();
  const s = suggestion('switch_time.off', { device: 'Leiste', time: '22:30', hits: 12, days: 14 }, 'day');
  s.evidence = { shape: 'day', from: 0, to: 1440, ist: [1435, 0], soll: [0], ist_spans: [], soll_spans: [] };
  assert.equal(api.title(s, t), 'automations.learn.switch_time.off.title');
  const host = document.createElement('div');
  host.innerHTML = evidence.render(s.evidence, t, { full: true });
  const bars = Array.from(host.querySelectorAll('path.auto-learn-bar')).map((b) => Number(b.getAttribute('data-x')));
  assert.equal(bars.length, 2, 'one bar for minute 0 and one for minute 1435');
  assert.ok(bars.every((x) => x >= 0 && x <= 100), 'no bar outside the axis');
  assert.ok(bars.some((x) => x < 1) && bars.some((x) => x > 99), 'bars sit on both edges');
  const xs = Array.from(host.querySelectorAll('line.auto-learn-mark-soll')).map((m) => Number(m.getAttribute('x1')));
  assert.equal(xs.length, 1);
  assert.ok(xs.every((x) => x >= 0 && x <= 100), 'no mark outside the axis');
  assert.ok(xs.some((x) => x === 0));
});

// Band tests: the Alpine data object with a fake fetch. The factory comes from a fake
// Alpine.data, the way automations.page.js registers its own component.
function finding(id, extra = {}) {
  return {
    id,
    group: 'habit',
    device: 'Werkstatt',
    confidence: 'high',
    summary: { code: 'switch_time.off', params: { device: 'Leiste', time: '22:30', hits: 12, days: 14 } },
    evidence: { shape: 'day', from: 0, to: 1440, ist: [1435], soll: [0], ist_spans: [], soll_spans: [] },
    facts: [{ code: 'hit_rate', value: 0.8 }],
    apply: [{ code: 'open_rule', rule_id: 'r1' }],
    ...extra,
  };
}

// Objects made inside the vm realm fail strict deep equality, so compare plain copies.
const plain = (value) => JSON.parse(JSON.stringify(value));

function withTemplate(s) {
  return { ...s, apply: [{ code: 'follow_switch', template: 'follow_switch', prefill: { source: 'a' } }] };
}

// A route that returns FAILED answers the request with HTTP 500.
const FAILED = Symbol('failed');

function loadBand(routes) {
  const dom = new JSDOM('<!doctype html><html><body></body></html>', { runScripts: 'outside-only' });
  const calls = [];
  let factory = null;
  dom.window.Alpine = { data: (name, fn) => { if (name === 'autoLearnBand') factory = fn; } };
  dom.window.fetch = async (url, options = {}) => {
    const method = options.method || 'GET';
    calls.push({ url, method, headers: options.headers || {} });
    const body = routes(url, method);
    if (body === FAILED) return { ok: false, status: 500, json: async () => ({}) };
    return { ok: true, status: 200, json: async () => body };
  };
  const context = dom.getInternalVMContext();
  vm.runInContext(suggestionsSource, context);
  vm.runInContext(evidenceSource, context);
  assert.equal(typeof factory, 'function', 'autoLearnBand is registered with Alpine');
  const band = factory();
  return { band, calls, window: dom.window, close: () => dom.window.close() };
}

const SUGGESTIONS_PATH = '/api/v1/automations/suggestions';
const listRoutes = (body) => (url, method) => (method === 'GET' ? body : { ok: true });

test('the band loads once and reads the suggestions and the learning counts', async () => {
  const a = finding('a:1');
  const b = finding('b:2');
  const { band, calls, close } = loadBand(listRoutes({ enabled: true, suggestions: [a, b], learning: { since: 1, devices: 14, days: 4 } }));
  await band.load();
  assert.equal(calls.length, 1);
  assert.equal(calls[0].url.endsWith(SUGGESTIONS_PATH), true);
  assert.equal(band.shown, true);
  assert.equal(band.count, 2);
  assert.equal(band.days, 4);
  assert.equal(band.devices, 14);
  close();
});

test('the band is absent when learning is off, and also when the load fails', async () => {
  const off = loadBand(listRoutes({ enabled: false, suggestions: [], learning: { since: 1, devices: 2, days: 1 } }));
  await off.band.load();
  assert.equal(off.band.shown, false);
  off.close();

  const failing = loadBand(() => { throw new Error('offline'); });
  await failing.band.load();
  assert.equal(failing.band.shown, false);
  failing.close();
});

test('without suggestions the band shows the learning text with days and devices', async () => {
  const { band, close } = loadBand(listRoutes({ enabled: true, suggestions: [], learning: { since: 1, devices: 14, days: 4 } }));
  await band.load();
  const { t, calls } = recorder();
  assert.equal(band.count, 0);
  band.learningText(t);
  assert.equal(calls[0].key, 'automations.learn.band.learning');
  assert.deepEqual(plain(calls[0].params), { days: 4, devices: 14 });
  close();
});

test('collapsed the band shows three tiles and counts the rest, expanded it shows all', async () => {
  const list = [finding('1'), finding('2'), finding('3'), finding('4'), finding('5'), finding('6')];
  const { band, close } = loadBand(listRoutes({ enabled: true, suggestions: list, learning: { since: 1, devices: 1, days: 1 } }));
  await band.load();
  assert.equal(band.visible.length, 3);
  assert.equal(band.rest, 3);
  band.expandAll();
  assert.equal(band.visible.length, 6);
  assert.equal(band.rest, 0);
  close();
});

test('dismiss removes the suggestion, shows the hint and posts the dismiss route', async () => {
  const a = finding('a:1');
  const b = finding('b:2');
  const { band, calls, window, close } = loadBand(listRoutes({ enabled: true, suggestions: [a, b], learning: { since: 1, devices: 1, days: 1 } }));
  let changed = 0;
  window.addEventListener('automation-findings-changed', () => { changed += 1; });
  await band.load();
  await band.dismiss(band.items[0]);
  const post = calls[calls.length - 1];
  assert.equal(post.method, 'POST');
  assert.equal(post.url, `${SUGGESTIONS_PATH}/${encodeURIComponent('a:1')}/dismiss`);
  assert.equal(post.headers['X-CSRF-Token'], '');
  assert.equal(band.count, 1);
  assert.equal(band.dropped.length, 1, 'the hint is shown');
  assert.equal(band.dropped[0].item.id, 'a:1');
  assert.equal(changed, 1);
  close();
});

test('later posts the later route and shows the same hint', async () => {
  const { band, calls, close } = loadBand(listRoutes({ enabled: true, suggestions: [finding('a:1')], learning: { since: 1, devices: 1, days: 1 } }));
  await band.load();
  band.csrf = 'token-1';
  await band.later(band.items[0]);
  const post = calls[calls.length - 1];
  assert.equal(post.url.endsWith('/later'), true);
  assert.equal(post.headers['X-CSRF-Token'], 'token-1');
  assert.equal(band.count, 0);
  assert.equal(band.dropped.length, 1);
  close();
});

test('undo posts the undo route and puts the suggestion back at its place', async () => {
  const a = finding('a:1');
  const b = finding('b:2');
  const c = finding('c:3');
  const { band, calls, window, close } = loadBand(listRoutes({ enabled: true, suggestions: [a, b, c], learning: { since: 1, devices: 1, days: 1 } }));
  let changed = 0;
  window.addEventListener('automation-findings-changed', () => { changed += 1; });
  await band.load();
  await band.dismiss(band.items[1]);
  await band.undo();
  const post = calls[calls.length - 1];
  assert.equal(post.url, `${SUGGESTIONS_PATH}/${encodeURIComponent('b:2')}/undo`);
  assert.deepEqual(band.items.map((s) => s.id), ['a:1', 'b:2', 'c:3']);
  assert.equal(band.dropped.length, 0);
  assert.equal(changed, 2);
  close();
});

test('two drops within the hint time are both kept, and undo brings both back in their places', async () => {
  const a = finding('a:1');
  const b = finding('b:2');
  const c = finding('c:3');
  const { band, calls, close } = loadBand(listRoutes({ enabled: true, suggestions: [a, b, c], learning: { since: 1, devices: 1, days: 1 } }));
  await band.load();
  await band.dismiss(band.items[0]);
  await band.dismiss(band.items[0]);
  assert.deepEqual(band.items.map((s) => s.id), ['c:3']);
  assert.equal(band.dropped.length, 2, 'one hint with the counter of both');
  await band.undo();
  const undone = calls.filter((entry) => entry.url.endsWith('/undo')).map((entry) => entry.url);
  assert.deepEqual(undone, [
    `${SUGGESTIONS_PATH}/${encodeURIComponent('b:2')}/undo`,
    `${SUGGESTIONS_PATH}/${encodeURIComponent('a:1')}/undo`,
  ]);
  assert.deepEqual(band.items.map((s) => s.id), ['a:1', 'b:2', 'c:3']);
  assert.equal(band.dropped.length, 0);
  close();
});

test('a dismiss that fails shows the drop_failed toast and keeps the suggestion', async () => {
  const a = finding('a:1');
  const { band, close } = loadBand((url, method) => (method === 'GET'
    ? { enabled: true, suggestions: [a], learning: { since: 1, devices: 1, days: 1 } }
    : FAILED));
  const pushed = [];
  band.$store = { toasts: { push: (message, severity) => pushed.push({ message, severity }) } };
  await band.load();
  await band.dismiss(band.items[0]);
  assert.equal(band.count, 1, 'the tile stays');
  assert.equal(band.dropped.length, 0, 'no hint, nothing to undo');
  assert.deepEqual(pushed.map((entry) => entry.message), ['automations.learn.drop_failed']);
  assert.equal(pushed[0].severity, 'critical');
  close();
});

test('the assistant button needs a template fix and the editing permission', async () => {
  const unplanned = finding('p:1');
  const templ = withTemplate(finding('t:1'));
  const { band, close } = loadBand(listRoutes({ enabled: true, suggestions: [unplanned, templ], learning: { since: 1, devices: 1, days: 1 } }));
  await band.load();
  band.canEdit = true;
  assert.deepEqual(plain(band.actionsOf(band.items[0])), { assistant: false, apply: false, later: true, dismiss: true, openRule: false, hide: false });
  assert.deepEqual(plain(band.actionsOf(band.items[1])), { assistant: true, apply: false, later: true, dismiss: true, openRule: false, hide: false });
  assert.equal(band.fixOf(band.items[1]).template, 'follow_switch');
  close();
});

test('originOf gives the id and the kind of the suggestion for the assistant', async () => {
  const { band, close } = loadBand(listRoutes({ enabled: true, suggestions: [withTemplate(finding('t:1', { kind: 'temp_limit' }))], learning: { since: 1, devices: 1, days: 1 } }));
  await band.load();
  assert.deepEqual(plain(band.originOf(band.items[0])), { suggestion: 't:1', kind: 'temp_limit' });
  close();
});

function withOpsFix(s) {
  const fix = { code: 'add_condition', rule_id: 'r1', ops: [{ path: ['conditions', 0], value: { type: 'entity_value' } }] };
  return { ...s, apply: [fix] };
}

test('a fix with ops and no template gets the apply button with the fix label', async () => {
  const limit = withOpsFix(finding('l:1'));
  const { band, close } = loadBand(listRoutes({ enabled: true, suggestions: [limit], learning: { since: 1, devices: 1, days: 1 } }));
  await band.load();
  band.canEdit = true;
  assert.deepEqual(plain(band.actionsOf(band.items[0])), { assistant: false, apply: true, later: true, dismiss: true, openRule: false, hide: false });
  assert.equal(band.opFixOf(band.items[0]).code, 'add_condition');
  assert.equal(band.applyLabelOf(band.items[0], catalogT('de')), catalogs.de['automations.learn.fix.add_condition']);
  band.canEdit = false;
  assert.equal(band.actionsOf(band.items[0]).apply, false);
  close();
});

test('without the automations permission there are no buttons at all', async () => {
  const templ = withTemplate(finding('t:1'));
  const { band, close } = loadBand(listRoutes({ enabled: true, suggestions: [templ], learning: { since: 1, devices: 1, days: 1 } }));
  await band.load();
  band.canEdit = false;
  assert.deepEqual(plain(band.actionsOf(band.items[0])), { assistant: false, apply: false, later: false, dismiss: false, openRule: false, hide: false });
  close();
});

test('the band texts and the evidence come from the shared helpers', async () => {
  const s = finding('a:1');
  const { band, close } = loadBand(listRoutes({ enabled: true, suggestions: [s], learning: { since: 1, devices: 1, days: 1 } }));
  await band.load();
  const { t, calls } = recorder();
  assert.equal(band.titleOf(s, t), 'automations.learn.switch_time.off.title');
  assert.equal(band.groupLabel(s, t), 'automations.learn.group.habit');
  assert.equal(band.confidenceOf(s, t).tone, 'ok');
  assert.equal(band.confidenceOf({ ...s, confidence: 'medium' }, t).tone, 'wait');
  assert.match(band.evidenceOf(s, t), /auto-learn-shape-day/);
  assert.equal(calls[0].key, 'automations.learn.switch_time.off.title');
  close();
});

test('expand all shows the less button, and the same method collapses again', async () => {
  const list = [finding('1'), finding('2'), finding('3'), finding('4'), finding('5')];
  const { band, close } = loadBand(listRoutes({ enabled: true, suggestions: list, learning: { since: 1, devices: 1, days: 1 } }));
  await band.load();
  assert.equal(band.moreShown, true, 'the more button shows while there is a rest');
  band.open = '5';
  band.expandAll();
  assert.equal(band.all, true);
  assert.equal(band.visible.length, 5);
  assert.equal(band.rest, 0);
  assert.equal(band.moreShown, true, 'the less button stays reachable once expanded');
  band.expandAll();
  assert.equal(band.all, false);
  assert.equal(band.visible.length, 3);
  assert.equal(band.open, '', 'a card outside the collapsed tiles closes');
  assert.equal(band.moreShown, true);
  close();
});

test('the more button hides when everything fits and the band is collapsed', async () => {
  const { band, close } = loadBand(listRoutes({ enabled: true, suggestions: [finding('1'), finding('2')], learning: { since: 1, devices: 1, days: 1 } }));
  await band.load();
  assert.equal(band.moreShown, false);
  close();
});

// Catalog-backed translation: looks the text up and fills the {placeholders}, so formatted values can be checked.
function catalogT(lang = 'de') {
  return (key, params = {}) => String(catalogs[lang][key] ?? key)
    .replace(/\{(\w+)\}/g, (_, name) => (name in params ? String(params[name]) : ''));
}

test('the legend texts exist for day, events and scale and are empty for the other shapes', () => {
  const { api } = load();
  const t = catalogT('de');
  assert.equal(api.legend(suggestion('switch_time.on', {}, 'day'), t), catalogs.de['automations.learn.legend.day']);
  assert.equal(api.legend(suggestion('switch_time.on', {}, 'events'), t), catalogs.de['automations.learn.legend.events']);
  assert.equal(api.legend(suggestion('switch_time.on', {}, 'scale'), t), catalogs.de['automations.learn.legend.scale']);
  assert.equal(api.legend(suggestion('switch_time.on', {}, 'curve'), t), '');
  assert.equal(api.legend({ summary: { code: 'x' }, evidence: {} }, t), '');
});

test('toggle closes the tooltip, and closeTip closes it for Escape and for a click outside', async () => {
  const { band, close } = loadBand(listRoutes({ enabled: true, suggestions: [finding('a:1')], learning: { since: 1, devices: 1, days: 1 } }));
  await band.load();
  band.tipOpen = true;
  band.toggle('a:1');
  assert.equal(band.tipOpen, false, 'a new card starts with the tooltip closed');
  band.toggle('a:1');
  band.tipOpen = true;
  band.closeTip();
  assert.equal(band.tipOpen, false);
  close();
});

test('toggle points the card caret at the middle of the chosen tile', async () => {
  const { band, close } = loadBand(listRoutes({ enabled: true, suggestions: [finding('a:1')], learning: { since: 1, devices: 1, days: 1 } }));
  await band.load();
  const row = { getBoundingClientRect: () => ({ left: 40, width: 900 }) };
  const tile = { parentElement: row, getBoundingClientRect: () => ({ left: 350, width: 300 }) };
  band.toggle('a:1', tile);
  assert.equal(band.caret, '460px');
  band.toggle('a:1', tile);
  assert.equal(band.open, '');
  assert.equal(band.caret, '460px', 'closing keeps the caret, so the card leaves where it came from');
  close();
});

test('opening a card sets enter for the trace entrance, switching cards does not, and it clears after the entrance', async () => {
  const { band, close } = loadBand(listRoutes({ enabled: true, suggestions: [finding('a:1'), finding('b:2')], learning: { since: 1, devices: 1, days: 1 } }));
  await band.load();
  assert.equal(band.enter, false);
  band.toggle('a:1');
  assert.equal(band.enter, true, 'expanding from closed starts the entrance');
  band.toggle('b:2');
  assert.equal(band.open, 'b:2');
  assert.equal(band.enter, true, 'switching to another card keeps the entrance as it is');
  band.toggle('b:2');
  assert.equal(band.enter, false, 'closing ends the entrance');
  band.toggle('a:1');
  assert.equal(band.enter, true, 'opening again starts the entrance again');
  await new Promise((resolve) => setTimeout(resolve, 450));
  assert.equal(band.enter, false, 'the entrance clears after 400 ms');
  close();
});

test('the band card carries the enter class and the trace has 280 ms with a 120 ms delay', () => {
  const template = fs.readFileSync(path.join(webui, 'templates', 'automations.html'), 'utf8');
  assert.match(template, /class="auto-learn-card" data-tour="auto-learn-card" x-bind:class="\{ 'is-enter': enter \}"/);
  const css = fs.readFileSync(path.join(webui, 'static', 'css', 'automations.css'), 'utf8');
  assert.match(css, /\.auto-learn-card\.is-enter \.auto-learn-plot-svg\.is-soll \{ animation: auto-learn-trace 280ms cubic-bezier\(0\.23, 1, 0\.32, 1\) 120ms both; \}/);
  assert.match(css, /\.auto-learn-card\.is-enter \.auto-learn-shape-events \.auto-learn-lane\.is-soll \.auto-learn-lane-svg \{ animation: auto-learn-trace 280ms cubic-bezier\(0\.23, 1, 0\.32, 1\) 120ms both; \}/);
  // Reduzierte Bewegung: nur Deckkraft, ohne Spur-Maske
  const reduced = css.slice(css.indexOf('@media (prefers-reduced-motion: reduce)', css.indexOf('.auto-learn-card.is-enter')));
  assert.match(reduced, /\.auto-learn-card\.is-enter \.auto-learn-plot-svg\.is-soll[^{]*\{ animation: auto-learn-chart-fade 280ms ease-out 120ms both; \}/);
});

test('the learning text in de and en is the agreed wording with both placeholders', () => {
  assert.equal(
    catalogs.de['automations.learn.band.learning'],
    'Lernt seit {days} Tagen aus {devices} Geräten. Erste Vorschläge kommen, sobald ein Muster an mindestens 10 Tagen sicher ist.',
  );
  for (const lang of ['de', 'en']) {
    assert.match(catalogs[lang]['automations.learn.band.learning'], /\{days\}/);
    assert.match(catalogs[lang]['automations.learn.band.learning'], /\{devices\}/);
  }
  assert.match(catalogs.en['automations.learn.band.learning'], /10 days/);
});

test('the energy group is drawn in the pv flow colour', () => {
  const css = fs.readFileSync(path.join(webui, 'static', 'css', 'automations.css'), 'utf8');
  assert.match(css, /\.auto-learn-group\.is-energy \{ color: var\(--flow-pv\); \}/);
});

// Fact values as the card shows them, for one language.
function factText(code, value, lang = 'de') {
  const { band, close } = loadBand(listRoutes({ enabled: true, suggestions: [], learning: { since: 1, devices: 1, days: 1 } }));
  const s = { ...finding('f:1'), facts: [{ code, value }] };
  const [fact] = band.factsOf(s, catalogT(lang));
  close();
  return fact.value;
}

test('spread in minutes is rounded to whole minutes with the unit', () => {
  assert.equal(factText('spread_min', 7.8333), '8 min');
});

test('seconds stay seconds below two minutes and switch to minutes from 120 s', () => {
  assert.equal(factText('window_s', 150), '2.5 min');
  assert.equal(factText('window_s', 90), '90 s');
  assert.equal(factText('limit_s', 120), '2 min');
  assert.equal(factText('limit_s', 59.6), '60 s');
});

test('minimum runtime is in seconds and per hour counts are whole numbers', () => {
  assert.equal(factText('min_runtime', 45), '45 s');
  assert.equal(factText('per_hour_max', 3), '3 pro Stunde');
  assert.equal(factText('per_hour_max', 3, 'en'), '3 per hour');
});

test('hit rate and direction share stay percent, season months stay as they are', () => {
  assert.equal(factText('hit_rate', 0.8), '80 %');
  assert.equal(factText('direction_share', 0.375), '38 %');
  assert.equal(factText('season_months', [1, 2]), '1,2');
});

test('any other numeric fact is rounded to at most one decimal', () => {
  assert.equal(factText('unknown_code', 3.14159), '3.1');
  assert.equal(factText('unknown_code', 4), '4');
});

test('the heating validity reads the knee and is empty without one', () => {
  const { band, close } = loadBand(listRoutes({ enabled: false, suggestions: [] }));
  const t = catalogT('de');
  const withKnee = { season: { from_week: 40, to_week: 16, heating_below_c: 15.04 } };
  assert.equal(band.heatingOf(withKnee, t), 'Heizzeit unter 15 °C');
  assert.equal(band.heatingOf({ season: { from_week: 40, to_week: 16 } }, t), '');
  assert.equal(band.heatingOf({}, t), '');
  close();
});

test('a heating only season shows no week range, a dated season shows its weeks', () => {
  const { band, close } = loadBand(listRoutes({ enabled: false, suggestions: [] }));
  const t = catalogT('de');
  assert.equal(band.seasonOf({ season: { heating_below_c: 15 } }, t), '');
  assert.equal(band.seasonOf({}, t), catalogs.de['automations.learn.season.all']);
  assert.equal(band.seasonOf({ season: { from_week: 40, to_week: 16 } }, t), 'Gilt von KW 40 bis KW 16');
  close();
});

test('a feedback finding shows no season pill, even without a season', () => {
  const { band, close } = loadBand(listRoutes({ enabled: false, suggestions: [] }));
  const t = catalogT('de');
  assert.equal(band.seasonOf({ group: 'feedback' }, t), '');
  assert.equal(band.seasonOf({ group: 'feedback', season: { from_week: 40, to_week: 16 } }, t), '');
  assert.equal(band.seasonOf({ group: 'check' }, t), catalogs.de['automations.learn.season.all']);
  close();
});

test('a finding with only the heating limit shows the chip and no week range', () => {
  const { band, close } = loadBand(listRoutes({ enabled: false, suggestions: [] }));
  const t = catalogT('de');
  const finding = { season: { from_week: 0, to_week: 0, heating_below_c: 15.04 } };
  assert.equal(band.seasonOf(finding, t), '');
  assert.equal(band.heatingOf(finding, t), 'Heizzeit unter 15 °C');
  close();
});

test('the temperature limit title and line show the rule, device, knee and weekly kWh', () => {
  const { api } = load(germanI18n);
  const t = catalogT('de');
  const s = suggestion('temperature.limit', { rule: 'Pumpe Nacht', device: 'Wärmepumpe', knee: 15, kwh_warm: 1.2345 }, 'scale');
  assert.equal(api.title(s, t), 'Pumpe Nacht nur bei Außentemperatur unter 15 °C');
  assert.equal(api.line(s, t), 'In warmen Wochen verbraucht Wärmepumpe 1,2 kWh pro Woche. Mit der Bedingung schaltet die Regel nur bei Kälte.');
  assert.equal(api.legend(s, t), catalogs.de['automations.learn.legend.scale']);
});

test('the baseload drift line names the cause, or an unmeasured consumer without a device', () => {
  const { api } = load(germanI18n);
  const t = catalogT('de');
  const measured = suggestion('baseload.drift', { w: 80, kwh_month: 57.6, candidate: 'Heizlüfter' }, 'scale');
  assert.equal(api.line(measured, t), 'Nachts 80 W mehr, rund 57,6 kWh im Monat');
  assert.ok(api.text(measured, t).endsWith('Verursacher ist Heizlüfter.'));
  const unmeasured = suggestion('baseload.drift', { w: 80, kwh_month: 57.6, candidate: '' }, 'scale');
  assert.ok(api.text(unmeasured, t).endsWith('Verursacher ist ein nicht gemessener Verbraucher.'));
});

test('the battery empty line names the night consumers, or an unmeasured one without a device', () => {
  const { api } = load(germanI18n);
  const t = catalogT('de');
  const measured = suggestion('battery.empty_early', { time: '00:00', kwh_missing: 12.4, candidates: 'Heizlüfter' }, 'curve');
  assert.ok(api.text(measured, t).endsWith('Hauptverbraucher in der Nacht: Heizlüfter.'));
  const unmeasured = suggestion('battery.empty_early', { time: '00:00', kwh_missing: 12.4, candidates: '' }, 'curve');
  assert.ok(api.text(unmeasured, t).endsWith('Hauptverbraucher in der Nacht: ein nicht gemessener Verbraucher.'));
});

test('a scale evidence with the weekly unit shows the catalog unit on the axis', () => {
  const { evidence } = load();
  const t = catalogT('de');
  const html = evidence.render({ shape: 'scale', ist_value: 12, soll_value: 0, unit: 'kwh_week' }, t);
  assert.ok(html.includes('kWh/Woche'), 'the unit text is shown');
  assert.ok(!html.includes('kwh_week'), 'the raw unit code is not shown');
});

test('the temperature limit and the knee fact have catalog texts in both languages', () => {
  ['de', 'en'].forEach((lang) => {
    ['automations.learn.temperature.limit.title', 'automations.learn.temperature.limit.line', 'automations.learn.fact.knee', 'automations.learn.group.energy'].forEach((key) => {
      assert.ok(catalogs[lang][key], `${lang}: ${key}`);
    });
  });
});

test('textOf gives the explanation text with the data of the code', () => {
  const { api } = load();
  const { t, calls } = recorder();
  const s = suggestion('switch_time.off', { device: 'Leiste', time: '22:30', hits: 12, days: 14 });
  const shown = api.text(s, catalogT());
  assert.match(shown, /Leiste/);
  assert.match(shown, /22:30/);
  api.text(s, t);
  assert.equal(calls[0].key, 'automations.learn.switch_time.off.text');
  assert.equal(calls[0].params.time, '22:30');
});

test('textOf leaves the text empty for a code without a text key', () => {
  const { api } = load();
  const s = suggestion('scale.summary', { n: 1 }, 'scale');
  assert.equal(api.text(s, catalogT()), '');
});

test('textOf returns a catalog text for the sun variants, and an unknown code gets none', () => {
  const { api } = load();
  const before = suggestion('switch_time.sun_on', { device: 'Lampe', hits: 9, days: 14, event: 'sunset', offset_min: -20 });
  const after = suggestion('switch_time.sun_off', { device: 'Lampe', hits: 9, days: 14, event: 'sunrise', offset_min: 15 });
  assert.ok(api.text(before, catalogT()).length > 0, 'the before variant has a text');
  assert.ok(api.text(after, catalogT()).length > 0, 'the after variant has a text');
  assert.ok(!api.text(before, catalogT()).includes('automations.learn'), 'no raw key shown');
  assert.equal(api.text(suggestion('unknown.code', {}), catalogT()), '');
});

test('the sun variants pick before or after by the sign and show minutes and the translated event', () => {
  const { api } = load();
  const { t, calls } = recorder();
  api.title(suggestion('switch_time.sun_on', { device: 'Lampe', hits: 9, days: 14, event: 'sunset', offset_min: -20 }), t);
  const titleCall = calls.find((c) => c.key.endsWith('.title'));
  assert.equal(titleCall.key, 'automations.learn.switch_time.sun_on.before.title');
  assert.equal(titleCall.params.minutes, 20);
  assert.equal(titleCall.params.event, 'automations.sun_event.sunset');
  assert.equal('offset_min' in titleCall.params, false);

  const later = recorder();
  api.line(suggestion('switch_time.sun_off', { device: 'Lampe', hits: 9, days: 14, event: 'sunrise', offset_min: 0 }), later.t);
  const lineCall = later.calls.find((c) => c.key.endsWith('.line'));
  assert.equal(lineCall.key, 'automations.learn.switch_time.sun_off.after.line');
  assert.equal(lineCall.params.minutes, 0);
});

test('the sun variants show a translated title, not a raw key', () => {
  const { api } = load();
  const s = suggestion('switch_time.sun_off', { device: 'Lampe', hits: 9, days: 14, event: 'sunset', offset_min: 15 });
  const title = api.title(s, catalogT());
  assert.notEqual(title, 'automations.learn.switch_time.sun_off.after.title');
  assert.ok(!title.includes('automations.'), title);
});

test('decimal numbers in the summary are rounded to one decimal in the page format', () => {
  const { api } = load(germanI18n);
  const { resolveSummary } = api;
  const float = resolveSummary({ code: 'runtime.forgotten', params: { extra_kwh: 0.30000000000000004, runs: 12, lag_s: 4 } }, (key) => key);
  assert.equal(float.params.extra_kwh, '0,3');
  assert.equal(float.params.runs, 12);
  assert.equal(float.params.lag_s, 4);
  const big = resolveSummary({ code: 'away.standby', params: { kwh_day: 1234.5678 } }, (key) => key);
  assert.equal(big.params.kwh_day, '1234,6');
  const whole = resolveSummary({ code: 'away.standby', params: { kwh_day: 2.04 } }, (key) => key);
  assert.equal(whole.params.kwh_day, '2');
  const knee = resolveSummary({ code: 'temperature.limit', params: { knee: 15.04 } }, (key) => key);
  assert.equal(knee.params.knee, '15');
});

test('without a page number format the decimals keep a dot and one place', () => {
  const { api } = load();
  const { resolveSummary } = api;
  assert.equal(resolveSummary({ code: 'away.standby', params: { kwh_day: 0.30000000000000004 } }, (key) => key).params.kwh_day, '0.3');
  assert.equal(resolveSummary({ code: 'away.standby', params: { kwh_day: 1234.5678 } }, (key) => key).params.kwh_day, '1234.6');
});

test('the rules texts keep their shape for a share and a sun code', () => {
  const { api } = load();
  const { resolveSummary } = api;
  const share = resolveSummary({ code: 'check.no_effect', params: { share: 0.38 } }, (key) => key);
  assert.equal(share.code, 'check.no_effect');
  assert.equal(share.params.share, 38);
  const sun = resolveSummary({ code: 'switch_time.sun_on', params: { event: 'sunrise', offset_min: -5 } }, (key) => key);
  assert.equal(sun.code, 'switch_time.sun_on.before');
  assert.equal(sun.params.minutes, 5);
});

test('a monitoring request opens its suggestion even beyond the band, and clears the request', async () => {
  const a = finding('a:1');
  const b = finding('b:2');
  const c = finding('c:3');
  const d = finding('d:4');
  const { band, window, close } = loadBand(listRoutes({ enabled: true, suggestions: [a, b, c, d], learning: { since: 1, devices: 1, days: 1 } }));
  await band.load();
  assert.ok(!band.visible.some((s) => s.id === 'd:4'), 'd:4 is beyond BAND_MAX');
  window.__automationSuggestionRequest__ = 'd:4';
  band.openRequested();
  assert.equal(band.open, 'd:4');
  assert.equal(band.all, true);
  assert.equal(window.__automationSuggestionRequest__, null);
  close();
});

test('an unknown monitoring request keeps the band as it is and the request', async () => {
  const a = finding('a:1');
  const { band, window, close } = loadBand(listRoutes({ enabled: true, suggestions: [a], learning: { since: 1, devices: 1, days: 1 } }));
  await band.load();
  window.__automationSuggestionRequest__ = 'zz:9';
  band.openRequested();
  assert.equal(band.open, '');
  assert.equal(window.__automationSuggestionRequest__, 'zz:9');
  close();
});

test('effect codes translate the unit and the waiting date through the page format', () => {
  const { api } = load({ formatDate: (d) => 'Datum ' + d.getDate() + '.' + (d.getMonth() + 1) + '.' });
  const { t } = recorder();
  const r = api.resolveSummary({ code: 'effect.ok', params: { unit: 'kwh_week', before: 1.25, since: 0.8 } }, t);
  assert.equal(r.params.unit, 'automations.learn.unit.kwh_week');
  assert.equal(r.params.before, '1.3');
  const w = api.resolveSummary({ code: 'effect.waiting', params: { unit: 'actions_week', date: '2026-12-01' } }, t);
  assert.equal(w.params.unit, 'automations.learn.unit.actions_week');
  assert.equal(w.params.date, 'Datum 1.12.');
});

test('effect dates stay ISO without a page date format', () => {
  const { api } = load();
  const { t } = recorder();
  const w = api.resolveSummary({ code: 'effect.waiting', params: { date: '2026-12-01' } }, t);
  assert.equal(w.params.date, '2026-12-01');
});

test('season shift codes get the translated parameter name, unknown kinds use the generic text', () => {
  const { api } = load();
  const { t } = recorder();
  const known = api.resolveSummary({ code: 'season_shift.surplus_window', params: { key: 'window_quarters', old: 8, new: 12, device: 'Wallbox' } }, t);
  assert.equal(known.code, 'season_shift.surplus_window');
  assert.equal(known.params.param, 'automations.learn.param.window_quarters');
  const unknown = api.resolveSummary({ code: 'season_shift.other', params: { key: 'on_w', old: 5, new: 7 } }, t);
  assert.equal(unknown.code, 'season_shift.generic');
  assert.equal(unknown.params.param, 'automations.learn.param.on_w');
});

test('withRuleName copies the finding and names its rule or scenario, with the id as fallback', () => {
  const { api } = load();
  const doc = { rules: [{ id: 'r1', name: 'Pumpe Nacht' }], scenarios: [{ id: 's1', name: 'Urlaub' }] };
  const s = { id: 'effect:r1', kind: 'effect', rule_ids: ['r1'], summary: { code: 'effect.ok', params: { before: 1 } } };
  const named = api.withRuleName(s, doc);
  assert.equal(named.summary.params.rule, 'Pumpe Nacht');
  assert.equal(named.summary.params.before, 1);
  assert.equal(s.summary.params.rule, undefined, 'the original finding stays as it was');
  assert.equal(api.withRuleName({ ...s, rule_ids: ['s1'] }, doc).summary.params.rule, 'Urlaub');
  assert.equal(api.withRuleName({ ...s, rule_ids: ['x9'] }, doc).summary.params.rule, 'x9');
});

test('the band titles an effect with the rule name from the page document', () => {
  const { band, close } = loadBand(listRoutes({ enabled: true, suggestions: [], learning: { since: 1, devices: 1, days: 1 } }));
  band.document = { rules: [{ id: 'r1', name: 'Pumpe Nacht' }], scenarios: [] };
  const { t, calls } = recorder();
  const s = { id: 'effect:r1', kind: 'effect', group: 'feedback', rule_ids: ['r1'], summary: { code: 'effect.not_measurable', params: { overridden: 0, fired: 3 } } };
  band.titleOf(s, t);
  assert.equal(calls[0].key, 'automations.learn.effect.not_measurable.title');
  assert.equal(calls[0].params.rule, 'Pumpe Nacht');
  close();
});

test('the legend of a before and since scale names both lanes', () => {
  const { api } = load();
  const { t, calls } = recorder();
  api.legend({ summary: { code: 'effect.ok' }, evidence: { shape: 'scale', labels: ['before', 'since'] } }, t);
  assert.equal(calls[0].key, 'automations.learn.legend.before_since');
});

test('feedback findings offer the rule button and hide, other findings do not', async () => {
  const feedback = { ...finding('effect:r1'), group: 'feedback', kind: 'effect', rule_ids: ['r1'] };
  const { band, close } = loadBand(listRoutes({ enabled: true, suggestions: [feedback, finding('p:1')], learning: { since: 1, devices: 1, days: 1 } }));
  await band.load();
  band.canEdit = true;
  assert.deepEqual(plain(band.actionsOf(band.items[0])), { assistant: false, apply: false, later: false, dismiss: false, openRule: true, hide: true });
  assert.deepEqual(plain(band.actionsOf(band.items[1])), { assistant: false, apply: false, later: true, dismiss: true, openRule: false, hide: false });
  band.canEdit = false;
  assert.equal(band.actionsOf(band.items[0]).hide, false);
  close();
});

test('openRuleOf opens the rules view on the rule, or the scenarios view on an expanded scenario', async () => {
  const { band, close } = loadBand(listRoutes({ enabled: true, suggestions: [], learning: { since: 1, devices: 1, days: 1 } }));
  const focused = [];
  band.focusRule = (id) => focused.push(id);
  band.scenarioExpanded = {};
  band.view = 'scenarios';
  band.document = { rules: [{ id: 'r1', name: 'Pumpe' }], scenarios: [{ id: 's1', name: 'Urlaub' }] };
  band.openRuleOf({ rule_ids: ['r1'] });
  assert.equal(band.view, 'rules');
  assert.deepEqual(focused, ['r1']);
  band.openRuleOf({ rule_ids: ['s1'] });
  assert.equal(band.view, 'scenarios');
  assert.equal(band.scenarioExpanded.s1, true);
  close();
});

test('scale axis labels below 10 use the decimal comma of the page format', () => {
  const { evidence, document } = load(germanI18n);
  const host = document.createElement('div');
  host.innerHTML = evidence.render({ shape: 'scale', ist_value: 2.5, soll_value: 1, unit: 'kwh_week' }, (key) => key);
  const labels = Array.from(host.querySelectorAll('.auto-learn-axis-label')).map((n) => n.textContent.split(' ')[0]);
  assert.deepEqual(labels, ['0', '2,5', '5']);
});
