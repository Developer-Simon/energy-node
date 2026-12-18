// features.js reads the feature list from body[data-features] on every call.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';
import { jsPath } from '../../helpers/paths.mjs';
import { JSDOM } from 'jsdom';

const source = fs.readFileSync(jsPath('features.js'), 'utf8');

function load(features) {
  const dom = new JSDOM('<!doctype html><html><body></body></html>', {
    runScripts: 'outside-only',
    url: 'http://localhost/',
  });
  if (features !== undefined) dom.window.document.body.dataset.features = features;
  vm.runInContext(source, dom.getInternalVMContext());
  return dom.window;
}

test('apiIf returns the path when the feature is in data-features', () => {
  const w = load('storage,automation');
  assert.equal(w.apiIf('storage', '/api/v1/storage/status'), '/api/v1/storage/status');
});

test('apiIf returns null when the feature is missing', () => {
  const w = load('automation');
  assert.equal(w.apiIf('storage', '/api/v1/storage/status'), null);
});

test('hasFeature follows data-features', () => {
  const w = load('storage,automation');
  assert.equal(w.hasFeature('storage'), true);
  assert.equal(w.hasFeature('automation'), true);
  assert.equal(w.hasFeature('network'), false);
});

test('hasFeature is false without a data-features attribute', () => {
  const w = load();
  assert.equal(w.hasFeature('storage'), false);
});

test('the list is read on each call, not when the file loads', () => {
  const w = load('automation');
  assert.equal(w.hasFeature('storage'), false);
  w.document.body.dataset.features = 'storage';
  assert.equal(w.hasFeature('storage'), true);
});
