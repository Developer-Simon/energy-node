// Guard for A2 of the localization: locale-dependent formatting lives in
// i18n.js only. Every other script calls I18n.formatNumber/formatValue/
// formatDateTime/formatDate/formatTime/compare, so the number format
// setting and the UI language apply everywhere.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { JS_DIR, jsFiles } from '../../helpers/paths.mjs';

const forbidden = [
  /de-DE/,
  /\.toLocale(Date|Time)?String\(/,
  /\.localeCompare\(/,
  // Only calls with arguments: Intl.DateTimeFormat().resolvedOptions() reads
  // the time zone for the history export and formats nothing.
  /Intl\.(DateTimeFormat|NumberFormat|Collator)\((?!\))/,
  /\.replace\('\.', ','\)/,
];
// battery-card-core.js also runs inside Home Assistant, which has no I18n.
// Its fallback formatter may use toLocaleString.
const allowed = { 'i18n.js': forbidden, 'battery-card-core.js': [forbidden[1]] };

test('no script formats numbers, dates or sort order on its own', () => {
  const offenders = [];
  assert.ok(jsFiles().length >= 100);
  for (const rel of jsFiles()) {
    const name = path.basename(rel);
    const lines = fs.readFileSync(path.join(JS_DIR, rel), 'utf8').split('\n');
    lines.forEach((line, index) => {
      if (line.trim().startsWith('//')) return;
      for (const pattern of forbidden) {
        if ((allowed[name] || []).includes(pattern)) continue;
        if (pattern.test(line)) offenders.push(`${rel}:${index + 1}: ${line.trim()}`);
      }
    });
  }
  assert.deepEqual(offenders, []);
});
