import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { JSDOM } from 'jsdom';

const here = path.dirname(fileURLToPath(import.meta.url));
const source = fs.readFileSync(path.join(here, '..', 'internal', 'webui', 'static', 'js', 'devicemap-viewport.js'), 'utf8');

// Objekte aus dem vm-Kontext haben einen anderen Prototyp, daher per JSON vergleichen.
const plain = value => JSON.parse(JSON.stringify(value));

const BB = { x1: 0, x2: 1000, y1: 0, y2: 500, w: 1000, h: 500 };

// Fake-cy: measured ist die von Cytoscape gecachte Groesse und aendert sich
// erst bei resize(), box ist die echte DOM-Groesse.
function fakeCy() {
  const cy = {
    box: { w: 548, h: 298 },
    measured: { w: 548, h: 298 },
    zoomValue: 1,
    panValue: { x: 0, y: 0 },
    handlers: {},
    viewportCalls: [],
    zoomCalls: [],
    bb: BB,
    width: () => cy.measured.w,
    height: () => cy.measured.h,
    resize() { cy.measured = { ...cy.box }; },
    zoom(arg) {
      if (arg === undefined) return cy.zoomValue;
      cy.zoomCalls.push(arg);
      cy.zoomValue = arg.level;
      cy.emit('viewport');
      return cy;
    },
    pan: () => ({ ...cy.panValue }),
    viewport(arg) {
      if (arg === undefined) return { zoom: cy.zoomValue, pan: { ...cy.panValue } };
      cy.viewportCalls.push(arg);
      cy.zoomValue = arg.zoom;
      cy.panValue = { ...arg.pan };
      cy.emit('viewport');
      return cy;
    },
    elements: () => ({ boundingBox: () => cy.bb }),
    on(name, fn) { (cy.handlers[name] ||= []).push(fn); return cy; },
    off(name, fn) { cy.handlers[name] = (cy.handlers[name] || []).filter(f => f !== fn); return cy; },
    emit(name) { (cy.handlers[name] || []).forEach(fn => fn()); },
    minZoom: () => cy,
    maxZoom: () => cy,
    userPanningEnabled: () => cy,
    userZoomingEnabled: () => cy,
  };
  return cy;
}

function setup({ reducedMotion = false, onFitShown = () => {}, onHint = () => {} } = {}) {
  const dom = new JSDOM('<!doctype html><html><body><div id="c"></div></body></html>', { runScripts: 'outside-only' });
  const win = dom.window;
  // Manuell getaktete rAF-Schleife
  const queue = new Map();
  let nextId = 1;
  win.requestAnimationFrame = fn => { const id = nextId++; queue.set(id, fn); return id; };
  win.cancelAnimationFrame = id => { queue.delete(id); };
  const raf = {
    tick(ms) { const pending = [...queue.values()]; queue.clear(); pending.forEach(fn => fn(ms)); },
    count: () => queue.size,
  };
  const roCallbacks = [];
  win.ResizeObserver = class { constructor(cb) { roCallbacks.push(cb); } observe() {} disconnect() {} };
  vm.runInContext(source, dom.getInternalVMContext());
  const container = win.document.getElementById('c');
  const api = win.DeviceMapViewport;
  const cy = fakeCy();
  const vp = api.create({
    container,
    getCy: () => cy,
    reducedMotion: () => reducedMotion,
    onFitShown,
    onHint,
  });
  const resize = () => roCallbacks.forEach(cb => cb([]));
  return { win, container, cy, api, vp, raf, resize };
}

function touchSeq(win, container, type, points) {
  const event = new win.Event(type, { bubbles: true, cancelable: true });
  event.touches = points.map(([clientX, clientY]) => ({ clientX, clientY }));
  container.dispatchEvent(event);
  return event;
}

function wheel(win, container, init) {
  const event = new win.WheelEvent('wheel', { bubbles: true, cancelable: true, clientX: 0, clientY: 0, deltaY: 0, ...init });
  container.dispatchEvent(event);
  return event;
}

test('fitTarget pads by 24 and centres', () => {
  const { api } = setup();
  const t = api.fitTarget({ bb: BB, width: 548, height: 298 });
  assert.equal(t.zoom, 0.5);
  assert.deepEqual(plain(t.pan), { x: 24, y: 24 });
});

test('fitTarget clamps to 0.1 and 3 and gives null without content or size', () => {
  const { api } = setup();
  const tiny = { x1: 0, x2: 1, y1: 0, y2: 1, w: 1, h: 1 };
  const huge = { x1: 0, x2: 1e6, y1: 0, y2: 1e6, w: 1e6, h: 1e6 };
  assert.equal(api.fitTarget({ bb: tiny, width: 548, height: 298 }).zoom, 3);
  assert.equal(api.fitTarget({ bb: huge, width: 548, height: 298 }).zoom, 0.1);
  assert.equal(api.fitTarget({ bb: { w: 0, h: 0 }, width: 548, height: 298 }), null);
  assert.equal(api.fitTarget({ bb: BB, width: 0, height: 298 }), null);
});

