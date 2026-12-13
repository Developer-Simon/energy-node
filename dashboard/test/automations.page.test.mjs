// Regression tests for the hand-written automation rule editor. Alpine
// templates drive the DOM here (unlike config.page.js's generic renderer),
// so these tests call plain component methods directly - the
// settings.page.js testing convention, not config.page.js's DOM-node one.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';
import { fileURLToPath } from 'node:url';
import path from 'node:path';
import { JSDOM } from 'jsdom';
import { attachStores } from './helpers/notify-stores.mjs';
import { catalog, installI18n } from './helpers/i18n.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const configStatusSource = fs.readFileSync(
  path.join(here, '..', 'internal', 'webui', 'static', 'js', 'config-status.js'),
  'utf8',
);
const jsDir = path.join(here, '..', 'internal', 'webui', 'static', 'js');
const viewSource = fs.readFileSync(path.join(jsDir, 'automations-view.js'), 'utf8');
const scenarioSource = fs.readFileSync(path.join(jsDir, 'automations-scenario.js'), 'utf8');
const chartSource = fs.readFileSync(path.join(jsDir, 'automations-chart.js'), 'utf8');
const devicesSource = fs.readFileSync(path.join(jsDir, 'automations-devices.js'), 'utf8');
const pickerSource = fs.readFileSync(path.join(jsDir, 'device-picker.js'), 'utf8');
const rollupSource = fs.readFileSync(path.join(jsDir, 'history-rollup.js'), 'utf8');
const wizardSource = fs.readFileSync(path.join(jsDir, 'automation-wizard.js'), 'utf8');
const templatesSource = fs.readFileSync(path.join(jsDir, 'automation-templates.js'), 'utf8');
const learnedSource = fs.readFileSync(path.join(jsDir, 'automation-learned.js'), 'utf8');
const suggestionsSource = fs.readFileSync(path.join(jsDir, 'automation-suggestions.js'), 'utf8');
const scriptSource = fs.readFileSync(
  path.join(here, '..', 'internal', 'webui', 'static', 'js', 'automations.page.js'),
  'utf8',
);

function createAutomationsPanel(setup) {
  const dom = new JSDOM('<!doctype html><html><body></body></html>', { runScripts: 'outside-only' });
  const context = dom.getInternalVMContext();
  installI18n(dom.window);
  if (setup) setup(dom.window);
  let factory;
  dom.window.Alpine = { data: (_name, fn) => { factory = fn; } };
  vm.runInContext(configStatusSource, context);
  vm.runInContext(viewSource, context);
  vm.runInContext(scenarioSource, context);
  vm.runInContext(chartSource, context);
  vm.runInContext(devicesSource, context);
  vm.runInContext(pickerSource, context);
  vm.runInContext(rollupSource, context);
  vm.runInContext(wizardSource, context);
  vm.runInContext(templatesSource, context);
  vm.runInContext(learnedSource, context);
  vm.runInContext(suggestionsSource, context);
  vm.runInContext(scriptSource, context);
  const component = factory();
  component.$refs = {};
  // Alpine stellt $nextTick bereit; ohne DOM laeuft der Rueckruf sofort.
  component.$nextTick = (callback) => callback();
  // Alpine stellt $watch bereit; ohne Alpine genuegt ein stiller Stub.
  component.$watch = () => {};
  const stores = attachStores(component);
  return { component, window: dom.window, stores };
}

test('setpoint mode builds a publish action with the entity command_topic and bounds', () => {
  const { component } = createAutomationsPanel();
  const entity = { unique_id: 'wallbox_power', command_topic: 'werkstatt/wallbox/set', min_value: 1380, max_value: 11000, step: 10 };
  const action = component.buildSetpointAction(entity, { mode: 'balance', field: 'grid_export', scale: 1, offset: -200 });
  assert.equal(action.type, 'publish');
  assert.equal(action.topic, 'werkstatt/wallbox/set');
  assert.equal(action.entity_id, 'wallbox_power');
  assert.equal(action.min, 1380);
  assert.equal(action.max, 11000);
  assert.equal(action.step, 10);
  assert.equal(action.payload_source, 'balance');
  assert.equal(action.field, 'grid_export');
});

test('switch mode builds a publish action with payload_on/payload_off', () => {
  const { component } = createAutomationsPanel();
  const entity = { unique_id: 'wallbox_enable', command_topic: 'werkstatt/wallbox/enable', payload_on: 'ON', payload_off: 'OFF' };
  const action = component.buildSwitchAction(entity, 'on');
  assert.equal(action.topic, 'werkstatt/wallbox/enable');
  assert.equal(action.payload, 'ON');
  assert.equal(action.payload_source, 'constant');
});

test('buildToggleAction reads state from the entity and carries payload_on/payload_off', () => {
  const { component } = createAutomationsPanel();
  const entity = {
    unique_id: 'wallbox_enable', command_topic: 'werkstatt/wallbox/enable', state_topic: 'werkstatt/wallbox/state',
    value_template: '{{ value_json.state }}', payload_on: 'ON', payload_off: 'OFF',
  };
  const action = component.buildToggleAction(entity);
  assert.equal(action.type, 'publish');
  assert.equal(action.topic, 'werkstatt/wallbox/enable');
  assert.equal(action.payload_source, 'toggle');
  assert.equal(action.source_topic, 'werkstatt/wallbox/state');
  assert.equal(action.value_template, '{{ value_json.state }}');
  assert.equal(action.payload_on, 'ON');
  assert.equal(action.payload_off, 'OFF');
  assert.equal(action.entity_id, 'wallbox_enable');
});

test('flattenCommandableEntities tags each entity with its device name', () => {
  const { component } = createAutomationsPanel();
  const devices = [
    { name: 'Wallbox', entities: [{ unique_id: 'wallbox_power', command_topic: 'werkstatt/wallbox/set' }] },
    { name: 'Ohne Topic', entities: [{ unique_id: 'no_command' }] },
  ];
  const entities = component.flattenCommandableEntities(devices);
  assert.equal(entities.length, 1);
  assert.equal(entities[0].deviceName, 'Wallbox');
});

test('commandableEntityGroups groups entities by device name', () => {
  const { component } = createAutomationsPanel();
  component.entities = [
    { unique_id: 'a', deviceName: 'Wallbox' },
    { unique_id: 'b', deviceName: 'Wallbox' },
    { unique_id: 'c', deviceName: 'Heizstab' },
    { unique_id: 'd' },
  ];
  const groups = component.commandableEntityGroups();
  assert.deepEqual(JSON.parse(JSON.stringify(groups.map(([name]) => name))), ['Wallbox', 'Heizstab', 'Ohne Gerät']);
  assert.equal(groups[0][1].length, 2);
});

test('drift warning fires when the stored topic no longer matches current discovery', () => {
  const { component } = createAutomationsPanel();
  const action = { type: 'publish', topic: 'werkstatt/wallbox/set_old', entity_id: 'wallbox_power' };
  const devices = [{ unique_id: 'wallbox_power', command_topic: 'werkstatt/wallbox/set_new' }];
  const drift = component.computeDrift(action, devices);
  assert.equal(drift.drifted, true);
  assert.equal(drift.currentTopic, 'werkstatt/wallbox/set_new');
});

test('no drift warning when topics still match', () => {
  const { component } = createAutomationsPanel();
  const action = { type: 'publish', topic: 'werkstatt/wallbox/set', entity_id: 'wallbox_power' };
  const devices = [{ unique_id: 'wallbox_power', command_topic: 'werkstatt/wallbox/set' }];
  assert.equal(component.computeDrift(action, devices).drifted, false);
});

test('no drift warning for actions without an entity_id (raw MQTT mode)', () => {
  const { component } = createAutomationsPanel();
  const action = { type: 'publish', topic: 'werkstatt/x/set' };
  assert.equal(component.computeDrift(action, []).drifted, false);
});

test('state document results render to German badge labels', () => {
  const { component } = createAutomationsPanel();
  assert.equal(component.badgeLabel('fired'), 'Ausgelöst');
  assert.equal(component.badgeLabel('conditions_not_met'), 'Bedingungen nicht erfüllt');
  assert.equal(component.badgeLabel('hold_pending'), 'Wartet auf Haltedauer');
  assert.equal(component.badgeLabel('cooldown'), 'Sperrzeit');
  assert.equal(component.badgeLabel('settling'), 'Beruhigungsphase');
  assert.equal(component.badgeLabel('balance_stale'), 'Bilanz veraltet');
  assert.equal(component.badgeLabel('blocked'), 'Blockiert');
  assert.equal(component.badgeLabel('disabled'), 'Deaktiviert');
  assert.equal(component.badgeLabel('error'), 'Fehler');
});

test('toggling enabled flips only the targeted rule but keeps the whole document intact', () => {
  const { component } = createAutomationsPanel();
  component.document = {
    version: 1,
    settings: { tick_interval_s: 10, settling_seconds: 60, balance_max_age_s: 30, publish_allowed_prefixes: [] },
    rules: [
      { id: 'r1', name: 'A', enabled: false, cooldown_seconds: 30, conditions: [], actions: [] },
      { id: 'r2', name: 'B', enabled: true, cooldown_seconds: 30, conditions: [], actions: [] },
    ],
  };
  component.toggleEnabled('r1');
  assert.equal(component.document.rules[0].enabled, true);
  assert.equal(component.document.rules[1].enabled, true);
  assert.equal(component.document.rules.length, 2);
});

test('client-side validation blocks a publishing rule with hold_seconds under 30', () => {
  const { component } = createAutomationsPanel();
  const rule = {
    id: 'r1', name: 'A', enabled: true, cooldown_seconds: 300,
    conditions: [{ type: 'balance_threshold', field: 'grid_export', comparison: 'above', threshold: 800, hysteresis: 0, hold_seconds: 10 }],
    actions: [{ type: 'publish', topic: 'werkstatt/x/set', retain: false, payload_source: 'constant', payload: '1' }],
  };
  const errors = component.validateRuleBeforeSave(rule);
  assert.ok(errors.some((message) => message.includes('hold_seconds')));
});

test('client-side validation blocks a publishing rule with cooldown_seconds under 30', () => {
  const { component } = createAutomationsPanel();
  const rule = {
    id: 'r1', name: 'A', enabled: true, cooldown_seconds: 10,
    conditions: [{ type: 'time_window', start: '08:00', end: '18:00', weekdays: [] }],
    actions: [{ type: 'publish', topic: 'werkstatt/x/set', retain: false, payload_source: 'constant', payload: '1' }],
  };
  const errors = component.validateRuleBeforeSave(rule);
  assert.ok(errors.some((message) => message.includes('cooldown_seconds')));
});

test('client-side validation passes a valid publishing rule', () => {
  const { component } = createAutomationsPanel();
  const rule = {
    id: 'r1', name: 'A', enabled: true, cooldown_seconds: 300,
    conditions: [{ type: 'balance_threshold', field: 'grid_export', comparison: 'above', threshold: 800, hysteresis: 0, hold_seconds: 300 }],
    actions: [{ type: 'publish', topic: 'werkstatt/x/set', retain: false, payload_source: 'constant', payload: '1' }],
  };
  assert.deepEqual(JSON.parse(JSON.stringify(component.validateRuleBeforeSave(rule))), []);
});

test('client-side validation does not require hold_seconds >= 30 for notification-only rules', () => {
  const { component } = createAutomationsPanel();
  const rule = {
    id: 'r1', name: 'A', enabled: true, cooldown_seconds: 0,
    conditions: [{ type: 'balance_threshold', field: 'grid_export', comparison: 'above', threshold: 800, hysteresis: 0, hold_seconds: 0 }],
    actions: [{ type: 'notification', severity: 'info', title: 't', message: 'm' }],
  };
  assert.deepEqual(JSON.parse(JSON.stringify(component.validateRuleBeforeSave(rule))), []);
});

test('client-side validation uses the configured publish minimum', () => {
  const { component } = createAutomationsPanel();
  const publish = { type: 'publish', topic: 'werkstatt/x/set', retain: false, payload_source: 'constant', payload: '1' };
  component.document.settings.publish_min_interval_s = 10;
  const atMinimum = {
    id: 'r1', name: 'A', enabled: true, cooldown_seconds: 10,
    conditions: [{ type: 'balance_threshold', field: 'grid_export', comparison: 'above', threshold: 800, hysteresis: 0, hold_seconds: 10 }],
    actions: [publish],
  };
  assert.deepEqual(JSON.parse(JSON.stringify(component.validateRuleBeforeSave(atMinimum))), []);
  component.document.settings.publish_min_interval_s = 60;
  const belowMinimum = {
    id: 'r1', name: 'A', enabled: true, cooldown_seconds: 30,
    conditions: [{ type: 'time_window', start: '08:00', end: '18:00', weekdays: [] }],
    actions: [publish],
  };
  const errors = component.validateRuleBeforeSave(belowMinimum);
  assert.equal(errors.length, 1);
  assert.ok(errors[0].includes('60'));
});

test('client-side validation blocks repeat with a toggle action', () => {
  const { component } = createAutomationsPanel();
  const rule = {
    id: 'r1', name: 'A', enabled: true, cooldown_seconds: 60, repeat_seconds: 60,
    conditions: [{ type: 'time_window', start: '08:00', end: '18:00', weekdays: [] }],
    actions: [{ type: 'publish', topic: 'werkstatt/x/set', retain: false, payload_source: 'toggle' }],
  };
  const errors = component.validateRuleBeforeSave(rule);
  assert.equal(errors.length, 1);
  assert.ok(errors[0].includes('Umschalten'));
  rule.repeat_seconds = 0;
  assert.deepEqual(JSON.parse(JSON.stringify(component.validateRuleBeforeSave(rule))), []);
});

test('client-side validation blocks repeat below the publish minimum on a publishing rule', () => {
  const { component } = createAutomationsPanel();
  const rule = {
    id: 'r1', name: 'A', enabled: true, cooldown_seconds: 60, repeat_seconds: 20,
    conditions: [{ type: 'time_window', start: '08:00', end: '18:00', weekdays: [] }],
    actions: [{ type: 'publish', topic: 'werkstatt/x/set', retain: false, payload_source: 'constant', payload: '1' }],
  };
  const errors = component.validateRuleBeforeSave(rule);
  assert.equal(errors.length, 1);
  assert.ok(errors[0].includes('repeat_seconds'));
  rule.repeat_seconds = 30;
  assert.deepEqual(JSON.parse(JSON.stringify(component.validateRuleBeforeSave(rule))), []);
});

test('hasToggleAction detects a toggle publish action', () => {
  const { component } = createAutomationsPanel();
  assert.equal(component.hasToggleAction({ actions: [{ type: 'publish', payload_source: 'toggle' }] }), true);
  assert.equal(component.hasToggleAction({ actions: [{ type: 'publish', payload_source: 'constant' }] }), false);
  assert.equal(component.hasToggleAction({ actions: [{ type: 'notification' }] }), false);
  assert.equal(component.hasToggleAction({}), false);
});

test('the view helpers load on their own, without the page', () => {
  const dom = new JSDOM('<!doctype html><html><body></body></html>', { runScripts: 'outside-only' });
  installI18n(dom.window);
  vm.runInContext(fs.readFileSync(path.join(jsDir, 'automations-view.js'), 'utf8'), dom.getInternalVMContext());
  const view = dom.window.__automationsView;
  const described = view.describeCondition({ type: 'balance_threshold', field: 'grid_export', comparison: 'above', threshold: 1500 }, null);
  assert.ok(described.title);
  assert.ok(described.summary.includes('1500'));
});

function view() {
  const { window } = createAutomationsPanel();
  return window.__automationsView;
}

test('conditionState maps the four live cases', () => {
  const v = view();
  assert.equal(v.conditionState({ value: null, raw_met: false, met: false }), 'novalue');
  assert.equal(v.conditionState({ value: 320, raw_met: false, met: false }), 'unmet');
  assert.equal(v.conditionState({ value: 620, raw_met: true, met: false }), 'pending');
  assert.equal(v.conditionState({ value: 620, raw_met: true, met: true }), 'met');
});

test('conditionState treats a missing report as novalue', () => {
  assert.equal(view().conditionState(undefined), 'novalue');
});

test('meterScale uses a percent scale for percentage conditions', () => {
  const v = view();
  const scale = v.meterScale({ type: 'balance_threshold', field: 'autarkie' }, { value: 62, target: 50 });
  assert.deepEqual({ min: scale.min, max: scale.max, kind: scale.kind }, { min: 0, max: 100, kind: 'percent' });
});

test('meterScale uses a day scale for time windows', () => {
  const scale = view().meterScale({ type: 'time_window' }, { value: '14:05', target: null });
  assert.equal(scale.kind, 'time');
  assert.equal(scale.max, 1440);
});

test('meterScale spans twice the threshold for a normal power condition', () => {
  const scale = view().meterScale(
    { type: 'balance_threshold', field: 'grid_export' }, { value: 620, target: 500 });
  assert.equal(scale.min, 0);
  assert.equal(scale.max, 1000);
  assert.equal(scale.kind, 'linear');
});

test('meterScale grows past twice the threshold when the value is larger', () => {
  const scale = view().meterScale(
    { type: 'balance_threshold', field: 'grid_export' }, { value: 2000, target: 500 });
  assert.equal(scale.max, 2200);
});

test('meterScale centres zero when value or threshold is negative', () => {
  const scale = view().meterScale(
    { type: 'balance_threshold', field: 'base' }, { value: -300, target: -100 });
  assert.equal(scale.kind, 'signed');
  assert.equal(scale.min, -330);
  assert.equal(scale.max, 330);
});

test('meterFraction clamps to the 0..1 range', () => {
  const v = view();
  const scale = { min: 0, max: 1000, kind: 'linear' };
  assert.equal(v.meterFraction(500, scale), 0.5);
  assert.equal(v.meterFraction(-50, scale), 0);
  assert.equal(v.meterFraction(5000, scale), 1);
});

test('gateVerdict covers every result the service can report', () => {
  const v = view();
  const results = ['fired', 'hold_pending', 'cooldown', 'conditions_not_met', 'settling',
                   'balance_stale', 'blocked', 'error', 'disabled'];
  for (const result of results) {
    const verdict = v.gateVerdict({ result, conditions: [], cooldown_remaining: 0 }, true);
    assert.ok(verdict.label && verdict.label !== result, `kein Klartext für ${result}`);
    assert.ok(['ok', 'wait', 'info', 'off', 'bad'].includes(verdict.tone), `unbekannter Ton bei ${result}`);
  }
});

test('gateVerdict reports the remaining hold time', () => {
  const verdict = view().gateVerdict(
    { result: 'hold_pending', conditions: [{ hold_remaining: 12 }, { hold_remaining: 0 }] }, true);
  assert.equal(verdict.tone, 'wait');
  assert.match(verdict.detail, /12/);
});

test('gateVerdict reports the remaining cooldown', () => {
  const verdict = view().gateVerdict({ result: 'cooldown', cooldown_remaining: 45, conditions: [] }, true);
  assert.match(verdict.detail, /45/);
});

test('gateVerdict overrides everything when the service is offline', () => {
  const verdict = view().gateVerdict({ result: 'fired', conditions: [] }, false);
  assert.equal(verdict.tone, 'off');
  assert.match(verdict.label, /offline/i);
});

test('describeCondition names the balance field in plain German', () => {
  const described = view().describeCondition(
    { type: 'balance_threshold', field: 'grid_export', comparison: 'above', threshold: 500, hysteresis: 100 });
  assert.equal(described.title, 'Netzeinspeisung');
  assert.equal(described.unit, 'W');
  assert.match(described.summary, /über 500/);
});

test('describeCondition falls back to a neutral card for an unknown type', () => {
  const described = view().describeCondition({ type: 'entity_state', entity_id: 'x' });
  assert.ok(described.title, 'ein unbekannter Typ muss einen Titel bekommen statt zu werfen');
  assert.ok(described.icon, 'ein unbekannter Typ muss ein Icon bekommen');
});

test('describeAction distinguishes commands from notifications', () => {
  const v = view();
  assert.equal(v.describeAction({ type: 'publish', topic: 'werkstatt/x/set' }).kind, 'command');
  assert.equal(v.describeAction({ type: 'notification', severity: 'info', title: 'T' }).kind, 'notify');
});

test('describeAction löst publish-Aktionen mit und ohne bekannte Entität auf', () => {
  const action = { type: 'publish', entity_id: 'plug_1', topic: 'outstation/plug_1/relay/0/set' };
  const entity = { unique_id: 'plug_1', name: 'Werkbank-Steckdose', device_class: 'power' };

  const withEntity = view().describeAction(action, entity);
  assert.equal(withEntity.title, 'Werkbank-Steckdose');
  assert.equal(withEntity.icon, 'ico-flash');

  const without = view().describeAction(action, null);
  assert.equal(without.title, 'outstation/plug_1/relay/0/set');
  assert.equal(without.icon, 'ico-switch');
});

test('formatSeconds stays readable across magnitudes', () => {
  const v = view();
  assert.equal(v.formatSeconds(0), '0 s');
  assert.equal(v.formatSeconds(45), '45 s');
  assert.equal(v.formatSeconds(90), '2 min');
  assert.equal(v.formatSeconds(1800), '30 min');
  assert.equal(v.formatSeconds(3600), '1 h');
  assert.equal(v.formatSeconds(7200), '2 h');
  assert.equal(v.formatSeconds(86400), '1 d');
  assert.equal(v.formatSeconds(172800), '2 d');
});

test('canTest refuses while the service is offline', () => {
  const result = view().canTest({ online: false, dirty: false, hasRole: true });
  assert.equal(result.allowed, false);
  assert.match(result.reason, /offline/i);
});

test('canTest refuses while the rule has unsaved changes', () => {
  const result = view().canTest({ online: true, dirty: true, hasRole: true });
  assert.equal(result.allowed, false);
  assert.match(result.reason, /speichern/i);
});

test('canTest allows a saved rule on an online service', () => {
  assert.equal(view().canTest({ online: true, dirty: false, hasRole: true }).allowed, true);
});

function panelWithState(stateDocument, { online = true, hasRole = true } = {}) {
  const { component } = createAutomationsPanel();
  component.runtimeState = stateDocument;
  component.online = online;
  component.hasAutomationsRole = hasRole;
  return component;
}

const sampleRule = {
  id: 'r1', name: 'Warmwasser', enabled: true, cooldown_seconds: 60,
  conditions: [{ type: 'balance_threshold', field: 'grid_export', comparison: 'above', threshold: 500, hysteresis: 100, hold_seconds: 50 }],
  actions: [{ type: 'publish', topic: 'werkstatt/heizstab/set', retain: false, payload_source: 'constant', payload: 'on' }],
};

const sampleState = {
  online: true,
  rules: {
    r1: {
      enabled: true, result: 'hold_pending', reason: null, fired_at: null, fire_count: 4,
      cooldown_remaining: 0,
      conditions: [{ met: false, raw_met: true, value: 620, target: 500, since: 1000, hold_remaining: 12 }],
      actions: [{ topic: 'werkstatt/heizstab/set', payload: 'on', blocked: false, reason: null }],
    },
  },
};

test('conditionState reads the live report of the addressed condition', () => {
  const component = panelWithState(sampleState);
  assert.equal(component.conditionState(sampleRule, 0), 'pending');
});

test('conditionStateText shows "erfüllt seit" in hours for a long-held condition', () => {
  const component = panelWithState({
    online: true,
    rules: { r1: { result: 'fired', conditions: [{ met: true, raw_met: true, value: 620, target: 500, since: 1000, hold_remaining: 0 }] } },
  });
  component.nowTick = (1000 + 2 * 3600) * 1000; // 2 Stunden nach "since"
  assert.equal(component.conditionStateText(sampleRule, 0), 'erfüllt seit 2 h');
});

// Regression: "erfüllt seit" muss ohne neue Server-Daten weiterlaufen - es
// reicht, den reaktiven Sekundentakt (nowTick) voranzustellen.
test('conditionStateText ticks with nowTick alone, without a fresh runtimeState', () => {
  const component = panelWithState({
    online: true,
    rules: { r1: { result: 'fired', conditions: [{ met: true, raw_met: true, value: 620, target: 500, since: 1000, hold_remaining: 0 }] } },
  });
  component.nowTick = 1000 * 1000;
  assert.equal(component.conditionStateText(sampleRule, 0), 'erfüllt seit 0 s');
  component.nowTick = (1000 + 90) * 1000;
  assert.equal(component.conditionStateText(sampleRule, 0), 'erfüllt seit 2 min');
});

test('conditionState is novalue when the service has no state for the rule', () => {
  const component = panelWithState({ online: true, rules: {} });
  assert.equal(component.conditionState(sampleRule, 0), 'novalue');
});

test('gateVerdict reports the waiting hold time of the rule', () => {
  const component = panelWithState(sampleState);
  const verdict = component.gateVerdict(sampleRule);
  assert.equal(verdict.tone, 'wait');
  assert.match(verdict.detail, /12/);
});

test('gateVerdict falls back to offline when the service is not available', () => {
  const component = panelWithState(sampleState, { online: false });
  assert.equal(component.gateVerdict(sampleRule).tone, 'off');
});

test('actionPreview shows the resolved topic and payload', () => {
  const component = panelWithState(sampleState);
  const preview = component.actionPreview(sampleRule, 0);
  assert.equal(preview.blocked, false);
  assert.match(preview.text, /werkstatt\/heizstab\/set/);
  assert.match(preview.text, /on/);
});

test('actionPreview surfaces the block reason instead of a payload', () => {
  const component = panelWithState({
    online: true,
    rules: { r1: { result: 'blocked', conditions: [], actions: [{ topic: 'fremd/x', payload: null, blocked: true, reason: 'topic does not match any allowed prefix' }] } },
  });
  const preview = component.actionPreview(sampleRule, 0);
  assert.equal(preview.blocked, true);
  assert.match(preview.text, /allowed prefix/);
});

test('meterStyle turns the live value into a bar width', () => {
  const component = panelWithState(sampleState);
  // Wert 620, Schwelle 500 -> Skala 0..1000 -> 62 %
  assert.match(component.meterStyle(sampleRule, 0).width, /^62(\.\d+)?%$/);
});

test('isDirty detects an edited but unsaved rule', () => {
  const component = panelWithState(sampleState);
  component.document = { version: 1, settings: {}, rules: [JSON.parse(JSON.stringify(sampleRule))] };
  component.savedDocument = JSON.parse(JSON.stringify(component.document));
  assert.equal(component.isDirty(component.document.rules[0]), false);
  component.document.rules[0].conditions[0].threshold = 900;
  assert.equal(component.isDirty(component.document.rules[0]), true);
});

test('collapsing an edited rule closes its editor and keeps the unsaved name', () => {
  const component = panelWithState(sampleState);
  component.document = { version: 1, settings: {}, rules: [JSON.parse(JSON.stringify(sampleRule))] };
  const rule = component.document.rules[0];
  component.expanded[rule.id] = true;
  component.editing[rule.id] = true;
  rule.name = 'Renamed but unsaved';
  component.toggleExpanded(rule);
  assert.equal(component.expanded[rule.id], false);
  assert.equal(component.editing[rule.id], false);
  assert.equal(component.document.rules[0].name, 'Renamed but unsaved');
});

test('expanding a collapsed rule does not start editing', () => {
  const component = panelWithState(sampleState);
  component.document = { version: 1, settings: {}, rules: [JSON.parse(JSON.stringify(sampleRule))] };
  const rule = component.document.rules[0];
  component.expanded[rule.id] = false;
  component.toggleExpanded(rule);
  assert.equal(component.expanded[rule.id], true);
  assert.equal(Boolean(component.editing[rule.id]), false);
});

test('collapsing a rule closes its editor even when it was open', () => {
  const component = panelWithState(sampleState);
  component.document = { version: 1, settings: {}, rules: [JSON.parse(JSON.stringify(sampleRule))] };
  const rule = component.document.rules[0];
  component.expanded[rule.id] = true;
  component.editing[rule.id] = true;
  component.toggleExpanded(rule);
  assert.equal(component.expanded[rule.id], false);
  assert.equal(component.editing[rule.id], false);
});

test('offline scenarios show a dash for net and setpoint and highlight no phase', () => {
  const { component } = createAutomationsPanel();
  const scenario = regulatorEditScenario();
  component.runtimeState = { rules: {}, scenarios: { [scenario.id]: { phase: 'active', output: 300, net: 120 } } };
  component.online = true;
  assert.equal(component.regulatorFigures(scenario).output, 300);
  assert.notEqual(component.gridNowText(scenario), '—');
  assert.equal(component.activePhaseIndex(scenario), 1);
  component.online = false;
  assert.equal(component.regulatorFigures(scenario).output, '—');
  assert.equal(component.gridNowText(scenario), '—');
  assert.equal(component.activePhaseIndex(scenario), -1);
  assert.equal(component.scenarioProgress(scenario), null);
});

test('applyStateObject stores the state and its timestamp', () => {
  const { component } = createAutomationsPanel();
  component.applyStateObject(sampleState);
  assert.equal(component.runtimeState.rules.r1.result, 'hold_pending');
  assert.ok(component.lastStateAt > 0);
});

// The state document is fetched from /api/v1/automation/state: last_message is
// capped at 4096 bytes and shared with the availability topic, so a larger
// document arrived truncated and an availability "online" replaced it.
test('loadRuntimeState fetches the state document from its own route when the state entity changes', async () => {
  const { component, window } = createAutomationsPanel();
  const calls = [];
  window.fetch = async (url) => {
    calls.push(String(url).replace(/^.*(\/api\/)/, '$1'));
    return { ok: true, json: async () => sampleState };
  };
  const deviceWithStateAt = (at, payload) => [{
    id: 'automation',
    entities: [{
      object_id: 'state', available: true, value: '1',
      last_message: { topic: 'outstation/automation/status/online', payload, at },
    }],
  }];
  component.devices = deviceWithStateAt('2026-10-15T10:00:00Z', 'online');
  component.loadRuntimeState();
  await new Promise(resolve => setTimeout(resolve, 0));
  assert.deepEqual(calls, ['/api/v1/automation/state']);
  assert.equal(component.online, true);
  assert.equal(component.runtimeState.rules.r1.result, 'hold_pending');

  component.loadRuntimeState();
  await new Promise(resolve => setTimeout(resolve, 0));
  assert.equal(calls.length, 1, 'an unchanged state entity must not refetch');

  component.devices = deviceWithStateAt('2026-10-15T10:00:05Z', '{"at":1,"rules":{"r1":');
  component.loadRuntimeState();
  await new Promise(resolve => setTimeout(resolve, 0));
  assert.equal(calls.length, 2);
});

test('applyStateObject ignores a document without rules', () => {
  const { component } = createAutomationsPanel();
  component.applyStateObject(sampleState);
  component.applyStateObject({});
  component.applyStateObject(null);
  assert.equal(component.runtimeState.rules.r1.result, 'hold_pending');
});

