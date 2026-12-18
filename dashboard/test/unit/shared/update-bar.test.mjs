// The update bar under the masthead (update-bar.js): update available,
// running, dashboard restarting, finished, failed. updateBarView() is the pure
// state function; updateBar() polls and acknowledges. Same vm + jsdom
// technique as the other page tests.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';
import { JSDOM } from 'jsdom';
import { installI18n } from '../../helpers/i18n.mjs';
import { jsPath, webuiPath } from '../../helpers/paths.mjs';

const source = fs.readFileSync(jsPath('update-bar.js'), 'utf8');
const featuresSource = fs.readFileSync(jsPath('features.js'), 'utf8');

function load({ fetchImpl, storage = {}, features = 'update_check,update_install' } = {}) {
  const dom = new JSDOM('<!doctype html><html><body></body></html>', { runScripts: 'outside-only', url: 'http://localhost/' });
  dom.window.document.body.dataset.features = features;
  vm.runInContext(featuresSource, dom.getInternalVMContext());
  installI18n(dom.window);
  const factories = {};
  // magic: i18n.js registers $t on alpine:init, which this loader dispatches.
  dom.window.Alpine = { data: (name, fn) => { factories[name] = fn; }, magic: () => {} };
  dom.window.fetch = fetchImpl || (async () => ({ ok: true, status: 200, json: async () => ({}) }));
  for (const [k, v] of Object.entries(storage)) dom.window.localStorage.setItem(k, v);
  const timers = [];
  dom.window.setTimeout = (fn, ms) => { timers.push({ fn, ms }); return timers.length; };
  dom.window.clearTimeout = () => {};
  vm.runInContext(source, dom.getInternalVMContext());
  dom.window.document.dispatchEvent(new dom.window.Event('alpine:init'));
  return { factories, window: dom.window, timers };
}

const NOW = Date.parse('2026-10-10T12:00:00Z');
const view = (input) => load().window.updateBarView({ now: NOW, acknowledged: '', restarting: false, canInstallDirect: false, canOpenInstaller: false, status: null, progress: { state: 'idle' }, ...input });

test('idle without an available update is hidden', () => {
  assert.equal(view({}).kind, 'hidden');
});

test('available update with install right offers install and GitHub', () => {
  const v = view({ status: { available: true, latest: 'v0.9.1', current: 'v0.9.0', notes_url: 'https://x' }, canInstallDirect: true });
  assert.equal(v.kind, 'available');
  assert.equal(v.canInstallDirect, true);
  assert.equal(v.notesUrl, 'https://x');
});

test('available update with install_updates alone shows the install button but no installer link', () => {
  const v = view({ status: { available: true, latest: 'v0.9.1', current: 'v0.9.0' }, canInstallDirect: true });
  assert.equal(v.canInstallDirect, true);
  assert.equal(v.canOpenInstaller, false);
  assert.match(v.detail, /Installiert ist v0\.9\.0/);
});

test('installer link needs update_settings and not install_updates', () => {
  const v = view({ status: { available: true, latest: 'v0.9.1', current: 'v0.9.0' }, canOpenInstaller: true });
  assert.equal(v.canOpenInstaller, true);
  assert.equal(v.canInstallDirect, false);
  assert.match(v.detail, /Installiert ist v0\.9\.0/);
});

test('available update without install right shows the login hint', () => {
  const v = view({ status: { available: true, latest: 'v0.9.1', current: 'v0.9.0' } });
  assert.equal(v.kind, 'available');
  assert.match(v.detail, /Logge dich als Admin ein/);
});

test('preparing shows the download title and counts as busy for polling', async () => {
  const v = view({ progress: { state: 'preparing', version: 'v0.9.1' } });
  assert.equal(v.kind, 'preparing');
  assert.equal(v.title, 'Update auf v0.9.1 wird heruntergeladen');
  assert.equal(v.percent, 0);
  const { factories, timers } = load({
    fetchImpl: async (url) => ({ ok: true, status: 200, json: async () => (url.endsWith('/progress') ? { state: 'preparing', version: 'v0.9.1' } : {}) }),
  });
  const bar = factories.updateBar();
  await bar.poll();
  assert.equal(timers.at(-1).ms, 2000);
});

