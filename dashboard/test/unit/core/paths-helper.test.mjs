import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { jsPath, jsFiles, webuiPath, repoPath } from '../../helpers/paths.mjs';

test('jsPath resolves a script by file name', () => {
  assert.ok(fs.existsSync(jsPath('i18n.js')));
  assert.ok(jsPath('i18n.js').endsWith('/i18n.js'));
});

test('jsPath throws for an unknown script', () => {
  assert.throws(() => jsPath('nope.js'), /not found/);
});

test('jsFiles lists the web UI scripts relative to the js folder', () => {
  assert.ok(jsFiles().some(f => path.basename(f) === 'i18n.js'));
  assert.ok(jsFiles().length >= 100);
});

test('webuiPath and repoPath resolve existing folders', () => {
  assert.ok(fs.existsSync(webuiPath('templates', 'base.html')));
  assert.ok(fs.existsSync(repoPath('services')));
});