test('without an automation device the page is offline and fetches nothing', async () => {
  const { component, window } = createAutomationsPanel();
  let called = false;
  window.fetch = async () => { called = true; return { ok: true, json: async () => ({}) }; };
  component.devices = [];
  component.loadRuntimeState();
  await new Promise(resolve => setTimeout(resolve, 0));
  assert.equal(component.online, false);
  assert.equal(called, false);
});

// last_message is capped at 4096 bytes and shared with the availability topic,
// so a long history arrived truncated there. The page fetches the full
// document from /api/v1/automation/history instead and only when something new
// landed on the history entity.
test('loadRuntimeState fetches the live history from its own route when the history entity changes', async () => {
  const { component, window } = createAutomationsPanel();
  const document = { at: 1, rule_count: 1, rules: { r1: [{ at: 1, result: 'fired', test: false, actions: [] }] } };
  const calls = [];
  const history = () => calls.filter(url => url.includes('/automation/history'));
  window.fetch = async (url) => {
    calls.push(String(url));
    return { ok: true, json: async () => (String(url).includes('/automation/state') ? sampleState : document) };
  };
  const deviceWithHistoryAt = at => [{
    id: 'automation',
    entities: [
      {
        object_id: 'state', available: true, value: '1',
        last_message: { topic: 'outstation/automation/state', payload: JSON.stringify(sampleState) },
      },
      {
        object_id: 'history', available: true, value: '1',
        // truncated by the registry, the page must not rely on it
        last_message: { topic: 'outstation/automation/history', payload: '{"at":1,"rules":{"r1":[...', at },
      },
    ],
  }];
  component.devices = deviceWithHistoryAt('2026-10-10T10:00:00Z');
  component.loadRuntimeState();
  await new Promise(resolve => setTimeout(resolve, 0));
  assert.deepEqual(history().map(url => url.replace(/^.*(\/api\/)/, '$1')), ['/api/v1/automation/history']);
  assert.equal(component.historyEntries({ id: 'r1', history_enabled: true }).length, 1);

  component.loadRuntimeState();
  await new Promise(resolve => setTimeout(resolve, 0));
  assert.equal(history().length, 1, 'an unchanged history entity must not refetch');

  component.devices = deviceWithHistoryAt('2026-10-10T10:01:00Z');
  component.loadRuntimeState();
  await new Promise(resolve => setTimeout(resolve, 0));
  assert.equal(history().length, 2);
});

test('applyHistoryDocument keeps the shown history on an empty 204 body', () => {
  const { component } = createAutomationsPanel();
  component.applyHistoryDocument({ at: 1, rule_count: 1, rules: { r1: [{ at: 1, result: 'fired', test: false, actions: [] }] } });
  component.applyHistoryDocument({});
  assert.equal(component.historyEntries({ id: 'r1', history_enabled: true }).length, 1);
});

test('testState refuses while the service is offline', () => {
  const component = panelWithState(sampleState, { online: false });
  component.savedDocument = { rules: [sampleRule] };
  const state = component.testState(sampleRule, 0);
  assert.equal(state.allowed, false);
  assert.match(state.reason, /offline/i);
});

test('testState refuses while the rule has unsaved changes', () => {
  const component = panelWithState(sampleState);
  component.document = { version: 1, settings: {}, rules: [JSON.parse(JSON.stringify(sampleRule))] };
  component.savedDocument = JSON.parse(JSON.stringify(component.document));
  component.document.rules[0].conditions[0].threshold = 900;
  const state = component.testState(component.document.rules[0], 0);
  assert.equal(state.allowed, false);
  assert.match(state.reason, /speichern/i);
});

test('testState allows a saved rule on an online service', () => {
  const component = panelWithState(sampleState);
  component.document = { version: 1, settings: {}, rules: [JSON.parse(JSON.stringify(sampleRule))] };
  component.savedDocument = JSON.parse(JSON.stringify(component.document));
  assert.equal(component.testState(component.document.rules[0], 0).allowed, true);
});

test('testState refuses without the automations role', () => {
  const component = panelWithState(sampleState, { hasRole: false });
  component.document = { version: 1, settings: {}, rules: [JSON.parse(JSON.stringify(sampleRule))] };
  component.savedDocument = JSON.parse(JSON.stringify(component.document));
  const state = component.testState(component.document.rules[0], 0);
  assert.equal(state.allowed, false);
  assert.match(state.reason, /Berechtigung/i);
});

test('confirmTest asks before a switching action', () => {
  const component = panelWithState(sampleState);
  assert.equal(component.confirmTest(sampleRule, 0).required, true);
  assert.match(component.confirmTest(sampleRule, 0).question, /werkstatt\/heizstab\/set/);
});

test('confirmTest does not ask for a notification', () => {
  const notifyRule = { ...sampleRule, actions: [{ type: 'notification', severity: 'info', title: 'T', message: 'M' }] };
  const component = panelWithState({
    online: true,
    rules: { r1: { result: 'fired', conditions: [], actions: [{ severity: 'info', title: 'T', message: 'M', blocked: false }] } },
  });
  assert.equal(component.confirmTest(notifyRule, 0).required, false);
});

test('testAction posts rule_id, action_index and the CSRF token', async () => {
  const { component, window } = createAutomationsPanel();
  component.runtimeState = sampleState;
  component.online = true;
  component.hasAutomationsRole = true;
  component.document = { version: 1, settings: {}, rules: [JSON.parse(JSON.stringify(sampleRule))] };
  component.savedDocument = JSON.parse(JSON.stringify(component.document));
  component.csrfToken = 'token-123';
  const calls = [];
  window.fetch = async (url, options) => {
    calls.push({ url, options });
    return { ok: true, json: async () => ({ status: 'requested' }) };
  };
  component.awaitTestResult = async () => ({ status: 'published', topic: 'werkstatt/heizstab/set', payload: 'on' });
  await component.testAction(component.document.rules[0], 0, { skipConfirm: true });
  assert.equal(calls.length, 1);
  assert.match(calls[0].url, /\/api\/v1\/automations\/test$/);
  assert.equal(calls[0].options.method, 'POST');
  assert.equal(calls[0].options.headers['X-CSRF-Token'], 'token-123');
  assert.deepEqual(JSON.parse(calls[0].options.body), { rule_id: 'r1', action_index: 0 });
});

test('testAction does nothing when testing is not allowed', async () => {
  const { component, window } = createAutomationsPanel();
  component.runtimeState = sampleState;
  component.online = false;
  component.hasAutomationsRole = true;
  component.document = { version: 1, settings: {}, rules: [JSON.parse(JSON.stringify(sampleRule))] };
  component.savedDocument = JSON.parse(JSON.stringify(component.document));
  let called = false;
  window.fetch = async () => { called = true; return { ok: true, json: async () => ({}) }; };
  await component.testAction(component.document.rules[0], 0, { skipConfirm: true });
  assert.equal(called, false);
});

test('testRule calls testAction for every action in order', async () => {
  const { component } = createAutomationsPanel();
  const rule = { id: 'r1', conditions: [], actions: [{ severity: 'info' }, { severity: 'info' }] };
  const calls = [];
  component.testAction = async (_rule, index) => {
    calls.push(index);
    return { index };
  };
  const results = await component.testRule(rule);
  assert.deepEqual(calls, [0, 1]);
  assert.deepEqual(JSON.parse(JSON.stringify(results)), [{ index: 0 }, { index: 1 }]);
});

test('discardEditing restores the rule as it was when editing started', () => {
  const { component } = createAutomationsPanel();
  const rule = { id: 'r1', enabled: true, conditions: [{ type: 'balance_threshold', field: 'grid_import', threshold: 500 }], actions: [] };
  component.rules = [rule];
  const reference = rule;
  component.startEditing(rule);
  rule.conditions[0].threshold = 800;
  component.discardEditing(rule);
  assert.equal(rule.conditions[0].threshold, 500);
  assert.equal(component.rules[0], reference);
  assert.equal(component.editing[rule.id], false);
});

test('computeAutoPublishPrefixes collects and sorts unique command_topics from known entities', () => {
  const { component } = createAutomationsPanel();
  component.entities = [
    { command_topic: 'werkstatt/wallbox/set' },
    { command_topic: 'werkstatt/heizstab/set' },
    { command_topic: 'werkstatt/wallbox/set' },
    {},
  ];
  assert.deepEqual(JSON.parse(JSON.stringify(component.computeAutoPublishPrefixes())), ['werkstatt/heizstab/set', 'werkstatt/wallbox/set']);
});

test('save() fills an empty prefix field with all known command_topics and flags it auto, without changing the displayed field', async () => {
  const { component, window } = createAutomationsPanel();
  component.document = {
    version: 1,
    settings: { tick_interval_s: 10, settling_seconds: 60, balance_max_age_s: 30,
                publish_allowed_prefixes: [], publish_allowed_prefixes_auto: false },
    rules: [],
  };
  component.csrfToken = 'tok';
  component.pollRuntimeStatus = async () => {};
  let sentBody;
  window.fetch = async (url, options) => {
    if (options && options.method === 'PUT') { sentBody = JSON.parse(options.body); return { ok: true, json: async () => ({}) }; }
    // save() refreshes the device catalog (A6) before computing auto prefixes.
    if (url.endsWith('/api/v1/devices')) {
      return {
        ok: true,
        json: async () => [
          { id: 'wallbox', name: 'Wallbox', entities: [{ unique_id: 'wallbox_power', command_topic: 'werkstatt/wallbox/set' }] },
          { id: 'heizstab', name: 'Heizstab', entities: [{ unique_id: 'heizstab_power', command_topic: 'werkstatt/heizstab/set' }] },
        ],
      };
    }
    return { ok: true, json: async () => ({}) };
  };
  await component.save();
  assert.deepEqual(sentBody.settings.publish_allowed_prefixes, ['werkstatt/heizstab/set', 'werkstatt/wallbox/set']);
  assert.equal(sentBody.settings.publish_allowed_prefixes_auto, true);
  // Die Anzeige bleibt leer - der Default sieht nicht wie eine manuelle Eingabe aus.
  assert.deepEqual(component.document.settings.publish_allowed_prefixes, []);
});

test('save() stores exactly the typed prefixes and clears the auto flag', async () => {
  const { component, window } = createAutomationsPanel();
  component.document = {
    version: 1,
    settings: { tick_interval_s: 10, settling_seconds: 60, balance_max_age_s: 30,
                publish_allowed_prefixes: ['werkstatt/'], publish_allowed_prefixes_auto: true },
    rules: [],
  };
  component.csrfToken = 'tok';
  component.pollRuntimeStatus = async () => {};
  let sentBody;
  window.fetch = async (url, options) => {
    if (options && options.method === 'PUT') { sentBody = JSON.parse(options.body); return { ok: true, json: async () => ({}) }; }
    // save() refreshes the device catalog (A6) before computing auto prefixes.
    if (url.endsWith('/api/v1/devices')) return { ok: true, json: async () => [] };
    return { ok: true, json: async () => ({}) };
  };
  await component.save();
  assert.deepEqual(sentBody.settings.publish_allowed_prefixes, ['werkstatt/']);
  assert.equal(sentBody.settings.publish_allowed_prefixes_auto, false);
});

function validScenario(id) {
  return {
    id, name: 'Nulleinspeisung', enabled: false,
    when: { conditions: [{ type: 'balance_threshold', field: 'grid_import', comparison: 'above', threshold: 100, hysteresis: 0, hold_seconds: 300 }] },
    on_start: { actions: [] },
    while: { mode: 'none' },
    on_end: { actions: [] },
  };
}

test('save keeps scenarios in the document', async () => {
  const { component, window } = createAutomationsPanel();
  component.document = {
    version: 1,
    settings: { tick_interval_s: 10, settling_seconds: 60, balance_max_age_s: 30,
                publish_allowed_prefixes: ['werkstatt/'], publish_allowed_prefixes_auto: false },
    rules: [],
    scenarios: [validScenario('nulleinspeisung')],
  };
  component.csrfToken = 'tok';
  component.pollRuntimeStatus = async () => {};
  let sentBody;
  window.fetch = async (url, options) => {
    if (options && options.method === 'PUT') { sentBody = JSON.parse(options.body); return { ok: true, json: async () => ({}) }; }
    if (url.endsWith('/api/v1/devices')) return { ok: true, json: async () => [] };
    return { ok: true, json: async () => ({}) };
  };
  await component.save();
  assert.deepEqual(JSON.parse(JSON.stringify(sentBody.scenarios)), [validScenario('nulleinspeisung')]);
});

test('load() displays an empty prefix field even though the auto-filled list is stored', async () => {
  const { component, window } = createAutomationsPanel();
  window.fetch = async (url) => {
    if (url.endsWith('/api/v1/configurations/automation_rules')) {
      return {
        ok: true,
        json: async () => ({
          version: 1,
          settings: { tick_interval_s: 10, settling_seconds: 60, balance_max_age_s: 30,
                      publish_allowed_prefixes: ['werkstatt/wallbox/set'], publish_allowed_prefixes_auto: true },
          rules: [],
        }),
      };
    }
    if (url.endsWith('/api/v1/devices')) return { ok: true, json: async () => [] };
    if (url.endsWith('/api/v1/auth/session')) return { ok: true, json: async () => ({ csrf_token: 'tok', automations: true }) };
    throw new Error(`unexpected fetch ${url}`);
  };
  await component.load();
  assert.deepEqual(JSON.parse(JSON.stringify(component.document.settings.publish_allowed_prefixes)), []);
  assert.equal(component.document.settings.publish_allowed_prefixes_auto, true);
  // load() startet den Sekundentakt fuer "erfüllt seit" (setInterval); ohne
  // window.close() haelt jsdoms interner Timer den Testprozess am Leben.
  window.close();
});

test('load() fills in missing history settings with their Python defaults', async () => {
  // Ein auf der Platte gespeichertes Dokument von vor Spec C hat weder
  // history_limit noch history_persist gesetzt - ohne den Merge in load()
  // wuerde die Oberflaeche history_persist als "aus" anzeigen, obwohl der
  // Python-Dienst dafuer seinen eigenen Default (true) anwendet.
  const { component, window } = createAutomationsPanel();
  window.fetch = async (url) => {
    if (url.endsWith('/api/v1/configurations/automation_rules')) {
      return {
        ok: true,
        json: async () => ({
          version: 1,
          settings: { tick_interval_s: 10, settling_seconds: 60, balance_max_age_s: 30,
                      publish_allowed_prefixes: [], publish_allowed_prefixes_auto: false },
          rules: [],
        }),
      };
    }
    if (url.endsWith('/api/v1/devices')) return { ok: true, json: async () => [] };
    if (url.endsWith('/api/v1/auth/session')) return { ok: true, json: async () => ({ csrf_token: 'tok', automations: true }) };
    throw new Error(`unexpected fetch ${url}`);
  };
  await component.load();
  assert.equal(component.document.settings.history_limit, 10);
  assert.equal(component.document.settings.history_persist, true);
  window.close();
});

// awaitTestResult() reads the full result document from its own route. The
// device route's last_message is not used: it is empty without
// view_device_analysis, and its templated "value" only holds the bare status.
test('awaitTestResult ignores a result that predates the request', async () => {
  const { component, window } = createAutomationsPanel();
  // sentAt (ms) / 1000 = 5 Sekunden; ein "at" von 2 Sekunden liegt davor.
  stubFetch(window, (url) => (String(url).includes('/api/v1/automation/test-result')
    ? { at: 2, rule_id: 'r1', action_index: 0, status: 'published' }
    : automationDeviceView()));
  const result = await component.awaitTestResult('r1', 0, 5000, { timeoutMs: 20, pollMs: 5 });
  assert.equal(result, null, 'ein aelteres Ergebnis darf nicht als Antwort auf die neue Anfrage gelten');
});

test('awaitTestResult accepts a matching, newer result from /api/v1/automation/test-result', async () => {
  const { component, window } = createAutomationsPanel();
  const document = { at: 9000, rule_id: 'r1', action_index: 0, status: 'blocked', reason: 'topic does not match any allowed prefix' };
  const calls = stubFetch(window, (url) => (String(url).includes('/api/v1/automation/test-result')
    ? document
    : automationDeviceView()));
  const result = await component.awaitTestResult('r1', 0, 5000, { timeoutMs: 50, pollMs: 5 });
  assert.equal(result.status, 'blocked');
  assert.ok(calls.includes('/api/v1/automation/test-result'));
});

test('awaitTestResult ignores last_message of the device route', async () => {
  const { component, window } = createAutomationsPanel();
  component.devices = [{
    id: 'automation',
    entities: [{
      object_id: 'test_result',
      available: true,
      value: 'published',
      last_message: { topic: 'outstation/automation/test/result', payload: JSON.stringify({ at: 9000, rule_id: 'r1', action_index: 0, status: 'published' }) },
    }],
  }];
  // Ohne Analyse-Recht kommt auf der eigenen Route nichts Brauchbares (204 -> {}).
  stubFetch(window, () => ({}));
  const result = await component.awaitTestResult('r1', 0, 5000, { timeoutMs: 20, pollMs: 5 });
  assert.equal(result, null);
});

test('battery_soc als Bilanzfeld bekommt eine Prozent-Skala, die kWh-Felder nicht', () => {
  const automations = view();
  assert.equal(automations.isPercentCondition({ type: 'balance_threshold', field: 'battery_soc' }), true);
  assert.equal(automations.isPercentCondition({ type: 'balance_threshold', field: 'battery_energy_kwh' }), false);

  const described = automations.describeCondition({
    type: 'balance_threshold', field: 'battery_soc', comparison: 'below', threshold: 20,
  });
  assert.equal(described.unit, '%');
  assert.match(described.title, /Füllstand/);
});

const readableDevices = [{
  id: 'bms', name: 'BMS',
  entities: [
    { unique_id: 'bank_a_soc', name: 'Bank A', state_topic: 'outstation/bms/state',
      value_template: '{{ value_json.soc_a }}', template_supported: true,
      unit_of_measurement: '%', device_class: 'battery' },
    { unique_id: 'exotic', name: 'Exotisch', state_topic: 'outstation/bms/state',
      value_template: '{{ value_json.a.b.c }}', template_supported: false },
    { unique_id: 'no_state', name: 'Ohne State-Topic', command_topic: 'outstation/x/set',
      template_supported: true },
  ],
}];

test('flattenReadableEntities filtert auf state_topic und template_supported', () => {
  const { component } = createAutomationsPanel();
  const readable = component.flattenReadableEntities(readableDevices);
  assert.deepEqual(JSON.parse(JSON.stringify(readable.map((entity) => entity.unique_id))), ['bank_a_soc']);
});

test('computeConditionDrift meldet Gleichstand, Abweichung und fehlende Entität', () => {
  const { component } = createAutomationsPanel();
  const entities = component.flattenReadableEntities(readableDevices);

  const same = component.computeConditionDrift(
    { entity_id: 'bank_a_soc', topic: 'outstation/bms/state', value_template: '{{ value_json.soc_a }}' },
    entities);
  assert.equal(same.drifted, false);
  assert.equal(same.missing, false);

  const moved = component.computeConditionDrift(
    { entity_id: 'bank_a_soc', topic: 'outstation/alt/state', value_template: '{{ value_json.soc_a }}' },
    entities);
  assert.equal(moved.drifted, true);
  assert.equal(moved.currentTopic, 'outstation/bms/state');

  const retemplated = component.computeConditionDrift(
    { entity_id: 'bank_a_soc', topic: 'outstation/bms/state', value_template: '{{ value_json.old }}' },
    entities);
  assert.equal(retemplated.drifted, true);
  assert.equal(retemplated.currentTemplate, '{{ value_json.soc_a }}');

  const gone = component.computeConditionDrift(
    { entity_id: 'weg', topic: 'outstation/bms/state', value_template: '' }, entities);
  assert.equal(gone.missing, true);
  assert.equal(gone.drifted, false);
});

test('Panel-describeAction löst entity_id über die steuerbaren Entitäten auf', () => {
  const { component } = createAutomationsPanel();
  component.entities = component.flattenCommandableEntities([{
    id: 'plug', name: 'Plug',
    entities: [{ unique_id: 'plug_1', name: 'Werkbank-Steckdose', command_topic: 'outstation/plug_1/relay/0/set', device_class: 'power' }],
  }]);

  const resolved = component.describeAction({ type: 'publish', entity_id: 'plug_1', topic: 'outstation/plug_1/relay/0/set' });
  assert.equal(resolved.title, 'Werkbank-Steckdose');

  const missing = component.describeAction({ type: 'publish', entity_id: 'weg', topic: 'outstation/weg/set' });
  assert.equal(missing.title, 'outstation/weg/set');
});

test('describeCondition beschreibt entity_value mit und ohne aufgelöste Entität', () => {
  const condition = { type: 'entity_value', entity_id: 'bank_a_soc',
                      topic: 'outstation/bms/state', comparison: 'below', value: 20 };
  const entity = { unique_id: 'bank_a_soc', name: 'Bank A',
                   unit_of_measurement: '%', device_class: 'battery' };

  const withEntity = view().describeCondition(condition, entity);
  assert.equal(withEntity.title, 'Bank A');
  assert.equal(withEntity.unit, '%');
  assert.equal(withEntity.icon, 'ico-battery');

  const without = view().describeCondition(condition, null);
  assert.equal(without.title, 'outstation/bms/state');
  assert.equal(without.unit, '');
});

test('isPercentCondition zieht die Einheit für entity_value aus der Entität', () => {
  const condition = { type: 'entity_value', entity_id: 'bank_a_soc' };
  assert.equal(view().isPercentCondition(condition, { unit_of_measurement: '%' }), true);
  assert.equal(view().isPercentCondition(condition, { unit_of_measurement: 'W' }), false);
  assert.equal(view().isPercentCondition(condition, null), false);

  const scale = view().meterScale(condition, { value: 55, target: 20 }, { unit_of_measurement: '%' });
  assert.equal(scale.min, 0);
  assert.equal(scale.max, 100);
});

test('describeCondition bleibt für die drei Alt-Typen unverändert', () => {
  assert.equal(view().describeCondition(
    { type: 'time_window', start: '08:00', end: '18:00' }).title, 'Zeitfenster');
  assert.equal(view().describeCondition(
    { type: 'topic_value', topic: 'werkstatt/x', comparison: 'equals', text: 'ON' }).icon, 'ico-topic');
  assert.equal(view().describeCondition(
    { type: 'balance_threshold', field: 'pv', comparison: 'above', threshold: 800 }).title, 'PV-Leistung');
});

test('describeCondition renders a balance_threshold summary with hysteresis via i18n in German', () => {
  const { window } = createAutomationsPanel();
  const deCatalog = JSON.parse(fs.readFileSync(
    path.join(here, '..', 'internal', 'webui', 'catalogs', 'de.json'), 'utf8'));
  const described = view().describeCondition(
    { type: 'balance_threshold', field: 'grid_export', comparison: 'above', threshold: 500, hysteresis: 100 });
  // German summary: "{comparison} {threshold} {unit}, Hysterese {hysteresis}"
  // Should be: "über 500 W, Hysterese 100"
  assert.equal(described.summary, 'über 500 W, Hysterese 100');
});

test('describeCondition renders a balance_threshold summary with hysteresis via i18n in English', () => {
  const { window } = createAutomationsPanel();
  installI18n(window, { lang: 'en' });
  const view_en = window.__automationsView;
  const described = view_en.describeCondition(
    { type: 'balance_threshold', field: 'grid_export', comparison: 'above', threshold: 500, hysteresis: 100 });
  assert.equal(described.summary, 'above 500 W, hysteresis 100');
});

// --- A6: der SSE-Tick zieht nicht mehr den ganzen Geraetepark ---------------

function stubFetch(window, handler) {
  const calls = [];
  window.fetch = async (url, options) => {
    calls.push(url);
    const body = handler(url, options);
    if (body === undefined) return { ok: false, status: 404, json: async () => ({ message: 'Gerät wurde nicht gefunden' }) };
    return { ok: true, status: 200, json: async () => body };
  };
  return calls;
}

function automationDeviceView({ rulesEnabled = true, available = true } = {}) {
  return {
    id: 'automation',
    entities: [{
      object_id: 'state',
      available,
      value: String(rulesEnabled),
      last_message: { payload: JSON.stringify({ rules_enabled: rulesEnabled, matches: [] }) },
    }],
  };
}

test('refreshFromRegistry holt nur das Automations-Geraet, nicht die Liste', async () => {
  const { component, window } = createAutomationsPanel();
  const calls = stubFetch(window, () => automationDeviceView({ rulesEnabled: true }));
  await component.refreshFromRegistry();
  // Der Zustand selbst kommt seit der eigenen Route ueber /api/v1/automation/state.
  assert.deepEqual(calls.filter(url => url.startsWith('/api/v1/devices')), ['/api/v1/devices/automation']);
});

test('refreshFromRegistry laesst die Auswahllisten unangetastet', async () => {
  const { component, window } = createAutomationsPanel();
  component.devices = [{ id: 'wallbox', name: 'Wallbox', entities: [] }];
  component.entities = [{ unique_id: 'wallbox_power', command_topic: 'werkstatt/wallbox/set' }];
  component.readableEntities = [{ unique_id: 'wallbox_state', state_topic: 'werkstatt/wallbox/state' }];
  stubFetch(window, () => automationDeviceView());
  await component.refreshFromRegistry();
  assert.equal(component.entities.length, 1);
  assert.equal(component.readableEntities.length, 1);
  assert.equal(component.devices.length, 1);
});

test('refreshFromRegistry uebernimmt Verfuegbarkeit aus dem Einzelgeraet und den Zustand aus der eigenen Route', async () => {
  const { component, window } = createAutomationsPanel();
  stubFetch(window, (url) => (String(url).includes('/api/v1/automation/state')
    ? { rules: {}, rules_enabled: false }
    : automationDeviceView({ rulesEnabled: false, available: true })));
  await component.refreshFromRegistry();
  await new Promise(resolve => setTimeout(resolve, 0));
  assert.equal(component.online, true);
  assert.equal(component.runtimeState.rules_enabled, false);
});

test('eine Instanz ohne Automations-Dienst wird offline, nicht fehlerhaft', async () => {
  const { component, window, stores } = createAutomationsPanel();
  component.online = true;
  stubFetch(window, () => undefined); // 404
  await component.refreshFromRegistry();
  assert.equal(component.online, false);
  assert.equal(stores.toasts.items.length, 0);
});

test('pollRuntimeStatus fragt die Konfigurationsstatus-Route', async () => {
  const { component, window, stores } = createAutomationsPanel();
  const calls = stubFetch(window, () => ({
    received: true, runtime_status: 'ok', config_revision: 'test-checksum'
  }));
  component.statusPollMs = 0;
  await component.pollRuntimeStatus('test-checksum');
  assert.deepEqual(calls, ['/api/v1/configurations/automation_rules/status']);
  assert.equal(stores.toasts.items[0].message, 'übernommen');
});

// save() ruft am Ende pollRuntimeStatus(), das bis zu 15 s lang pollt.
// Deshalb liefert der Stub fuer /api/v1/configurations/automation_rules/status hier sofort ein
// runtime_status: 'ok' - sonst laeuft der Test in den Deadline.
test('save frischt den Geraetekatalog auf, bevor es die Auto-Praefixe bildet', async () => {
  const { component, window } = createAutomationsPanel();
  component.document = { rules: [], settings: { publish_allowed_prefixes: [] } };
  component.savedDocument = JSON.parse(JSON.stringify(component.document));
  // Der Katalog im Speicher ist veraltet: das Geraet hat inzwischen ein
  // anderes command_topic. Ohne Auffrischung wuerde ein fail-closed falscher
  // Praefix-Satz gespeichert - ein fachlicher Fehler, kein Darstellungsproblem.
  component.devices = [];
  component.entities = [{ unique_id: 'wallbox_power', command_topic: 'werkstatt/alt/set' }];
  component.statusPollMs = 0;
  let saved = null;
  stubFetch(window, (url, options) => {
    if (url === '/api/v1/devices') {
      return [{ id: 'wallbox', name: 'Wallbox', entities: [{ unique_id: 'wallbox_power', command_topic: 'werkstatt/neu/set' }] }];
    }
    if (url === '/api/v1/configurations/automation_rules/status') {
      return { received: true, runtime_status: 'ok', config_revision: 'test-checksum' };
    }
    saved = JSON.parse(options.body);
    return { checksum: 'test-checksum' };
  });
  await component.save();
  assert.deepEqual(saved.settings.publish_allowed_prefixes, ['werkstatt/neu/set']);
  assert.equal(saved.settings.publish_allowed_prefixes_auto, true);
});

// --- Typ-Kacheln und Hilfetexte -------------------------------------------

test('CONDITION_TYPES liefert genau die sechs anbietbaren Bedingungstypen', () => {
  const { component } = createAutomationsPanel();
  const types = component.conditionTypes();
  // Spread statt direktem .map()-Vergleich: das Array kommt aus dem vm-Sandbox-
  // Realm der Komponente, deepEqual vergleicht sonst auch das Array-Prototyp.
  assert.deepEqual([...types.map((entry) => entry.key)], ['balance', 'entity', 'time', 'sun', 'learned_state', 'learned_value']);
  assert.equal(types[0].label, 'Energiewert');
  for (const entry of types) {
    assert.ok(entry.icon.startsWith('ico-'), `${entry.key} hat kein Sprite-Icon`);
    assert.ok(entry.hint.length > 10, `${entry.key} hat keinen Erklaertext`);
  }
});

test('ACTION_TYPES markiert den rohen MQTT-Befehl als fortgeschritten', () => {
  const { component } = createAutomationsPanel();
  const types = component.actionTypes();
  assert.deepEqual([...types.map((entry) => entry.key)], ['entity', 'notify', 'mqtt']);
  assert.equal(types.find((entry) => entry.key === 'mqtt').advanced, true);
  assert.equal(types.find((entry) => entry.key === 'entity').advanced, false);
});

test('fieldHelp liefert fuer jeden Fachbegriff einen Text und sonst einen leeren String', () => {
  const { component } = createAutomationsPanel();
  for (const key of ['hysteresis', 'hold_seconds', 'cooldown_seconds', 'tick_interval_s',
                     'settling_seconds', 'balance_max_age_s', 'publish_allowed_prefixes',
                     'history_limit', 'history_persist', 'history_enabled', 'ha_forward_enabled',
                     'retain', 'scale', 'offset', 'json_key', 'topic', 'payload']) {
    assert.ok(component.fieldHelp(key).length > 10, `kein Hilfetext fuer ${key}`);
  }
  assert.equal(component.fieldHelp('gibtesnicht'), '');
});

// --- Hinzufuegen ueber die Typ-Kacheln --------------------------------------