test('deviation threshold', () => {
  const { api } = setup();
  const target = { zoom: 0.5, pan: { x: 24, y: 24 } };
  const size = { width: 548, height: 298 };
  const low = api.deviation({ zoom: 0.5 * 1.019, pan: { x: 24, y: 24 } }, target, size);
  const high = api.deviation({ zoom: 0.5 * 1.021, pan: { x: 24, y: 24 } }, target, size);
  assert.ok(low < api.THRESHOLD);
  assert.ok(high > api.THRESHOLD);
});

test('spring settles without overshoot', () => {
  const { api } = setup();
  const omega = (2 * Math.PI) / 0.4;
  const channel = { p: 2, v: 0 };
  const positions = [];
  for (let i = 1; i <= 60; i++) {
    api.springStep(channel, 1, omega, 1 / 60);
    positions.push(channel.p);
  }
  assert.ok(positions.every(p => p >= 1 - 1e-9), 'never below the target');
  assert.ok(Math.abs(positions[17] - 1) < 0.1, 'after 0.3 s closer than 0.1');
  assert.ok(Math.abs(positions[47] - 1) < 0.001, 'after 0.8 s closer than 0.001');
});

test('deviation stays finite for a zero-sized map', () => {
  const { api } = setup();
  const target = { zoom: 0.5, pan: { x: 24, y: 24 } };
  const value = api.deviation({ zoom: 0.5, pan: { x: 30, y: 24 } }, target, { width: 0, height: 0 });
  assert.ok(Number.isFinite(value));
});

test('attaching the same cy twice keeps one viewport handler', () => {
  const shown = [];
  const { cy, vp } = setup({ onFitShown: value => shown.push(value) });
  vp.attach(cy);
  vp.attach(cy);
  assert.equal(cy.handlers.viewport.length, 1, 'one viewport listener after two attaches');
  assert.equal(cy.handlers.dbltap.length, 1, 'one dbltap listener after two attaches');
  cy.viewport({ zoom: 1, pan: { x: 0, y: 0 } });
  assert.deepEqual(shown, [true], 'one viewport event gives one pill update');
});

test('isHorizontalSwipe needs 24 px and a ratio of 2.5', () => {
  const { api } = setup();
  assert.equal(api.isHorizontalSwipe(30, 10), true);
  assert.equal(api.isHorizontalSwipe(30, 13), false);
  assert.equal(api.isHorizontalSwipe(20, 2), false);
  assert.equal(api.isHorizontalSwipe(-30, 10), true);
});

test('ctrl wheel zooms around the pointer, plain wheel hints once', () => {
  const hints = [];
  const { win, container, cy, vp } = setup({ onHint: kind => hints.push(kind) });
  vp.attach(cy);
  const plain1 = wheel(win, container, { deltaY: 100 });
  const plain2 = wheel(win, container, { deltaY: 100 });
  assert.deepEqual(hints, ['wheel']);
  assert.equal(plain1.defaultPrevented, false);
  assert.equal(plain2.defaultPrevented, false);
  assert.equal(cy.zoomCalls.length, 0);
  const ctrl = wheel(win, container, { deltaY: -100, ctrlKey: true, clientX: 30, clientY: 40 });
  assert.equal(ctrl.defaultPrevented, true);
  assert.equal(cy.zoomCalls.length, 1);
  assert.deepEqual(plain(cy.zoomCalls[0].renderedPosition), { x: 30, y: 40 });
  assert.ok(cy.zoomCalls[0].level > 0.5, 'zoom in on a negative deltaY');
});

test('two-finger pinch doubles the zoom and keeps the point under the fingers', () => {
  const { win, container, cy, vp } = setup();
  vp.attach(cy);
  cy.viewport({ zoom: 1, pan: { x: 0, y: 0 } });
  touchSeq(win, container, 'touchstart', [[100, 100], [200, 100]]);
  touchSeq(win, container, 'touchmove', [[50, 100], [250, 100]]);
  assert.ok(Math.abs(cy.zoom() / 2 - 1) < 0.05, `zoom ${cy.zoom()} is about 2`);
  const pan = cy.pan();
  assert.ok(Math.abs((150 - pan.x) / cy.zoom() - 150) < 1e-6, 'model point x under the midpoint');
  assert.ok(Math.abs((100 - pan.y) / cy.zoom() - 100) < 1e-6, 'model point y under the midpoint');
});