test('install posts without body and switches to preparing', async () => {
  const calls = [];
  const toasts = [];
  let progress = { state: 'idle' };
  let installingDuringCall = null;
  let bar = null;
  const { factories } = load({
    fetchImpl: async (url, options = {}) => {
      calls.push({ url, options });
      if (url.endsWith('/api/v1/updates/install')) {
        installingDuringCall = bar.installing;
        return { ok: true, status: 202, json: async () => ({ version: 'v0.9.1' }) };
      }
      if (url.endsWith('/api/v1/updates/progress')) return { ok: true, status: 200, json: async () => progress };
      return { ok: true, status: 200, json: async () => ({}) };
    },
  });
  bar = factories.updateBar();
  bar.csrfToken = 'tok';
  bar.$store = { toasts: { push: (message, level) => toasts.push({ message, level }) }, modal: { confirm: async () => true } };
  progress = { state: 'preparing', version: 'v0.9.1' };
  await bar.installOffered();
  const post = calls.find((c) => c.options.method === 'POST');
  assert.equal(post.url, '/api/v1/updates/install');
  assert.equal(post.options.body, undefined);
  assert.equal(post.options.headers['X-CSRF-Token'], 'tok');
  assert.equal(installingDuringCall, true, 'the button is disabled while the call runs');
  assert.equal(bar.installing, false);
  assert.equal(bar.progress.state, 'preparing');
  assert.equal(bar.view.kind, 'preparing');
  assert.deepEqual(toasts, []);
});

test('a refused install shows the server message as a critical toast and keeps the bar', async () => {
  const { factories, window } = load({
    fetchImpl: async () => ({ ok: false, status: 409, json: async () => ({ code: 'update_in_progress', message_key: 'error.update_in_progress' }) }),
  });
  const bar = factories.updateBar();
  const toasts = [];
  bar.$store = { toasts: { push: (message, level) => toasts.push({ message, level }) }, modal: { confirm: async () => true } };
  await bar.installOffered();
  assert.deepEqual(toasts, [{ message: window.I18n.t('error.update_in_progress'), level: 'critical' }]);
  assert.equal(bar.installing, false);
  assert.equal(bar.view.kind, 'hidden');
});

test('install asks first and posts nothing when the dialog is declined', async () => {
  const calls = [];
  const { factories, window } = load({ fetchImpl: async (url, options = {}) => { calls.push({ url, options }); return { ok: true, status: 200, json: async () => ({}) }; } });
  const bar = factories.updateBar();
  bar.status = { available: true, latest: 'v0.9.1', current: 'v0.9.0' };
  bar.canInstallDirect = true;
  const asked = [];
  bar.$store = { toasts: { push: () => {} }, modal: { confirm: async (options) => { asked.push(options); return false; } } };
  await bar.installOffered();
  assert.equal(asked.length, 1);
  assert.equal(asked[0].title, window.I18n.t('update_bar.confirm.title', { version: 'v0.9.1' }));
  assert.equal(asked[0].confirmLabel, window.I18n.t('update_bar.install'));
  assert.equal(calls.filter((c) => c.options.method === 'POST').length, 0);
  assert.equal(bar.installing, false);
});

test('the available view carries the offered version for the dialog', () => {
  assert.equal(view({ status: { available: true, latest: 'v0.9.1', current: 'v0.9.0' }, canInstallDirect: true }).version, 'v0.9.1');
});

test('running shows step counter, title and fraction', () => {
  const v = view({ progress: { state: 'running', version: 'v0.9.1', total: 8, done: 3, step: { id: '60', title: 'Dashboard und MQTT-Brücke' } } });
  assert.equal(v.kind, 'running');
  assert.equal(v.detail, 'Schritt 4 von 8 · Dashboard und MQTT-Brücke');
  assert.equal(v.percent, 37.5);
});

test('running without a step title still counts', () => {
  const v = view({ progress: { state: 'running', version: 'v0.9.1', total: 2, done: 0, step: { id: '10', title: '' } } });
  assert.equal(v.detail, 'Schritt 1 von 2');
});

test('restarting after a failed poll while running', () => {
  const v = view({ restarting: true, lastProgress: { state: 'running', version: 'v0.9.1', total: 4, done: 2 } });
  assert.equal(v.kind, 'restarting');
  assert.match(v.detail, /startet neu/);
  assert.equal(v.percent, 50);
});

test('ok is shown until acknowledged and hides an available update for the same version', () => {
  const progress = { state: 'ok', version: 'v0.9.1', run_id: 'r1', total: 4, done: 4, finished_at: '2026-10-10T11:00:00Z' };
  const status = { available: true, latest: 'v0.9.1', current: 'v0.9.0' };
  assert.equal(view({ progress, status }).kind, 'ok');
  assert.equal(view({ progress, status, acknowledged: 'r1' }).kind, 'hidden');
});