test('addCondition legt je Schluessel die richtige Bedingung an', () => {
  const { component } = createAutomationsPanel();
  const rule = { id: 'r1', conditions: [], actions: [] };

  component.addCondition(rule, 'balance');
  assert.equal(rule.conditions[0].type, 'balance_threshold');
  assert.equal(rule.conditions[0].field, 'grid_export');
  assert.equal(rule.conditions[0].comparison, 'above');
  assert.equal(rule.conditions[0].threshold, 800);
  assert.equal(rule.conditions[0].hold_seconds, 300);

  component.addCondition(rule, 'entity');
  assert.equal(rule.conditions[1].type, 'entity_value');

  component.addCondition(rule, 'time');
  assert.equal(rule.conditions[2].type, 'time_window');
  assert.equal(rule.conditions[2].start, '08:00');
});

test('addCondition ignoriert einen unbekannten Schluessel, statt Muell anzulegen', () => {
  const { component } = createAutomationsPanel();
  const rule = { id: 'r1', conditions: [], actions: [] };
  component.addCondition(rule, 'gibtesnicht');
  assert.equal(rule.conditions.length, 0);
});

test('addAction legt Benachrichtigung und rohen MQTT-Befehl an', () => {
  const { component } = createAutomationsPanel();
  const rule = { id: 'r1', conditions: [], actions: [] };

  component.addAction(rule, 'notify');
  assert.equal(rule.actions[0].type, 'notification');
  assert.equal(rule.actions[0].severity, 'info');

  component.addAction(rule, 'mqtt');
  assert.equal(rule.actions[1].type, 'publish');
  assert.equal(rule.actions[1].payload_source, 'constant');
  assert.equal(rule.actions[1].topic, '');
});

test('addAction mit "entity" oeffnet den Picker und legt die Aktion erst mit der Wahl an', async () => {
  const { component } = createAutomationsPanel();
  component.devices = [{ id: 'wb', name: 'Wallbox', entities: [switchEntity, { ...setpointEntity, value: '4200' }] }];
  component.entities = component.flattenCommandableEntities(component.devices);
  const rule = { id: 'r1', conditions: [], actions: [] };
  let options = null;
  component.openPicker = async (request) => { options = request; return null; };
  await component.addAction(rule, 'entity');
  assert.equal(options.mode, 'single');
  assert.equal(options.items.map((item) => item.id).sort().join(), 'wallbox_enable,wallbox_power');
  assert.equal(rule.actions.length, 0);
  component.openPicker = async () => 'wallbox_enable';
  await component.addAction(rule, 'entity');
  assert.equal(rule.actions[0].payload, 'ON');
  component.openPicker = async () => 'wallbox_power';
  await component.addAction(rule, 'entity');
  assert.equal(component.actionKind(rule.actions[1]), 'setpoint');
  assert.equal(rule.actions[1].payload, '4200');
});

test('a publish action on a device topic counts as setpoint even without entity_id', () => {
  const { component } = createAutomationsPanel();
  component.entities = [setpointEntity];
  const action = { type: 'publish', topic: 'werkstatt/wallbox/set', payload_source: 'constant', payload: '20', retain: false };
  assert.equal(component.actionKind(action), 'setpoint');
  assert.deepEqual(JSON.parse(JSON.stringify(component.actionBounds(action))), { min: 1380, max: 11000, step: 10, unit: '' });
  assert.equal(component.actionKind({ ...action, topic: 'fremd/topic' }), 'mqtt');
});

test('new rules and scenarios start enabled with history, new balance conditions with hysteresis 5', () => {
  const { component } = createAutomationsPanel();
  component.addRule();
  const rule = component.document.rules.at(-1);
  assert.equal(rule.enabled, true);
  assert.equal(rule.history_enabled, true);
  component.addBalanceCondition(rule);
  assert.equal(rule.conditions[0].hysteresis, 5);
  component.addScenario();
  const scenario = component.document.scenarios.at(-1);
  assert.equal(scenario.enabled, true);
  assert.equal(scenario.history_enabled, true);
});

test('picking a wallbox as actuator switches the regulator to consumer', () => {
  const { component } = createAutomationsPanel();
  component.devices = [{ id: 'wb', name: 'Wallbox', entities: [setpointEntity] }];
  component.assignments = { wallbox_power: { role: 'wallbox' } };
  component.entities = component.flattenCommandableEntities(component.devices);
  const scenario = chipRegulator({ output: null });
  component.setRegulatorOutput(scenario, 'wallbox_power');
  assert.equal(scenario.while.regulator.direction, 'consumer');
});

test('liveBars has one bar per numeric condition', () => {
  const { component } = createAutomationsPanel();
  const rule = { id: 'r1', conditions: [
    { type: 'balance_threshold', field: 'grid_export', comparison: 'above', threshold: 50 },
    { type: 'time_window', start: '08:00', end: '18:00' },
    { type: 'entity_value', entity_id: '', comparison: 'below', value: 20 },
    { type: 'entity_value', entity_id: '', comparison: 'equals', text: 'ON' },
  ], actions: [] };
  assert.deepEqual(component.liveBars(rule).map((bar) => bar.index), [0, 2]);
});

test('liveBars adds one beam per learned value from min to max, start and end of one window share it', () => {
  const { component } = createAutomationsPanel();
  component.nowTick = 1794000000 * 1000;
  component.learned = { enabled: true, values: [
    { key: 'device/plug/usual_off', kind: 'time', value: '22:30', n: 12, at: 1794000000 - 60, changed_at: 1794000000 - 60 },
  ] };
  const ref = { learned: 'device/plug/usual_off', min: '21:30', max: '23:30', fallback: '22:00' };
  const rule = { id: 'r1', conditions: [
    { type: 'time_window', start: ref, end: { ...ref, offset: 5 }, weekdays: [] },
    { type: 'learned_state', learned: 'site/house_state', equals: 'quiet', fallback: 'active', max_age_s: 7200, hold_seconds: 1800 },
  ], actions: [] };
  const bars = component.liveBars(rule);
  assert.equal(bars.length, 1);
  assert.equal(bars[0].learned, true);
  assert.equal(bars[0].index, '0-start');
  assert.equal(bars[0].valueText, '22:30');
  assert.equal(bars[0].rangeText, '21:30 bis 23:30');
  assert.equal(bars[0].mark, 0.5);
  assert.equal(bars[0].tone, 'learned');
});

test('setComparison allows equals only outside balance conditions', () => {
  const { component } = createAutomationsPanel();
  const balance = { type: 'balance_threshold', comparison: 'above' };
  component.setComparison(balance, 'equals');
  assert.equal(balance.comparison, 'above');
  const entity = { type: 'entity_value', comparison: 'above' };
  component.setComparison(entity, 'not_equals');
  assert.equal(entity.comparison, 'not_equals');
});

test('setComparison allows stale for entity values only, not for balance', () => {
  const { component } = createAutomationsPanel();
  const balance = { type: 'balance_threshold', comparison: 'above', threshold: 500 };
  component.setComparison(balance, 'stale');
  assert.equal(balance.comparison, 'above');
  assert.equal(balance.max_age_s, undefined);

  const entity = { type: 'entity_value', comparison: 'above', value: 50 };
  component.setComparison(entity, 'stale');
  assert.equal(entity.comparison, 'stale');
  assert.equal(entity.max_age_s, 900);

  component.setComparison(entity, 'below');
  assert.equal(entity.comparison, 'below');
  assert.equal(entity.max_age_s, undefined);
  assert.equal(entity.value, 50, 'der Vergleichswert bleibt beim Wechsel zurueck erhalten');

  const topic = { type: 'topic_value', comparison: 'equals', value: 1 };
  component.setComparison(topic, 'stale');
  assert.equal(topic.comparison, 'stale');
  assert.equal(topic.max_age_s, 900);

  const cleared = { type: 'entity_value', comparison: 'stale', max_age_s: 300 };
  component.setComparison(cleared, 'not_equals');
  assert.equal(cleared.comparison, 'not_equals');
  assert.equal(cleared.max_age_s, undefined);
  assert.equal(cleared.value, 20, 'ohne Vergleichswert greift der Standard von 20');
});

test('describeCondition stale', () => {
  const entity = view().describeCondition(
    { type: 'entity_value', entity_id: 'inverter_pv', comparison: 'stale', max_age_s: 900 },
    { name: 'Wechselrichter', unit_of_measurement: 'W' });
  assert.equal(entity.title, 'Wechselrichter');
  assert.equal(entity.summary, 'Wechselrichter ohne neue Werte seit 15 min');

  const rounded = view().describeCondition(
    { type: 'topic_value', topic: 'shelly/temp', comparison: 'stale', max_age_s: 130 });
  assert.equal(rounded.title, 'shelly/temp');
  assert.equal(rounded.summary, 'shelly/temp ohne neue Werte seit 3 min');

  const fallback = view().describeCondition({ type: 'topic_value', topic: 'shelly/temp', comparison: 'stale' });
  assert.equal(fallback.summary, 'shelly/temp ohne neue Werte seit 15 min');
});

test('describeCondition month days', () => {
  assert.equal(view().formatMonthDays([]), '');
  assert.equal(view().formatMonthDays([15, 1, 15]), '1, 15');
  const window = view().describeCondition({ type: 'time_window', start: '08:00', end: '18:00', month_days: [15, 1] });
  assert.equal(window.summary, '08:00 – 18:00, am 1, 15. des Monats');
  const both = view().describeCondition({
    type: 'time_window', start: '08:00', end: '18:00', weekdays: [0, 1, 2, 3, 4], month_days: [1] });
  assert.equal(both.summary, '08:00 – 18:00, Mo–Fr, am 1. des Monats');
  const sun = view().describeCondition({
    type: 'sun_window', from: 'sunrise', from_offset_min: 0, to: 'sunset', to_offset_min: 0, month_days: [28] });
  assert.equal(sun.summary, 'Sonnenaufgang – Sonnenuntergang, am 28. des Monats');
});

// --- Loeschen mit Rueckfrage ------------------------------------------------

test('removeRule fragt vor dem Loeschen nach und entfernt erst nach Bestaetigung', async () => {
  const { component, stores } = createAutomationsPanel();
  component.document.rules = [{ id: 'r1', name: 'Warmwasser' }, { id: 'r2', name: 'Wallbox' }];

  await component.removeRule('r1');

  assert.equal(stores.modal.calls.length, 1);
  assert.match(stores.modal.calls[0].title, /Warmwasser/);
  assert.equal(stores.modal.calls[0].danger, true);
  assert.deepEqual(component.document.rules.map((rule) => rule.id), ['r2']);
});

test('removeRule laesst die Regel stehen, wenn die Rueckfrage verneint wird', async () => {
  const { component } = createAutomationsPanel();
  const modal = { calls: [], async confirm(options) { this.calls.push(options); return false; } };
  component.$store.modal = modal;
  component.document.rules = [{ id: 'r1', name: 'Warmwasser' }];

  await component.removeRule('r1');

  assert.equal(modal.calls.length, 1);
  assert.deepEqual(component.document.rules.map((rule) => rule.id), ['r1']);
});

test('historyResultInfo maps result codes to tone and German label', () => {
  const { component } = createAutomationsPanel();
  assert.deepEqual(JSON.parse(JSON.stringify(component.historyResultInfo('fired'))), { tone: 'ok', label: 'Ausgelöst' });
  assert.deepEqual(JSON.parse(JSON.stringify(component.historyResultInfo('blocked'))), { tone: 'bad', label: 'Blockiert' });
  assert.deepEqual(JSON.parse(JSON.stringify(component.historyResultInfo('error'))), { tone: 'bad', label: 'Fehler' });
});

test('historyEventParts splits publish, blocked and notification entries', () => {
  const { component } = createAutomationsPanel();
  const parts = (event) => JSON.parse(JSON.stringify(component.historyEventParts(event)));
  assert.deepEqual(parts({ actions: [{ type: 'publish', topic: 'werkstatt/x/set', payload: '1', blocked: false }] }), [
    { kind: 'topic', title: '', text: 'werkstatt/x/set → 1' },
  ]);
  assert.deepEqual(parts({ actions: [{ type: 'publish', topic: 'werkstatt/x/set', blocked: true, reason: 'kein Präfix erlaubt' }] }), [
    { kind: 'reason', title: '', text: 'kein Präfix erlaubt' },
  ]);
  assert.deepEqual(parts({ actions: [{ type: 'notification', severity: 'info', title: 'T', message: 'M' }] }), [
    { kind: 'notify', title: 'T', text: 'M' },
  ]);
  assert.deepEqual(parts({ actions: [], reason: 'Grund' }), [{ kind: 'reason', title: '', text: 'Grund' }]);
  assert.deepEqual(parts({ reason: null }), []);
});

test('toggleHistory only flips visibility, it never fetches', async () => {
  const { component, window } = createAutomationsPanel();
  let calls = 0;
  window.fetch = async () => { calls += 1; throw new Error('toggleHistory should not fetch anymore'); };
  const rule = { id: 'r1', history_enabled: true };
  await component.toggleHistory(rule);
  assert.equal(component.historyExpanded.r1, true);
  assert.equal(component.historyRendered.r1, true);
  assert.equal(calls, 0);
  await component.toggleHistory(rule);
  assert.equal(component.historyExpanded.r1, false);
  assert.equal(component.historyRendered.r1, true);
  assert.equal(calls, 0);
});

test('a mark opens the history and marks its entry, closing clears the mark', async () => {
  const { component } = createAutomationsPanel();
  const rule = { id: 'r1', history_enabled: true };
  await component.selectHistoryMark(rule, 42);
  assert.equal(component.historyExpanded.r1, true);
  assert.equal(component.historySelected.r1, 42);
  await component.toggleHistory(rule);
  assert.equal(component.historyExpanded.r1, false);
  assert.equal(component.historySelected.r1, undefined);
});

test('toggleHistoryEntry marks an entry and a second click clears it', () => {
  const { component } = createAutomationsPanel();
  const rule = { id: 'r1', history_enabled: true };
  component.toggleHistoryEntry(rule, 42);
  assert.equal(component.historySelected.r1, 42);
  component.toggleHistoryEntry(rule, 42);
  assert.equal(component.historySelected.r1, undefined);
});

test('historyEntries reads the live per-rule history set by applyHistoryDocument', () => {
  const { component } = createAutomationsPanel();
  component.applyHistoryDocument({
    at: 1, rule_count: 1,
    rules: { r1: [{ at: 1, result: 'fired', test: false, actions: [] }] },
  });
  const rule = { id: 'r1', history_enabled: true };
  assert.equal(component.historyEntries(rule).length, 1);
  assert.equal(component.historyEntries(rule)[0].result, 'fired');
});

test('historyEntries is empty for a rule missing from the live history document', () => {
  const { component } = createAutomationsPanel();
  component.applyHistoryDocument({ at: 1, rule_count: 0, rules: {} });
  const rule = { id: 'r1', history_enabled: true };
  assert.deepEqual(JSON.parse(JSON.stringify(component.historyEntries(rule))), []);
});

test('applyHistoryDocument ignores a document without a rules object', () => {
  const { component } = createAutomationsPanel();
  component.applyHistoryDocument(1);
  assert.deepEqual(JSON.parse(JSON.stringify(component.liveHistory)), {});
});

test('pollRuntimeStatus reports the result of its own revision', async () => {
  const { component, window, stores } = createAutomationsPanel();
  const statuses = [
    { received: true, runtime_status: 'ok', config_revision: 'old' },
    { received: true, runtime_status: 'ok', config_revision: 'new' },
  ];
  window.fetch = async url => {
    assert.match(String(url), /\/api\/v1\/configurations\/automation_rules\/status$/);
    return { ok: true, json: async () => statuses.shift() };
  };
  component.statusPollMs = 0;
  await component.pollRuntimeStatus('new');
  assert.equal(stores.toasts.last('info'), 'übernommen');
});

// --- Wochentage, Sonnenzeit, Standort -------------------------------------

test('formatWeekdays fasst zusammenhaengende Tage zu Spannen zusammen', () => {
  assert.equal(view().formatWeekdays([]), 'täglich');
  assert.equal(view().formatWeekdays([0, 1, 2, 3, 4, 5, 6]), 'täglich');
  assert.equal(view().formatWeekdays([0, 1, 2, 3, 4]), 'Mo–Fr');
  assert.equal(view().formatWeekdays([6, 5]), 'Sa, So');
  assert.equal(view().formatWeekdays([0, 2, 3, 4]), 'Mo, Mi–Fr');
  assert.equal(view().formatWeekdays([4]), 'Fr');
});

test('describeCondition nennt die gewaehlten Wochentage im Zeitfenster', () => {
  const plain = view().describeCondition({ type: 'time_window', start: '08:00', end: '18:00', weekdays: [] });
  assert.equal(plain.summary, '08:00 – 18:00');
  const workdays = view().describeCondition({ type: 'time_window', start: '08:00', end: '18:00', weekdays: [0, 1, 2, 3, 4] });
  assert.equal(workdays.summary, '08:00 – 18:00, Mo–Fr');
});

test('describeCondition beschreibt ein Sonnenfenster mit Versatz', () => {
  const described = view().describeCondition({
    type: 'sun_window', from: 'sunset', from_offset_min: -30, to: 'sunrise', to_offset_min: 15, weekdays: [5, 6] });
  assert.equal(described.title, 'Sonnenzeit');
  assert.equal(described.icon, 'ico-sun');
  assert.equal(described.summary, 'Sonnenuntergang −30 min – Sonnenaufgang +15 min, Sa, So');
  const plain = view().describeCondition({
    type: 'sun_window', from: 'sunrise', from_offset_min: 0, to: 'sunset', to_offset_min: 0, weekdays: [] });
  assert.equal(plain.summary, 'Sonnenaufgang – Sonnenuntergang');
});

test('addCondition legt fuer "sun" ein Tagfenster ohne Versatz an', () => {
  const { component } = createAutomationsPanel();
  const rule = { id: 'r1', conditions: [], actions: [] };
  component.addCondition(rule, 'sun');
  assert.deepEqual(JSON.parse(JSON.stringify(rule.conditions[0])), {
    type: 'sun_window', from: 'sunrise', from_offset_min: 0, to: 'sunset', to_offset_min: 0, weekdays: [] });
});

test('toggleWeekday schaltet einen Tag um und haelt die Liste sortiert', () => {
  const { component } = createAutomationsPanel();
  const condition = { type: 'time_window', start: '08:00', end: '18:00', weekdays: [4] };
  component.toggleWeekday(condition, 0);
  assert.deepEqual([...condition.weekdays], [0, 4]);
  component.toggleWeekday(condition, 4);
  assert.deepEqual([...condition.weekdays], [0]);
  const legacy = { type: 'time_window', start: '08:00', end: '18:00' };
  component.toggleWeekday(legacy, 2);
  assert.deepEqual([...legacy.weekdays], [2]);
});

test('toggleMonthDay schaltet einen Monatstag um und haelt die Liste sortiert', () => {
  const { component } = createAutomationsPanel();
  const condition = { type: 'time_window', start: '08:00', end: '18:00', month_days: [15] };
  assert.equal(component.hasMonthDay(condition, 15), true);
  assert.equal(component.hasMonthDay(condition, 1), false);
  component.toggleMonthDay(condition, 31);
  component.toggleMonthDay(condition, 1);
  assert.deepEqual([...condition.month_days], [1, 15, 31]);
  component.toggleMonthDay(condition, 15);
  assert.deepEqual([...condition.month_days], [1, 31]);
  const legacy = { type: 'sun_window', from: 'sunrise', to: 'sunset' };
  assert.equal(component.hasMonthDay(legacy, 3), false);
  component.toggleMonthDay(legacy, 10);
  assert.deepEqual([...legacy.month_days], [10]);
  assert.deepEqual(component.monthDayNumbers().length, 31);
});

test('conditionStateText erklaert ein Sonnenfenster ohne Standort', () => {
  const component = panelWithState({ online: true, rules: { r1: { result: 'conditions_not_met',
    conditions: [{ met: false, raw_met: false, value: null, target: null, since: null, hold_remaining: 0 }], actions: [] } } });
  const rule = { id: 'r1', conditions: [{ type: 'sun_window', from: 'sunrise', to: 'sunset' }], actions: [] };
  component.document = { version: 1, settings: {}, rules: [rule] };
  assert.match(component.conditionStateText(rule, 0), /Standort/);
});

test('conditionStateText sagt bei Zeitfenstern "außerhalb" statt "Schwelle"', () => {
  const component = panelWithState({ online: true, rules: { r1: { result: 'conditions_not_met',
    conditions: [{ met: false, raw_met: false, value: '07:00', target: null, since: null, hold_remaining: 0 }], actions: [] } } });
  const rule = { id: 'r1', conditions: [{ type: 'time_window', start: '08:00', end: '18:00' }], actions: [] };
  assert.equal(component.conditionStateText(rule, 0), 'außerhalb des Zeitfensters');
});

test('needsLocation meldet eine Sonnenregel ohne Standort', () => {
  const { component } = createAutomationsPanel();
  const rule = { id: 'r1', conditions: [{ type: 'sun_window' }], actions: [] };
  component.document = { version: 1, settings: {}, rules: [rule] };
  assert.equal(component.needsLocation(rule), true);
  component.document.settings = { latitude: 52.52, longitude: 13.4 };
  assert.equal(component.needsLocation(rule), false);
  assert.equal(component.needsLocation({ conditions: [{ type: 'time_window' }] }), false);
});

function saveCapturingBody(component, window) {
  component.csrfToken = 'tok';
  component.pollRuntimeStatus = async () => {};
  const captured = {};
  window.fetch = async (url, options) => {
    if (options && options.method === 'PUT') { captured.body = JSON.parse(options.body); return { ok: true, json: async () => ({}) }; }
    if (url.endsWith('/api/v1/devices')) return { ok: true, json: async () => [] };
    return { ok: true, json: async () => ({}) };
  };
  return captured;
}

test('save() laesst leere Standortfelder weg', async () => {
  const { component, window } = createAutomationsPanel();
  component.document = { version: 1, settings: { publish_allowed_prefixes: ['x/'], latitude: '', longitude: '' }, rules: [] };
  const captured = saveCapturingBody(component, window);
  await component.save();
  assert.equal('latitude' in captured.body.settings, false);
  assert.equal('longitude' in captured.body.settings, false);
});

test('save() speichert einen vollstaendigen Standort', async () => {
  const { component, window } = createAutomationsPanel();
  component.document = { version: 1, settings: { publish_allowed_prefixes: ['x/'], latitude: 52.52, longitude: 13.405 }, rules: [] };
  const captured = saveCapturingBody(component, window);
  await component.save();
  assert.equal(captured.body.settings.latitude, 52.52);
  assert.equal(captured.body.settings.longitude, 13.405);
});

test('save() lehnt einen halben Standort ab', async () => {
  const { component, window, stores } = createAutomationsPanel();
  component.document = { version: 1, settings: { publish_allowed_prefixes: ['x/'], latitude: 52.52, longitude: '' }, rules: [] };
  const captured = saveCapturingBody(component, window);
  await component.save();
  assert.equal(captured.body, undefined);
  assert.match(stores.toasts.last("critical"), /Breiten- und Längengrad/);
});

test('geolocationAvailable verlangt einen sicheren Kontext', () => {
  const { component, window } = createAutomationsPanel();
  Object.defineProperty(window.navigator, 'geolocation', { value: { getCurrentPosition() {} }, configurable: true });
  Object.defineProperty(window, 'isSecureContext', { value: false, configurable: true });
  assert.equal(component.geolocationAvailable(), false);
  Object.defineProperty(window, 'isSecureContext', { value: true, configurable: true });
  assert.equal(component.geolocationAvailable(), true);
});

test('useCurrentLocation uebernimmt die Position auf drei Nachkommastellen', async () => {
  const { component, window } = createAutomationsPanel();
  component.document = { version: 1, settings: {}, rules: [] };
  Object.defineProperty(window, 'isSecureContext', { value: true, configurable: true });
  Object.defineProperty(window.navigator, 'geolocation', { configurable: true, value: {
    getCurrentPosition(ok) { ok({ coords: { latitude: 52.520008, longitude: 13.404954 } }); } } });
  await component.useCurrentLocation();
  assert.equal(component.document.settings.latitude, 52.52);
  assert.equal(component.document.settings.longitude, 13.405);
  assert.equal(component.locating, false);
});

test('useCurrentLocation meldet eine verweigerte Freigabe', async () => {
  const { component, window, stores } = createAutomationsPanel();
  component.document = { version: 1, settings: {}, rules: [] };
  Object.defineProperty(window, 'isSecureContext', { value: true, configurable: true });
  Object.defineProperty(window.navigator, 'geolocation', { configurable: true, value: {
    getCurrentPosition(_ok, fail) { fail({ code: 1, message: 'denied' }); } } });
  await component.useCurrentLocation();
  assert.equal(component.document.settings.latitude, undefined);
  assert.match(stores.toasts.last("critical"), /Standort/);
});

test('client-side validation verlangt ganze Minuten im Sonnenversatz', () => {
  const { component } = createAutomationsPanel();
  const rule = { id: 'r1', name: 'Nacht', cooldown_seconds: 0, actions: [{ type: 'notification' }],
    conditions: [{ type: 'sun_window', from: 'sunset', from_offset_min: '', to: 'sunrise', to_offset_min: 0 }] };
  assert.equal(component.validateRuleBeforeSave(rule).length, 1);
  rule.conditions[0].from_offset_min = 300;
  assert.equal(component.validateRuleBeforeSave(rule).length, 1);
  rule.conditions[0].from_offset_min = -30;
  assert.equal(component.validateRuleBeforeSave(rule).length, 0);
});

test('openLocationSettings opens the advanced settings and tolerates a missing latitude field', () => {
  const { component, window } = createAutomationsPanel();
  let scheduled = 0;
  component.$nextTick = callback => { scheduled += 1; callback(); };
  assert.equal(component.settingsOpen, false);
  component.openLocationSettings();
  assert.equal(component.settingsOpen, true);
  assert.equal(scheduled, 1);
  window.close();
});

test('focusRule expands the rule and marks it for the flash', () => {
  const { component, window } = createAutomationsPanel();
  // jsdom kennt CSS.escape nicht; focusRule braucht es nur fuers Suchen des Knotens.
  window.CSS = { escape: value => value };
  component.document = { version: 1, settings: {}, rules: [{ id: 'r 1', name: 'A', enabled: false, cooldown_seconds: 30, conditions: [], actions: [] }] };
  component.focusRule('r 1');
  assert.equal(component.expanded['r 1'], true);
  assert.equal(component.flashRule, 'r 1');
});

test('focusRule opens the rules view for a rule and the expanded scenario for a scenario', () => {
  const { component, window } = createAutomationsPanel();
  window.CSS = { escape: value => value };
  component.document = { version: 1, settings: {}, rules: [{ id: 'r1', name: 'A', conditions: [], actions: [] }], scenarios: [{ id: 's1', name: 'B' }] };
  component.view = 'scenarios';
  component.focusRule('r1');
  assert.equal(component.view, 'rules');
  assert.equal(component.expanded.r1, true);
  component.focusRule('s1');
  assert.equal(component.view, 'scenarios');
  assert.equal(component.scenarioExpanded.s1, true);
});

test('customBalanceFields lists categories by label and keeps a removed one used in a rule', () => {
  const { component } = createAutomationsPanel();
  component.categories = {
    wp: { label: 'Waermepumpe', base: 'consumer' },
    sauna: { label: 'Sauna', base: 'consumer' },
  };
  component.document = { version: 1, settings: {}, rules: [
    { id: 'r1', name: 'A', enabled: false, cooldown_seconds: 60, conditions: [
      { type: 'balance_threshold', field: 'custom:gone', comparison: 'above', threshold: 100 },
    ], actions: [] },
    { id: 'r2', name: 'B', enabled: false, cooldown_seconds: 60, conditions: [
      { type: 'balance_threshold', field: 'custom:gone', comparison: 'above', threshold: 100 },
    ], actions: [
      { type: 'publish', topic: 'x', payload_source: 'balance', field: 'custom:wp' },
    ] },
  ] };
  // JSON-Umweg: das Getter-Array stammt aus dem vm-Kontext (andere Realm).
  const fields = JSON.parse(JSON.stringify(component.customBalanceFields));
  assert.deepEqual(fields.map(([field]) => field), ['custom:sauna', 'custom:wp', 'custom:gone']);
  assert.equal(fields[0][1], 'Sauna');
  assert.equal(fields[1][1], 'Waermepumpe');
  assert.match(fields[2][1], /gone/);
});

test('describeCondition shows custom categories with their label, unit and base icon', () => {
  const categories = { sauna: { label: 'Sauna', base: 'consumer' }, gone: undefined };
  const sauna = view().describeCondition(
    { type: 'balance_threshold', field: 'custom:sauna', comparison: 'above', threshold: 500 }, null, categories);
  assert.equal(sauna.title, 'Sauna');
  assert.equal(sauna.unit, 'W');
  assert.equal(sauna.icon, 'ico-load');
  const gone = view().describeCondition(
    { type: 'balance_threshold', field: 'custom:gone', comparison: 'above', threshold: 500 }, null, categories);
  assert.match(gone.title, /gone/);
  assert.equal(gone.unit, 'W');
  assert.equal(gone.icon, 'ico-warning');
});

test('load() stores the custom categories from /api/v1/energy/roles', async () => {
  const { component, window } = createAutomationsPanel();
  window.fetch = async (url) => {
    if (url.endsWith('/api/v1/configurations/automation_rules')) {
      return { ok: true, json: async () => ({ version: 1, settings: {}, rules: [] }) };
    }
    if (url.endsWith('/api/v1/devices')) return { ok: true, json: async () => [] };
    if (url.endsWith('/api/v1/auth/session')) return { ok: true, json: async () => ({ csrf_token: 'tok', automations: true }) };
    if (url.endsWith('/api/v1/energy/roles')) {
      return { ok: true, json: async () => ({ categories: { sauna: { label: 'Sauna', base: 'consumer', color: '#f00', icon: 'ico-load' } } }) };
    }
    throw new Error(`unexpected fetch ${url}`);
  };
  await component.load();
  assert.equal(component.categories.sauna.label, 'Sauna');
  assert.equal(component.categories.sauna.base, 'consumer');
  window.close();
});

test('the old wizard is gone from the page component', () => {
  for (const name of ['startRuleWizard', 'wizardRule', 'wizardCanAdvance', 'wizardNext', 'wizardBack', 'wizardFinish', 'isWizardRule', 'wizardShows', 'this.wizard']) {
    assert.equal(scriptSource.includes(name), false, name);
  }
});

test('the old wizard is gone from the templates and the stylesheet', () => {
  const webui = path.join(here, '..', 'internal', 'webui');
  const templateDir = path.join(webui, 'templates');
  const templates = fs.readdirSync(templateDir).filter((name) => /^automations.*\.html$/.test(name));
  assert.ok(templates.includes('automations-rows.html'));
  for (const name of templates) {
    const source = fs.readFileSync(path.join(templateDir, name), 'utf8');
    for (const marker of ['wizard-bar', 'startRuleWizard', 'wizardShows', 'isWizardRule', 'wizardCanAdvance', 'wizardNext', 'wizardBack', 'wizard.step']) {
      assert.equal(source.includes(marker), false, `${name} still contains ${marker}`);
    }
  }
  const css = fs.readFileSync(path.join(webui, 'static', 'css', 'automations.css'), 'utf8');
  assert.equal(css.includes('.wizard-'), false);
});