test('one-finger horizontal swipe hints once, vertical never, no preventDefault', () => {
  const hints = [];
  const { win, container, cy, vp } = setup({ onHint: kind => hints.push(kind) });
  vp.attach(cy);
  const h1 = touchSeq(win, container, 'touchstart', [[100, 100]]);
  const m1 = touchSeq(win, container, 'touchmove', [[140, 105]]);
  const m2 = touchSeq(win, container, 'touchmove', [[170, 106]]);
  touchSeq(win, container, 'touchend', []);
  assert.deepEqual(hints, ['two_fingers']);
  assert.equal(m1.defaultPrevented, false);
  assert.equal(m2.defaultPrevented, false);
  assert.equal(h1.defaultPrevented, false);
  touchSeq(win, container, 'touchstart', [[100, 100]]);
  touchSeq(win, container, 'touchmove', [[105, 160]]);
  touchSeq(win, container, 'touchmove', [[106, 220]]);
  touchSeq(win, container, 'touchend', []);
  assert.deepEqual(hints, ['two_fingers'], 'vertical swipe gives no hint');
});

test('a new gesture cancels the spring', () => {
  const { win, container, cy, vp, raf } = setup();
  vp.attach(cy);
  cy.viewport({ zoom: 1, pan: { x: 0, y: 0 } });
  vp.fitAnimated();
  raf.tick(1000 / 60);
  assert.equal(raf.count(), 1, 'spring is running');
  container.dispatchEvent(new win.Event('pointerdown', { bubbles: true }));
  assert.equal(raf.count(), 0, 'frame cancelled');
  const frozen = JSON.stringify(cy.viewport());
  for (let i = 2; i <= 30; i++) raf.tick((i * 1000) / 60);
  assert.equal(JSON.stringify(cy.viewport()), frozen);
});

test('reduced motion jumps to the fit target', () => {
  const { cy, vp, raf } = setup({ reducedMotion: true });
  vp.attach(cy);
  cy.viewport({ zoom: 1, pan: { x: 0, y: 0 } });
  vp.fitAnimated();
  assert.equal(cy.zoom(), 0.5);
  assert.deepEqual(plain(cy.pan()), { x: 24, y: 24 });
  assert.equal(raf.count(), 0);
});

test('fitAnimated moves over frames and settles on the target', () => {
  const { cy, vp, raf } = setup();
  vp.attach(cy);
  cy.viewport({ zoom: 1, pan: { x: 0, y: 0 } });
  vp.fitAnimated();
  raf.tick(1000 / 60);
  assert.ok(cy.zoom() > 0.5 && cy.zoom() < 1, 'moving after one frame');
  for (let i = 2; i <= 120; i++) raf.tick((i * 1000) / 60);
  assert.equal(cy.zoom(), 0.5);
  assert.deepEqual(plain(cy.pan()), { x: 24, y: 24 });
});

test('the fit pill follows the deviation from the fitted view', () => {
  const shown = [];
  const { cy, vp, raf } = setup({ onFitShown: value => shown.push(value) });
  vp.attach(cy);
  assert.deepEqual(shown, []);
  cy.viewport({ zoom: 1, pan: { x: 0, y: 0 } });
  assert.deepEqual(shown, [true]);
  vp.fitAnimated();
  for (let i = 1; i <= 120; i++) raf.tick((i * 1000) / 60);
  assert.deepEqual(shown, [true, false]);
});

test('resize keeps a fitted map fitted and a zoomed map zoomed', () => {
  const { api, cy, vp, resize } = setup();
  vp.attach(cy);
  cy.box = { w: 600, h: 320 };
  const before = cy.viewportCalls.length;
  resize();
  assert.equal(cy.viewportCalls.length, before + 1, 'fitted map is refitted');
  const expected = api.fitTarget({ bb: BB, width: 600, height: 320 });
  assert.ok(Math.abs(cy.zoom() - expected.zoom) < 1e-9);

  cy.viewport({ zoom: 2, pan: { x: 0, y: 0 } });
  cy.box = { w: 500, h: 300 };
  const zoomedBefore = cy.viewportCalls.length;
  resize();
  assert.equal(cy.viewportCalls.length, zoomedBefore, 'zoomed map is left alone');
});

test('destroy stops listening on the container', () => {
  const { win, container, cy, vp } = setup();
  vp.attach(cy);
  vp.destroy();
  wheel(win, container, { deltaY: -100, ctrlKey: true });
  assert.equal(cy.zoomCalls.length, 0);
});

test('attaching a new cy cancels a running fit spring on the old one', () => {
  const { cy: cyA, vp, raf } = setup();
  const cyB = fakeCy();
  vp.attach(cyA);
  cyA.viewport({ zoom: 1, pan: { x: 0, y: 0 } });
  vp.fitAnimated();
  raf.tick(1000 / 60);
  assert.equal(raf.count(), 1, 'spring is running on cy A');
  const callsOnA = cyA.viewportCalls.length;
  vp.attach(cyB);
  assert.equal(raf.count(), 0, 'the spring frame is cancelled by attach');
  for (let i = 2; i <= 10; i++) raf.tick((i * 1000) / 60);
  assert.equal(cyA.viewportCalls.length, callsOnA, 'cy A gets no viewport call after the re-render');
});
