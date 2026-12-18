// Tests for the monitoring page model (part A): groups, order, since text, steps, shade facts, week ranges.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { JSDOM } from 'jsdom';

const here = path.dirname(fileURLToPath(import.meta.url));
const jsDir = path.join(here, '..', 'internal', 'webui', 'static', 'js');
const source = fs.readFileSync(path.join(jsDir, 'monitoring-model.js'), 'utf8');

function load() {
  const dom = new JSDOM('<!doctype html><html><body></body></html>', { runScripts: 'outside-only' });
  // Zahlen kommen aus I18n.formatNumber, hier mit deutschem Tausenderpunkt.
  dom.window.I18n = { formatNumber: (value) => Number(value).toLocaleString('de-DE') };
  vm.runInContext(source, dom.getInternalVMContext());
  return dom.window.MonitoringModel;
}

// Results come from the vm realm, so they are copied into this realm before strict comparison.
const plain = (v) => (v === undefined ? v : JSON.parse(JSON.stringify(v)));
const raw = load();
const M = Object.fromEntries(Object.entries(raw).map(([name, fn]) => [name, (...args) => plain(fn(...args))]));
const t = (key, params) => (params ? key + JSON.stringify(params) : key);
const tWeeks = (key, p) => {
  if (key === 'monitoring.weeks.range') return p.from + ' bis ' + p.to;
  if (key === 'monitoring.weeks.and') return p.a + ' und ' + p.b;
  return key;
};

test('groups puts new before known and drops empty groups', () => {
  const onlyNew = [{ id: 'a', ack: null }, { id: 'b', ack: null }];
  assert.deepEqual(M.groups(onlyNew), [{ id: 'new', items: onlyNew }]);
  const mixed = [{ id: 'k', ack: { at: 1, user: 'x' } }, { id: 'n', ack: null }];
  assert.deepEqual(M.groups(mixed).map((g) => g.id), ['new', 'known']);
  const onlyKnown = [{ id: 'k', ack: { at: 1, user: 'x' } }];
  assert.deepEqual(M.groups(onlyKnown).map((g) => g.id), ['known']);
});

test('sortNotices orders warn before info inside new', () => {
  const notices = [
    { id: 'info-new', severity: 'info', ack: null, first_seen: 300 },
    { id: 'warn-old', severity: 'warn', ack: null, first_seen: 100 },
    { id: 'warn-new', severity: 'warn', ack: null, first_seen: 200 },
    { id: 'acked', severity: 'warn', ack: { at: 1, user: 'x' }, first_seen: 999 },
  ];
  assert.deepEqual(M.sortNotices(notices).map((n) => n.id), ['warn-new', 'warn-old', 'info-new', 'acked']);
});

test('sinceText says heute, gestern and vor n Tagen', () => {
  const now = 1794000000;
  assert.equal(M.sinceText(now - 3600, now, t), 'monitoring.since.today');
  assert.equal(M.sinceText(now - 90000, now, t), 'monitoring.since.yesterday');
  assert.equal(M.sinceText(now - 5 * 86400, now, t), 'monitoring.since.days{"n":5}');
});

test('steps drop targets without the right but keep the text', () => {
  const notice = {
    code: 'unassigned',
    source: 'energy',
    steps: [{ code: 'assign_roles', target: 'energy.focus', ids: ['sensor.a'] }],
  };
  const withRight = M.steps(notice, { view_energy: true }, t)[0];
  assert.equal(withRight.target, 'energy.focus');
  assert.equal(withRight.label, 'monitoring.step.assign_roles.button');

  const without = M.steps(notice, { view_energy: false }, t)[0];
  assert.equal(without.text, 'monitoring.step.assign_roles');
  assert.equal(without.target, '');
  assert.equal(without.label, '');
  assert.deepEqual(without.ids, ['sensor.a']);
});

test('steps hide role_keep without edit_energy', () => {
  const notice = {
    code: 'role_needed',
    source: 'energy',
    steps: [{ code: 'role_keep', target: 'action.role_keep', ids: ['sensor.a'] }],
  };
  const off = M.steps(notice, { view_energy: true, edit_energy: false }, t)[0];
  assert.equal(off.text, 'monitoring.step.role_keep');
  assert.equal(off.target, '');
  assert.equal(off.label, '');

  const on = M.steps(notice, { edit_energy: true }, t)[0];
  assert.equal(on.target, 'action.role_keep');
  assert.equal(on.label, 'monitoring.step.role_keep.button');
});

test('role_needed facts list the labels', () => {
  const notice = { code: 'role_needed', source: 'energy', params: { ids: ['a', 'b'], labels: ['Speicher', 'b'] } };
  assert.deepEqual(M.facts(notice, t), [['monitoring.fact.value', 'Speicher'], ['monitoring.fact.value', 'b']]);
});