test('unsavedCount counts new, changed and deleted entries and settings', () => {
  const { component } = createAutomationsPanel();
  component.document = {
    version: 1, settings: { history_limit: 10 },
    rules: [JSON.parse(JSON.stringify(sampleRule))],
    scenarios: [{ id: 's1', name: 'Pumpe', enabled: false }],
  };
  component.savedDocument = JSON.parse(JSON.stringify(component.document));
  assert.equal(component.unsavedCount(), 0);
  component.document.rules[0].name = 'Geaendert';
  component.document.rules.push({ id: 'r9', name: 'Neu', conditions: [], actions: [] });
  component.document.scenarios = [];
  component.document.settings.history_limit = 20;
  assert.equal(component.unsavedCount(), 4);
});

test('addScenario marks the entry new, opens it and offers undo', () => {
  const { component } = createAutomationsPanel();
  component.addScenario();
  const scenario = component.document.scenarios[0];
  assert.match(scenario.id, /^szenario_\d+$/);
  assert.equal(component.newIds[scenario.id], true);
  assert.equal(component.scenarioExpanded[scenario.id], true);
  assert.equal(component.scenarioEditing[scenario.id], true);
  assert.equal(component.view, 'scenarios');
  assert.equal(component.undo.kind, 'scenario');
  assert.equal(component.undo.id, scenario.id);
  component.undoInsert();
});

test('undoInsert removes the new entry even after it was edited', () => {
  const { component } = createAutomationsPanel();
  component.addRule();
  const rule = component.document.rules[0];
  component.addCondition(rule, 'balance');
  rule.name = 'Geaendert';
  component.undoInsert();
  assert.equal(component.document.rules.length, 0);
  assert.equal(component.newIds[rule.id], undefined);
  assert.equal(component.undo, null);
});

test('adding is blocked at 16 rules and 8 scenarios', () => {
  const { component } = createAutomationsPanel();
  for (let i = 0; i < 16; i += 1) component.document.rules.push({ id: `r${i}`, name: 'x', conditions: [], actions: [] });
  component.addRule();
  assert.equal(component.document.rules.length, 16);
  assert.equal(component.canAddRule(), false);
  for (let i = 0; i < 8; i += 1) component.document.scenarios.push({ id: `s${i}`, name: 'x' });
  component.addScenario();
  assert.equal(component.document.scenarios.length, 8);
  assert.equal(component.canAddScenario(), false);
});

function savePanelWithFetch(component, window, sent) {
  component.csrfToken = 'tok';
  component.pollRuntimeStatus = async () => {};
  window.fetch = async (url, options) => {
    if (options && options.method === 'PUT') { sent.body = options.body; return { ok: true, json: async () => ({}) }; }
    if (url.endsWith('/api/v1/devices')) return { ok: true, json: async () => [] };
    return { ok: true, json: async () => ({}) };
  };
}

test('save strips regulator defaults and never sends null', async () => {
  const { component, window } = createAutomationsPanel();
  component.document = {
    version: 1,
    settings: { tick_interval_s: 10, settling_seconds: 60, balance_max_age_s: 30,
                publish_allowed_prefixes: ['werkstatt/'], publish_allowed_prefixes_auto: false },
    rules: [],
    scenarios: [{
      ...validScenario('regler'),
      when: { conditions: [{ type: 'balance_threshold', field: 'grid_import', comparison: 'above', threshold: 100, hysteresis: null, hold_seconds: 300 }] },
      while: { mode: 'regulate', regulator: {
        output: { topic: 'werkstatt/heizstab/set', min: 0, max: 3000, step: 1, decimals: 0 },
        gain: 0.8, deadband_w: 20, direction: 'consumer',
      } },
    }],
  };
  const sent = {};
  savePanelWithFetch(component, window, sent);
  await component.save();
  assert.ok(sent.body, 'the save must reach the server');
  assert.equal(sent.body.includes('"gain":0.8'), false);
  assert.equal(sent.body.includes('null'), false);
  assert.equal(component.document.scenarios[0].while.regulator.gain, 0.8, 'the document keeps its values');
});

test('save clears the new markers and the undo bar', async () => {
  const { component, window } = createAutomationsPanel();
  component.addScenario();
  const scenario = component.document.scenarios[0];
  scenario.when.conditions.push({ type: 'balance_threshold', field: 'grid_import', comparison: 'above', threshold: 100, hysteresis: 0, hold_seconds: 300 });
  const sent = {};
  savePanelWithFetch(component, window, sent);
  await component.save();
  assert.ok(sent.body, 'the save must reach the server');
  assert.deepEqual(Object.keys(component.newIds), []);
  assert.equal(component.undo, null);
});

// --- Szenario-Karte: Daten, Live-Punkte, Tagesexport ---------------------

const regulatorScenario = (id) => ({
  id, name: id, enabled: true,
  when: { conditions: [{ type: 'balance_threshold', field: 'grid_import', comparison: 'above', threshold: 100, hysteresis: 0, hold_seconds: 0 }] },
  on_start: { actions: [] },
  while: { mode: 'regulate', regulator: { output: { topic: 't', min: 0, max: 800 }, direction: 'producer', target_w: 0 } },
  on_end: { actions: [] },
});

const holdScenario = (id) => ({
  id, name: id, enabled: true,
  when: { conditions: [] }, on_start: { actions: [] }, while: { mode: 'none' }, on_end: { actions: [] },
});

test('regulating scenarios start expanded, others collapsed', async () => {
  const { component, window } = createAutomationsPanel();
  try {
    const doc = { version: 1, settings: {}, rules: [], scenarios: [regulatorScenario('reg'), holdScenario('plain')] };
    window.fetch = async (url) => {
      if (url.endsWith('/api/v1/configurations/automation_rules')) return { ok: true, json: async () => doc };
      if (url.endsWith('/api/v1/devices')) return { ok: true, json: async () => [] };
      if (url.endsWith('/api/v1/auth/session')) return { ok: true, json: async () => ({ csrf_token: 'tok', automations: true }) };
      if (url.endsWith('/api/v1/energy/roles')) return { ok: true, json: async () => ({ categories: {} }) };
      if (url.includes('/api/v1/energy/stats')) return { ok: true, json: async () => ({ total: { kwh: { grid_export: 1 } } }) };
      throw new Error(`unexpected fetch ${url}`);
    };
    await component.load();
    assert.equal(component.scenarioExpanded.reg, true);
    assert.notEqual(component.scenarioExpanded.plain, true);
  } finally {
    window.close();
  }
});

test('loadScenarioChart survives a missing HistoryStore', async () => {
  const { component, window } = createAutomationsPanel();
  try {
    delete window.HistoryStore;
    await component.loadScenarioChart(regulatorScenario('a'));
    assert.deepEqual(JSON.parse(JSON.stringify(component.chartPoints.a)), { grid: [], output: [] });
  } finally {
    window.close();
  }
});

test('loadScenarioChart fills raw gaps with minute rows', async () => {
  const { component, window } = createAutomationsPanel();
  try {
    const now = Date.now();
    const minute = 60000;
    // Rohwerte bis 21 min vor jetzt, 1m-Werte danach: die Luecke fuellt die Minutenreihe.
    const raw = Array.from({ length: 10 }, (_, i) => ({ series: 'role:grid', ts: now - 30 * minute + i * minute, v: 100, u: 'W' }));
    const rollup = Array.from({ length: 20 }, (_, i) => ({ series: 'role:grid', ts: now - 20 * minute + i * minute, min: 50, max: 50, avg: 50, n: 1, u: 'W' }));
    window.HistoryStore = {
      readRange: async (tier, series) => {
        if (series !== 'role:grid') return [];
        return tier === 'raw' ? raw : rollup;
      },
    };
    await component.loadScenarioChart(regulatorScenario('a'));
    const points = JSON.parse(JSON.stringify(component.chartPoints.a.grid));
    assert.equal(points.length, 30);
    assert.ok(points.every((point, index) => index === 0 || point.ts > points[index - 1].ts), 'points are ordered by time');
    assert.ok(points[points.length - 1].ts >= now / 1000 - 120, 'the chart reaches the present');
    assert.deepEqual(JSON.parse(JSON.stringify(component.chartPoints.a.output)), []);
  } finally {
    window.close();
  }
});

// Regel mit einer Bilanzbedingung auf dem gegebenen Feld, Schwelle 400 W.
function ruleOn(field) {
  return { id: `r-${field}`, enabled: true, conditions: [{ type: 'balance_threshold', field, comparison: 'above', threshold: 400 }], actions: [] };
}

test('ruleSeries maps balance fields to history series', () => {
  const { component } = createAutomationsPanel();
  assert.equal(component.ruleSeries(ruleOn('grid_export')), 'role:grid');
  assert.equal(component.ruleSeries(ruleOn('grid_import')), 'role:grid');
  assert.equal(component.ruleSeries(ruleOn('pv')), 'role:pv');
  assert.equal(component.ruleSeries(ruleOn('load_total')), 'role:load');
  assert.equal(component.ruleSeries(ruleOn('wallbox')), 'role:wallbox');
  assert.equal(component.ruleSeries(ruleOn('heat_pump')), 'role:heat_pump');
  assert.equal(component.ruleSeries(ruleOn('battery_soc')), 'role:battery_soc');
  assert.equal(component.ruleSeries(ruleOn('battery_charge')), 'role:battery');
  assert.equal(component.ruleSeries(ruleOn('battery_discharge')), 'role:battery');
  assert.equal(component.ruleSeries(ruleOn('autarkie')), null);
  assert.equal(component.ruleSeries({ id: 'none', conditions: [], actions: [] }), null);
  component.categories = { wp1: { base: 'consumer', label: 'WP' } };
  assert.equal(component.ruleSeries(ruleOn('custom:wp1')), 'role:custom:consumer:wp1');
  assert.equal(component.ruleSeries(ruleOn('custom:unknown')), null);
});

test('ruleSparkFor flips grid export to positive feed-in', async () => {
  const { component, window } = createAutomationsPanel();
  try {
    const now = Date.now();
    const minute = 60000;
    // Netz negativ heisst Einspeisung: -500 W sind 500 W Einspeisung, ueber der Schwelle 400 W.
    const raw = Array.from({ length: 10 }, (_, i) => ({ series: 'role:grid', ts: now - 9 * minute + i * minute, v: -500, u: 'W' }));
    window.HistoryStore = { readRange: async (tier, series) => (series === 'role:grid' && tier === 'raw' ? raw : []) };
    component.nowTick = now;
    const rule = ruleOn('grid_export');
    await component.loadRuleSpark(rule);
    const points = JSON.parse(JSON.stringify(component.ruleSparkPoints[rule.id]));
    assert.ok(points.length > 0, 'the sparkline has points');
    assert.ok(points.every((point) => point.value === 500), 'feed-in is positive');
    const spark = JSON.parse(JSON.stringify(component.ruleSparkFor(rule)));
    assert.equal(spark.empty, false);
    assert.equal(spark.band.height, 0, 'the threshold has no deadband');
  } finally {
    window.close();
  }
});

test('ruleSparkFor clamps negative grid import to zero', async () => {
  const { component, window } = createAutomationsPanel();
  try {
    const now = Date.now();
    const minute = 60000;
    const raw = Array.from({ length: 10 }, (_, i) => ({ series: 'role:grid', ts: now - 9 * minute + i * minute, v: -500, u: 'W' }));
    window.HistoryStore = { readRange: async (tier, series) => (series === 'role:grid' && tier === 'raw' ? raw : []) };
    component.nowTick = now;
    const rule = ruleOn('grid_import');
    await component.loadRuleSpark(rule);
    const points = JSON.parse(JSON.stringify(component.ruleSparkPoints[rule.id]));
    assert.ok(points.length > 0);
    assert.ok(points.every((point) => point.value === 0), 'import is never negative');
  } finally {
    window.close();
  }
});

test('loadRuleSpark survives a missing HistoryStore', async () => {
  const { component, window } = createAutomationsPanel();
  try {
    delete window.HistoryStore;
    const rule = ruleOn('grid_export');
    await component.loadRuleSpark(rule);
    assert.deepEqual(JSON.parse(JSON.stringify(component.ruleSparkPoints[rule.id])), []);
  } finally {
    window.close();
  }
});

test('setShowHistory loads rule sparklines only for rules with a series', async () => {
  const { component, window } = createAutomationsPanel();
  try {
    window.HistoryStore = { readRange: async () => [] };
    component.document = { rules: [ruleOn('grid_export'), ruleOn('autarkie')], scenarios: [] };
    const loaded = [];
    component.loadRuleSpark = async (rule) => { loaded.push(rule.id); };
    await component.setShowHistory(true);
    assert.deepEqual(loaded, ['r-grid_export']);
  } finally {
    window.close();
  }
});

test('closeAssistant restores focus to the opener', () => {
  const { component, window } = createAutomationsPanel();
  const opener = window.document.createElement('button');
  const elsewhere = window.document.createElement('button');
  window.document.body.appendChild(opener);
  window.document.body.appendChild(elsewhere);
  elsewhere.focus();
  component.assistantOpener = opener;
  component.closeAssistant();
  assert.equal(window.document.activeElement, opener);
  assert.equal(component.assistantOpener, null);
});

test('ruleEditStatus shows only the status without a trigger history', () => {
  const { component } = createAutomationsPanel();
  component.online = true;
  component.runtimeState = { rules: {}, scenarios: {} };
  component.liveHistory = {};
  const rule = { id: 'h1', enabled: true, conditions: [], actions: [] };
  assert.equal(component.ruleEditStatus(rule), component.gateVerdict(rule).label);
});

test('ruleShortStatus shows off for disabled rules and not met without a live state', () => {
  const { component } = createAutomationsPanel();
  component.online = true;
  component.runtimeState = { rules: {}, scenarios: {} };
  const disabled = component.ruleShortStatus({ id: 'a', enabled: false, conditions: [], actions: [] });
  assert.equal(disabled.tone, 'disabled');
  const unknown = component.ruleShortStatus({ id: 'b', enabled: true, conditions: [], actions: [] });
  assert.equal(unknown.tone, 'off');
  assert.equal(typeof unknown.label, 'string');
});

test('state updates append live points and drop those older than 30 minutes', () => {
  const { component } = createAutomationsPanel();
  const nowSec = Date.now() / 1000;
  component.livePoints = { a: [{ ts: nowSec - 1900, grid: 5 }, { ts: nowSec - 60, grid: 6 }] };
  component.applyStateObject({ rules: {}, scenarios: { a: { phase: 'active', net: 120, output: 300 } } });
  const points = JSON.parse(JSON.stringify(component.livePoints.a));
  assert.equal(points.length, 2);
  assert.ok(Math.abs(points[0].ts - (nowSec - 60)) < 1, 'the 30 minute old point is gone');
  assert.equal(points[0].grid, 6);
  assert.equal(points[1].grid, 120);
  assert.equal(points[1].output, 300);
  assert.ok(Math.abs(points[1].ts - nowSec) < 5, 'live points carry seconds');
});

test('gridNowText falls back to the last chart point and then to a dash', () => {
  const { component } = createAutomationsPanel();
  component.online = true;
  const scenario = regulatorScenario('a');
  const nowSec = Date.now() / 1000;
  component.nowTick = nowSec * 1000;
  component.runtimeState = { rules: {}, scenarios: { a: { phase: 'active' } } };
  component.chartPoints = { a: { grid: [{ ts: nowSec - 30, value: 250 }], output: [] } };
  assert.equal(component.gridNowText(scenario), '+250');
  component.chartPoints.a.grid[0].ts = nowSec - 300;
  assert.equal(component.gridNowText(scenario), '—');
  component.runtimeState.scenarios.a.net = -120;
  assert.equal(component.gridNowText(scenario), '−120');
});

test('today export reads grid_export from the day statistics', async () => {
  const { component, window } = createAutomationsPanel();
  try {
    let requested = '';
    window.fetch = async (url) => {
      requested = String(url);
      return { ok: true, json: async () => ({ total: { kwh: { grid_export: 12.34 } } }) };
    };
    await component.refreshTodayExport();
    assert.match(requested, /\/api\/v1\/energy\/stats\?period=day$/);
    assert.equal(component.todayExportKWh, 12.34);
    // Ein Fehler laesst den alten Wert stehen.
    window.fetch = async () => { throw new Error('offline'); };
    await component.refreshTodayExport();
    assert.equal(component.todayExportKWh, 12.34);
  } finally {
    window.close();
  }
});

test('an offline service shows no running time', () => {
  const { component } = createAutomationsPanel();
  component.online = false;
  component.runtimeState = { rules: {}, scenarios: { a: { phase: 'active', since: Date.now() / 1000 - 100 } } };
  const status = component.scenarioStatus(regulatorScenario('a'));
  assert.equal(status.key, 'offline');
  assert.equal(status.label, 'Dienst offline');
  assert.equal(status.detail, '');
});

test('regulator figures read target, band, limits and the live output', () => {
  const { component } = createAutomationsPanel();
  component.online = true;
  const scenario = regulatorScenario('a');
  component.runtimeState = { rules: {}, scenarios: { a: { phase: 'active', output: 412.4 } } };
  assert.deepEqual(JSON.parse(JSON.stringify(component.regulatorFigures(scenario))), { target: 0, band: 20, min: 0, max: 800, output: 412, direction: 'producer' });
  component.runtimeState.scenarios.a = { phase: 'active' };
  assert.equal(component.regulatorFigures(scenario).output, '—');
});

test('the tile icon is the inverter for producers and the first start action otherwise', () => {
  const { component } = createAutomationsPanel();
  assert.equal(component.scenarioIcon(regulatorScenario('a')), 'ico-inverter');
  const consumer = regulatorScenario('b');
  consumer.while.regulator.direction = 'consumer';
  assert.equal(component.scenarioIcon(consumer), 'ico-flash');
  assert.equal(component.scenarioIcon(holdScenario('c')), 'ico-power-on');
});

test('today export text uses two decimals with a comma and a dash before the first value', () => {
  const { component } = createAutomationsPanel();
  assert.equal(component.todayExportText(), '—');
  component.todayExportKWh = 12.3;
  assert.equal(component.todayExportText(), '12,30');
});

test('the phase bar marks the while phase while running and the end phase just after it ended', () => {
  const { component } = createAutomationsPanel();
  component.online = true;
  const scenario = regulatorScenario('a');
  const nowSec = Date.now() / 1000;
  component.nowTick = nowSec * 1000;
  component.runtimeState = { rules: {}, scenarios: { a: { phase: 'active', since: nowSec - 100 } } };
  assert.equal(component.activePhaseIndex(scenario), 1);
  component.runtimeState.scenarios.a = { phase: 'idle', since: nowSec - 5, conditions: [] };
  assert.equal(component.activePhaseIndex(scenario), 2);
  component.runtimeState.scenarios.a = { phase: 'idle', since: nowSec - 600, conditions: [] };
  assert.equal(component.activePhaseIndex(scenario), -1);
  const phases = JSON.parse(JSON.stringify(component.scenarioPhases(scenario)));
  assert.deepEqual(phases.map((row) => row.phase), ['start', 'while', 'end']);
  assert.ok(phases.every((row) => typeof row.label === 'string' && row.label.length > 0));
});

test('the start progress bar shows only while waiting for the start', () => {
  const { component } = createAutomationsPanel();
  const scenario = regulatorScenario('a');
  component.online = true;
  component.runtimeState = { rules: {}, scenarios: { a: { phase: 'idle', conditions: [{ value: 50, raw_met: false, met: false }] } } };
  const progress = JSON.parse(JSON.stringify(component.scenarioProgress(scenario)));
  assert.equal(progress.percent, Math.round(50 / 100 * 100));
  assert.equal(progress.label, '50 / 100 W');
  component.runtimeState.scenarios.a.phase = 'active';
  assert.equal(component.scenarioProgress(scenario), null);
});

test('ruleIcon follows the first action', () => {
  const { component } = createAutomationsPanel();
  assert.equal(component.ruleIcon({ actions: [{ type: 'notification', title: 'Hallo' }] }), 'ico-bell');
  assert.equal(component.ruleIcon({ actions: [{ type: 'publish', topic: 'werkstatt/x/set', payload_source: 'constant', payload: '1' }] }), 'ico-switch');
  assert.equal(component.ruleIcon({ actions: [] }), 'ico-flash');
  assert.equal(component.ruleIcon({}), 'ico-flash');
});

test('rulePreview lists condition states and action icons', () => {
  const { component } = createAutomationsPanel();
  const rule = {
    id: 'r1', name: 'A',
    conditions: [{ type: 'balance_threshold', field: 'grid_export', comparison: 'above', threshold: 800, hysteresis: 0, hold_seconds: 0 }],
    actions: [{ type: 'notification', title: 'Hallo' }],
  };
  component.runtimeState = { rules: { r1: { conditions: [{ value: 900, target: 800, raw_met: true, met: true }] } } };
  const preview = JSON.parse(JSON.stringify(component.rulePreview(rule)));
  assert.equal(preview.conditions.length, 1);
  assert.equal(preview.conditions[0].state, 'met');
  assert.deepEqual(preview.actions, [{ icon: 'ico-bell' }]);
  assert.deepEqual(JSON.parse(JSON.stringify(component.rulePreview({}))), { conditions: [], actions: [] });
});

test('liveBars falls back to the preloaded value in edit mode', async () => {
  const { component, window } = createAutomationsPanel();
  try {
    const now = Date.now();
    window.HistoryStore = { readRange: async (tier, series) => (series === 'role:grid' && tier === 'raw' ? [{ series: 'role:grid', ts: now - 1000, v: -500 }] : []) };
    const rule = ruleOn('grid_export');
    await component.loadEditLive(rule);
    component.editing[rule.id] = true;
    assert.equal(component.liveBars(rule)[0].valueText, '500 W');
    component.editing[rule.id] = false;
    assert.equal(component.liveBars(rule)[0].valueText, '—');
  } finally {
    window.close();
  }
});

test('liveBars prefers the service report over the preload', async () => {
  const { component, window } = createAutomationsPanel();
  try {
    const now = Date.now();
    window.HistoryStore = { readRange: async (tier, series) => (series === 'role:grid' && tier === 'raw' ? [{ series: 'role:grid', ts: now - 1000, v: -500 }] : []) };
    const rule = ruleOn('grid_export');
    await component.loadEditLive(rule);
    component.runtimeState = { rules: { [rule.id]: { conditions: [{ value: 650, target: 400, raw_met: false, met: false }] } } };
    component.editing[rule.id] = true;
    assert.equal(component.liveBars(rule)[0].valueText, '650 W');
  } finally {
    window.close();
  }
});

test('liveBars uses the entity live value in edit mode', () => {
  const { component } = createAutomationsPanel();
  component.readableEntities = [{ unique_id: 'temp', deviceName: 'Pumpe', name: 'Vorlauf', value: '42.5', unit_of_measurement: '°C', state_topic: 'x', template_supported: true }];
  const rule = { id: 'r-temp', conditions: [{ type: 'entity_value', entity_id: 'temp', comparison: 'above', value: 40 }], actions: [] };
  component.editing[rule.id] = true;
  assert.equal(component.liveBars(rule)[0].valueText, '42,5 °C');
  component.editing[rule.id] = false;
  assert.equal(component.liveBars(rule)[0].valueText, '—');
});

test('liveBar formats values in the page locale: watts whole, other units one decimal', () => {
  const { component } = createAutomationsPanel();
  const rule = { id: 'r-fmt', conditions: [{ type: 'balance_threshold', field: 'grid_import', comparison: 'above', threshold: 1234.5 }], actions: [] };
  component.runtimeState = { rules: { 'r-fmt': { conditions: [{ value: 872.3, target: 1234.5, raw_met: false, met: false }] } } };
  const bar = JSON.parse(JSON.stringify(component.liveBar(rule)));
  assert.equal(bar.valueText, '872 W');
  assert.equal(bar.thresholdText, '1235 W');
  const percent = { id: 'r-pct', conditions: [{ type: 'balance_threshold', field: 'autarkie', comparison: 'above', threshold: 50 }], actions: [] };
  component.runtimeState = { rules: { 'r-pct': { conditions: [{ value: 64.25, target: 50, raw_met: false, met: false }] } } };
  assert.equal(JSON.parse(JSON.stringify(component.liveBar(percent))).valueText, '64,3 %');
});

test('liveBar puts the hysteresis band below an above-threshold', () => {
  const { component } = createAutomationsPanel();
  const rule = {
    id: 'r1', name: 'A',
    conditions: [{ type: 'balance_threshold', field: 'grid_export', comparison: 'above', threshold: 800, hysteresis: 100, hold_seconds: 300 }],
    actions: [],
  };
  component.runtimeState = { rules: { r1: { conditions: [{ value: 650, target: 800, raw_met: false, met: false }] } } };
  const bar = JSON.parse(JSON.stringify(component.liveBar(rule)));
  assert.equal(bar.fraction, 650 / 1600);
  assert.equal(bar.mark, 800 / 1600);
  assert.equal(bar.band.left, 700 / 1600);
  assert.equal(bar.band.width, 100 / 1600);
  assert.equal(bar.valueText, '650 W');
});

test('liveBar puts the hysteresis band above a below-threshold', () => {
  const { component } = createAutomationsPanel();
  const rule = {
    id: 'r1', name: 'A',
    conditions: [{ type: 'balance_threshold', field: 'grid_export', comparison: 'below', threshold: 800, hysteresis: 100, hold_seconds: 0 }],
    actions: [],
  };
  component.runtimeState = { rules: { r1: { conditions: [{ value: 900, target: 800, raw_met: false, met: false }] } } };
  const bar = JSON.parse(JSON.stringify(component.liveBar(rule)));
  assert.equal(bar.band.left, 800 / 1600);
  assert.equal(bar.band.width, 100 / 1600);
});

test('liveBar is null without a balance condition and has no band without hysteresis', () => {
  const { component } = createAutomationsPanel();
  const timeOnly = { id: 'r1', conditions: [{ type: 'time_window', start: '08:00', end: '18:00', weekdays: [] }], actions: [] };
  assert.equal(component.liveBar(timeOnly), null);
  const plain = { id: 'r2', conditions: [{ type: 'balance_threshold', field: 'pv', comparison: 'above', threshold: 500, hysteresis: 0, hold_seconds: 0 }], actions: [] };
  assert.equal(component.liveBar(plain).band, null);
});

test('setRepeatMode once removes repeat_seconds', () => {
  const { component } = createAutomationsPanel();
  const rule = { id: 'r1', repeat_seconds: 120, actions: [] };
  component.setRepeatMode(rule, 'once');
  assert.equal('repeat_seconds' in rule, false);
});

test('setRepeatMode repeat uses 60 s or the publish minimum when that is larger', () => {
  const { component } = createAutomationsPanel();
  const rule = { id: 'r1', actions: [] };
  component.setRepeatMode(rule, 'repeat');
  assert.equal(rule.repeat_seconds, 60);
  component.document.settings.publish_min_interval_s = 90;
  component.setRepeatMode(rule, 'repeat');
  assert.equal(rule.repeat_seconds, 90);
});

test('repeat stays locked while a toggle action exists', () => {
  const { component } = createAutomationsPanel();
  const rule = { id: 'r1', actions: [{ type: 'publish', topic: 'werkstatt/x/set', payload_source: 'toggle' }] };
  assert.equal(component.setRepeatMode(rule, 'repeat'), false);
  assert.equal('repeat_seconds' in rule, false);
  component.setRepeatMode(rule, 'once');
  assert.equal('repeat_seconds' in rule, false);
});

test('row editors write into the model', () => {
  const { component } = createAutomationsPanel();
  const rule = {
    id: 'r1', name: 'A',
    conditions: [{ type: 'balance_threshold', field: 'grid_export', comparison: 'above', threshold: 800, hysteresis: 100, hold_seconds: 300 }],
    actions: [],
  };
  component.setComparison(rule.conditions[0], 'below');
  assert.equal(rule.conditions[0].comparison, 'below');
  component.setComparison(rule.conditions[0], 'sideways');
  assert.equal(rule.conditions[0].comparison, 'below');
  rule.conditions[0].threshold = 950;
  assert.equal(rule.conditions[0].threshold, 950);
});

test('ruleTriggers shows the last four triggers and nothing for an unknown rule', () => {
  const { component } = createAutomationsPanel();
  const nowSec = 1_000_000;
  component.nowTick = nowSec * 1000;
  component.liveHistory = {
    r1: [
      { at: nowSec - 7 * 3600, result: 'fired' },
      { at: nowSec - 5 * 3600, result: 'blocked' },
      { at: nowSec - 60, result: 'fired' },
      { at: nowSec - 6 * 3600 - 300, result: 'fired' },
    ],
  };
  const triggers = JSON.parse(JSON.stringify(component.ruleTriggers({ id: 'r1' })));
  assert.equal(triggers.empty, false);
  assert.equal(triggers.marks.length, 4);
  assert.equal(triggers.marks[0].tone, 'ok');
  assert.equal(triggers.marks[1].tone, 'bad');
  const unknown = JSON.parse(JSON.stringify(component.ruleTriggers({ id: 'unknown' })));
  assert.deepEqual(unknown.marks, []);
  assert.equal(unknown.empty, true);
});

test('a consumer regulator reports its direction so the card takes the consumer colour', () => {
  const { component } = createAutomationsPanel();
  const consumer = regulatorScenario('a');
  consumer.while.regulator.direction = 'consumer';
  assert.equal(component.regulatorFigures(consumer).direction, 'consumer');
  assert.equal(component.regulatorFigures(regulatorScenario('b')).direction, 'producer');
});

// --- Szenario-Regler und Phasen bearbeiten (Task 8a) ---------------------

const regulatorEditScenario = () => ({
  id: 's1', name: 'Regler', enabled: false,
  when: { conditions: [{ type: 'balance_threshold', field: 'grid_import', comparison: 'above', threshold: 100, hysteresis: 0, hold_seconds: 300 }] },
  on_start: { actions: [] },
  while: { mode: 'regulate', regulator: {
    output: { topic: 'werkstatt/x/set', min: 0, max: 800 },
    direction: 'producer', target_w: 0, base: { source: 'last' }, fallback: { payload: '800' },
  } },
  on_end: { actions: [] },
});

test('setRegulatorOutput takes topic and bounds from the entity and seeds the fallback', () => {
  const { component } = createAutomationsPanel();
  component.entities = [{ unique_id: 'heizstab', command_topic: 'werkstatt/heizstab/set', min_value: 0, max_value: 3000, step: 1 }];
  const scenario = regulatorEditScenario();
  component.setRegulatorOutput(scenario, 'heizstab');
  assert.deepEqual(JSON.parse(JSON.stringify(scenario.while.regulator.output)),
    { topic: 'werkstatt/heizstab/set', entity_id: 'heizstab', min: 0, max: 3000, step: 1 });
  assert.deepEqual(JSON.parse(JSON.stringify(scenario.while.regulator.fallback)), { payload: '3000' });
});