test('ok older than seven days is not shown', () => {
  const progress = { state: 'ok', version: 'v0.9.1', run_id: 'r1', finished_at: '2026-10-01T11:00:00Z' };
  assert.equal(view({ progress }).kind, 'hidden');
});

test('ack key falls back to finished_at', () => {
  const progress = { state: 'ok', version: 'v0.9.1', finished_at: '2026-10-10T11:00:00Z' };
  assert.equal(view({ progress }).ackKey, '2026-10-10T11:00:00Z');
  assert.equal(view({ progress, acknowledged: '2026-10-10T11:00:00Z' }).kind, 'hidden');
});

test('fail names step, title and code, rejected names the code', () => {
  const fail = view({ progress: { state: 'fail', version: 'v0.9.1', run_id: 'r2', code: 'X_FAILED', step: { id: '20', title: 'MQTT-Broker' } } });
  assert.equal(fail.kind, 'fail');
  assert.equal(fail.detail, 'Schritt 20 · MQTT-Broker · X_FAILED');
  const rejected = view({ progress: { state: 'rejected', version: 'v0.9.1', run_id: 'r3', code: 'BUNDLE_SIGNATURE_INVALID' } });
  assert.equal(rejected.kind, 'fail');
  assert.match(rejected.detail, /abgelehnt/);
});

test('acknowledge stores the key and openWhatsNew opens the checklist in explore mode', () => {
  const { factories, window } = load();
  const bar = factories.updateBar();
  bar.progress = { state: 'ok', version: 'v0.9.1', run_id: 'r1', finished_at: '2026-10-10T11:00:00Z' };
  const visited = [];
  bar.go = (url) => visited.push(url);
  bar.openWhatsNew();
  assert.equal(window.localStorage.getItem('energy-node.update-bar.acknowledged'), 'r1');
  assert.deepEqual(visited, ['/?panel=settings&page=checklist&mode=explore']);
});

test('openWhatsNew keeps the dashboard base path in front of the checklist link', () => {
  const { factories, window } = load();
  const bar = factories.updateBar();
  bar.progress = { state: 'ok', version: 'v0.9.1', run_id: 'r1', finished_at: '2026-10-10T11:00:00Z' };
  const visited = [];
  bar.go = (url) => visited.push(url);
  window.__DASHBOARD_BASE_PATH__ = '/energy';
  try {
    bar.openWhatsNew();
  } finally {
    delete window.__DASHBOARD_BASE_PATH__;
  }
  assert.deepEqual(visited, ['/energy/?panel=settings&page=checklist&mode=explore']);
});

test('the what\'s new dialog is gone from the base page and its script is not loaded', () => {
  const base = fs.readFileSync(webuiPath('templates', 'base.html'), 'utf8');
  assert.equal(base.includes('update-whatsnew-open'), false);
  assert.equal(base.includes('whatsNewPanel'), false);
  assert.equal(base.includes('whatsnew.page.js'), false);
  assert.equal(base.includes('update-bar-modal'), false);
});

test('a failed poll during a run switches to restarting and polls fast', async () => {
  let calls = 0;
  const { factories, timers } = load({
    fetchImpl: async (url) => {
      if (url.endsWith('/api/v1/updates/progress')) {
        calls += 1;
        if (calls === 1) return { ok: true, status: 200, json: async () => ({ state: 'running', version: 'v0.9.1', total: 4, done: 1 }) };
        throw new TypeError('network down');
      }
      return { ok: true, status: 200, json: async () => ({}) };
    },
  });
  const bar = factories.updateBar();
  await bar.poll();
  assert.equal(bar.view.kind, 'running');
  await bar.poll();
  assert.equal(bar.restarting, true);
  assert.equal(bar.view.kind, 'restarting');
  assert.equal(timers.at(-1).ms, 2000);
});

test('a 403 on the update status just means no available state', async () => {
  const { factories } = load({
    fetchImpl: async (url) => {
      if (url.endsWith('/api/v1/updates/status')) return { ok: false, status: 403, json: async () => ({ error: 'check_updates_forbidden' }) };
      if (url.endsWith('/api/v1/updates/progress')) return { ok: true, status: 200, json: async () => ({ state: 'idle' }) };
      return { ok: true, status: 200, json: async () => ({}) };
    },
  });
  const bar = factories.updateBar();
  await bar.init();
  assert.equal(bar.view.kind, 'hidden');
});