test('shade facts read direction and height from the id', () => {
  const notice = {
    id: 'learn:shade:225:15',
    source: 'learn',
    code: 'shade',
    params: { kind: 'shade', from: '14:35', to: '15:49', kwh_lost: 5.7, weeks: [4, 5, 6, 7, 44, 45, 46, 47] },
  };
  const facts = M.facts(notice, t);
  assert.deepEqual(facts.map(([label]) => label), [
    'monitoring.fact.time',
    'monitoring.fact.weeks',
    'monitoring.fact.direction',
    'monitoring.fact.loss',
  ]);
  assert.deepEqual(facts[2], [
    'monitoring.fact.direction',
    'monitoring.fact.direction_value{"az":225,"compass":"monitoring.compass.sw","el":15}',
  ]);
  assert.deepEqual(facts[0], ['monitoring.fact.time', 'monitoring.fact.time_value{"from":"14:35","to":"15:49"}']);
});

test('weekRanges joins runs', () => {
  assert.equal(M.weekRanges([4, 5, 6, 7, 44, 45], tWeeks), '4 bis 7, 44 und 45');
  assert.equal(M.weekRanges([45, 4], tWeeks), '4 und 45');
  assert.equal(M.weekRanges([12], tWeeks), '12');
  assert.equal(M.weekRanges([], tWeeks), '');
});

test('learn findings without a culprit name the placeholder instead of the template field', () => {
  const calls = [];
  const spy = (key, params) => { calls.push(key); return key + JSON.stringify(params || {}); };
  const drift = { source: 'learn', code: 'baseload.drift', params: { w: 80, kwh_month: 57.6, candidate: '' } };
  const text = M.text(drift, spy);
  assert.ok(text.includes('automations.learn.baseload.candidate.none'));
  assert.ok(!text.includes('{candidate}'));
  assert.ok(calls.includes('automations.learn.baseload.candidate.none'));
  const empty = { source: 'learn', code: 'battery.empty_early', params: { time: '05:10', kwh_missing: 3.2, candidates: '' } };
  const emptyText = M.text(empty, spy);
  assert.ok(emptyText.includes('automations.learn.battery.candidate.none'));
  assert.ok(!emptyText.includes('{candidates}'));
});

test('a suggestion step targets the automations page only with the view_automations right', () => {
  const notice = { source: 'learn', code: 'runtime.long', steps: [{ code: 'suggestion_open', target: 'suggestion', ids: ['runtime:plug'] }] };
  const with_ = M.steps(notice, { view_automations: true }, t)[0];
  assert.equal(with_.target, 'suggestion');
  assert.ok(with_.label.length > 0);
  const without = M.steps(notice, {}, t)[0];
  assert.equal(without.target, '');
  assert.equal(without.label, '');
});

test('suggestion notices have their own source and filter and use the learn texts', () => {
  const learn = { id: 'learn:x', source: 'learn', code: 'battery.full_early', params: {} };
  const suggest = { id: 'suggest:y', source: 'suggest', code: 'runtime.long', params: { device: 'Plug', kind: 'runtime' } };
  const energy = { id: 'energy:z', source: 'energy', code: 'unassigned', params: {} };
  const all = [learn, suggest, energy];
  assert.equal(M.sourceOf(suggest), 'suggest');
  assert.deepEqual(M.filterNotices(all, 'suggest').map((n) => n.id), ['suggest:y']);
  assert.deepEqual(M.filterNotices(all, 'learn').map((n) => n.id), ['learn:x']);
  assert.equal(M.filterNotices(all, 'all').length, 3);
  assert.ok(M.title(suggest, t).startsWith('automations.learn.runtime.long.title'));
});

test('learned notices list their figures only with the suggestion band, shade keeps its rows', () => {
  const notice = {
    id: 'learn:regulator:nulleinspeisung_last', source: 'learn', code: 'regulator.quality',
    params: { scenario: 'Nulleinspeisung' }, facts: [{ code: 'k', value: 1 }],
  };
  // Ohne geladenes Vorschlagsband gibt es keine Zahlen, aber auch keinen Fehler.
  assert.equal(M.facts(notice, t).length, 0);
  assert.equal(M.facts({ ...notice, facts: undefined }, t).length, 0);
});