test('regulatorOutputEntities keeps only entities with numeric bounds', () => {
  const { component } = createAutomationsPanel();
  component.entities = [
    { unique_id: 'heizstab', min_value: 0, max_value: 3000 },
    { unique_id: 'schalter', payload_on: 'ON', payload_off: 'OFF' },
    { unique_id: 'halb', min_value: 0 },
  ];
  assert.deepEqual(component.regulatorOutputEntities().map((entity) => entity.unique_id), ['heizstab']);
});

test('setRegulatorBase entity copies topic and template', () => {
  const { component } = createAutomationsPanel();
  component.readableEntities = [{ unique_id: 'pv_inv', state_topic: 'werkstatt/pv/state', value_template: '{{ value_json.power }}' }];
  const scenario = regulatorEditScenario();
  component.setRegulatorBase(scenario, 'entity', 'pv_inv');
  assert.deepEqual(JSON.parse(JSON.stringify(scenario.while.regulator.base)),
    { source: 'entity', entity_id: 'pv_inv', topic: 'werkstatt/pv/state', value_template: '{{ value_json.power }}' });
  component.setRegulatorBase(scenario, 'balance');
  assert.deepEqual(JSON.parse(JSON.stringify(scenario.while.regulator.base)), { source: 'balance', field: 'pv' });
  component.setRegulatorBase(scenario, 'last');
  assert.deepEqual(JSON.parse(JSON.stringify(scenario.while.regulator.base)), { source: 'last' });
});

test('setRegulatorDirection keeps the fallback for consumers and seeds it for producers', () => {
  const { component } = createAutomationsPanel();
  const scenario = regulatorEditScenario();
  component.setRegulatorDirection(scenario, 'consumer');
  assert.equal(scenario.while.regulator.direction, 'consumer');
  assert.equal(scenario.while.regulator.fallback.payload, '800');
  scenario.while.regulator.fallback = undefined;
  component.setRegulatorDirection(scenario, 'producer');
  assert.equal(scenario.while.regulator.fallback.payload, '800');
});

test('turning the end condition off leaves no until key', async () => {
  const { component, window } = createAutomationsPanel();
  const scenario = { ...regulatorEditScenario(), while: { mode: 'none' },
    until: { conditions: [{ type: 'balance_threshold', field: 'grid_import', comparison: 'above', threshold: 100, hysteresis: 0, hold_seconds: 300 }] } };
  component.document = {
    version: 1,
    settings: { tick_interval_s: 10, settling_seconds: 60, balance_max_age_s: 30,
                publish_allowed_prefixes: ['werkstatt/'], publish_allowed_prefixes_auto: false },
    rules: [],
    scenarios: [scenario],
  };
  component.toggleUntil(scenario, false);
  const sent = {};
  savePanelWithFetch(component, window, sent);
  await component.save();
  assert.ok(sent.body, 'the save must reach the server');
  assert.equal('until' in JSON.parse(sent.body).scenarios[0], false);
});

test('switching while mode to hold starts with a 60 s repeat', () => {
  const { component } = createAutomationsPanel();
  const scenario = { ...regulatorEditScenario() };
  component.changeWhileMode(scenario, 'hold');
  assert.equal(scenario.while.mode, 'hold');
  assert.equal(scenario.while.repeat_seconds, 60);
  assert.deepEqual(JSON.parse(JSON.stringify(scenario.while.actions)), []);
});

test('scenario condition rows read reports from the scenario state', () => {
  const { component } = createAutomationsPanel();
  const scenario = regulatorEditScenario();
  const report = { met: true, raw_met: true, value: 120, target: 100, since: 1, hold_remaining: 0 };
  component.runtimeState = { rules: {}, scenarios: { s1: { when: [report], until: [] } } };
  assert.equal(component.scenarioConditionReport(scenario, 'when', 0), report);
  assert.equal(component.scenarioConditionReport(scenario, 'until', 0), null);
  assert.equal(component.scenarioConditionReport(scenario, 'when', 3), null);
});

test('the owner hooks derive condition and action text from a report, not from a rule', () => {
  const { component } = createAutomationsPanel();
  const report = { met: true, raw_met: true, value: 120, target: 100, since: 1, hold_remaining: 0 };
  assert.equal(component.conditionStateOf(null), 'novalue');
  assert.equal(component.conditionStateOf(report), 'met');
  assert.equal(component.conditionStateOf({ value: 120, raw_met: true, met: false }), 'pending');
  assert.equal(component.conditionTextOf(null, { type: 'balance_threshold' }), component.conditionStateText({ conditions: [{ type: 'balance_threshold' }] }, 0));
  assert.equal(component.actionPreviewOf({ topic: 'a/set', payload: 'ON' }, { type: 'publish' }).text, 'a/set → ON');
  assert.equal(component.actionPreviewOf({ blocked: true, reason: 'nope' }, { type: 'publish' }).blocked, true);
});

test('the shared editors add and remove rows on scenario owners', () => {
  const { component } = createAutomationsPanel();
  const scenario = { ...regulatorEditScenario(), when: { conditions: [] }, on_start: { actions: [] } };
  component.addCondition(scenario.when, 'balance');
  component.addCondition(scenario.when, 'time');
  component.removeCondition(scenario.when, 0);
  assert.equal(scenario.when.conditions.length, 1);
  assert.equal(scenario.when.conditions[0].type, 'time_window');
  component.addAction(scenario.on_start, 'notify');
  component.addAction(scenario.on_start, 'mqtt');
  assert.equal(scenario.on_start.actions.length, 2);
  component.removeAction(scenario.on_start, 0);
  assert.equal(scenario.on_start.actions.length, 1);
  assert.equal(scenario.on_start.actions[0].type, 'publish');
});

test('scenarioRows follows the owner when the while mode changes', () => {
  const { component } = createAutomationsPanel();
  const scenario = regulatorEditScenario();
  const scope = component.scenarioRows(scenario, 'while', null);
  assert.equal(scope.rowsOwner, scenario.while);
  component.changeWhileMode(scenario, 'hold');
  assert.equal(scope.rowsOwner.mode, 'hold');
  assert.equal(scope.rowsOwner.actions.length, 0);
  assert.equal(scope.showActTiles, false);
  assert.equal(component.scenarioRows(scenario, 'until', 'until').rowsReport(0), null);
});

test('the editor keeps default fine tuning out of the saved document', async () => {
  const { component, window } = createAutomationsPanel();
  const scenario = regulatorEditScenario();
  scenario.while.regulator.gain = 0.8;
  component.document = {
    version: 1,
    settings: { tick_interval_s: 10, settling_seconds: 60, balance_max_age_s: 30,
                publish_allowed_prefixes: ['werkstatt/'], publish_allowed_prefixes_auto: false },
    rules: [],
    scenarios: [scenario],
  };
  let sent = {};
  savePanelWithFetch(component, window, sent);
  await component.save();
  assert.equal(JSON.parse(sent.body).scenarios[0].while.regulator.gain, undefined);
  scenario.while.regulator.gain = 0.5;
  sent = {};
  savePanelWithFetch(component, window, sent);
  await component.save();
  assert.equal(JSON.parse(sent.body).scenarios[0].while.regulator.gain, 0.5);
});

test('stepValue starts empty fields at the default', () => {
  const { component } = createAutomationsPanel();
  const target = {};
  component.stepValue(target, 'gain', 1, { fallback: 0.8, step: 0.1 });
  assert.equal(target.gain, 0.9);
});

test('stepValue clamps at the bounds', () => {
  const { component } = createAutomationsPanel();
  const target = { offset: 0 };
  component.stepValue(target, 'offset', -1, { min: 0, step: 1 });
  assert.equal(target.offset, 0);
  component.stepValue(target, 'offset', 5, { min: 0, max: 4, step: 1 });
  assert.equal(target.offset, 4);
});

test('stepValue leaves an untouched default out', () => {
  const { component } = createAutomationsPanel();
  const target = {};
  component.stepValue(target, 'gain', 1, { fallback: 0.8, step: 0.1 });
  component.stepValue(target, 'gain', -1, { fallback: 0.8, step: 0.1 });
  assert.equal('gain' in target, false);
});

test('fine tuning steppers keep defaults out of the saved document', async () => {
  const { component, window } = createAutomationsPanel();
  const scenario = regulatorEditScenario();
  component.document = {
    version: 1,
    settings: { tick_interval_s: 10, settling_seconds: 60, balance_max_age_s: 30,
                publish_allowed_prefixes: ['werkstatt/'], publish_allowed_prefixes_auto: false },
    rules: [],
    scenarios: [scenario],
  };
  const gainOpts = { fallback: 0.8, min: 0.1, max: 1, step: 0.1 };
  const regulator = scenario.while.regulator;
  component.stepValue(regulator, 'gain', 1, gainOpts);
  component.stepValue(regulator, 'gain', -1, gainOpts);
  let sent = {};
  savePanelWithFetch(component, window, sent);
  await component.save();
  assert.equal(JSON.parse(sent.body).scenarios[0].while.regulator.gain, undefined);
  component.stepValue(regulator, 'gain', 1, gainOpts);
  sent = {};
  savePanelWithFetch(component, window, sent);
  await component.save();
  assert.equal(JSON.parse(sent.body).scenarios[0].while.regulator.gain, 0.9);
});

// Regler-Kacheln: Stellglied und Messgerät, Picker, unbekanntes Gerät, Hinweis.
function chipRegulator(regulator) {
  return { id: 'scn-reg', while: { mode: 'regulate', regulator: { direction: 'producer', target_w: 0, deadband_w: 20, ...regulator } } };
}

function inverterDevices() {
  return [{
    id: 'inv',
    name: 'Wechselrichter',
    entities: [{ unique_id: 'inv_limit', name: 'Leistungslimit', command_topic: 'inv/limit/set', min_value: 0, max_value: 800, step: 10, unit_of_measurement: 'W' }],
  }];
}

test('chooseActuator writes topic and bounds from the picked entity', async () => {
  const { component } = createAutomationsPanel();
  component.devices = inverterDevices();
  component.assignments = { inv_limit: { role: 'pv' } };
  component.entities = component.flattenCommandableEntities(component.devices);
  const scenario = chipRegulator({ output: null });
  let options = null;
  component.openPicker = async (request) => {
    options = request;
    return 'inv_limit';
  };
  await component.chooseActuator(scenario);
  assert.equal(options.mode, 'single');
  assert.equal(scenario.while.regulator.output.topic, 'inv/limit/set');
  assert.equal(scenario.while.regulator.output.min, 0);
  assert.equal(scenario.while.regulator.output.max, 800);
  assert.equal(scenario.while.regulator.fallback.payload, '800');
});

test('a missing saved actuator shows as unknown', () => {
  const { component } = createAutomationsPanel();
  component.devices = [];
  component.assignments = {};
  component.entities = [];
  const scenario = chipRegulator({ output: { topic: 'old/limit/set', entity_id: 'gone', min: 0, max: 800 } });
  const result = component.actuatorChips(scenario);
  assert.equal(result.chips.length, 1);
  assert.equal(result.chips[0].unknown, true);
  assert.equal(result.chips[0].deviceName, 'Unbekanntes Gerät');
  assert.equal(result.chips[0].subtitle, 'old/limit/set');
});

test('no actuator candidates shows the hint', () => {
  const { component, window } = createAutomationsPanel();
  component.devices = [];
  component.assignments = {};
  component.entities = [];
  const result = component.actuatorChips(chipRegulator({ output: null }));
  assert.equal(result.chips.length, 0);
  assert.equal(result.hint, window.I18n.t('automations.scenario.edit.no_actuator'));
  assert.notEqual(result.hint, 'automations.scenario.edit.no_actuator');
});

test('actuatorChips and meterChips report the candidate count as a number', () => {
  const { component } = createAutomationsPanel();
  component.devices = [
    ...inverterDevices(),
    {
      id: 'inv2',
      name: 'Zweiter Wechselrichter',
      entities: [{ unique_id: 'inv2_limit', name: 'Limit', command_topic: 'inv2/limit/set', min_value: 0, max_value: 500 }],
    },
    {
      id: 'meters',
      name: 'Zähler',
      entities: [
        { unique_id: 'm1', name: 'A', state_topic: 'm1/state', template_supported: true, value: 1 },
        { unique_id: 'm2', name: 'B', state_topic: 'm2/state', template_supported: true },
        { unique_id: 'm3', name: 'C', state_topic: 'm3/state', template_supported: true, value: 3 },
      ],
    },
  ];
  component.assignments = { inv_limit: { role: 'pv' }, inv2_limit: { role: 'pv' } };
  component.entities = component.flattenCommandableEntities(component.devices);
  const scenario = chipRegulator({ output: null, base: null });
  const actuators = component.actuatorChips(scenario);
  const meters = component.meterChips(scenario);
  assert.equal(typeof actuators.more, 'number');
  assert.equal(actuators.more, 2);
  assert.equal(typeof meters.more, 'number');
  assert.equal(meters.more, 3);
});

// Aktionskarten: Art erkennen, Schalter umschalten, Sollwert-Quelle wechseln.
const switchEntity = {
  unique_id: 'wallbox_enable', name: 'Freigabe', command_topic: 'werkstatt/wallbox/enable',
  state_topic: 'werkstatt/wallbox/state', value_template: '{{ value_json.state }}', payload_on: 'ON', payload_off: 'OFF',
};
const setpointEntity = { unique_id: 'wallbox_power', name: 'Leistung', command_topic: 'werkstatt/wallbox/set', min_value: 1380, max_value: 11000, step: 10 };

test('actionKind tells switch, setpoint, notify and mqtt apart', () => {
  const { component } = createAutomationsPanel();
  component.entities = [switchEntity, setpointEntity];
  assert.equal(component.actionKind(component.buildSwitchAction(switchEntity, 'on')), 'switch');
  assert.equal(component.actionKind(component.buildToggleAction(switchEntity)), 'switch');
  assert.equal(component.actionKind(component.buildSetpointAction(setpointEntity, { mode: 'constant', value: 800 })), 'setpoint');
  assert.equal(component.actionKind(component.buildSetpointAction(setpointEntity, { mode: 'balance', field: 'pv' })), 'setpoint');
  assert.equal(component.actionKind(component.buildMqttAction()), 'mqtt');
  assert.equal(component.actionKind({ type: 'notification' }), 'notify');
});

test('setSwitchState toggle builds a toggle action for the same entity', () => {
  const { component } = createAutomationsPanel();
  component.entities = [switchEntity];
  const rule = { actions: [component.buildSwitchAction(switchEntity, 'on')] };
  component.setSwitchState(rule, 0, 'toggle');
  const action = rule.actions[0];
  assert.equal(action.payload_source, 'toggle');
  assert.equal(action.entity_id, 'wallbox_enable');
  assert.equal(action.topic, 'werkstatt/wallbox/enable');
  assert.equal(action.source_topic, 'werkstatt/wallbox/state');
  assert.equal(action.payload_on, 'ON');
  assert.equal(action.payload_off, 'OFF');
});

test('setSetpointSource balance keeps the entity and bounds', () => {
  const { component } = createAutomationsPanel();
  component.entities = [setpointEntity];
  const action = component.buildSetpointAction(setpointEntity, { mode: 'constant', value: 900 });
  component.setSetpointSource(action, 'balance');
  assert.equal(action.payload_source, 'balance');
  assert.equal(action.field, 'pv');
  assert.equal(action.entity_id, 'wallbox_power');
  assert.equal(action.topic, 'werkstatt/wallbox/set');
  assert.equal(action.min, 1380);
  assert.equal(action.max, 11000);
  assert.equal(action.step, 10);
  component.setSetpointSource(action, 'constant');
  assert.equal(action.payload_source, 'constant');
  assert.equal(action.entity_id, 'wallbox_power');
  assert.equal(action.min, 1380);
  assert.equal(action.max, 11000);
});

test('showHistory survives a throwing localStorage', () => {
  const { component, window } = createAutomationsPanel((win) => {
    Object.defineProperty(win, 'localStorage', { get() { throw new Error('denied'); } });
  });
  try {
    assert.equal(component.showHistory, false);
    component.setShowHistory(true);
    assert.equal(component.showHistory, true);
  } finally {
    window.close();
  }
});

test('turning history on loads charts for collapsed regulators', async () => {
  const { component, window } = createAutomationsPanel();
  try {
    component.document = { version: 1, settings: {}, rules: [], scenarios: [regulatorScenario('reg'), holdScenario('plain')] };
    const loaded = [];
    component.loadScenarioChart = async (scenario) => { loaded.push(scenario.id); };
    await component.setShowHistory(true);
    assert.deepEqual(loaded, ['reg']);
    assert.notEqual(component.scenarioExpanded.reg, true);
  } finally {
    window.close();
  }
});

// Assistent (Task 5a): Zustand und Anlegen. Die Geraete und der Snapshot
// kommen ueber fetch, wie auf der Seite.
const assistantDevices = [
  {
    id: 'pv1', name: 'Wechselrichter Dach',
    entities: [
      { unique_id: 'pv1_limit', name: 'Leistungsgrenze', command_topic: 'werkstatt/pv1/limit', min_value: 50, max_value: 800, step: 10, unit_of_measurement: 'W', has_value: true, value: '500' },
      { unique_id: 'pv1_power', name: 'Leistung', state_topic: 'werkstatt/pv1/power', template_supported: true, unit_of_measurement: 'W', has_value: true, value: '742' },
    ],
  },
  {
    id: 'pv2', name: 'Wechselrichter Garage',
    entities: [
      { unique_id: 'pv2_limit', name: 'Leistungsgrenze', command_topic: 'werkstatt/pv2/limit', min_value: 50, max_value: 600, step: 10, unit_of_measurement: 'W', has_value: true, value: '400' },
      { unique_id: 'pv2_power', name: 'Leistung', state_topic: 'werkstatt/pv2/power', template_supported: true, unit_of_measurement: 'W', has_value: true, value: '310' },
    ],
  },
];

const assistantSnapshot = {
  values: { pv: 1052, grid_export: 0, grid_import: 0, battery_soc: 64 },
  entities: [
    { device_id: 'pv1', entity_id: 'pv1_power', role: { role: 'pv' } },
    { device_id: 'pv2', entity_id: 'pv2_power', role: { role: 'pv' } },
  ],
};

function stubAssistantFetch(window, devices = assistantDevices) {
  window.fetch = async (url) => {
    let body = null;
    if (url.endsWith('/api/v1/devices')) body = devices;
    if (url.endsWith('/api/v1/energy')) body = assistantSnapshot;
    if (body === null) throw new Error(`unexpected fetch ${url}`);
    return { ok: true, status: 200, json: async () => JSON.parse(JSON.stringify(body)) };
  };
}

// Panel mit gespeichertem Stand, damit unsavedCount() die Aenderungen zaehlt.
async function assistantPanel(devices) {
  const harness = createAutomationsPanel();
  stubAssistantFetch(harness.window, devices);
  harness.component.savedDocument = JSON.parse(JSON.stringify(harness.component.document));
  return harness;
}

test('openAssistant builds the context and shows the gallery', async () => {
  const { component } = await assistantPanel();
  await component.openAssistant();
  assert.equal(component.assistant.open, true);
  assert.equal(component.assistant.templateId, '');
  assert.ok(component.assistant.context, 'the context is built on open');
  assert.equal(component.assistant.context.inverters.length, 2);
  assert.equal(component.assistantSteps().length, 0);
  const { fitting, others } = component.assistantTemplates();
  assert.ok(fitting.some((template) => template.id === 'zero_feed'));
  assert.ok(others.some((template) => template.id === 'surplus_wallbox'), 'no wallbox means the template is listed as unavailable');
});

test('closing the assistant by escape creates nothing', async () => {
  const { component } = await assistantPanel();
  await component.openAssistant();
  component.startTemplate('zero_feed');
  component.assistant.query = 'Feed';
  const before = JSON.stringify(component.document);
  component.closeAssistant();
  assert.equal(JSON.stringify(component.document), before);
  assert.equal(component.unsavedCount(), 0);
  assert.equal(component.assistant.open, false);
  await component.openAssistant();
  assert.equal(component.assistant.query, '', 'a new open starts with an empty search');
  assert.equal(component.assistant.templateId, '');
});

test('creating zero_feed inserts an active unsaved scenario and offers undo', async () => {
  const { component } = await assistantPanel();
  await component.openAssistant();
  component.view = 'rules';
  component.startTemplate('zero_feed');
  component.assistantGoTo('summary');
  component.assistantCreate();
  const scenarios = component.document.scenarios;
  assert.equal(scenarios.length, 1);
  assert.equal(scenarios[0].id, 'zero_feed');
  assert.equal(scenarios[0].enabled, true);
  assert.equal(component.view, 'scenarios');
  assert.equal(component.newIds.zero_feed, true);
  assert.equal(component.undo.id, 'zero_feed');
  assert.equal(component.unsavedCount(), 1);
  assert.equal(component.assistant.open, false);
});

// Die Vorlagen mit Schalter brauchen ein schaltbares Geraet im Fixture.
const switchDevices = [
  ...assistantDevices,
  {
    id: 'lamp', name: 'Steckdose Werkstatt',
    entities: [
      { unique_id: 'lamp_switch', name: 'Schalter', command_topic: 'werkstatt/lamp/switch', state_topic: 'werkstatt/lamp/state', payload_on: 'ON', payload_off: 'OFF', has_value: true, value: 'OFF' },
    ],
  },
];

test('creating shift_start inserts one scenario and undo removes it', async () => {
  const { component } = await assistantPanel(switchDevices);
  await component.openAssistant();
  component.view = 'rules';
  component.startTemplate('shift_start');
  component.assistantGoTo('summary');
  const before = component.document.scenarios.length;
  component.assistantCreate();
  assert.equal(component.document.scenarios.length, before + 1);
  const added = component.document.scenarios[before];
  assert.equal(added.id, 'shift_start');
  assert.equal(component.view, 'scenarios');
  assert.equal(component.assistant.open, false);
  assert.deepEqual([...component.undo.ids], ['shift_start']);
  component.undoInsert();
  assert.equal(component.document.scenarios.length, before);
  assert.equal(component.newIds.shift_start, undefined);
});

test('creating shift_start is blocked when the scenario list is full', async () => {
  const { component } = await assistantPanel(switchDevices);
  await component.openAssistant();
  component.startTemplate('shift_start');
  component.assistantGoTo('summary');
  component.document.scenarios = Array.from({ length: 8 }, (_, index) => ({ id: `szenario_${index}`, name: 'Voll', enabled: true }));
  assert.equal(component.assistantListFull(), true);
  component.assistantCreate();
  assert.equal(component.document.scenarios.length, 8);
  assert.equal(component.undo, null);
  assert.equal(component.assistant.open, true, 'the dialog stays open');
});

test('creating battery_warn switches to the rules tab', async () => {
  const { component } = await assistantPanel();
  await component.openAssistant();
  component.view = 'scenarios';
  component.startTemplate('battery_warn');
  component.assistantGoTo('summary');
  component.assistantCreate();
  assert.equal(component.document.rules.length, 1);
  assert.equal(component.view, 'rules');
});

test('create is blocked when the scenario list is full', async () => {
  const { component } = await assistantPanel();
  await component.openAssistant();
  component.document.scenarios = Array.from({ length: 8 }, (_, index) => ({ id: `szenario_${index}`, name: 'Voll', enabled: true }));
  component.startTemplate('zero_feed');
  component.assistantGoTo('summary');
  assert.equal(component.assistantListFull(), true);
  component.assistantCreate();
  assert.equal(component.document.scenarios.length, 8);
  assert.equal(component.undo, null);
  assert.equal(component.assistant.open, true, 'the dialog stays open');
});

test('back from the first step returns to the gallery', async () => {
  const { component } = await assistantPanel();
  await component.openAssistant();
  component.startTemplate('zero_feed');
  assert.equal(component.assistantStep().id, 'device');
  component.assistantBack();
  assert.equal(component.assistant.templateId, '');
  assert.equal(component.assistant.open, true);
});

test('assistantGoTo jumps from the summary to the step', async () => {
  const { component } = await assistantPanel();
  await component.openAssistant();
  component.startTemplate('zero_feed');
  component.assistantGoTo('summary');
  assert.equal(component.assistantStep().id, 'summary');
  component.assistantGoTo('target');
  assert.equal(component.assistantStep().id, 'target');
});

test('assistantToggleDay adds and removes a weekday in a holder', async () => {
  const { component } = await assistantPanel();
  const holder = { days: [0, 2] };
  component.assistantToggleDay(holder, 'days', 1);
  assert.equal(JSON.stringify(holder.days), '[0,1,2]');
  component.assistantToggleDay(holder, 'days', 0);
  assert.equal(JSON.stringify(holder.days), '[1,2]');
});

test('a second zero_feed gets its own id and cannot pick the same inverter', async () => {
  const { component } = await assistantPanel();
  await component.openAssistant();
  component.startTemplate('zero_feed');
  assert.equal(component.assistant.answers.device, 'pv1_limit');
  component.assistantGoTo('summary');
  component.assistantCreate();

  await component.openAssistant();
  component.startTemplate('zero_feed');
  assert.equal(component.assistant.answers.device, 'pv2_limit', 'the regulated inverter is disabled');
  component.assistantGoTo('summary');
  component.assistantCreate();

  const [first, second] = component.document.scenarios;
  assert.equal(first.id, 'zero_feed');
  assert.equal(second.id, 'zero_feed_2');
  assert.equal(second.while.regulator.output.topic, 'werkstatt/pv2/limit');
});

// Read-only states: without edit_automations the editor is read-only. With
// operate_automations alone only the on/off switches stay usable, and save()
// sends the stored document with the new enabled flags.
test('operate-only save sends the stored GET document with only enabled flags changed', async () => {
  // Der Stand kommt ueber den echten load()-Pfad: fehlende neuere Settings-
  // Felder und gesetztes publish_allowed_prefixes_auto. Der Server vergleicht
  // mit der Datei auf der Platte, also muss der Body genau dieses Dokument sein.
  const { component, window } = createAutomationsPanel();
  const stored = {
    version: 1,
    settings: { tick_interval_s: 10, settling_seconds: 60, balance_max_age_s: 30,
                publish_allowed_prefixes: ['werkstatt/wallbox/set'], publish_allowed_prefixes_auto: true },
    rules: [
      { id: 'r1', name: 'A', enabled: false, cooldown_seconds: 30, conditions: [], actions: [] },
      { id: 'r2', name: 'B', enabled: true, cooldown_seconds: 30, conditions: [], actions: [] },
    ],
    scenarios: [validScenario('nulleinspeisung')],
  };
  let sentBody;
  window.fetch = async (url, options) => {
    if (options && options.method === 'PUT') { sentBody = JSON.parse(options.body); return { ok: true, json: async () => ({}) }; }
    if (url.endsWith('/api/v1/configurations/automation_rules')) return { ok: true, json: async () => JSON.parse(JSON.stringify(stored)) };
    if (url.endsWith('/api/v1/devices')) return { ok: true, json: async () => [] };
    if (url.endsWith('/api/v1/auth/session')) {
      return { ok: true, json: async () => ({ csrf_token: 'tok', roles: ['operate_automations', 'view_automations'] }) };
    }
    return { ok: true, json: async () => ({}) };
  };
  try {
    await component.load();
    component.pollRuntimeStatus = async () => {};
    component.toggleEnabled('r1');
    await component.save();
    const expected = JSON.parse(JSON.stringify(stored));
    expected.rules[0].enabled = true;
    assert.deepEqual(sentBody, expected);
  } finally {
    window.close();
  }
});

test('automations without any permission hide the toggles', () => {
  const { component } = createAutomationsPanel();
  component.sessionRoles = ['view_automations'];
  assert.equal(component.canEditAutomations, false);
  assert.equal(component.canOperateAutomations, false);
});

test('operate_automations alone keeps the switches but not the editor', () => {
  const { component } = createAutomationsPanel();
  component.sessionRoles = ['operate_automations'];
  assert.equal(component.canEditAutomations, false);
  assert.equal(component.canOperateAutomations, true);
});

test('operate_automations alone cannot enter the rule edit mode', () => {
  const { component } = createAutomationsPanel();
  component.sessionRoles = ['operate_automations'];
  const rule = { id: 'r1', name: 'A', enabled: true, cooldown_seconds: 30, conditions: [], actions: [] };
  component.startEditing(rule);
  assert.ok(!component.editing[rule.id]);
});

test('a session without a roles list keeps automations editable', () => {
  const { component } = createAutomationsPanel();
  assert.equal(component.canEditAutomations, true);
  assert.equal(component.canOperateAutomations, true);
});

test('the read-only hints carry the agreed texts in both catalogs', () => {
  const texts = {
    de: {
      'automations.read_only': 'Du kannst die Automationen ansehen, aber nicht bearbeiten.',
      'automations.operate_only': 'Du kannst Regeln und Szenarien ein- und ausschalten, aber nicht bearbeiten.',
    },
    en: {
      'automations.read_only': 'You can view the automations but not edit them.',
      'automations.operate_only': 'You can switch rules and scenarios on and off but not edit them.',
    },
  };
  for (const lang of ['de', 'en']) {
    for (const [key, text] of Object.entries(texts[lang])) {
      assert.equal(catalog(lang)[key], text, `${lang} ${key}`);
    }
  }
});

test('assistantPick sets the reveal default of a tile and keeps a changed value', async () => {
  const { component } = await assistantPanel();
  component.assistant.answers = {};
  const step = {
    id: 'priority', type: 'tiles',
    options: [
      { id: 'battery', reveal: { id: 'battery_soc', min: 10, max: 90, step: 5, unit: '%', default: 30 } },
      { id: 'house' },
    ],
  };
  component.assistantPick(step, 'battery');
  assert.equal(component.assistant.answers.priority, 'battery');
  assert.equal(component.assistant.answers.battery_soc, 30);
  component.assistant.answers.battery_soc = 55;
  component.assistantPick(step, 'house');
  component.assistantPick(step, 'battery');
  assert.equal(component.assistant.answers.battery_soc, 55);
  assert.equal(component.assistantRevealOption(step).id, 'battery');
  component.assistantPick(step, 'house');
  assert.equal(component.assistantRevealOption(step), null);
});

test('assistantToggleDevice adds and removes ids and marks them as picked', async () => {
  const { component } = await assistantPanel();
  component.assistant.answers = {};
  const step = { id: 'chargers', type: 'devices', filter: 'wallbox' };
  component.assistantToggleDevice(step, 'wb_limit');
  component.assistantToggleDevice(step, 'sw_a');
  assert.deepEqual([...component.assistant.answers.chargers], ['wb_limit', 'sw_a']);
  assert.equal(component.assistantPicked(step, 'sw_a'), true);
  component.assistantToggleDevice(step, 'wb_limit');
  assert.deepEqual([...component.assistant.answers.chargers], ['sw_a']);
  assert.equal(component.assistantPicked(step, 'wb_limit'), false);
});

