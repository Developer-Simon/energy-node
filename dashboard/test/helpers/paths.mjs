// Central path resolution for the dashboard tests. Tests import these
// helpers instead of building relative paths, so moving a file only
// changes this module.
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

// This file lives in dashboard/test/helpers/, so the dashboard root is two levels up.
const HERE = path.dirname(fileURLToPath(import.meta.url));
export const DASHBOARD = path.resolve(HERE, '..', '..');
export const REPO = path.resolve(DASHBOARD, '..');
export const WEBUI = path.join(DASHBOARD, 'internal', 'webui');
export const JS_DIR = path.join(WEBUI, 'static', 'js');

export function dashboardPath(...parts) {
  return path.join(DASHBOARD, ...parts);
}

export function repoPath(...parts) {
  return path.join(REPO, ...parts);
}

export function webuiPath(...parts) {
  return path.join(WEBUI, ...parts);
}

// All .js scripts under JS_DIR, recursively, relative to JS_DIR, sorted.
export function jsFiles() {
  return fs.readdirSync(JS_DIR, { recursive: true })
    .map(entry => String(entry).split(path.sep).join('/'))
    .filter(entry => entry.endsWith('.js'))
    .sort();
}

// Absolute path of the one script with this file name. Throws when the
// name is unknown or matches more than one script.
export function jsPath(name) {
  const matches = jsFiles().filter(rel => path.basename(rel) === name);
  if (matches.length === 0) throw new Error(`jsPath: ${name} not found`);
  if (matches.length > 1) throw new Error(`jsPath: ${name} is ambiguous`);
  return path.join(JS_DIR, matches[0]);
}