test('effect notices form their own filter and read the texts of the automations', () => {
  const notices = [
    { id: 'effect:r1', source: 'effect' },
    { id: 'learn:x', source: 'learn' },
    { id: 'suggest:y', source: 'suggest' },
  ];
  assert.equal(M.sourceOf(notices[0]), 'effect');
  assert.equal(M.isLearned(notices[0]), true);
  assert.deepEqual(M.filterNotices(notices, 'effect').map((n) => n.id), ['effect:r1']);
  assert.deepEqual(M.filterNotices(notices, 'learn').map((n) => n.id), ['learn:x']);
  const notice = { source: 'effect', code: 'effect.ok', params: { rule: 'Pumpe', before: 20, since: 2 } };
  assert.equal(M.title(notice, t), 'automations.learn.effect.ok.title' + JSON.stringify(notice.params));
  assert.equal(M.text(notice, t), 'automations.learn.effect.ok.text' + JSON.stringify(notice.params));
});

test('an effect notice says how certain it is', () => {
  const notice = (confidence) => ({ source: 'effect', code: 'effect.ok', params: { kind: 'effect', confidence } });
  assert.deepEqual(M.facts(notice('high'), t), [['monitoring.fact.confidence', 'automations.learn.confidence.sure']]);
  assert.deepEqual(M.facts(notice('estimate'), t), [['monitoring.fact.confidence', 'automations.learn.confidence.estimate']]);
});

test('the rule step needs the right to view automations', () => {
  const notice = { id: 'effect:r1', source: 'effect', steps: [{ code: 'rule_open', target: 'rule', ids: ['r1'] }] };
  const withRight = M.steps(notice, { view_automations: true }, t)[0];
  assert.equal(withRight.target, 'rule');
  assert.equal(withRight.label, 'monitoring.step.rule_open.button');
  assert.equal(M.steps(notice, {}, t)[0].target, '');
});

test('the location step needs the view_automations right and the notice reads its own texts', () => {
  const notice = { id: 'learn:no_location', source: 'learn', severity: 'warn', code: 'no_location', steps: [{ code: 'set_location', target: 'location', ids: [] }] };
  const withRight = M.steps(notice, { view_automations: true }, t)[0];
  assert.equal(withRight.target, 'location');
  assert.equal(withRight.label, 'monitoring.step.set_location.button');
  assert.equal(M.steps(notice, {}, t)[0].target, '');
  assert.equal(M.steps(notice, {}, t)[0].label, '');
  assert.equal(M.isLearned(notice), false);
  assert.equal(M.title(notice, t), 'monitoring.notice.no_location.title');
  assert.equal(M.text(notice, t), 'monitoring.notice.no_location.text');
  assert.equal(M.sourceOf(notice), 'learn');
});

test('overload notices keep the plain texts but count under the learn filter', () => {
  for (const code of ['overload', 'overload_max']) {
    const notice = { id: 'learn:overload', source: 'learn', severity: 'warn', code, steps: [] };
    assert.equal(M.isLearned(notice), false);
    assert.equal(M.filterNotices([notice], 'learn').length, 1);
    assert.equal(M.title(notice, t), 'monitoring.notice.' + code + '.title');
    assert.equal(M.text(notice, t), 'monitoring.notice.' + code + '.text');
  }
});

test('overload facts name each paused evaluation with its device and the time it needs', () => {
  const notice = {
    id: 'learn:overload', source: 'learn', severity: 'warn', code: 'overload',
    params: {
      count: 2, round_s: 2, suggest: 6,
      items: [
        { detector: 'pv_model', device: 'Wärmepumpe', need_s: 4.1 },
        { detector: 'temperature', device: '', need_s: 0 },
      ],
    },
    steps: [],
  };
  assert.deepEqual(M.facts(notice, t), [
    ['automations.learn.detector.pv_model, Wärmepumpe', 'monitoring.fact.needs{"seconds":"4,1"}'],
    ['automations.learn.detector.temperature', 'monitoring.fact.needs_more'],
  ]);
});

test('the raise_round step targets performance only with view_diagnostics, round_max has no target', () => {
  const notice = { id: 'learn:overload', source: 'learn', code: 'overload', steps: [{ code: 'raise_round', target: 'performance' }] };
  const withRight = M.steps(notice, { view_diagnostics: true }, t)[0];
  assert.equal(withRight.target, 'performance');
  assert.equal(withRight.label, 'monitoring.step.raise_round.button');
  assert.equal(M.steps(notice, {}, t)[0].target, '');
  assert.equal(M.steps(notice, {}, t)[0].label, '');
  const max = { id: 'learn:overload', source: 'learn', code: 'overload_max', steps: [{ code: 'round_max' }] };
  const step = M.steps(max, { view_diagnostics: true }, t)[0];
  assert.equal(step.text, 'monitoring.step.round_max');
  assert.equal(step.target, '');
  assert.equal(step.label, '');
});