test('assistantCustom steps a decimal preset by its step', async () => {
  const { component } = await assistantPanel();
  component.assistant.answers = { price: 28.5 };
  const step = { id: 'price', type: 'presets', step: 0.5, options: [{ id: 28 }, { id: 28.5 }] };
  component.assistant.answers = { price: 28 };
  component.assistantCustom(step);
  assert.equal(component.assistant.answers.price, 29);
});

// --- Messketten-Bedingungen ------------------------------------------------

const testChains = [{
  id: 'balkon', label: 'Balkon',
  points: [
    { entity_id: 'sensor.dc', label: 'DC-Eingang', device_id: 'wr' },
    { entity_id: 'sensor.ac', label: 'Wechselrichter', device_id: 'wr' },
  ],
}];

test('the chain tile is hidden without chains and shows with one', () => {
  const { component } = createAutomationsPanel();
  assert.deepEqual([...component.conditionTypes().map((entry) => entry.key)], ['balance', 'entity', 'time', 'sun', 'learned_state', 'learned_value']);
  component.chains = [...testChains];
  const keys = [...component.conditionTypes().map((entry) => entry.key)];
  assert.deepEqual(keys, ['balance', 'entity', 'time', 'sun', 'chain', 'learned_state', 'learned_value']);
  const tile = component.conditionTypes().find((entry) => entry.key === 'chain');
  assert.equal(tile.icon, 'ico-chain');
  assert.equal(tile.label, 'Messkette');
});

test('addChainCondition adds a finding on the first chain', () => {
  const { component } = createAutomationsPanel();
  component.chains = [...testChains];
  const rule = { conditions: [] };
  component.addCondition(rule, 'chain');
  assert.deepEqual(JSON.parse(JSON.stringify(rule.conditions)), [
    { type: 'chain_finding', chain_id: 'balkon', kind: 'any', points: [], min_age_s: 0, once: false },
  ]);
});

test('addChainCondition does nothing without chains', () => {
  const { component } = createAutomationsPanel();
  const rule = { conditions: [] };
  component.addChainCondition(rule);
  assert.equal(rule.conditions.length, 0);
});

test('setChainSignal turns a finding into a value and back, keeping the chain', () => {
  const { component } = createAutomationsPanel();
  component.chains = [...testChains];
  const condition = { type: 'chain_finding', chain_id: 'balkon', kind: 'drift', points: ['sensor.dc'], min_age_s: 900, once: true };
  component.setChainSignal(condition, 'standby_w');
  assert.deepEqual(JSON.parse(JSON.stringify(condition)), {
    type: 'chain_value', chain_id: 'balkon', field: 'standby_w', comparison: 'above', value: 10, hold_seconds: 0,
  });
  assert.equal(component.chainSignal(condition), 'standby_w');
  component.setChainSignal(condition, 'finding');
  assert.deepEqual(JSON.parse(JSON.stringify(condition)), {
    type: 'chain_finding', chain_id: 'balkon', kind: 'any', points: [], min_age_s: 0, once: false,
  });
  assert.equal(component.chainSignal(condition), 'finding');
});

test('setChainSignal ignores an unknown signal', () => {
  const { component } = createAutomationsPanel();
  const condition = { type: 'chain_finding', chain_id: 'balkon', kind: 'any', points: [], min_age_s: 0, once: false };
  component.setChainSignal(condition, 'bogus');
  assert.equal(condition.type, 'chain_finding');
});

test('chainOptions keeps a saved chain id that is missing from the snapshot', () => {
  const { component } = createAutomationsPanel();
  component.chains = [...testChains];
  const options = component.chainOptions({ type: 'chain_finding', chain_id: 'keller' });
  assert.deepEqual(JSON.parse(JSON.stringify(options)), [
    { id: 'balkon', label: 'Balkon' },
    { id: 'keller', label: 'Messkette fehlt' },
  ]);
  assert.equal(component.chainById('keller'), null);
});

test('describeCondition on the page reads the chain labels and marks a missing chain', () => {
  const { component } = createAutomationsPanel();
  component.chains = [...testChains];
  const found = component.describeCondition({ type: 'chain_finding', chain_id: 'balkon', kind: 'any', points: ['sensor.ac'], min_age_s: 0, once: false });
  assert.equal(found.title, 'Balkon');
  assert.equal(found.detail, 'Wechselrichter');
  const missing = component.describeCondition({ type: 'chain_value', chain_id: 'keller', field: 'loss_w', comparison: 'above', value: 5, hold_seconds: 0 });
  assert.equal(missing.title, 'Messkette fehlt');
});

test('chainLiveText shows the live value of a value condition with its unit', () => {
  const { component } = createAutomationsPanel();
  component.chains = [...testChains];
  const value = { type: 'chain_value', chain_id: 'balkon', field: 'efficiency_pct', comparison: 'below', value: 80, hold_seconds: 0 };
  assert.equal(component.chainLiveText(value, { value: 76.44 }), '76.4 %');
  assert.equal(component.chainLiveText(value, { value: null }), '');
  assert.equal(component.chainLiveText(value, null), '');
  const finding = { type: 'chain_finding', chain_id: 'balkon', kind: 'any', points: [], min_age_s: 0, once: false };
  assert.equal(component.chainLiveText(finding, { value: 2 }), '');
});

test('toggleChainPoint adds and removes a point of the chain', () => {
  const { component } = createAutomationsPanel();
  component.chains = [...testChains];
  const condition = { type: 'chain_finding', chain_id: 'balkon', kind: 'any', points: [], min_age_s: 0, once: false };
  assert.deepEqual(JSON.parse(JSON.stringify(component.chainPointChips(condition))).map((point) => point.label), ['DC-Eingang', 'Wechselrichter']);
  component.toggleChainPoint(condition, 'sensor.dc');
  assert.equal(component.hasChainPoint(condition, 'sensor.dc'), true);
  component.toggleChainPoint(condition, 'sensor.dc');
  assert.equal(component.hasChainPoint(condition, 'sensor.dc'), false);
});

// --- Regler-Schalter Wirkungsgradbereich -----------------------------------

const efficiencyPageDevices = [
  { id: 'wr', name: 'Wechselrichter', entities: [{ unique_id: 'inverter_power', command_topic: 'werkstatt/inv/set', min_value: 0, max_value: 800 }] },
];

test('the efficiency switch shows only in regulate mode with chains or a set option', () => {
  const { component } = createAutomationsPanel();
  const regulate = (efficiency) => ({
    while: { mode: 'regulate', regulator: { output: { entity_id: 'inverter_power' }, direction: 'producer', ...(efficiency ? { efficiency } : {}) } },
  });
  assert.equal(component.efficiencyVisible(regulate(null)), false, 'no chains and no option');
  component.chains = [...testChains];
  assert.equal(component.efficiencyVisible(regulate(null)), true, 'chains exist');
  assert.equal(component.efficiencyVisible({ while: { mode: 'hold', actions: [] } }), false, 'hold mode');
  component.chains = [];
  assert.equal(component.efficiencyVisible(regulate({ chain_id: 'keller' })), true, 'option set without chains');
});

test('toggleEfficiency on the page preselects the chain of the output device', () => {
  const { component } = createAutomationsPanel();
  component.devices = [...efficiencyPageDevices];
  component.chains = [{ id: 'wr_chain', label: 'Wechselrichter', points: [{ entity_id: 'sensor.ac', label: 'AC', device_id: 'wr' }] }];
  const scenario = { while: { mode: 'regulate', regulator: { output: { entity_id: 'inverter_power' }, direction: 'producer' } } };
  component.toggleEfficiency(scenario, true);
  assert.deepEqual(JSON.parse(JSON.stringify(scenario.while.regulator.efficiency)), { chain_id: 'wr_chain' });
  component.toggleEfficiency(scenario, false);
  assert.equal('efficiency' in scenario.while.regulator, false);
});

test('efficiencyStatus on the page reads the report from the scenario state', () => {
  const { component } = createAutomationsPanel();
  const scenario = { id: 'wr_scenario', while: { mode: 'regulate', regulator: { output: {}, efficiency: { chain_id: 'balkon' } } } };
  component.runtimeState = { rules: {}, scenarios: { wr_scenario: { phase: 'active', efficiency: { chain_id: 'balkon', from_w: 250, to_w: 500 } } } };
  assert.equal(component.efficiencyStatus(scenario).text, 'Bester Bereich 250 bis 500 W');
});

// --- Laufzeit-Einheit im Seitenzustand --------------------------------------

test('switching the duration unit on the page updates the shown value and keeps the seconds', () => {
  const { component } = createAutomationsPanel();
  const scenario = { id: 'wallbox', max_duration_s: 120 };
  assert.equal(component.maxDurationUnit(scenario), 'min');
  assert.equal(component.maxDurationValue(scenario), 2);
  component.setMaxDurationUnit(scenario, 's');
  assert.equal(component.durationUnits.wallbox, 's');
  assert.equal(component.maxDurationUnit(scenario), 's');
  assert.equal(component.maxDurationValue(scenario), 120);
  assert.equal(scenario.max_duration_s, 120);
});

test('the page refuses minutes for a value that is not a whole minute', () => {
  const { component } = createAutomationsPanel();
  const scenario = { id: 'pumpe', max_duration_s: 30 };
  component.setMaxDurationUnit(scenario, 'min');
  assert.equal(component.maxDurationUnit(scenario), 's');
  assert.equal(component.maxDurationValue(scenario), 30);
});

test('typing a fraction of a minute keeps the minute unit it was entered in', () => {
  const { component } = createAutomationsPanel();
  const scenario = { id: 'wallbox', max_duration_s: 120 };
  component.setMaxDurationValue(scenario, 1.5);
  assert.equal(scenario.max_duration_s, 90);
  assert.equal(component.maxDurationUnit(scenario), 'min');
  assert.equal(component.maxDurationValue(scenario), 1.5);
});

// Befunde der Regelpruefung: Marke, Popover, Loesungen, Ignorieren.
const sampleFinding = {
  id: 'f-hyst',
  kind: 'duplicate',
  group: 'r1',
  rule_ids: ['r1', 'r2'],
  severity: 'warn',
  confidence: 'high',
  summary: { code: 'check.duplicate', params: { other: 'Heizstab' } },
  evidence: {},
  facts: [],
  apply: [{ code: 'fix.set_hysteresis', rule_id: 'r1', ops: [{ path: ['conditions', 0, 'hysteresis'], value: 15 }] }],
};

test('findingFor finds the finding that lists the rule id', () => {
  const { component } = createAutomationsPanel();
  component.findings = [sampleFinding];
  assert.equal(component.findingFor('r2').id, 'f-hyst');
  assert.equal(component.findingFor('r9'), null);
});

// Ein Regler-Befund nennt die Id seines Szenarios. Die Szenario-Karte zeigt ihn, und
// der Fix schreibt in den Szenario-Entwurf.
test('findingFor finds a regulator finding by its scenario id and the fix writes the scenario draft', () => {
  const { component } = createAutomationsPanel();
  component.document = { version: 1, settings: {}, rules: [], scenarios: [
    { id: 'nulleinspeisung_last', name: 'Nulleinspeisung', while: { mode: 'regulate', gain: 0.8 } },
    { id: 'andere', name: 'Andere', while: { mode: 'regulate', gain: 0.2 } },
  ] };
  const regulatorFinding = {
    id: 'regulator:nulleinspeisung_last',
    kind: 'regulator',
    group: 'check',
    rule_ids: ['nulleinspeisung_last'],
    severity: 'warn',
    summary: { code: 'check.regulator', params: {} },
    evidence: {},
    apply: [{ code: 'fix.set_gain', rule_id: 'nulleinspeisung_last', ops: [{ path: ['while', 'gain'], value: 0.5 }] }],
  };
  component.findings = [regulatorFinding];
  assert.equal(component.findingFor('nulleinspeisung_last').id, 'regulator:nulleinspeisung_last');
  assert.equal(component.findingFor('andere'), null);
  component.findingOpen = regulatorFinding.id;
  component.applyFix(regulatorFinding.apply[0], regulatorFinding);
  assert.equal(component.document.scenarios[0].while.gain, 0.5);
  assert.equal(component.document.scenarios[1].while.gain, 0.2);
  assert.equal(component.view, 'scenarios');
  assert.equal(component.scenarioEditing.nulleinspeisung_last, true);
  assert.equal(component.scenarioExpanded.nulleinspeisung_last, true);
  assert.equal(component.findingOpen, null);
});

// Wirkung und Jahreszeit: der Befund ist eine Regelmarke mit Info- oder Warnstufe.
const effectFinding = {
  id: 'effect:r1',
  kind: 'effect',
  group: 'check',
  rule_ids: ['r1'],
  severity: 'info',
  summary: { code: 'effect.ok', params: { value: 12, unit: 'kwh_week' } },
  evidence: {},
  facts: [],
  apply: [],
};

test('findingFor returns an effect finding of a rule with severity info', () => {
  const { component } = createAutomationsPanel();
  component.findings = [effectFinding];
  const found = component.findingFor('r1');
  assert.equal(found.id, 'effect:r1');
  assert.equal(found.severity, 'info');
});

test('findingText of an effect marker names the rule', () => {
  const { component, window } = createAutomationsPanel();
  window.I18n.t = (key, params) => `${key}|${params ? params.rule : ''}`;
  component.document = { version: 1, settings: {}, rules: [{ id: 'r1', name: 'Pumpe', conditions: [], actions: [] }], scenarios: [] };
  const text = component.findingText(effectFinding);
  assert.ok(text.title.includes('Pumpe'), text.title);
});

test('applyFix on a season_shift fix with replace opens the assistant and writes nothing into the rule', async () => {
  const { component } = createAutomationsPanel();
  const rule = { id: 'r1', name: 'Pumpe', conditions: [{ type: 'balance_threshold', threshold: 100 }], actions: [] };
  component.document = { version: 1, settings: {}, rules: [rule], scenarios: [] };
  const seasonFinding = {
    id: 'season_shift:r1',
    kind: 'season_shift',
    group: 'check',
    rule_ids: ['r1'],
    severity: 'warn',
    summary: { code: 'season_shift.switch_time', params: { rule: 'Pumpe', suggestion: 'season_shift:lampe', device: 'lampe' } },
    evidence: {},
    facts: [],
    apply: [],
  };
  const fix = { code: 'replace_time', rule_id: 'r1', ops: [], template: 'time_point', prefill: { device: 'lampe', at: '21:00' }, replace: true };
  const calls = [];
  component.openAssistantWith = async (...args) => { calls.push(args); };
  component.findings = [seasonFinding];
  component.findingOpen = seasonFinding.id;
  const before = JSON.stringify(component.document);
  await component.applyFix(fix, seasonFinding, false);
  assert.equal(calls.length, 1);
  const [templateId, prefill, origin] = calls[0];
  assert.equal(templateId, 'time_point');
  assert.deepEqual(prefill, { device: 'lampe', at: '21:00' });
  // Das Objekt entsteht im vm-Kontext der Seite, deshalb der Vergleich ueber JSON.
  assert.equal(JSON.stringify(origin), JSON.stringify({ suggestion: 'season_shift:lampe', kind: 'switch_time', replaceId: 'r1' }));
  assert.equal(JSON.stringify(component.document), before);
  assert.equal(component.findingOpen, null);
});

test('applyFix with replace keeps the popover open until the assistant is open', async () => {
  const { component } = createAutomationsPanel();
  component.document = { version: 1, settings: {}, rules: [{ id: 'r1', name: 'Pumpe', conditions: [], actions: [] }], scenarios: [] };
  const seasonFinding = { id: 'season_shift:r1', kind: 'season_shift', group: 'check', rule_ids: ['r1'], severity: 'warn',
    summary: { code: 'season_shift.switch_time', params: { suggestion: 'season_shift:lampe' } }, evidence: {}, facts: [], apply: [] };
  const fix = { code: 'replace_time', rule_id: 'r1', ops: [], template: 'time_point', prefill: {}, replace: true };
  let finish;
  component.openAssistantWith = () => new Promise((resolve) => { finish = resolve; });
  component.findings = [seasonFinding];
  component.findingOpen = seasonFinding.id;
  const pending = component.applyFix(fix, seasonFinding, false);
  assert.equal(component.findingOpen, 'season_shift:r1', 'popover stays open while the assistant opens');
  finish();
  await pending;
  assert.equal(component.findingOpen, null, 'popover closes once the assistant is open');
});

test('findingText builds the title and text keys from summary.code', () => {
  const { component, window } = createAutomationsPanel();
  window.I18n.t = (key, params) => `${key}|${params ? params.other : ''}`;
  const finding = { ...sampleFinding, kind: 'never_fired',
    summary: { code: 'check.seasonal_rest', params: { other: 'Heizstab' } } };
  const text = component.findingText(finding);
  assert.equal(text.title, 'automations.learn.check.seasonal_rest.title|Heizstab');
  assert.equal(text.text, 'automations.learn.check.seasonal_rest.text|Heizstab');
});

test('findingText shows the share of a reliability finding as a percentage', () => {
  const { component, window } = createAutomationsPanel();
  window.I18n.t = (key, params) => `${key}|${params ? params.share : ''}`;
  const finding = { ...sampleFinding, kind: 'no_effect',
    summary: { code: 'check.no_effect', params: { rule: 'R', device: 'D', failures: 9, share: 0.38 } } };
  assert.equal(component.findingText(finding).text, 'automations.learn.check.no_effect.text|38');
});

test('findingText words a sun switch time as after or before with the absolute minutes', () => {
  const { component, window } = createAutomationsPanel();
  const calls = [];
  window.I18n.t = (key, params) => {
    calls.push({ key, params });
    return key;
  };
  const sunFinding = (offset) => ({ ...sampleFinding, kind: 'switch_time',
    summary: { code: 'switch_time.sun_on', params: { device: 'Lampe', hits: 9, days: 10, event: 'sunset', offset_min: offset } } });
  const after = component.findingText(sunFinding(20));
  assert.equal(after.title, 'automations.learn.switch_time.sun_on.after.title');
  const afterCall = calls.find((call) => call.key === 'automations.learn.switch_time.sun_on.after.title');
  assert.equal(afterCall.params.minutes, 20);
  assert.equal(afterCall.params.event, 'automations.sun_event.sunset');
  assert.equal('offset_min' in afterCall.params, false);

  calls.length = 0;
  const before = component.findingText(sunFinding(-20));
  assert.equal(before.title, 'automations.learn.switch_time.sun_on.before.title');
  const beforeCall = calls.find((call) => call.key === 'automations.learn.switch_time.sun_on.before.title');
  assert.equal(beforeCall.params.minutes, 20);
});

test('applyFix writes only the draft, starts editing and never posts to the rules endpoint', () => {
  const { component, window } = createAutomationsPanel();
  component.document = { version: 1, settings: {}, rules: [
    { id: 'r1', name: 'Pumpe', conditions: [{ type: 'balance_threshold', threshold: 100, hysteresis: 0 }], actions: [] },
    { id: 'r2', name: 'Anderes', conditions: [], actions: [] },
  ] };
  component.findings = [sampleFinding];
  component.findingOpen = 'f-hyst';
  const started = [];
  component.startEditing = (rule) => started.push(rule.id);
  const posted = [];
  window.fetch = async (url, options) => { if (options && options.method === 'POST') posted.push(url); return { ok: true, json: async () => ({}) }; };
  component.applyFix(sampleFinding.apply[0]);
  assert.equal(component.document.rules[0].conditions[0].hysteresis, 15);
  assert.equal(component.document.rules[0].conditions[0].threshold, 100);
  assert.equal(component.document.rules[1].conditions.length, 0);
  assert.deepEqual(started, ['r1']);
  assert.equal(component.findingOpen, null);
  assert.equal(component.expanded.r1, true);
  assert.deepEqual(posted, []);
});

test('ignoreFinding posts with the CSRF header, removes the finding and arms the undo', async () => {
  const { component, window } = createAutomationsPanel();
  component.csrfToken = 'tok';
  component.findings = [sampleFinding];
  const sent = [];
  window.fetch = async (url, options) => { sent.push({ url, options }); return { ok: true, json: async () => ({}) }; };
  await component.ignoreFinding(sampleFinding);
  assert.equal(sent.length, 1);
  assert.equal(sent[0].url, '/api/v1/automations/findings/ignore');
  assert.equal(sent[0].options.method, 'POST');
  assert.equal(sent[0].options.headers['X-CSRF-Token'], 'tok');
  assert.deepEqual(JSON.parse(sent[0].options.body), { id: 'f-hyst', undo: false });
  assert.deepEqual(component.findings, []);
  assert.equal(component.undo.findingId, 'f-hyst');
});

test('undo of an ignored finding posts undo true and reloads the findings', async () => {
  const { component, window } = createAutomationsPanel();
  component.csrfToken = 'tok';
  component.findings = [];
  const sent = [];
  window.fetch = async (url, options) => {
    sent.push({ url, options });
    if (url.endsWith('/api/v1/automations/findings')) return { ok: true, json: async () => ({ findings: [sampleFinding] }) };
    return { ok: true, json: async () => ({}) };
  };
  component.undo = { label: 'x', findingId: 'f-hyst' };
  await component.undoInsert();
  assert.equal(component.undo, null);
  assert.equal(sent[0].url, '/api/v1/automations/findings/ignore');
  assert.deepEqual(JSON.parse(sent[0].options.body), { id: 'f-hyst', undo: true });
  assert.equal(sent[1].url, '/api/v1/automations/findings');
  assert.equal(component.findings.length, 1);
});

test('loadFindings keeps the old list when the fetch fails', async () => {
  const { component, window } = createAutomationsPanel();
  component.findings = [sampleFinding];
  window.fetch = async () => { throw new Error('offline'); };
  await component.loadFindings();
  assert.deepEqual(component.findings, [sampleFinding]);
});

test('placeFinding keeps the popover inside the viewport and below the mark', () => {
  const { component, window } = createAutomationsPanel();
  window.innerHeight = 800;
  component.findingOpen = 'f-hyst';
  component.placeFinding({ getBoundingClientRect: () => ({ left: 100, right: 130, top: 200, bottom: 230, width: 30 }) });
  assert.match(component.findingStyle, /left:16px;/);
  assert.match(component.findingStyle, /top:238px;/);
  assert.match(component.findingStyle, /width:360px;/);
});

test('applying a temperature limit suggestion adds the condition to the draft and saves nothing', () => {
  const { component, window } = createAutomationsPanel();
  const condition = { type: 'entity_value', topic: 'outstation/aussen', entity_id: 'aussen', value_template: '{{ value_json.t }}', comparison: 'below', value: 15 };
  component.document = { version: 1, settings: {}, rules: [
    { id: 'regel_pv', name: 'PV-Überschuss, WP an', conditions: [{ type: 'balance_threshold', field: 'grid_export', threshold: 1000 }], actions: [] },
  ] };
  const suggestion = { id: 'temp_limit:regel_pv', kind: 'temp_limit', device: 'Wärmepumpe', apply: [
    { code: 'add_condition', rule_id: 'regel_pv', ops: [{ path: ['conditions', 1], value: condition }] },
  ] };
  const started = [];
  component.startEditing = (rule) => started.push(rule.id);
  const posted = [];
  window.fetch = async (url, options) => { if (options && options.method === 'POST') posted.push(url); return { ok: true, json: async () => ({}) }; };
  component.applyFix(suggestion.apply[0]);
  assert.equal(component.document.rules[0].conditions.length, 2);
  assert.deepEqual(JSON.parse(JSON.stringify(component.document.rules[0].conditions[1])), condition);
  assert.deepEqual(started, ['regel_pv']);
  assert.deepEqual(posted, []);
});

test('applyFix with a finding marks the rule it wrote to with learned_from', () => {
  const { component } = createAutomationsPanel();
  component.document = { version: 1, settings: {}, rules: [
    { id: 'r1', name: 'Pumpe', conditions: [{ type: 'balance_threshold', threshold: 100, hysteresis: 0 }], actions: [] },
  ] };
  component.startEditing = () => {};
  component.applyFix({ code: 'shift_thresholds', rule_id: 'r1', ops: [{ path: ['conditions', 0, 'threshold'], value: 120 }] }, { id: 'f-hyst', kind: 'hysteresis' });
  assert.equal(component.document.rules[0].conditions[0].threshold, 120);
  assert.equal(component.document.rules[0].learned_from.suggestion, 'f-hyst');
  assert.equal(component.document.rules[0].learned_from.kind, 'hysteresis');
});

test('applyFix on an ops-based replace fix renews learned_from with the suggestion of the finding even without asSuggestion', () => {
  const { component } = createAutomationsPanel();
  component.document = { version: 1, settings: {}, rules: [
    { id: 'r1', name: 'Pumpe', conditions: [{ type: 'balance_threshold', threshold: 100, hysteresis: 0 }], actions: [], learned_from: { suggestion: 'threshold:old', kind: 'threshold', at: 1 } },
  ] };
  component.startEditing = () => {};
  const finding = {
    id: 'season_shift:r1',
    kind: 'season_shift',
    summary: { code: 'season_shift.threshold', params: { suggestion: 'threshold:plug.x:1' } },
  };
  component.applyFix({ code: 'shift_thresholds', rule_id: 'r1', ops: [{ path: ['conditions', 0, 'threshold'], value: 120 }], replace: true }, finding, false);
  const lf = component.document.rules[0].learned_from;
  assert.equal(component.document.rules[0].conditions[0].threshold, 120);
  assert.equal(lf.suggestion, 'threshold:plug.x:1');
  assert.equal(lf.kind, 'threshold');
  assert.ok(typeof lf.at === 'number' && lf.at > 1);
});

test('applyFix without a finding and applyFix with an unresolvable path write no learned_from', () => {
  const { component } = createAutomationsPanel();
  component.document = { version: 1, settings: {}, rules: [
    { id: 'r1', name: 'Pumpe', conditions: [{ type: 'balance_threshold', threshold: 100, hysteresis: 0 }], actions: [] },
  ] };
  component.startEditing = () => {};
  component.applyFix({ code: 'shift_thresholds', rule_id: 'r1', ops: [{ path: ['conditions', 0, 'threshold'], value: 120 }] });
  assert.equal(component.document.rules[0].conditions[0].threshold, 120);
  assert.equal('learned_from' in component.document.rules[0], false);
  component.applyFix({ code: 'shift_thresholds', rule_id: 'r1', ops: [{ path: ['conditions', 4, 'threshold'], value: 90 }] }, { id: 'f-hyst', kind: 'hysteresis' });
  assert.equal(component.document.rules[0].conditions[0].threshold, 120);
  assert.equal('learned_from' in component.document.rules[0], false);
});

test('applyFix with rules changes every listed rule in the draft', () => {
  const { component } = createAutomationsPanel();
  component.document = { version: 1, settings: {}, rules: [
    { id: 'r1', name: 'Pumpe', conditions: [{ type: 'balance_threshold', threshold: 100, hysteresis: 0 }], actions: [] },
    { id: 'r2', name: 'Heizstab', conditions: [{ type: 'balance_threshold', threshold: 300, hysteresis: 0 }], actions: [] },
  ] };
  const started = [];
  component.startEditing = (rule) => started.push(rule.id);
  component.applyFix({ code: 'shift_thresholds', rule_id: 'r1', ops: [], rules: [
    { rule_id: 'r1', ops: [{ path: ['conditions', 0, 'threshold'], value: 120 }] },
    { rule_id: 'r2', ops: [{ path: ['conditions', 0, 'threshold'], value: 320 }] },
  ] });
  assert.equal(component.document.rules[0].conditions[0].threshold, 120);
  assert.equal(component.document.rules[1].conditions[0].threshold, 320);
  assert.deepEqual(started, ['r1']);
  assert.equal(component.expanded.r1, true);
  assert.equal(component.expanded.r2, true);
});

test('applyFix with rules changes none when a path of the second rule does not resolve', () => {
  const { component } = createAutomationsPanel();
  component.document = { version: 1, settings: {}, rules: [
    { id: 'r1', name: 'Pumpe', conditions: [{ type: 'balance_threshold', threshold: 100, hysteresis: 0 }], actions: [] },
    { id: 'r2', name: 'Heizstab', conditions: [{ type: 'balance_threshold', threshold: 300, hysteresis: 0 }], actions: [] },
  ] };
  component.startEditing = () => {};
  component.applyFix({ code: 'shift_thresholds', rule_id: 'r1', ops: [], rules: [
    { rule_id: 'r1', ops: [{ path: ['conditions', 0, 'threshold'], value: 120 }] },
    { rule_id: 'r2', ops: [{ path: ['conditions', 4, 'threshold'], value: 320 }] },
  ] });
  assert.equal(component.document.rules[0].conditions[0].threshold, 100);
  assert.equal(component.document.rules[1].conditions[0].threshold, 300);
});

test('applyFix writes nothing and still opens the rule when a path element is missing', () => {
  const { component, window } = createAutomationsPanel();
  component.document = { version: 1, settings: {}, rules: [
    { id: 'r1', name: 'Pumpe', conditions: [{ type: 'balance_threshold', threshold: 100, hysteresis: 0 }], actions: [] },
  ] };
  const before = JSON.parse(JSON.stringify(component.document.rules));
  component.findings = [sampleFinding];
  component.findingOpen = 'f-hyst';
  const started = [];
  component.startEditing = (rule) => started.push(rule.id);
  window.fetch = async () => ({ ok: true, json: async () => ({}) });
  const missing = { rule_id: 'r1', ops: [{ path: ['conditions', 3, 'hysteresis'], value: 15 }] };
  assert.doesNotThrow(() => component.applyFix(missing));
  assert.deepEqual(component.document.rules, before);
  assert.deepEqual(started, ['r1']);
  assert.equal(component.expanded.r1, true);
  assert.equal(component.findingOpen, null);
});

test('applyFix does not half-apply when only one of two paths resolves', () => {
  const { component } = createAutomationsPanel();
  component.document = { version: 1, settings: {}, rules: [
    { id: 'r1', name: 'Pumpe', conditions: [{ type: 'balance_threshold', threshold: 100, hysteresis: 0 }], actions: [] },
  ] };
  component.startEditing = () => {};
  component.applyFix({ rule_id: 'r1', ops: [
    { path: ['conditions', 0, 'hysteresis'], value: 15 },
    { path: ['conditions', 5, 'threshold'], value: 90 },
  ] });
  assert.equal(component.document.rules[0].conditions[0].hysteresis, 0);
});