test('a fail without run_id or finished_at is shown on a fresh browser and hidden after acknowledge', () => {
  const { factories, window } = load();
  const bar = factories.updateBar();
  bar.progress = { state: 'fail', version: 'v0.9.1', code: 'X_FAILED', step: { id: '20', title: 'MQTT-Broker' } };
  assert.equal(bar.view.kind, 'fail');
  bar.acknowledge();
  assert.equal(window.localStorage.getItem('energy-node.update-bar.acknowledged'), 'v0.9.1:fail');
  assert.equal(bar.view.kind, 'hidden');
});

test('fail leaves out an empty step title or code instead of doubling the separator', () => {
  const noCode = view({ progress: { state: 'fail', version: 'v0.9.1', run_id: 'r4', code: '', step: { id: '60', title: 'Dashboard' } } });
  assert.equal(noCode.detail, 'Schritt 60 · Dashboard');
  const noTitle = view({ progress: { state: 'fail', version: 'v0.9.1', run_id: 'r5', code: 'X_FAILED', step: { id: '60', title: '' } } });
  assert.equal(noTitle.detail, 'Schritt 60 · X_FAILED');
  const neither = view({ progress: { state: 'fail', version: 'v0.9.1', run_id: 'r6', code: '', step: { id: '60', title: '' } } });
  assert.equal(neither.detail, 'Schritt 60');
});

async function recoveryBar(finalProgress) {
  let calls = 0;
  const { factories, timers } = load({
    fetchImpl: async (url) => {
      if (url.endsWith('/api/v1/updates/progress')) {
        calls += 1;
        if (calls === 1) return { ok: true, status: 200, json: async () => ({ state: 'running', version: 'v0.9.1', total: 4, done: 1 }) };
        if (calls === 2) throw new TypeError('network down');
        return { ok: true, status: 200, json: async () => finalProgress };
      }
      return { ok: true, status: 200, json: async () => ({}) };
    },
  });
  const bar = factories.updateBar();
  await bar.poll();
  await bar.poll();
  assert.equal(bar.restarting, true);
  await bar.poll();
  return { bar, timers };
}

test('polling recovers from restarting into running', async () => {
  const { bar, timers } = await recoveryBar({ state: 'running', version: 'v0.9.1', total: 4, done: 2 });
  assert.equal(bar.restarting, false);
  assert.equal(bar.view.kind, 'running');
  assert.equal(timers.at(-1).ms, 2000);
});

test('polling recovers from restarting into ok', async () => {
  const finished = new Date().toISOString();
  const { bar, timers } = await recoveryBar({ state: 'ok', version: 'v0.9.1', run_id: 'r9', total: 4, done: 4, finished_at: finished });
  assert.equal(bar.restarting, false);
  assert.equal(bar.view.kind, 'ok');
  assert.equal(timers.at(-1).ms, 30000);
});

test('init without update_check sends no status request', async () => {
  const urls = [];
  const { factories } = load({
    features: 'update_install',
    fetchImpl: async (url) => {
      urls.push(url);
      if (url.endsWith('/api/v1/auth/session')) return { ok: true, status: 200, json: async () => ({ install_updates: true, csrf_token: 't' }) };
      return { ok: true, status: 200, json: async () => ({ state: 'idle' }) };
    },
  });
  const bar = factories.updateBar();
  await bar.init();
  assert.equal(urls.some((url) => url.endsWith('/api/v1/updates/status')), false);
  assert.equal(bar.status, null);
  assert.equal(bar.view.kind, 'hidden');
});

test('without update_install the bar offers no install button even with the session right', async () => {
  const { factories } = load({
    features: 'update_check',
    fetchImpl: async (url) => {
      if (url.endsWith('/api/v1/auth/session')) return { ok: true, status: 200, json: async () => ({ install_updates: true, update_settings: true }) };
      if (url.endsWith('/api/v1/updates/status')) return { ok: true, status: 200, json: async () => ({ available: true, latest: 'v0.9.1', current: 'v0.9.0' }) };
      return { ok: true, status: 200, json: async () => ({ state: 'idle' }) };
    },
  });
  const bar = factories.updateBar();
  await bar.init();
  assert.equal(bar.canInstallDirect, false);
  assert.equal(bar.canOpenInstaller, true);
  assert.equal(bar.view.kind, 'available');
});
