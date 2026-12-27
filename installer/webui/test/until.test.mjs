import { test } from 'node:test';
import assert from 'node:assert/strict';
import { until } from './helpers/until.mjs';

test('until wartet auf eine Bedingung, die spaeter eintritt', async () => {
  let ready = false;
  setTimeout(() => { ready = true; }, 30);
  await until(() => ready, 'ready');
  assert.equal(ready, true);
});

test('until misst nicht am alten Stand: Microtasks laufen vor der ersten Pruefung', async () => {
  let value = 'alt';
  queueMicrotask(() => { value = 'neu'; });
  const seen = [];
  await until(() => seen.push(value), 'geprueft');
  assert.deepEqual(seen, ['neu']);
});

test('until meldet nach Ablauf, worauf es gewartet hat, samt letztem Fehler', async () => {
  await assert.rejects(until(() => false, 'der Chip ist weg', 20), /nicht eingetreten: der Chip ist weg/);
  await assert.rejects(until(() => null.style, 'das Element', 20), (error) => error.cause instanceof TypeError);
});