test('applyFix on a regulator finding writes the gain into the scenario draft and opens it', () => {
  const { component } = createAutomationsPanel();
  component.document = { version: 1, settings: {}, rules: [
    { id: 'r1', name: 'Pumpe', conditions: [{ type: 'balance_threshold', threshold: 100, hysteresis: 0 }], actions: [] },
  ], scenarios: [
    { id: 'reg', name: 'Regler', enabled: true, while: { mode: 'regulate', regulator: { gain: 0.8, deadband_w: 20 } } },
  ] };
  const started = [];
  component.startEditing = (rule) => started.push(rule.id);
  component.applyFix({ code: 'regulator', rule_id: 'reg', ops: [
    { path: ['while', 'regulator', 'gain'], value: 0.5 },
    { path: ['while', 'regulator', 'deadband_w'], value: 40 },
  ] });
  assert.equal(component.document.scenarios[0].while.regulator.gain, 0.5);
  assert.equal(component.document.scenarios[0].while.regulator.deadband_w, 40);
  assert.deepEqual(started, [], 'a scenario is opened in its own editor, not the rule editor');
  assert.equal(component.view, 'scenarios');
  assert.equal(component.scenarioEditing.reg, true);
  assert.equal(component.scenarioExpanded.reg, true);
});

test('applyFix with a rule and a scenario group writes both or none', () => {
  const { component } = createAutomationsPanel();
  component.document = { version: 1, settings: {}, rules: [
    { id: 'r1', name: 'Pumpe', conditions: [{ type: 'balance_threshold', threshold: 100, hysteresis: 0 }], actions: [] },
  ], scenarios: [
    { id: 'reg', name: 'Regler', enabled: true, while: { mode: 'regulate', regulator: { gain: 0.8 } } },
  ] };
  const started = [];
  component.startEditing = (rule) => started.push(rule.id);
  component.applyFix({ code: 'mixed', rule_id: 'r1', ops: [], rules: [
    { rule_id: 'r1', ops: [{ path: ['conditions', 0, 'threshold'], value: 120 }] },
    { rule_id: 'reg', ops: [{ path: ['while', 'regulator', 'gain'], value: 0.5 }] },
  ] });
  assert.equal(component.document.rules[0].conditions[0].threshold, 120);
  assert.equal(component.document.scenarios[0].while.regulator.gain, 0.5);
  assert.deepEqual(started, ['r1']);
  assert.equal(component.scenarioExpanded.reg, true);

  component.document.rules[0].conditions[0].threshold = 100;
  component.document.scenarios[0].while.regulator.gain = 0.8;
  component.applyFix({ code: 'mixed', rule_id: 'r1', ops: [], rules: [
    { rule_id: 'r1', ops: [{ path: ['conditions', 0, 'threshold'], value: 120 }] },
    { rule_id: 'reg', ops: [{ path: ['while', 'regulator', 'gain', 'x'], value: 0.5 }] },
  ] });
  assert.equal(component.document.rules[0].conditions[0].threshold, 100, 'the second group does not resolve, nothing is written');
  assert.equal(component.document.scenarios[0].while.regulator.gain, 0.8);
});

test('toggleFinding opens the popover and a second toggle closes it', () => {
  const { component } = createAutomationsPanel();
  component.findings = [sampleFinding];
  const mark = { getBoundingClientRect: () => ({ left: 100, right: 130, top: 200, bottom: 230, width: 30 }) };
  component.toggleFinding('r1', mark);
  assert.equal(component.findingOpen, 'f-hyst');
  assert.match(component.findingStyle, /top:238px;/);
  component.toggleFinding('r1', mark);
  assert.equal(component.findingOpen, null);
  assert.equal(component.findingStyle, '');
});

test('the popover actions are hidden without the automations right', () => {
  const template = fs.readFileSync(path.join(here, '..', 'internal', 'webui', 'templates', 'automations-finding.html'), 'utf8');
  // Ignorieren und die Loesungen haengen an einer Zeile: der Container traegt das Recht.
  assert.match(template, /class="auto-learn-pop-actions" x-show="canEditAutomations"/);
});

test('the popover leaves with a 160 ms scale and fade, and reduced motion keeps only the fade', () => {
  const template = fs.readFileSync(path.join(here, '..', 'internal', 'webui', 'templates', 'automations-finding.html'), 'utf8');
  assert.match(template, /class="auto-learn-pop" role="dialog"[^>]*x-transition:leave="auto-learn-pop-leave" x-transition:leave-end="auto-learn-pop-out"/);
  const css = fs.readFileSync(path.join(here, '..', 'internal', 'webui', 'static', 'css', 'automations.css'), 'utf8');
  assert.match(css, /\.auto-learn-pop-leave \{ transition: opacity 160ms var\(--ease-out\), transform 160ms var\(--ease-out\); \}/);
  assert.match(css, /\.auto-learn-pop-out \{ opacity: 0; transform: scale\(\.96\); \}/);
  // Der Einlauf endet ohne Fuellmodus, sonst hielte er den Endwert und der Austritt griffe nicht.
  assert.match(css, /animation: auto-learn-pop-in 160ms var\(--ease-out\) backwards;/);
  const reduced = css.slice(css.indexOf('@media (prefers-reduced-motion: reduce)', css.indexOf('.auto-learn-pop-out {')));
  assert.match(reduced, /\.auto-learn-pop-leave \{ transition: opacity 160ms ease; \}/);
  assert.match(reduced, /\.auto-learn-pop-out \{ transform: none; \}/);
});

test('the popover closes on a page scroll and on a resize', () => {
  const { component, window } = createAutomationsPanel();
  component.init();
  for (const type of ['scroll', 'resize']) {
    component.findingOpen = 'f-hyst';
    component.findingStyle = 'left:16px;top:238px;';
    window.dispatchEvent(new window.Event(type));
    assert.equal(component.findingOpen, null, type);
    assert.equal(component.findingStyle, '', type);
  }
});

test('load() calls loadFindings', async () => {
  const { component, window } = createAutomationsPanel();
  let calls = 0;
  component.loadFindings = async () => { calls += 1; };
  component.loadDeviceCatalog = async () => {};
  component.loadRuntimeState = () => {};
  component.scenarioTick = () => {};
  window.fetch = async () => ({ ok: true, json: async () => ({}) });
  await component.load();
  window.clearInterval(component._clockTimer);
  assert.equal(calls, 1);
});

test('a successful save() calls loadFindings', async () => {
  const { component, window } = createAutomationsPanel();
  const sent = {};
  savePanelWithFetch(component, window, sent);
  component.document = { version: 1, settings: { tick_interval_s: 10, settling_seconds: 60, balance_max_age_s: 30,
    publish_allowed_prefixes: [], publish_allowed_prefixes_auto: false }, rules: [] };
  component.pollRuntimeStatus = async () => {};
  let calls = 0;
  component.loadFindings = async () => { calls += 1; };
  await component.save();
  assert.ok(sent.body, 'save must send the document');
  assert.equal(calls, 1);
});

// Befunde fuer den ungespeicherten Entwurf: Vorschau nach dem Speichern-Stand,
// Vorschau-Befunde ersetzen die statischen, beobachtete bleiben gespuelt.
const draftDocument = (threshold) => ({ version: 1, settings: { tick_interval_s: 10 }, rules: [
  { id: 'r1', name: 'Pumpe', conditions: [{ type: 'balance_threshold', threshold, hysteresis: 0 }], actions: [] },
  { id: 'r2', name: 'Anderes', conditions: [], actions: [] },
] });

const draftDuplicate = { ...sampleFinding, id: 'd-dup', kind: 'duplicate', rule_ids: ['r1', 'r2'] };

test('a changed draft shows the preview duplicate through findingFor', async () => {
  const { component, window } = createAutomationsPanel();
  component.csrfToken = 'tok';
  component.document = draftDocument(120);
  component.savedDocument = draftDocument(100);
  window.fetch = async () => ({ ok: true, json: async () => ({ findings: [draftDuplicate] }) });
  await component.refreshDraftPreview();
  assert.deepEqual(component.draftFindings, [draftDuplicate]);
  assert.equal(component.findingFor('r2').id, 'd-dup');
});

test('an equal document drops the draft findings and shows the saved list again', async () => {
  const { component, window } = createAutomationsPanel();
  component.document = draftDocument(100);
  component.savedDocument = draftDocument(100);
  component.findings = [sampleFinding];
  component.draftFindings = [draftDuplicate];
  let calls = 0;
  window.fetch = async () => { calls += 1; return { ok: true, json: async () => ({ findings: [] }) }; };
  await component.refreshDraftPreview();
  assert.equal(component.draftFindings, null);
  assert.equal(calls, 0, 'an equal document must not call the preview');
  assert.equal(component.findingFor('r1').id, 'f-hyst');
});

test('the preview posts the document with the CSRF header', async () => {
  const { component, window } = createAutomationsPanel();
  component.csrfToken = 'tok';
  component.document = draftDocument(120);
  component.savedDocument = draftDocument(100);
  const sent = [];
  window.fetch = async (url, options) => { sent.push({ url, options }); return { ok: true, json: async () => ({ findings: [] }) }; };
  await component.refreshDraftPreview();
  assert.equal(sent.length, 1);
  assert.equal(sent[0].url, '/api/v1/automations/findings/preview');
  assert.equal(sent[0].options.method, 'POST');
  assert.equal(sent[0].options.headers['X-CSRF-Token'], 'tok');
  assert.deepEqual(JSON.parse(sent[0].options.body), { ...draftDocument(120), scenarios: [] });
});

test('a failing preview keeps the previous draft findings and shows no toast', async () => {
  const { component, window, stores } = createAutomationsPanel();
  component.document = draftDocument(120);
  component.savedDocument = draftDocument(100);
  component.draftFindings = [draftDuplicate];
  window.fetch = async () => { throw new Error('offline'); };
  await component.refreshDraftPreview();
  assert.deepEqual(component.draftFindings, [draftDuplicate]);
  assert.equal(stores.toasts.items.length, 0);
});

test('a stale preview response does not overwrite a newer one', async () => {
  const { component, window } = createAutomationsPanel();
  component.document = draftDocument(120);
  component.savedDocument = draftDocument(100);
  const answers = [];
  window.fetch = () => new Promise((resolve) => { answers.push(resolve); });
  const older = component.refreshDraftPreview();
  component.document = draftDocument(130);
  const newer = component.refreshDraftPreview();
  answers[1]({ ok: true, json: async () => ({ findings: [draftDuplicate] }) });
  await newer;
  answers[0]({ ok: true, json: async () => ({ findings: [] }) });
  await older;
  assert.deepEqual(component.draftFindings, [draftDuplicate]);
});

test('every non-static kind of the saved list stays while a draft preview exists', () => {
  const { component } = createAutomationsPanel();
  const frequent = { id: 'o-freq', kind: 'frequent', rule_ids: ['r1'], severity: 'info', summary: {}, apply: [] };
  const neverFired = { id: 'o-never', kind: 'never_fired', rule_ids: ['r2'], severity: 'info', summary: {}, apply: [] };
  const feedback = { id: 'o-feed', kind: 'feedback', rule_ids: ['r1', 'r2'], severity: 'warn', summary: {}, apply: [] };
  const competition = { id: 'o-comp', kind: 'competition', rule_ids: ['r2'], severity: 'warn', summary: {}, apply: [] };
  component.findings = [sampleFinding, frequent, neverFired, feedback, competition];
  component.draftFindings = [draftDuplicate];
  const ids = component.allFindings().map((finding) => finding.id).sort();
  assert.equal(ids.join(','), 'd-dup,o-comp,o-feed,o-freq,o-never');
  assert.equal(component.findingFor('r1').id, 'd-dup');
});

test('applyFix with its finding hides only that finding until the next load', async () => {
  const { component, window } = createAutomationsPanel();
  component.document = { version: 1, settings: {}, rules: [
    { id: 'r1', name: 'Pumpe', conditions: [{ type: 'balance_threshold', threshold: 100, hysteresis: 0 }], actions: [] },
    { id: 'r2', name: 'Anderes', conditions: [], actions: [] },
  ] };
  const other = { id: 'o-feed', kind: 'feedback', rule_ids: ['r2'], severity: 'warn', summary: {}, apply: [] };
  component.findings = [sampleFinding, other];
  component.startEditing = () => {};
  component.applyFix(sampleFinding.apply[0], sampleFinding);
  assert.deepEqual([...component.appliedFindingIds], ['f-hyst']);
  assert.deepEqual([...component.allFindings().map((finding) => finding.id)], ['o-feed']);
  component.draftFindings = [];
  assert.deepEqual([...component.allFindings().map((finding) => finding.id)], ['o-feed']);
  window.fetch = async () => ({ ok: true, json: async () => ({ findings: [sampleFinding, other] }) });
  component.refreshDraftPreview = async () => {};
  await component.loadFindings();
  assert.deepEqual([...component.appliedFindingIds], []);
});

test('applyFix keeps the finding visible when the rule changed and nothing was written', () => {
  const { component } = createAutomationsPanel();
  component.document = { version: 1, settings: {}, rules: [{ id: 'r1', name: 'Pumpe', conditions: [], actions: [] }] };
  component.findings = [sampleFinding];
  component.startEditing = () => {};
  component.applyFix(sampleFinding.apply[0], sampleFinding);
  assert.deepEqual([...component.appliedFindingIds], []);
  assert.equal(component.allFindings().length, 1);
});

test('ignoreFinding removes a draft finding from the draft list', async () => {
  const { component, window } = createAutomationsPanel();
  component.csrfToken = 'tok';
  component.findings = [];
  component.draftFindings = [draftDuplicate];
  window.fetch = async () => ({ ok: true, json: async () => ({}) });
  await component.ignoreFinding(draftDuplicate);
  assert.deepEqual(component.draftFindings, []);
});

// Fixture mit einem Schalter mit Zustandsthema, fuer die Vorlagen mit Vorbelegung.
const prefillDevices = [
  ...assistantDevices,
  {
    id: 'lampe', name: 'Lampe',
    entities: [{
      unique_id: 'lamp_switch', name: 'Schalter', command_topic: 'werkstatt/lamp/switch', state_topic: 'werkstatt/lamp/state',
      payload_on: 'ON', payload_off: 'OFF', has_value: true, value: 'OFF',
    }],
  },
];

function prefillPanel() {
  return assistantPanel(prefillDevices);
}

test('prefillToAnswers maps a time point to the action and the five minute window', () => {
  const { window } = createAutomationsPanel();
  const { prefillToAnswers } = window.__automationsPrefill;
  const answers = prefillToAnswers('time_point', { device: 'lamp_switch', on: false, time: '22:30', days: [0, 1, 2, 3, 4, 5, 6] });
  assert.deepEqual(JSON.parse(JSON.stringify(answers)), {
    device: 'lamp_switch', action: 'off', time: { from: '22:30', to: '22:35', days: [0, 1, 2, 3, 4, 5, 6] },
  });
  const wrapped = prefillToAnswers('time_point', { device: 'lamp_switch', on: true, time: '23:58', days: [5] });
  assert.equal(wrapped.action, 'on');
  assert.equal(wrapped.time.to, '00:03');
});

test('prefillToAnswers opens a sun suggestion with the sun anchor and the offset', () => {
  const { window } = createAutomationsPanel();
  const { prefillToAnswers } = window.__automationsPrefill;
  const sun = prefillToAnswers('time_point', {
    device: 'lamp_switch', on: true, anchor: 'sunset', offset_min: -20, days: [0, 1, 2, 3, 4, 5, 6],
  });
  assert.deepEqual(JSON.parse(JSON.stringify(sun)), {
    device: 'lamp_switch', action: 'on', anchor: 'sunset', offset_min: -20, time: { days: [0, 1, 2, 3, 4, 5, 6] },
  });
  assert.equal(prefillToAnswers('time_point', { device: 'lamp_switch', anchor: 'noon' }), null);
  assert.equal(prefillToAnswers('time_point', { device: 'lamp_switch', anchor: 'sunrise', offset_min: 2.5 }), null);
});

test('prefillToAnswers maps a surplus switch suggestion to device, start, source and a fixed runtime', () => {
  const { window } = createAutomationsPanel();
  const { prefillToAnswers } = window.__automationsPrefill;
  const answers = JSON.parse(JSON.stringify(prefillToAnswers('surplus_switch', {
    device: 'plug', on_w: 1720, source: 'reserve', min_run_s: 7200,
  })));
  assert.deepEqual(answers, { device: 'plug', on: 1700, source: 'reserve', runtime: 120, off: 'runtime' });
  const entity = JSON.parse(JSON.stringify(prefillToAnswers('surplus_switch', { entity: 'lamp_switch', device: 'lampe', on_w: 1000 })));
  assert.equal(entity.device, 'lamp_switch', 'the entity wins over the device id');
  assert.equal('runtime' in entity, false, 'without min_run_s the runtime step stays empty');
});

test('prefillToAnswers maps a surplus wallbox suggestion to its start step and drops the runtime', () => {
  const { window } = createAutomationsPanel();
  const { prefillToAnswers } = window.__automationsPrefill;
  const answers = JSON.parse(JSON.stringify(prefillToAnswers('surplus_wallbox', {
    device: 'wb', on_w: 2450, source: 'export', min_run_s: 3600,
  })));
  assert.deepEqual(answers, { device: 'wb', start: 2500, source: 'export' });
});

test('prefillToAnswers returns null for an invalid surplus power or source and leaves an invalid runtime empty', () => {
  const { window } = createAutomationsPanel();
  const { prefillToAnswers } = window.__automationsPrefill;
  assert.equal(prefillToAnswers('surplus_switch', { device: 'plug', on_w: '1500' }), null);
  assert.equal(prefillToAnswers('surplus_switch', { device: 'plug', on_w: -5 }), null);
  assert.equal(prefillToAnswers('surplus_switch', { device: 'plug', source: 'sonne' }), null);
  assert.equal(prefillToAnswers('surplus_wallbox', { device: 'wb', source: 'sonne' }), null);
  const tooShort = JSON.parse(JSON.stringify(prefillToAnswers('surplus_switch', { device: 'plug', min_run_s: 30 })));
  assert.equal('runtime' in tooShort, false, 'a run under 10 minutes leaves the runtime step empty');
  const tooLong = JSON.parse(JSON.stringify(prefillToAnswers('surplus_switch', { device: 'plug', min_run_s: 40000 })));
  assert.equal('runtime' in tooLong, false, 'a run over 600 minutes leaves the runtime step empty');
});

test('openAssistantWith resolves a surplus suggestion by device id to the switch entity', async () => {
  const { component } = await prefillPanel();
  await component.openAssistantWith('surplus_switch', { device: 'lampe', on_w: 1500, source: 'reserve', min_run_s: 600 });
  assert.equal(component.assistant.templateId, 'surplus_switch');
  assert.equal(component.assistant.answers.device, 'lamp_switch');
  assert.equal(component.assistant.answers.on, 1500);
  assert.equal(component.assistant.answers.source, 'reserve');
  assert.equal(component.assistant.answers.off, 'runtime');
  assert.equal(component.assistant.answers.runtime, 10);
});

test('prefillToAnswers maps a shift suggestion to device, start power and a five minute latest window', () => {
  const { window } = createAutomationsPanel();
  const { prefillToAnswers } = window.__automationsPrefill;
  const answers = JSON.parse(JSON.stringify(prefillToAnswers('shift_start', {
    device: 'lampe', entity: 'lamp_switch', on_w: 1480, latest: '20:00', min_run_s: 5400,
  })));
  assert.deepEqual(answers, {
    device: 'lampe', on_w: 1500, latest: { from: '20:00', to: '20:05', days: [0, 1, 2, 3, 4, 5, 6] },
  });
  const entityOnly = JSON.parse(JSON.stringify(prefillToAnswers('shift_start', { entity: 'lamp_switch', latest: '23:58' })));
  assert.equal(entityOnly.device, 'lamp_switch', 'without a device id the entity is used');
  assert.equal(entityOnly.latest.to, '00:03', 'the window wraps over midnight');
});

test('prefillToAnswers returns null for an invalid shift latest time or start power', () => {
  const { window } = createAutomationsPanel();
  const { prefillToAnswers } = window.__automationsPrefill;
  assert.equal(prefillToAnswers('shift_start', { device: 'lampe', latest: '7:00' }), null);
  assert.equal(prefillToAnswers('shift_start', { device: 'lampe', latest: 2000 }), null);
  assert.equal(prefillToAnswers('shift_start', { device: 'lampe', on_w: '1500' }), null);
  assert.equal(prefillToAnswers('shift_start', { device: 'lampe', on_w: -1 }), null);
});

test('openAssistantWith on a shift suggestion creates the scenario of the template', async () => {
  const { component } = await prefillPanel();
  const before = component.document.scenarios.length;
  await component.openAssistantWith('shift_start', { device: 'lampe', on_w: 1500, latest: '20:00' });
  assert.equal(component.assistant.templateId, 'shift_start');
  assert.equal(component.assistant.answers.device, 'lamp_switch');
  assert.equal(component.assistant.answers.latest.from, '20:00');
  component.assistantGoTo('summary');
  component.assistantCreate();
  assert.equal(component.document.scenarios.length, before + 1);
  assert.equal(component.document.scenarios[before].template, 'shift_start');
  assert.equal(component.assistant.open, false);
});

test('an assistant from a learned suggestion marks the created scenario with learned_from', async () => {
  const { component } = await prefillPanel();
  const before = component.document.scenarios.length;
  await component.openAssistantWith('shift_start', { device: 'lampe', on_w: 1500, latest: '20:00' }, { suggestion: 'load_shift:lampe', kind: 'load_shift' });
  component.assistantGoTo('summary');
  component.assistantCreate();
  const created = component.document.scenarios[before];
  assert.equal(created.learned_from.suggestion, 'load_shift:lampe');
  assert.equal(created.learned_from.kind, 'load_shift');
  assert.ok(Number.isInteger(created.learned_from.at) && created.learned_from.at > 0);
});

test('an unmappable prefill or an unknown template leaves no origin, so a template picked by hand gets no learned_from', async () => {
  const { component } = await prefillPanel();
  const origin = { suggestion: 'load_shift:lampe', kind: 'load_shift' };
  await component.openAssistantWith('shift_start', { device: 'lampe', latest: 2000 }, origin);
  assert.equal(component.assistant.origin, null);
  await component.openAssistantWith('no_such_template', { device: 'lampe', on_w: 1500, latest: '20:00' }, origin);
  assert.equal(component.assistant.origin, null);
  const before = component.document.scenarios.length;
  await component.openAssistantWith('shift_start', { device: 'lampe', on_w: 1500, latest: '20:00' });
  component.assistantGoTo('summary');
  component.assistantCreate();
  assert.equal('learned_from' in component.document.scenarios[before], false);
});

test('an assistant without a suggestion writes no learned_from', async () => {
  const { component } = await prefillPanel();
  const before = component.document.scenarios.length;
  await component.openAssistantWith('shift_start', { device: 'lampe', on_w: 1500, latest: '20:00' });
  component.assistantGoTo('summary');
  component.assistantCreate();
  assert.equal(component.document.scenarios.length, before + 1);
  assert.equal('learned_from' in component.document.scenarios[before], false);
});

test('replaceId keeps the count and the id of the replaced entry and takes the new conditions and a new stamp', async () => {
  const { component } = await prefillPanel();
  await component.openAssistantWith('shift_start', { device: 'lampe', on_w: 1500, latest: '20:00' }, { suggestion: 'load_shift:lampe', kind: 'load_shift' });
  component.assistantGoTo('summary');
  component.assistantCreate();
  const before = component.document.scenarios.length;
  const old = component.document.scenarios[before - 1];
  old.learned_from.at = 1;
  await component.openAssistantWith('shift_start', { device: 'lampe', on_w: 1500, latest: '21:00' }, { suggestion: 'season_shift:lampe', kind: 'season_shift', replaceId: old.id });
  component.assistantGoTo('summary');
  component.assistantCreate();
  assert.equal(component.document.scenarios.length, before);
  const replaced = component.document.scenarios[before - 1];
  assert.equal(replaced.id, old.id);
  assert.equal(replaced.learned_from.suggestion, 'season_shift:lampe');
  assert.notEqual(replaced.learned_from.at, 1);
  assert.match(JSON.stringify(replaced), /21:00/);
  assert.doesNotMatch(JSON.stringify(replaced), /20:00/);
});

// Die Demo-Spuelmaschine wie sie der Erkenner nennt: Geraete-Id spuelmaschine, Schalter spuelmaschine_steckdose.
const dishwasherDevices = [
  ...assistantDevices,
  {
    id: 'spuelmaschine', name: 'Dishwasher', entities: [
      { unique_id: 'spuelmaschine_steckdose', name: 'Socket', command_topic: 'plug/spuelmaschine/output/set', state_topic: 'plug/spuelmaschine/output', payload_on: 'ON', payload_off: 'OFF', has_value: true, value: 'OFF' },
      { unique_id: 'spuelmaschine_power', name: 'Power', state_topic: 'plug/spuelmaschine/status', template_supported: true, unit_of_measurement: 'W', has_value: true, value: '0' },
    ],
  },
];

// Die echten Apply-Eintraege der Demo (SeedDemo, Erkenner ShiftDetector und SurplusDetector).
const realShiftPrefill = { device: 'spuelmaschine', latest: '20:45', min_run_s: 3580, on_w: 500 };
const realSurplusPrefill = { device: 'spuelmaschine', min_run_s: 3600, on_w: 700, source: 'export' };

test('the real demo shift suggestion of the dishwasher maps to device, start power and latest window', () => {
  const { window } = createAutomationsPanel();
  const answers = JSON.parse(JSON.stringify(window.__automationsPrefill.prefillToAnswers('shift_start', realShiftPrefill)));
  assert.deepEqual(answers, {
    device: 'spuelmaschine', on_w: 500, latest: { from: '20:45', to: '20:50', days: [0, 1, 2, 3, 4, 5, 6] },
  });
});

test('the real demo shift suggestion opens the assistant on the dishwasher switch and creates the scenario', async () => {
  const { component } = await assistantPanel(dishwasherDevices);
  const before = component.document.scenarios.length;
  await component.openAssistantWith('shift_start', realShiftPrefill);
  assert.equal(component.assistant.templateId, 'shift_start');
  assert.equal(component.assistant.answers.device, 'spuelmaschine_steckdose', 'the device id resolves to the switch');
  assert.equal(component.assistant.answers.on_w, 500);
  assert.equal(component.assistant.answers.latest.from, '20:45');
  component.assistantGoTo('summary');
  component.assistantCreate();
  assert.equal(component.document.scenarios.length, before + 1);
  const created = component.document.scenarios[before];
  assert.equal(created.template, 'shift_start');
  assert.equal(created.on_start.actions[0].entity_id, 'spuelmaschine_steckdose');
  assert.equal(created.on_start.actions[0].payload, 'ON');
  assert.equal(created.when.conditions[2].end, '20:45');
});

test('the real demo surplus suggestion of the dishwasher opens the surplus switch with its values', async () => {
  const { component } = await assistantPanel(dishwasherDevices);
  await component.openAssistantWith('surplus_switch', realSurplusPrefill);
  assert.equal(component.assistant.templateId, 'surplus_switch');
  assert.equal(component.assistant.answers.device, 'spuelmaschine_steckdose');
  assert.equal(component.assistant.answers.on, 700);
  assert.equal(component.assistant.answers.source, 'export');
  assert.equal(component.assistant.answers.off, 'runtime');
  assert.equal(component.assistant.answers.runtime, 60);
});

test('prefillToAnswers maps a battery full suggestion to device and the nearest run time step', () => {
  const { window } = createAutomationsPanel();
  const { prefillToAnswers } = window.__automationsPrefill;
  const answers = JSON.parse(JSON.stringify(prefillToAnswers('after_battery_full', {
    device: 'lampe', entity: 'lamp_switch', min_run_s: 290,
  })));
  assert.deepEqual(answers, { device: 'lampe', min_run_s: 'standard' });
  const long = JSON.parse(JSON.stringify(prefillToAnswers('after_battery_full', { entity: 'lamp_switch', min_run_s: 600 })));
  assert.deepEqual(long, { device: 'lamp_switch', min_run_s: 'long' }, 'without a device id the entity is used');
  assert.equal(JSON.parse(JSON.stringify(prefillToAnswers('after_battery_full', { device: 'lampe', min_run_s: 40 }))).min_run_s, 'none');
});

test('prefillToAnswers returns null for an invalid battery full run time or device', () => {
  const { window } = createAutomationsPanel();
  const { prefillToAnswers } = window.__automationsPrefill;
  assert.equal(prefillToAnswers('after_battery_full', { device: 'lampe', min_run_s: '300' }), null);
  assert.equal(prefillToAnswers('after_battery_full', { device: 'lampe', min_run_s: -60 }), null);
  assert.equal(prefillToAnswers('after_battery_full', { device: 7 }), null);
});

test('openAssistantWith on a battery full suggestion creates a valid scenario', async () => {
  const { component } = await prefillPanel();
  const before = component.document.scenarios.length;
  await component.openAssistantWith('after_battery_full', { device: 'lampe', min_run_s: 180 });
  assert.equal(component.assistant.templateId, 'after_battery_full');
  assert.equal(component.assistant.answers.device, 'lamp_switch');
  assert.equal(component.assistant.answers.min_run_s, 'short');
  component.assistantGoTo('summary');
  component.assistantCreate();
  assert.equal(component.document.scenarios.length, before + 1);
  const created = component.document.scenarios[component.document.scenarios.length - 1];
  assert.equal(created.template, 'after_battery_full');
  assert.equal(created.min_run_s, 180);
  assert.equal(created.on_start.actions[0].payload, 'ON');
  assert.equal(component.assistant.open, false);
});

test('prefillToAnswers maps a runtime limit to minutes', () => {
  const { window } = createAutomationsPanel();
  const answers = window.__automationsPrefill.prefillToAnswers('runtime_off', { device: 'lamp_switch', minutes: 120 });
  assert.deepEqual(JSON.parse(JSON.stringify(answers)), { device: 'lamp_switch', minutes: 120 });
});

test('prefillToAnswers maps a following switch to on and off tiles', () => {
  const { window } = createAutomationsPanel();
  const answers = window.__automationsPrefill.prefillToAnswers('follow_switch', {
    source: 'lamp_switch', source_on: true, target: 'wb_switch', target_on: false,
  });
  assert.deepEqual(JSON.parse(JSON.stringify(answers)), {
    source: 'lamp_switch', source_on: 'on', target: 'wb_switch', target_on: 'off',
  });
});

test('prefillToAnswers returns null for unknown templates and malformed prefill', () => {
  const { window } = createAutomationsPanel();
  const { prefillToAnswers } = window.__automationsPrefill;
  assert.equal(prefillToAnswers('gibt_es_nicht', { device: 'x' }), null);
  assert.equal(prefillToAnswers('time_point', null), null);
  assert.equal(prefillToAnswers('time_point', 'text'), null);
  assert.equal(prefillToAnswers('time_point', { on: 'ja' }), null);
  assert.equal(prefillToAnswers('time_point', { time: '7:00' }), null);
  assert.equal(prefillToAnswers('time_point', { days: [7] }), null);
  assert.equal(prefillToAnswers('runtime_off', { minutes: 'viel' }), null);
  assert.equal(prefillToAnswers('follow_switch', { source_on: 'on' }), null);
});

test('openAssistantWith sets the time point answers and lands on the summary', async () => {
  const { component } = await prefillPanel();
  await component.openAssistantWith('time_point', { device: 'lamp_switch', on: false, time: '22:30', days: [0, 1, 2, 3, 4, 5, 6] });
  assert.equal(component.assistant.templateId, 'time_point');
  assert.equal(component.assistant.answers.device, 'lamp_switch');
  assert.equal(component.assistant.answers.action, 'off');
  assert.equal(component.assistant.answers.time.from, '22:30');
  assert.equal(component.assistant.answers.time.to, '22:35');
  assert.equal(component.assistantStep().id, 'summary');
});

test('openAssistantWith lands on the first incomplete step', async () => {
  const { component } = await prefillPanel();
  await component.openAssistantWith('time_point', { device: 'gibt_keinen_schalter' });
  assert.equal(component.assistant.templateId, 'time_point');
  assert.equal(component.assistant.answers.device, '', 'an unknown device is not taken over');
  assert.equal(component.assistantStep().id, 'device');

  await component.openAssistantWith('runtime_off', { device: 'lamp_switch', minutes: 5 });
  assert.equal(component.assistant.templateId, 'runtime_off');
  assert.equal(component.assistantStep().id, 'minutes', 'five minutes is below the step minimum');
});

test('openAssistantWith opens the gallery for unknown or malformed prefill without throwing', async () => {
  const { component } = await prefillPanel();
  await component.openAssistantWith('gibt_es_nicht', { device: 'lamp_switch' });
  assert.equal(component.assistant.open, true);
  assert.equal(component.assistant.templateId, '');

  await component.openAssistantWith('time_point', { on: 'ja', time: 'spaet' });
  assert.equal(component.assistant.open, true);
  assert.equal(component.assistant.templateId, '');

  await component.openAssistantWith('time_point', null);
  assert.equal(component.assistant.open, true);
  assert.equal(component.assistant.templateId, '');
});

test('prefillToAnswers takes the switch entity over the device for time points and runtimes', () => {
  const { window } = createAutomationsPanel();
  const { prefillToAnswers } = window.__automationsPrefill;
  const timed = prefillToAnswers('time_point', { device: 'lampe', entity: 'lamp_switch', on: true, time: '07:00', days: [5] });
  assert.equal(timed.device, 'lamp_switch');
  const runtime = prefillToAnswers('runtime_off', { device: 'lampe', entity: 'lamp_switch', minutes: 45 });
  assert.deepEqual(JSON.parse(JSON.stringify(runtime)), { device: 'lamp_switch', minutes: 45 });
  assert.equal(prefillToAnswers('time_point', { entity: 7 }), null, 'a malformed entity makes the prefill malformed');
});

test('prefillToAnswers takes the source and target entities for a following switch', () => {
  const { window } = createAutomationsPanel();
  const answers = window.__automationsPrefill.prefillToAnswers('follow_switch', {
    source: 'lampe', source_entity: 'lamp_switch', source_on: true, target: 'wb', target_entity: 'wb_switch', target_on: false,
  });
  assert.deepEqual(JSON.parse(JSON.stringify(answers)), {
    source: 'lamp_switch', source_on: 'on', target: 'wb_switch', target_on: 'off',
  });
});

test('openAssistantWith selects the switch entity and lands on the summary', async () => {
  const { component } = await prefillPanel();
  await component.openAssistantWith('time_point', {
    device: 'lampe', entity: 'lamp_switch', on: false, time: '22:30', days: [0, 1, 2, 3, 4, 5, 6],
  });
  assert.equal(component.assistant.templateId, 'time_point');
  assert.equal(component.assistant.answers.device, 'lamp_switch');
  assert.equal(component.assistantStep().id, 'summary');
});

test('openAssistantWith clears a switch entity that is not in the list', async () => {
  const { component } = await prefillPanel();
  await component.openAssistantWith('time_point', { device: 'lampe', entity: 'gibt_keinen_schalter', on: false });
  assert.equal(component.assistant.templateId, 'time_point');
  assert.equal(component.assistant.answers.device, '', 'an unknown entity is not taken over, not even via the device');
  assert.equal(component.assistantStep().id, 'device');
});

test('prefillToAnswers carries the learned key of a time point into the answers', () => {
  const { window } = createAutomationsPanel();
  const answers = window.__automationsPrefill.prefillToAnswers('time_point', {
    device: 'lamp_switch', on: true, time: '07:00', days: [0, 1, 2, 3, 4, 5, 6], learned: 'device/lamp/usual_on',
  });
  assert.equal(answers.learned, 'device/lamp/usual_on');
  assert.equal(answers.device, 'lamp_switch');
  assert.equal(answers.action, 'on');
  assert.equal(answers.source, undefined);
  assert.equal(window.__automationsPrefill.prefillToAnswers('time_point', { device: 'lamp_switch', learned: 7 }), null);
});

test('prefillToAnswers carries the learned runtime and its offset into the answers', () => {
  const { window } = createAutomationsPanel();
  const { prefillToAnswers } = window.__automationsPrefill;
  const answers = prefillToAnswers('runtime_off', {
    device: 'lamp_switch', minutes: 60, learned: 'device/lamp/usual_runtime_s', offset_s: 300,
  });
  assert.deepEqual(JSON.parse(JSON.stringify(answers)), {
    device: 'lamp_switch', minutes: 60, learned: 'device/lamp/usual_runtime_s', offset_s: 300,
  });
  assert.equal(prefillToAnswers('runtime_off', { device: 'lamp_switch', offset_s: 1.5 }), null);
  assert.equal(prefillToAnswers('runtime_off', { device: 'lamp_switch', learned: '' }), null);
});

test('prefillToAnswers maps the device of a quiet switch-off', () => {
  const { window } = createAutomationsPanel();
  const { prefillToAnswers } = window.__automationsPrefill;
  assert.deepEqual(JSON.parse(JSON.stringify(prefillToAnswers('quiet_off', { device: 'lamp_switch' }))), { device: 'lamp_switch' });
  assert.equal(prefillToAnswers('quiet_off', { device: 3 }), null);
});

test('prefillToAnswers opens a night off suggestion with its device and nothing else', () => {
  const { window } = createAutomationsPanel();
  const { prefillToAnswers } = window.__automationsPrefill;
  assert.deepEqual(JSON.parse(JSON.stringify(prefillToAnswers('night_off', { device: 'lamp_switch' }))), { device: 'lamp_switch' });
  assert.equal(prefillToAnswers('night_off', { device: 3 }), null);
});

// --- Lernwerte im Editor ----------------------------------------------------

const LEARNED_VALUES = [
  { key: 'site/day_start', kind: 'time', value: '23:30', n: 4, at: 1794000000 },
  { key: 'device/pump_1/usual_runtime_s', device: 'pump_1', kind: 'duration', value: 300, n: 4, at: 1794000000 },
];

function withLearned(component, values = LEARNED_VALUES) {
  component.learned = { enabled: true, values };
  return component;
}

test('switching a time field to learned sets a valid reference and back sets the fallback', () => {
  const { component } = createAutomationsPanel();
  withLearned(component);
  const condition = { type: 'time_window', start: '08:00', end: '18:00', weekdays: [] };
  assert.equal(component.switchToLearned(condition, 'start'), true);
  assert.deepEqual(JSON.parse(JSON.stringify(condition.start)),
    { learned: 'site/day_start', min: '22:30', max: '00:30', fallback: '23:30' });
  assert.equal(component.isLearnedRef(condition, 'start'), true);
  assert.deepEqual(JSON.parse(JSON.stringify(component.validateRuleBeforeSave({
    id: 'r1', name: 'R', conditions: [condition], actions: [{ type: 'notification', title: 'x' }],
  }))), []);
  component.switchToFixed(condition, 'start');
  assert.equal(condition.start, '23:30');
  assert.equal(component.isLearnedRef(condition, 'start'), false);
});

test('switching a duration to learned prefills the bounds and back sets a number', () => {
  const { component } = createAutomationsPanel();
  withLearned(component);
  const condition = { type: 'balance_threshold', field: 'grid_export', comparison: 'above', threshold: 800, hysteresis: 0, hold_seconds: 60 };
  assert.equal(component.switchToLearned(condition, 'hold_seconds'), true);
  assert.deepEqual(JSON.parse(JSON.stringify(condition.hold_seconds)),
    { learned: 'device/pump_1/usual_runtime_s', min: 180, max: 900, fallback: 300 });
  component.switchToFixed(condition, 'hold_seconds');
  assert.equal(condition.hold_seconds, 300);
});

test('saving a reference with min above max shows learned.min_max and does not save', async () => {
  const { component, window, stores } = createAutomationsPanel();
  withLearned(component);
  const condition = { type: 'balance_threshold', field: 'grid_export', comparison: 'above', threshold: 800, hysteresis: 0, hold_seconds: 0 };
  component.switchToLearned(condition, 'hold_seconds');
  condition.hold_seconds.min = 1000;
  component.document = { version: 1, settings: { publish_allowed_prefixes: ['x/'] }, rules: [{
    id: 'r1', name: 'R', enabled: true, conditions: [condition], actions: [{ type: 'notification', title: 'x' }],
  }] };
  const captured = saveCapturingBody(component, window);
  await component.save();
  assert.equal(captured.body, undefined);
  assert.match(stores.toasts.last('critical'), /Mindestwert darf nicht/);
});

test('without learned values no switch is offered and nothing changes', () => {
  const { component } = createAutomationsPanel();
  withLearned(component, []);
  const condition = { type: 'time_window', start: '08:00', end: '18:00', weekdays: [] };
  assert.equal(component.learnOffered(condition, 'start'), false);
  assert.equal(component.switchToLearned(condition, 'start'), false);
  assert.equal(condition.start, '08:00');
  // Ein Feld mit schon gesetztem Bezug zeigt den Schalter auch ohne Werte.
  const kept = { type: 'time_window', start: { learned: 'site/day_start', min: '22:30', max: '00:30', fallback: '23:30' }, end: '18:00' };
  assert.equal(component.learnOffered(kept, 'start'), true);
});

test('a learned value of another kind does not reach a field', () => {
  const { component } = createAutomationsPanel();
  withLearned(component);
  const condition = { type: 'balance_threshold', field: 'grid_export', comparison: 'above', threshold: 800, hysteresis: 0, hold_seconds: 0 };
  assert.deepEqual(JSON.parse(JSON.stringify(component.learnedChoices(condition, 'hold_seconds'))).map((v) => v.key),
    ['device/pump_1/usual_runtime_s']);
  assert.equal(component.learnedChoices(condition, 'threshold').length, 0);
  assert.equal(component.learnedChoices({ type: 'chain_value' }, 'hold_seconds').length, 0);
});

test('learned_state is offered as a condition type and gets the default reference fields', () => {
  const { component } = createAutomationsPanel();
  const rule = { id: 'r1', name: 'R', conditions: [], actions: [] };
  component.addCondition(rule, 'learned_state');
  // Eine halbe Stunde ruhig: mit 0 lehnt die Pruefung eine Regel mit Schalt-Aktion ab (hold_seconds >= 30).
  assert.deepEqual(JSON.parse(JSON.stringify(rule.conditions)), [
    { type: 'learned_state', learned: 'site/house_state', equals: 'quiet', fallback: 'active', max_age_s: 7200, hold_seconds: 1800 },
  ]);
});

test('learned_value is added with a half hour hold, so a publishing rule is not rejected', () => {
  const { component } = createAutomationsPanel();
  const rule = { id: 'r1', name: 'R', conditions: [], actions: [] };
  component.addCondition(rule, 'learned_value');
  assert.deepEqual(JSON.parse(JSON.stringify(rule.conditions)), [
    { type: 'learned_value', learned: 'site/pv_reserve_w', comparison: 'above', threshold: 1500, hysteresis: 100,
      fallback: 0, max_age_s: 1800, hold_seconds: 1800 },
  ]);
});

test('learned_value fields edit the condition and the picker keeps the current key', () => {
  const { component } = createAutomationsPanel();
  const condition = { type: 'learned_value', learned: 'site/pv_reserve_w', comparison: 'above', threshold: 1500,
    hysteresis: 100, fallback: 0, max_age_s: 1800, hold_seconds: 1800 };
  component.learned = { enabled: true, values: [
    { key: 'site/pv_reserve_w', kind: 'number', unit: 'W', value: 1200, n: 5, at: 1794000000 },
    { key: 'device/wb/cycle_wh', kind: 'number', unit: 'Wh', value: 900, n: 5, at: 1794000000 },
  ] };
  // Der gewaehlte Wert steht in der Auswahl, auch wenn er nicht im Endpunkt liegt.
  assert.deepEqual(component.learnedValueOptions(condition).map((option) => option.key),
    ['site/pv_reserve_w', 'device/wb/cycle_wh']);
  component.learned.values = [];
  condition.learned = 'site/gone';
  assert.deepEqual(component.learnedValueOptions(condition).map((option) => option.key), ['site/gone']);
  // Vergleich, Schwelle und Ersatzwert schreiben in die Bedingung.
  component.setComparison(condition, 'below');
  assert.equal(condition.comparison, 'below');
  component.stepValue(condition, 'max_age_s', 1, { min: 1, step: 60 });
  assert.equal(condition.max_age_s, 1860);
  component.stepValue(condition, 'fallback', 1, { step: 1 });
  assert.equal(condition.fallback, 1);
});

test('the learned_value block renders the fields the editor needs as one root', () => {
  const rows = fs.readFileSync(path.join(here, '..', 'internal', 'webui', 'templates', 'automations-rows.html'), 'utf8');
  const start = rows.indexOf(`<template x-if="condition.type === 'learned_value'">`);
  assert.ok(start > 0, 'learned_value block missing');
  const block = rows.slice(start, rows.indexOf(`<template x-if="condition.type === 'chain_finding'">`, start));
  for (const marker of [
    `learnedValueOptions(condition)`,
    `{{template "auto-comparison" "balance"}}`,
    `{{template "auto-learn" (dict "field" "threshold"`,
    `stepKey: 'hysteresis'`,
    `stepKey: 'fallback'`,
    `stepKey: 'max_age_s'`,
    `{{template "auto-learn" (dict "field" "hold_seconds"`,
  ]) {
    assert.ok(block.includes(marker), `learned_value block without ${marker}`);
  }
  // Ein Wurzelelement: genau ein oeffnendes auto-fields direkt nach dem x-if.
  assert.equal(block.match(/<div class="auto-fields">/g).length, 1);
});

test('learned_state editor shows the learned state, the fallback without data and a stale value', () => {
  const { component } = createAutomationsPanel();
  const condition = { type: 'learned_state', learned: 'site/house_state', equals: 'quiet', fallback: 'active', max_age_s: 7200, hold_seconds: 1800 };
  component.nowTick = 1794000000 * 1000;
  component.learned = { enabled: true, values: [] };
  const none = component.learnedStateNow(condition);
  assert.equal(none.tone, 'none');
  assert.match(none.text, /Noch nichts gelernt\. Bis dahin gilt: Haus ist aktiv\./);
  component.learned = { enabled: true, values: [{ key: 'site/house_state', kind: 'state', value: 'quiet', n: 14, at: 1794000000 - 600 }] };
  const now = component.learnedStateNow(condition);
  assert.equal(now.tone, 'met');
  assert.match(now.text, /Jetzt Haus ist ruhig\. Gelernt aus 14 Tagen/);
  component.learned = { enabled: true, values: [{ key: 'site/house_state', kind: 'state', value: 'quiet', n: 14, at: 1794000000 - 9000 }] };
  const stale = component.learnedStateNow(condition);
  assert.equal(stale.tone, 'stale');
  assert.match(stale.text, /Es gilt: Haus ist aktiv\./);
});

test('learned bounds of a runtime are edited in minutes and stored in seconds', () => {
  const { component } = createAutomationsPanel();
  const condition = { type: 'balance_threshold', field: 'grid_export', comparison: 'above', threshold: 800, hysteresis: 0,
    hold_seconds: { learned: 'device/x/usual_runtime_s', min: 600, max: 3600, fallback: 1800 } };
  const target = component.learnedStepTarget(condition, 'hold_seconds');
  assert.equal(target.min, 10);
  assert.equal(target.offset, 0);
  target.max = 90;
  target.offset = 5;
  assert.equal(condition.hold_seconds.max, 5400);
  assert.equal(condition.hold_seconds.offset, 300);
  target.offset = 0;
  assert.equal('offset' in condition.hold_seconds, false);
  target.fallback = '';
  assert.equal(condition.hold_seconds.fallback, null);
  assert.equal(Object.keys(component.learnedStepTarget({ type: 'balance_threshold', hold_seconds: 30 }, 'hold_seconds')).length, 0);
});

test('leaving the stale comparison keeps a learned reference in the value', () => {
  const { component } = createAutomationsPanel();
  withLearned(component);
  const ref = { learned: 'device/pump_1/usual_runtime_s', min: 100, max: 900, fallback: 300 };
  const condition = { type: 'entity_value', entity_id: 'e', topic: 't', comparison: 'below', value: ref, hold_seconds: 0 };
  component.setComparison(condition, 'stale');
  component.setComparison(condition, 'below');
  assert.deepEqual(JSON.parse(JSON.stringify(condition.value)), ref);
  // Ohne Lernwert gilt weiter der Standard fuer den Vergleichswert.
  const plain = { type: 'entity_value', topic: 't', comparison: 'stale', max_age_s: 900, hold_seconds: 0 };
  component.setComparison(plain, 'below');
  assert.equal(plain.value, 20);
});

test('a cleared learned bound blocks saving with the missing message', async () => {
  const { component, window, stores } = createAutomationsPanel();
  withLearned(component);
  const condition = { type: 'time_window', start: { learned: 'site/day_start', min: '22:30', max: '00:30', fallback: '23:30' }, end: '18:00', weekdays: [] };
  component.setLearnedBound(condition, 'start', 'min', '');
  component.document = { version: 1, settings: { publish_allowed_prefixes: ['x/'] }, rules: [{
    id: 'r1', name: 'R', enabled: true, conditions: [condition], actions: [{ type: 'notification', title: 'x' }],
  }] };
  const captured = saveCapturingBody(component, window);
  await component.save();
  assert.equal(captured.body, undefined);
  assert.match(stores.toasts.last('critical'), /Bitte einen Lernwert/);
});

test('the learned accessors do not throw for a condition without the field keys', () => {
  const { component } = createAutomationsPanel();
  withLearned(component, []);
  const condition = { type: 'entity_value', topic: 't', comparison: 'equals', text: 'ON' };
  assert.equal(component.learnOffered(condition, 'value'), false);
  assert.equal(component.learnedBound(condition, 'value', 'min'), '');
  assert.equal(component.learnedOptions(condition, 'hold_seconds').length, 0);
  assert.equal(typeof component.learnedCurrent(condition, 'hold_seconds'), 'string');
  // Ohne Listen im Zustand bleibt die Pruefung stumm statt zu werfen.
  component.learned = { enabled: false, values: null };
  assert.equal(component.learnedChoices(condition, 'hold_seconds').length, 0);
  assert.deepEqual([...component.validateRuleBeforeSave({ id: 'r1', name: 'R', conditions: [condition], actions: [{ type: 'notification', title: 'x' }] })], []);
});

test('a reference hold is checked against its minimum for publish rules', () => {
  const { component } = createAutomationsPanel();
  const publish = { type: 'publish', topic: 'werkstatt/x/set', retain: false, payload_source: 'constant', payload: '1' };
  component.document.settings.publish_min_interval_s = 60;
  const holdRef = (min) => ({ learned: 'device/pump_1/usual_runtime_s', min, max: 900, fallback: 300 });
  const rule = (min) => ({
    id: 'r1', name: 'A', enabled: true, cooldown_seconds: 60,
    conditions: [{ type: 'balance_threshold', field: 'grid_export', comparison: 'above', threshold: 800, hysteresis: 0, hold_seconds: holdRef(min) }],
    actions: [publish],
  });
  assert.equal(component.validateRuleBeforeSave(rule(120)).length, 0);
  assert.equal(component.validateRuleBeforeSave(rule(30)).length, 1);
});

// Der Editor rendert das Bezugs-Formular nur bei einem Bezug; sonst wuerde die Auswahl ohne Feld lesen.
test('the learned picker reads an absent field null safe and writes only into a reference', () => {
  const rows = fs.readFileSync(path.join(here, '..', 'internal', 'webui', 'templates', 'automations-rows.html'), 'utf8');
  const start = rows.indexOf('{{define "auto-learn"}}');
  const body = rows.slice(start, rows.indexOf('{{end}}\n', rows.indexOf('<p class="auto-lv-help">', start)));
  assert.equal(body.includes(`x-model="condition['{{.field}}'].learned"`), false, 'no x-model on a field that may be absent');
  assert.ok(body.includes(`x-bind:value="(condition['{{.field}}'] || {}).learned"`), 'picker reads null safe');
  assert.ok(body.includes(`isLearnedRef(condition, '{{.field}}') && (condition['{{.field}}'].learned = $event.target.value)`), 'picker writes only into a reference');
});

test('applyFix appends an add_condition even when its index is stale', () => {
  const { component } = createAutomationsPanel();
  const existing = { type: 'balance_threshold', threshold: 100, hysteresis: 0 };
  const extra = { type: 'time_window', start: '06:00', end: '08:00' };
  const added = { type: 'balance_threshold', threshold: 300, hysteresis: 0 };
  component.document = { version: 1, settings: {}, rules: [
    { id: 'r1', name: 'Pumpe', conditions: [existing, extra], actions: [] },
  ] };
  component.startEditing = () => {};
  // The finding was made when the rule had one condition, so its index is 1.
  component.applyFix({ rule_id: 'r1', code: 'add_condition', ops: [{ path: ['conditions', 1], value: added }] });
  const conditions = JSON.parse(JSON.stringify(component.document.rules[0].conditions));
  assert.deepEqual(conditions, [existing, extra, added]);
});

test('night_off and quiet_off prefer the entity of the prefill over the device', () => {
  const { window } = createAutomationsPanel();
  const { prefillToAnswers } = window.__automationsPrefill;
  for (const id of ['night_off', 'quiet_off']) {
    assert.deepEqual({ ...prefillToAnswers(id, { device: 'pump', entity: 'pump_switch' }) }, { device: 'pump_switch' });
    assert.deepEqual({ ...prefillToAnswers(id, { device: 'pump' }) }, { device: 'pump' });
    assert.equal(prefillToAnswers(id, { entity: 5 }), null);
  }
});

test('the location request opens the location settings on load and on the event', async () => {
  const { component, window } = createAutomationsPanel();
  window.fetch = async (url) => {
    if (url.endsWith('/api/v1/configurations/automation_rules')) {
      return { ok: true, json: async () => ({ version: 1, settings: {}, rules: [] }) };
    }
    if (url.endsWith('/api/v1/devices')) return { ok: true, json: async () => [] };
    if (url.endsWith('/api/v1/auth/session')) return { ok: true, json: async () => ({ csrf_token: 'tok', automations: true }) };
    throw new Error(`unexpected fetch ${url}`);
  };
  window.__automationLocationRequest__ = true;
  await component.load();
  assert.equal(component.settingsOpen, true);
  assert.equal(window.__automationLocationRequest__, null);
  component.settingsOpen = false;
  window.__automationLocationRequest__ = true;
  window.dispatchEvent(new window.CustomEvent('automation-open-location'));
  assert.equal(component.settingsOpen, true);
  assert.equal(window.__automationLocationRequest__, null);
  window.close();
});

// --- Alle Aenderungen verwerfen ---

test('toDisplayDocument fills settings defaults, empties auto prefixes and copies deeply', () => {
  const { component } = createAutomationsPanel();
  const stored = { version: 1, rules: [{ id: 'r1' }],
    settings: { publish_allowed_prefixes: ['a/set'], publish_allowed_prefixes_auto: true } };
  const shown = component.toDisplayDocument(stored);
  assert.deepEqual(JSON.parse(JSON.stringify(shown.settings.publish_allowed_prefixes)), []);
  assert.deepEqual(JSON.parse(JSON.stringify(shown.scenarios)), []);
  assert.ok('history_limit' in shown.settings);
  shown.rules[0].id = 'changed';
  assert.equal(stored.rules[0].id, 'r1');
  assert.deepEqual(stored.settings.publish_allowed_prefixes, ['a/set']);
});

test('saveOperate leaves no unsaved change behind when prefixes are auto-filled', async () => {
  const { component, window } = createAutomationsPanel();
  const stored = { version: 1, scenarios: [], rules: [{ id: 'r1', enabled: true }],
    settings: { publish_allowed_prefixes: ['a/set'], publish_allowed_prefixes_auto: true } };
  component.storedDocument = JSON.parse(JSON.stringify(stored));
  component.document = component.toDisplayDocument(stored);
  component.savedDocument = component.toDisplayDocument(stored);
  component.document.rules[0].enabled = false;
  component.pollRuntimeStatus = async () => {};
  component.loadFindings = async () => {};
  window.fetch = async () => ({ ok: true, json: async () => ({}) });
  await component.saveOperate();
  assert.equal(component.unsavedCount(), 0);
  assert.deepEqual(JSON.parse(JSON.stringify(component.savedDocument.settings.publish_allowed_prefixes)), []);
});

function discardHarness() {
  const harness = createAutomationsPanel();
  const { component } = harness;
  component.sessionRoles = ['automations'];
  component.document = component.toDisplayDocument({ version: 1, settings: {}, scenarios: [{ id: 's1', name: 'S' }],
    rules: [{ id: 'r1', name: 'A', enabled: true }, { id: 'r2', name: 'B', enabled: true }] });
  component.savedDocument = JSON.parse(JSON.stringify(component.document));
  harness.findingsLoads = 0;
  component.loadFindings = async () => { harness.findingsLoads += 1; };
  harness.focused = 0;
  component.$refs = { undoButton: { focus: () => { harness.focused += 1; } } };
  return harness;
}

test('discardAll brings back added, removed, reordered and toggled entries and settings', () => {
  const { component } = discardHarness();
  component.document.rules.reverse();
  component.document.rules[0].enabled = false;
  component.document.rules.push({ id: 'r3', name: 'C' });
  component.document.scenarios = [];
  component.document.settings.tick_interval_s = 99;
  component.discardAll();
  assert.equal(component.unsavedCount(), 0);
  assert.deepEqual(JSON.parse(JSON.stringify(component.document.rules.map((rule) => rule.id))), ['r1', 'r2']);
  component.document.rules[0].name = 'later';
  assert.equal(component.savedDocument.rules[0].name, 'A');
});

test('discardAll resets editors and draft state but keeps expansion of entries that still exist', () => {
  const harness = discardHarness();
  const { component } = harness;
  component.document.rules.push({ id: 'r3', name: 'C' });
  component.expanded = { r1: true, r3: true };
  component.editing = { r1: true, r3: true };
  component.editSnapshot = { r1: {} };
  component.scenarioEditing = { s1: true };
  component.newIds = { r3: true };
  component.appliedFindingIds = ['f1'];
  component.draftFindings = [];
  component.discardAll();
  assert.deepEqual({ ...component.expanded }, { r1: true });
  assert.deepEqual({ ...component.editing }, {});
  assert.deepEqual({ ...component.editSnapshot }, {});
  assert.deepEqual({ ...component.scenarioEditing }, {});
  assert.deepEqual({ ...component.newIds }, {});
  assert.deepEqual([...component.appliedFindingIds], []);
  assert.equal(component.draftFindings, null);
  assert.equal(harness.findingsLoads, 1);
  assert.equal(harness.focused, 1);
  assert.equal(component.undo.label, 'Änderungen verworfen');
});

test('discardAll does nothing while saving, without changes or without a role', () => {
  const { component } = discardHarness();
  component.document.rules.pop();
  component.saving = true;
  component.discardAll();
  assert.equal(component.document.rules.length, 1);
  component.saving = false;
  component.sessionRoles = ['view_automations'];
  component.discardAll();
  assert.equal(component.document.rules.length, 1);
  assert.equal(component.undo, null);
});

test('undo after discardAll restores the draft and hides adopted findings again', () => {
  const { component } = discardHarness();
  component.document.rules.push({ id: 'r3', name: 'C' });
  component.newIds = { r3: true };
  component.appliedFindingIds = ['f1'];
  component.discardAll();
  component.findings = [{ id: 'f1' }, { id: 'f2' }];
  component.undoInsert();
  assert.deepEqual(JSON.parse(JSON.stringify(component.document.rules.map((rule) => rule.id))), ['r1', 'r2', 'r3']);
  assert.deepEqual({ ...component.newIds }, { r3: true });
  assert.deepEqual([...component.appliedFindingIds], ['f1']);
  assert.deepEqual(JSON.parse(JSON.stringify(component.findings.map((finding) => finding.id))), ['f2']);
  assert.equal(component.undo, null);
});

test('saveOperate drops the undo of a discard', async () => {
  const { component, window } = createAutomationsPanel();
  component.storedDocument = { version: 1, scenarios: [], rules: [{ id: 'r1', enabled: true }], settings: {} };
  component.document = component.toDisplayDocument(component.storedDocument);
  component.savedDocument = component.toDisplayDocument(component.storedDocument);
  component.pollRuntimeStatus = async () => {};
  component.loadFindings = async () => {};
  window.fetch = async () => ({ ok: true, json: async () => ({}) });
  component.undo = { label: 'x', discarded: {} };
  await component.saveOperate();
  assert.equal(component.undo, null);
});

// --- Weiterleitung an Home Assistant ----------------------------------------

test('forwardsToHA is on unless the action sets forward_ha to false', () => {
  const { component } = createAutomationsPanel();
  assert.equal(component.forwardsToHA({}), true);
  assert.equal(component.forwardsToHA({ forward_ha: false }), false);
});

test('setForwardToHA removes the flag when on and stores false when off', () => {
  const { component } = createAutomationsPanel();
  const action = { type: 'notify' };
  component.setForwardToHA(action, false);
  assert.equal(action.forward_ha, false);
  component.setForwardToHA(action, true);
  assert.equal('forward_ha' in action, false);
});

test('a loaded document without the HA settings gets the defaults', () => {
  const { component } = createAutomationsPanel();
  const shown = component.toDisplayDocument({ version: 1, rules: [], settings: {} });
  assert.equal(shown.settings.ha_forward_enabled, true);
  assert.equal(shown.settings.ha_forward_min_severity, 'warning');
});

test('a loaded document with ha_forward_enabled false still shows false', () => {
  const { component } = createAutomationsPanel();
  const shown = component.toDisplayDocument({ version: 1, rules: [], settings: { ha_forward_enabled: false } });
  assert.equal(shown.settings.ha_forward_enabled, false);
});
