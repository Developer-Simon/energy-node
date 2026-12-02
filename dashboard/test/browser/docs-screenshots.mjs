#!/usr/bin/env node
// Nimmt die Dashboard-Screenshots fuer docs/ neu auf (docs/images/dashboard*.png).
// Erwartet die laufende Demo: demo/demo.sh --docs --no-simulate (Bilder, Versionen,
// Statistik und Service-Logs). Die Anmeldung laeuft als Admin ueber die API mit dem
// Header, den das Smoke-Skript auch nutzt (X-Forwarded-Proto: https).
//
//   demo/demo.sh --docs --no-simulate
//   node dashboard/test/browser/docs-screenshots.mjs
//   node dashboard/test/browser/docs-screenshots.mjs --history     # ca. 12 min Aufzeichnung
//
//   demo/demo.sh --docs
//   node dashboard/test/browser/docs-screenshots.mjs --cards
//
// --cards nimmt jede Uebersichtskarte einzeln in ihrer Mindestgroesse auf
// (docs/images/dashboard-card-*.png, fuer docs/dashboard/overview-cards.md).
// Dafuer legt es eine eigene Layout-Seite an, zeichnet --record-minutes lang
// Verlauf auf (Vorgabe hier 16 min, die Batterie-Trajektorie braucht 15) und stellt
// das Layout danach wieder her. Mit demo/demo.sh --docs laufen Tagesband und
// Verlauf bereits und bewegen sich.
//
//   demo/demo.sh --reset
//   node dashboard/test/browser/docs-screenshots.mjs --learning
//
// --learning nimmt die Bilder der Lernfunktionen auf (Monitoring, Automationen,
// Effizienz, Energie, Geraetekarte, Einstellungen) und laeuft gegen die dauerhafte
// Demo auf der Standardadresse. Nach demo/demo.sh --reset zuerst 2 min warten, bis
// der erste Lernlauf gelaufen ist.
//
// Ohne Namen werden alle Bilder ausser dashboard-history,
// dashboard-settings-versions, dashboard-statistics, dashboard-statistics-mobile und dashboard-service-logs geschrieben. Namen als Argumente begrenzen den
// Lauf auf genau diese Bilder.
//
// Der Verlauf wird im Browser aufgezeichnet (IndexedDB, history-recorder.js).
// --history haelt deshalb eine Seite --record-minutes lang offen und
// fotografiert danach im selben Kontext den Verlauf-Tab.
import { chromium } from 'playwright';
import { mkdir } from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const REPO_DIR = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../../..');

function parseArgs(argv) {
  const args = {
    url: 'https://localhost:18200',
    consoleUrl: 'http://127.0.0.1:18202',
    out: path.join(REPO_DIR, 'docs/images'),
    password: 'smoketest1234',
    history: false,
    cards: false,
    learning: false,
    recordMinutes: null,
    names: [],
  };
  for (let i = 0; i < argv.length; i++) {
    if (!argv[i].startsWith('--')) { args.names.push(argv[i]); continue; }
    const [flag, inlineValue] = argv[i].split(/=(.*)/s);
    if (flag === '--history') { args.history = true; continue; }
    if (flag === '--cards') { args.cards = true; continue; }
    if (flag === '--learning') { args.learning = true; continue; }
    const value = inlineValue ?? argv[++i];
    if (flag === '--url') args.url = value.replace(/\/$/, '');
    else if (flag === '--out') args.out = path.resolve(value);
    else if (flag === '--password') args.password = value;
    else if (flag === '--console-url') args.consoleUrl = value.replace(/\/$/, '');
    else if (flag === '--record-minutes') args.recordMinutes = Number(value);
    else throw new Error(`unbekannte Option: ${flag}`);
  }
  return args;
}

const args = parseArgs(process.argv.slice(2));
// dashboard-config nur auf Zuruf: die Docs-Fixture hat keinen Eintrag in der Batterie-Konfiguration,
// das Bild zeigt dann ein leeres Formular. Das heutige Bild stammt aus der Zeit davor.
const OPT_IN = ['dashboard-config', 'dashboard-history', 'dashboard-settings-versions', 'dashboard-statistics', 'dashboard-statistics-mobile', 'dashboard-service-logs'];
const want = (name) => (args.names.length ? args.names.includes(name) : !OPT_IN.includes(name));

await mkdir(args.out, { recursive: true });
const browser = await chromium.launch({ args: ['--no-sandbox'] });

// Schliesst das Onboarding fuer die Demo-Sitzung (Setup, Willkommen, Neuerungen-Hinweis),
// damit keine Leiste und kein Spotlight in die normalen Bilder kommen. Die Tour-Sitzung bekommt das nicht.
async function closeOnboarding(ctx) {
  const csrf = (await (await ctx.request.get(`${args.url}/api/v1/auth/session`)).json()).csrf_token;
  const headers = { 'X-CSRF-Token': csrf };
  const setup = await ctx.request.post(`${args.url}/api/v1/onboarding/setup/complete`, { headers });
  if (!setup.ok()) throw new Error(`Onboarding schliessen (setup/complete): HTTP ${setup.status()}`);
  const me = await ctx.request.put(`${args.url}/api/v1/onboarding/me`, { data: { run: null, queue: [], welcomed: true }, headers });
  if (!me.ok()) throw new Error(`Onboarding schliessen (me): HTTP ${me.status()}`);
}

// Koppelt den Fake-Companion der Demo mit dem Dashboard, falls er noch nicht gekoppelt ist.
async function pairCompanion(ctx) {
  const users = await (await ctx.request.get(`${args.url}/api/v1/users`)).json();
  if (users.companion?.paired) return;
  const csrf = (await (await ctx.request.get(`${args.url}/api/v1/auth/session`)).json()).csrf_token;
  const made = await ctx.request.post(`${args.url}/api/v1/users/companion/pairing-code`, { headers: { 'X-CSRF-Token': csrf } });
  if (!made.ok()) throw new Error(`Koppelcode: HTTP ${made.status()}`);
  const { code } = await made.json();
  const paired = await fetch(`${args.consoleUrl}/api/companion/pair`, {
    method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ code }),
  });
  if (!paired.ok) throw new Error(`Koppeln: HTTP ${paired.status}`);
  await new Promise((resolve) => setTimeout(resolve, 2000));
}

async function session(width, height, { tour = false } = {}) {
  const ctx = await browser.newContext({ ignoreHTTPSErrors: true, extraHTTPHeaders: { 'X-Forwarded-Proto': 'https' }, viewport: { width, height } });
  await ctx.request.post(`${args.url}/api/v1/auth/login`, { data: { username: 'admin', password: args.password } });
  if (!tour) {
    await closeOnboarding(ctx);
    await ctx.addInitScript(() => { try { sessionStorage.setItem('ob-news-note-dismissed', '9999'); sessionStorage.setItem('ob-welcome-done', '1'); } catch {} });
  }
  await ctx.addCookies([{ name: 'lang', value: 'en', url: args.url }]);
  const page = await ctx.newPage();
  await page.goto(`${args.url}/`, { waitUntil: 'networkidle' });
  await page.waitForTimeout(2500);
  return { ctx, page };
}

async function tab(page, name) {
  if (name === 'overview') await page.locator('button.tab.is-page').first().click();
  else {
    const button = page.locator('#tab-' + name).first();
    if (await button.isVisible()) await button.click();
    // Passt der Reiter nicht in die Leiste, liegt er im Menue "Mehr".
    else {
      // Nur der erste Textknoten, dahinter folgt Text fuer Vorleseprogramme.
      const label = await button.evaluate((el) => el.firstChild.textContent.trim());
      await page.locator('.nav-more-toggle').click();
      await page.locator('#dashboard-more-list [role="menuitem"]', { hasText: label }).click();
    }
  }
  await page.waitForTimeout(3000);
}

// Die Bilder beginnen an der Tab-Leiste, nicht am Seitenkopf. Das Polster
// unten erlaubt das Scrollen auch auf kurzen Seiten.
async function scrollToTabs(page) {
  await page.evaluate(() => {
    document.body.style.paddingBottom = '1200px';
    const nav = document.querySelector('#tab-devices');
    window.scrollTo(0, nav.getBoundingClientRect().top + window.scrollY - 12);
  });
  await page.waitForTimeout(600);
}

// Legt ueber den Vorlagen-Assistenten das Szenario "Zero feed-in" an und speichert.
// Vorausgewaehlte Antworten bleiben, sonst wird die erste waehlbare Option genommen.
async function createZeroFeedInScenario(page) {
  const dialog = page.locator('dialog.auto-assist');
  const foot = dialog.locator('.auto-assist-foot');
  const next = foot.locator('button', { hasText: /^\s*Next\s*$/ });
  const create = foot.locator('button', { hasText: /^\s*Create\s*$/ });
  await page.locator('.auto-assist-open', { hasText: 'Assistant' }).click();
  await page.waitForTimeout(1500);
  await dialog.locator('.auto-assist-tile', { hasText: 'Zero feed-in' }).click();
  await page.waitForTimeout(1200);
  for (let i = 0; i < 12 && !(await create.isVisible()); i++) {
    if (await next.isEnabled()) {
      await next.click();
    } else {
      const option = dialog.locator('.auto-assist-body label.auto-assist-option:not(:has(input:disabled)), '
        + '.auto-assist-body button.auto-assist-card:not([disabled]), .auto-assist-body button.auto-assist-pick:not([disabled])').first();
      if (await option.count() === 0) throw new Error('Assistent: keine waehlbare Option im Schritt');
      await option.click();
    }
    await page.waitForTimeout(900);
  }
  if (!(await create.isVisible())) throw new Error('Assistent: Zusammenfassung nicht erreicht');
  await create.click();
  await page.waitForTimeout(1500);
  await page.locator('button[aria-label="Save all rules"]').click();
  await page.locator('.notification-toasts').getByText(/applied|rejected|Service not responding/i).first().waitFor({ timeout: 15000 });
  await page.waitForTimeout(800);
}

// Oeffnet den Vorlagen-Assistenten und klickt die Kachel `template`. Ohne headingText
// bleibt der Dialog direkt nach dem Kachelklick stehen. Mit headingText laeuft er
// Schritt fuer Schritt wie createZeroFeedInScenario, bis der Text sichtbar ist.
// Liegt die Kachel in "More templates" (deaktiviert) oder fehlt sie, gibt es false zurueck.
async function assistantStep(page, template, headingText) {
  const dialog = page.locator('dialog.auto-assist');
  const foot = dialog.locator('.auto-assist-foot');
  const next = foot.locator('button', { hasText: /^\s*Next\s*$/ });
  await page.locator('.auto-assist-open', { hasText: 'Assistant' }).click();
  await page.waitForTimeout(1500);
  const tile = dialog.locator('.auto-assist-tile', { hasText: template });
  if (await tile.count() === 0 || await tile.first().isDisabled()) {
    console.warn('übersprungen:', template);
    return false;
  }
  await tile.first().click();
  await page.waitForTimeout(1200);
  if (headingText === null) return true;
  for (let i = 0; i < 12 && !(await dialog.getByText(headingText).first().isVisible()); i++) {
    if (await next.isEnabled()) {
      await next.click();
    } else {
      const option = dialog.locator('.auto-assist-body label.auto-assist-option:not(:has(input:disabled)), '
        + '.auto-assist-body button.auto-assist-card:not([disabled]), .auto-assist-body button.auto-assist-pick:not([disabled])').first();
      if (await option.count() === 0) throw new Error('Assistent: keine waehlbare Option im Schritt');
      await option.click();
    }
    await page.waitForTimeout(900);
  }
  if (!(await dialog.getByText(headingText).first().isVisible())) throw new Error(`Assistent: "${headingText}" nicht erreicht`);
  return true;
}

async function shot(page, name) {
  await page.screenshot({ path: path.join(args.out, `${name}.png`) });
  console.log('geschrieben:', name);
}

async function history() {
  args.recordMinutes ??= 12;
  const s = await session(1110, 818);
  console.log(`zeichne den Verlauf ${args.recordMinutes} min auf ...`);
  await s.page.waitForTimeout(args.recordMinutes * 60 * 1000);
  await tab(s.page, 'history');
  await s.page.getByRole('button', { name: '1 h', exact: true }).first().click().catch(() => {});
  await s.page.waitForTimeout(3000);
  await scrollToTabs(s.page);
  await shot(s.page, 'dashboard-history');
  await s.ctx.close();
}

async function all() {
  let s;
  if (want('dashboard')) {
    s = await session(1920, 997);
    await shot(s.page, 'dashboard');
    await s.ctx.close();
  }
  if (want('dashboard-update-available')) {
    s = await session(1280, 650);
    await shot(s.page, 'dashboard-update-available');
    await s.ctx.close();
  }

  const tabs = [
    ['dashboard-overview', 'overview', 996],
    ['dashboard-devices', 'devices', 553],
    ['dashboard-config', 'config', 997],
    ['dashboard-device-map', 'devicemap', 928],
    ['dashboard-diagnosis', 'diagnostics', 1175],
  ];
  for (const [name, id, height] of tabs) {
    if (!want(name)) continue;
    s = await session(1110, height);
    await tab(s.page, id);
    if (id === 'config') {
      // Die Konfigurationskarten brauchen einen Moment, bis alle Dienste
      // geantwortet haben; danach einmal alle Karten auffrischen.
      await s.page.waitForTimeout(20000);
      for (const b of await s.page.getByRole('button', { name: 'Refresh', exact: true }).all()) await b.click().catch(() => {});
      await s.page.waitForTimeout(3000);
      // Das Bild zeigt die Batterie-Konfiguration, nicht die Automationsregeln,
      // die das Auswahlfeld sonst zuerst laedt.
      const select = s.page.locator('#config-name');
      const battery = await select.locator('option', { hasText: /battery/i }).first().getAttribute('value');
      await select.selectOption(battery);
      await s.page.waitForTimeout(3000);
      for (const b of await s.page.getByRole('button', { name: 'Refresh', exact: true }).all()) await b.click().catch(() => {});
      await s.page.waitForTimeout(3000);
    }
    if (id === 'devices' && await s.page.locator('.device-density-toggle.active').count()) {
      await s.page.locator('.device-density-toggle').first().click();
      await s.page.waitForTimeout(1500);
    }
    if (id === 'devicemap') {
      // Die Info-Kanten des Energy Node kreuzen die Verkabelung. Nur fuer
      // dieses Bild ausgeblendet, die Sitzung endet danach.
      await s.page.evaluate(() => window.Alpine.$data(document.querySelector('#devicemap-panel')).toggleWiringType('info'));
      await frameMap(s.page, 1, 64);
    }
    await scrollToTabs(s.page);
    await shot(s.page, name);
    await s.ctx.close();
  }

  if (want('dashboard-devices-detailed')) {
    s = await session(1110, 997);
    await tab(s.page, 'devices');
    if (!await s.page.locator('.device-density-toggle.active').count()) await s.page.locator('.device-density-toggle').first().click();
    await s.page.waitForTimeout(1500);
    await scrollToTabs(s.page);
    await shot(s.page, 'dashboard-devices-detailed');
    await s.ctx.close();
  }
  if (want('dashboard-layout-editor')) {
    s = await session(1110, 1000);
    await s.page.getByRole('button', { name: 'Edit', exact: true }).first().click();
    await s.page.waitForTimeout(2000);
    await s.page.getByRole('button', { name: /^\s*Block\s*$/ }).first().click();
    await s.page.waitForTimeout(1500);
    await scrollToTabs(s.page);
    await shot(s.page, 'dashboard-layout-editor');
    await s.ctx.close();
  }
  if (want('dashboard-automation')) {
    s = await session(1110, 819);
    await tab(s.page, 'automations');
    // Seit das Szenario in der Demo liegt, startet die Seite auf den Szenarien: Einzelregeln wählen.
    await s.page.locator('#automations-tab-rules').click();
    await s.page.waitForTimeout(1000);
    await s.page.locator('[x-bind\\:aria-expanded^="Boolean(expanded"]').first().click();
    await s.page.waitForTimeout(1500);
    await scrollToTabs(s.page);
    await shot(s.page, 'dashboard-automation');
    await s.ctx.close();
  }

  if (want('dashboard-automation-rule-editor')) {
    // Die erste Regel aufklappen und in den Bearbeiten-Modus schalten. Gespeichert wird nicht.
    s = await session(1110, 1100);
    await tab(s.page, 'automations');
    await s.page.locator('#automations-tab-rules').click();
    await s.page.waitForTimeout(1000);
    await s.page.locator('.automation-rule-head').first().click();
    await s.page.waitForTimeout(1200);
    await s.page.locator('.automation-rule-head button[aria-pressed]').first().click();
    await s.page.waitForTimeout(1200);
    await s.page.mouse.move(1, 1);
    let ruleItem = s.page.locator('li:has(> .automation-rule-head)').first();
    if (await ruleItem.count() === 0) ruleItem = s.page.locator('.automation-rule-head').first().locator('xpath=ancestor::li[1]');
    await element(ruleItem, 'dashboard-automation-rule-editor');
    await s.ctx.close();
  }

  await energyShowcase();
  await deviceMapShowcase();
  await deviceModalShowcase();
  await layoutEditorShowcase();
  await overviewShowcase();

  if (want('dashboard-statistics')) {
    // Needs the fake companion (--fake-companion): it feeds the hourly values.
    s = await session(1110, 1100);
    await tab(s.page, 'stats');
    await s.page.waitForTimeout(2000);
    await scrollToTabs(s.page);
    await shot(s.page, 'dashboard-statistics');
    await s.ctx.close();
  }
  if (want('dashboard-statistics-mobile')) {
    // Phone width, interval view: the bottom pill must be in the picture, so no scrollToTabs.
    s = await session(390, 844);
    // Auf dem Telefon liegt der Statistik-Tab im Menue "Mehr" (nav-more).
    await s.page.locator('.nav-more-toggle').click();
    await s.page.locator('#dashboard-more-list [role="menuitem"]', { hasText: 'Statistics' }).click();
    await s.page.waitForTimeout(3000);
    await s.page.locator('.stats-view-toggle button', { hasText: 'Interval' }).click();
    await s.page.waitForTimeout(1500);
    await shot(s.page, 'dashboard-statistics-mobile');
    await s.ctx.close();
  }
  if (want('dashboard-service-logs')) {
    // Needs the simulated journal (--simulate-journal): it feeds the lines.
    // Its over-long test line comes every 97 s, so reload until the visible
    // part of the list holds none, then take the section on its own.
    s = await session(1110, 900);
    await tab(s.page, 'diagnostics');
    const logs = s.page.locator('section.service-logs');
    await logs.locator('.log-line').first().waitFor({ timeout: 15000 });
    for (let i = 0; i < 30; i++) {
      const clean = await logs.evaluate((el) => {
        const list = el.querySelector('.log-lines');
        const box = list.getBoundingClientRect();
        return ![...list.querySelectorAll('.log-line')].some((li) => {
          const r = li.getBoundingClientRect();
          return r.bottom > box.top && r.top < box.bottom && li.textContent.length > 300;
        });
      });
      if (clean) break;
      await s.page.waitForTimeout(5000);
      await logs.getByRole('button', { name: 'Load', exact: true }).click();
      await s.page.waitForTimeout(1500);
    }
    await logs.scrollIntoViewIfNeeded();
    await s.page.waitForTimeout(600);
    const box = await logs.boundingBox();
    await s.page.screenshot({
      path: path.join(args.out, 'dashboard-service-logs.png'),
      clip: { x: box.x - 16, y: box.y - 16, width: box.width + 32, height: box.height + 32 },
    });
    console.log('geschrieben:', 'dashboard-service-logs');
    await s.ctx.close();
  }

  const subpages = [
    ['dashboard-settings-backup', 'settings-backup', 1300],
    ['dashboard-settings-checklist', 'settings-checklist', 1100, async (page) => {
      await page.locator('#settings-checklist .ob-cl-switch').getByText('Set up', { exact: true }).click();
      await page.waitForTimeout(1500);
    }],
    ['dashboard-settings-display', 'settings-display', 769],
    ['dashboard-settings-history', 'settings-history', 1235],
    ['dashboard-settings-tinytuya', 'settings-tiny-tuya', 691],
    // Tall enough for the whole connection card, so its save bar does not float over it.
    ['dashboard-settings-mqtt', 'settings-mqtt', 1500],
    ['dashboard-settings-tailscale', 'settings-tailscale', 988],
    // Der Standardpfad der Passwortdatei steht im Bild, nicht der Demo-Pfad. Nur die Anzeige, nicht gespeichert.
    ['dashboard-settings-system', 'settings-system', 997, async (page) => {
      await page.evaluate(() => {
        const label = [...document.querySelectorAll('label')].find((l) => l.textContent.trim().startsWith('Admin password file'));
        const input = label?.control ?? label?.parentElement?.querySelector('input');
        if (!input) throw new Error('Feld "Admin password file" nicht gefunden');
        input.value = '/etc/energy-node-dashboard/auth.pw';
      });
    }],
    // Die Aenderungen des Dashboards aufgeklappt, damit der Schalter
    // Highlights/Alles etwas zu zeigen hat.
    ['dashboard-settings-versions', 'settings-versions', 1200, async (page) => {
      await page.locator('#settings-versions .version-item button').first().click();
      await page.waitForTimeout(1500);
    }],
  ];
  for (const [name, id, height, prepare] of subpages) {
    if (!want(name)) continue;
    s = await session(1110, height);
    await tab(s.page, 'settings');
    await s.page.locator(`#settings-panel [role="tab"][aria-controls="${id}"]`).click();
    await s.page.waitForTimeout(2000);
    if (prepare) await prepare(s.page);
    // Keep the pointer off the sidebar, or the last hovered page stays lit.
    await s.page.mouse.move(1, 1);
    await scrollToTabs(s.page);
    await shot(s.page, name);
    await s.ctx.close();
  }

  // Benutzer: ein zweites Konto anlegen (409 heisst: gibt es schon), dessen Karte aufklappen.
  if (want('dashboard-settings-users') || want('dashboard-settings-users-permissions')) {
    s = await session(1110, 1100);
    const csrf = (await (await s.ctx.request.get(`${args.url}/api/v1/auth/session`)).json()).csrf_token;
    const created = await s.ctx.request.post(`${args.url}/api/v1/users`, {
      data: { username: 'anna', password: 'demo-anna-2026', roles: ['view_overview', 'view_devices', 'view_history', 'view_stats', 'operate_devices'] },
      headers: { 'X-CSRF-Token': csrf },
    });
    if (![200, 201, 409].includes(created.status())) throw new Error(`Konto anna: HTTP ${created.status()}`);
    await tab(s.page, 'settings');
    await s.page.locator('#settings-panel [role="tab"][aria-controls="settings-users"]').click();
    await s.page.waitForTimeout(2000);
    await s.page.locator('button.users-tab[data-tab="accounts"]').click();
    await s.page.waitForTimeout(1000);
    const anna = s.page.locator('.users-list-item').filter({ has: s.page.locator('.users-card-head', { hasText: 'anna' }) }).first();
    await anna.locator('.users-card-head').click();
    await s.page.waitForTimeout(1000);
    await s.page.mouse.move(1, 1);
    if (want('dashboard-settings-users')) {
      await scrollToTabs(s.page);
      await shot(s.page, 'dashboard-settings-users');
    }
    if (want('dashboard-settings-users-permissions')) {
      await element(anna.locator('.users-groups'), 'dashboard-settings-users-permissions');
    }
    await s.ctx.close();
  }

  // Home Assistant: der Fake-Companion wird gekoppelt, damit der Schalter fuer HTTP-Aktionen sichtbar ist.
  if (want('dashboard-settings-users-home-assistant')) {
    s = await session(1110, 1100);
    await pairCompanion(s.ctx);
    await tab(s.page, 'settings');
    await s.page.locator('#settings-panel [role="tab"][aria-controls="settings-users"]').click();
    await s.page.waitForTimeout(2000);
    await s.page.locator('button.users-tab[data-tab="accounts"]').click();
    await s.page.waitForSelector('[data-tour="companion-http"]', { timeout: 10000 });
    await s.page.mouse.move(1, 1);
    await element(s.page.locator('[data-tour="companion"]'), 'dashboard-settings-users-home-assistant');
    await s.ctx.close();
  }

  if (want('dashboard-automation-assistant')) {
    s = await session(1110, 900);
    await tab(s.page, 'automations');
    await s.page.locator('.auto-assist-open', { hasText: 'Assistant' }).click();
    await s.page.waitForTimeout(2000);
    await element(s.page.locator('dialog.auto-assist'), 'dashboard-automation-assistant');
    await s.ctx.close();
  }

  // Der Assistent in drei Stellungen, vor den Szenario-Blocken: die Vorlage "Zero feed-in" fehlt danach.
  for (const [name, template, heading] of [
    ['dashboard-automation-assistant-step', 'Zero feed-in', 'How tight should it regulate?'],
    ['dashboard-template-surplus-charging', 'Surplus charging', 'Start power'],
    ['dashboard-template-battery-tariff', 'Charge battery on low tariff', null],
  ]) {
    if (!want(name)) continue;
    s = await session(1110, 900);
    await tab(s.page, 'automations');
    if (await assistantStep(s.page, template, heading)) {
      await s.page.mouse.move(1, 1);
      // Das Sheet statt des Dialogs: der Dialog ist ein transparenter Rahmen und
      // laesst unter kurzen Schritten leere Flaeche mit der Seite dahinter stehen.
      await element(s.page.locator('dialog.auto-assist .auto-assist-sheet'), name);
    }
    await s.ctx.close();
  }

  if (want('dashboard-automation-scenario')) {
    s = await session(1110, 900);
    await tab(s.page, 'automations');
    await s.page.locator('#automations-tab-scenarios').click();
    await s.page.waitForTimeout(1500);
    if (await s.page.locator('li.auto-scenario').count() === 0) {
      // Die Demo hat kein Szenario: eins ueber den Assistenten anlegen und speichern.
      await createZeroFeedInScenario(s.page);
      await s.page.reload({ waitUntil: 'networkidle' });
      await s.page.waitForTimeout(2500);
        await tab(s.page, 'automations');
      await s.page.locator('#automations-tab-scenarios').click();
      await s.page.waitForTimeout(1500);
    }
    const card = s.page.locator('li.auto-scenario').first();
    // Ein frisch angelegtes Szenario ist schon aufgeklappt, dann gibt es keine Zeile zum Klicken.
    const row = card.locator('.auto-scenario-row');
    if (await row.count() > 0) await row.click();
    await s.page.waitForTimeout(1200);
    await s.page.mouse.move(1, 1);
    await element(card, 'dashboard-automation-scenario');
    await s.ctx.close();
  }

  if (want('dashboard-automation-scenario-editor')) {
    // Dasselbe Szenario wie oben, diesmal im Bearbeiten-Modus der Karte. Gespeichert wird nicht.
    s = await session(1110, 900);
    await tab(s.page, 'automations');
    await s.page.locator('#automations-tab-scenarios').click();
    await s.page.waitForTimeout(1500);
    if (await s.page.locator('li.auto-scenario').count() === 0) {
      await createZeroFeedInScenario(s.page);
      await s.page.reload({ waitUntil: 'networkidle' });
      await s.page.waitForTimeout(2500);
      await tab(s.page, 'automations');
      await s.page.locator('#automations-tab-scenarios').click();
      await s.page.waitForTimeout(1500);
    }
    const card = s.page.locator('li.auto-scenario').first();
    const row = card.locator('.auto-scenario-row');
    if (await row.count() > 0) await row.click();
    await s.page.waitForTimeout(1200);
    await card.locator('button.auto-btn-ghost').first().click();
    await s.page.waitForTimeout(1200);
    await s.page.mouse.move(1, 1);
    await element(card, 'dashboard-automation-scenario-editor');
    await s.ctx.close();
  }


  // Die Tour ist hier absichtlich sichtbar, sie ist der Gegenstand der Bilder.
  if (want('dashboard-onboarding-tour-welcome') || want('dashboard-onboarding-tour-step')) {
    // Das echte Changelog der Konsole rendern, damit die Demo Touren hat (sonst bleibt der Lauf leer).
    const render = await fetch(`${args.consoleUrl}/api/highlights/render`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ since: 'v0.10.8' }),
    });
    if (!render.ok) throw new Error(`Changelog rendern: HTTP ${render.status}`);
    s = await session(1280, 800, { tour: true });
    const started = await s.page.evaluate(() => Alpine.store('onboarding').start('news'));
    if (started !== true) {
      const info = await s.page.evaluate(() => ({ versions: Alpine.store('onboarding').exploreVersions.length, firstItems: Alpine.store('onboarding').exploreVersions[0]?.items?.length ?? null }));
      throw new Error(`Tour start('news') liefert ${JSON.stringify(started)}, exploreVersions: ${JSON.stringify(info)}`);
    }
    await s.page.waitForTimeout(2000);
    await s.page.getByText('There is something new to discover', { exact: true }).waitFor({ timeout: 5000 });
    await shot(s.page, 'dashboard-onboarding-tour-welcome');
    // Der Einfuehrungsschritt hat 'Start' statt 'Next', damit geht es zum ersten Schritt.
    await s.page.getByRole('button', { name: 'Start', exact: true }).click();
    await s.page.waitForTimeout(2500);
    await shot(s.page, 'dashboard-onboarding-tour-step');
    await s.page.evaluate(() => Alpine.store('onboarding').close());
    await s.ctx.close();
  }

  // Setup-Tour: der Startschritt, dann ein Schritt mitten drin (Theme).
  if (want('dashboard-onboarding-setup-start') || want('dashboard-onboarding-setup-step')) {
    s = await session(1280, 800, { tour: true });
    const started = await s.page.evaluate(() => Alpine.store('onboarding').start('setup', null, { all: true }));
    if (started !== true) throw new Error(`Tour start('setup') liefert ${JSON.stringify(started)}`);
    await s.page.waitForTimeout(2500);
    if (want('dashboard-onboarding-setup-start')) await shot(s.page, 'dashboard-onboarding-setup-start');
    const step = await s.page.evaluate(() => Alpine.store('onboarding').start('setup', 'theme', { all: true }));
    if (step !== true) throw new Error(`Tour start('setup', 'theme') liefert ${JSON.stringify(step)}`);
    await s.page.waitForTimeout(2500);
    if (want('dashboard-onboarding-setup-step')) await shot(s.page, 'dashboard-onboarding-setup-step');
    await s.page.evaluate(() => Alpine.store('onboarding').close());
    await s.ctx.close();
  }

  // Einzelne Karten des MQTT-Tabs, eingebunden in docs/dashboard/settings-mqtt.md.
  const mqttCards = [
    ['dashboard-settings-mqtt-sensors', 'Home Assistant & simulation'],
    ['dashboard-settings-mqtt-metrics', 'Publish system metrics'],
    ['dashboard-settings-mqtt-bridge', 'Mosquitto bridge status'],
  ];
  if (mqttCards.some(([name]) => want(name))) {
    s = await session(1110, 1800);
    await tab(s.page, 'settings');
    await s.page.locator('#settings-panel [role="tab"][aria-controls="settings-mqtt"]').click();
    await s.page.waitForTimeout(2000);
    for (const [name, title] of mqttCards) {
      if (!want(name)) continue;
      await element(s.page.locator('#settings-mqtt .setting-card', { has: s.page.getByRole('heading', { name: title }) }), name);
    }
    await s.ctx.close();
  }

  if (want('dashboard-update-preview')) {
    s = await session(1280, 600);
    await s.page.goto(`${args.url}/redeploy/`, { waitUntil: 'networkidle' });
    await s.page.waitForTimeout(8000);
    await shot(s.page, 'dashboard-update-preview');
    await s.ctx.close();
  }

  // Mint zuletzt, damit das Dashboard danach wieder im Standardschema steht.
  const themes = [
    ['dashboard-theme-blue', 'Power blue'],
    ['dashboard-theme-yellow', 'Signal yellow'],
    ['dashboard-theme-light', 'Daylight'],
    ['dashboard-theme-default-mint', 'Mint'],
  ];
  for (const [name, label] of themes) {
    if (!want(name)) continue;
    s = await session(1920, 997);
    await tab(s.page, 'settings');
    await s.page.locator('#settings-panel [role="tab"][aria-controls="settings-display"]').click();
    await s.page.waitForTimeout(1000);
    await s.page.locator('#settings-display').getByText(label, { exact: true }).first().click();
    await s.page.locator('#settings-save').click();
    await s.page.waitForTimeout(2500);
    await s.page.goto(`${args.url}/`, { waitUntil: 'networkidle' });
    await s.page.waitForTimeout(2500);
    await shot(s.page, name);
    await s.ctx.close();
  }
}

// Ganze Seite ab der Tab-Leiste, fuer die Uebersichtsbilder am Anfang einer Doku-Seite.
async function overviewShot(page, name) {
  await page.mouse.move(1, 1);
  await scrollToTabs(page);
  await shot(page, name);
}

// Uebersichtsbilder, die die Fixture von --docs brauchen.
async function overviewShowcase() {
  if (want('dashboard-automation-scenarios')) {
    const s = await session(1280, 900);
    await tab(s.page, 'automations');
    await s.page.locator('#automations-tab-scenarios').click();
    await s.page.waitForTimeout(1500);
    if (await s.page.locator('li.auto-scenario').count() === 0) {
      await createZeroFeedInScenario(s.page);
      await s.page.reload({ waitUntil: 'networkidle' });
      await s.page.waitForTimeout(2500);
      await tab(s.page, 'automations');
      await s.page.locator('#automations-tab-scenarios').click();
      await s.page.waitForTimeout(1500);
    }
    const row = s.page.locator('li.auto-scenario').first().locator('.auto-scenario-row');
    if (await row.count() > 0) await row.click();
    await s.page.waitForTimeout(1500);
    await overviewShot(s.page, 'dashboard-automation-scenarios');
    await s.ctx.close();
  }
  if (want('dashboard-energy')) {
    const s = await session(1110, 1000);
    await tab(s.page, 'energy');
    await overviewShot(s.page, 'dashboard-energy');
    await s.ctx.close();
  }
  if (want('dashboard-cards')) await cardsOverview();
}

// Eine eigene Layout-Seite mit verschiedenen Karten, danach wird das Layout wiederhergestellt.
async function cardsOverview() {
  const s = await session(1280, 1150);
  const api = `${args.url}/api/v1/layout`;
  const original = await (await s.ctx.request.get(api)).json();
  const csrf = (await (await s.ctx.request.get(`${args.url}/api/v1/auth/session`)).json()).csrf_token;
  const put = (doc) => s.ctx.request.put(api, { data: { version: doc.version, pages: doc.pages }, headers: { 'X-CSRF-Token': csrf } });
  const entries = [
    ['energy_ring', {}], ['battery_status', { display: 'column' }], ['diagnostics', {}],
    ['entity_value', { ref: 'bank_a_voltage' }],
    ['entity_group', { title: 'Battery banks', entity_refs: ['bank_a_voltage', 'bank_b_voltage', 'bank_soc'] }],
    ['device', { ref: 'wallbox', display: 'detail' }],
    ['energy_band', {}],
  ];
  const items = entries.map(([type, extra]) => ({
    id: `overview-${type}`, type, span: String(original.card_types[type].min_span), visible: true, ...extra,
  }));
  const page = { id: 'docs-overview', name: 'Cards', order: original.pages.length, groups: [{ id: 'docs-overview-all', name: 'Cards', items }] };
  const res = await put({ version: original.version, pages: [...original.pages, page] });
  if (!res.ok()) throw new Error(`Layout abgelehnt: ${res.status()} ${await res.text()}`);
  try {
    await s.page.goto(`${args.url}/`, { waitUntil: 'networkidle' });
    await s.page.waitForTimeout(2500);
    await s.page.locator('button.tab.is-page', { hasText: 'Cards' }).first().click();
    await s.page.waitForTimeout(5000);
    await overviewShot(s.page, 'dashboard-cards');
  } finally {
    const current = await (await s.ctx.request.get(api)).json();
    await put({ version: current.version, pages: original.pages });
    await s.ctx.close();
  }
}

// Die ganze Anordnung der Device Map ins Bild holen und dann zur Ecke unten
// links hin verkleinern: oben liegt die Werkzeugleiste ueber der Flaeche,
// rechts bei offenem Panel das Panel. ratio < 1 laesst dafuer Platz.
async function frameMap(page, ratio, padding = 40) {
  await page.evaluate(([r, pad]) => {
    const container = document.querySelector('#devicemap-panel [x-ref="canvas"]');
    const cy = container._cyreg.cy;
    cy.fit(cy.elements().filter(el => el.visible() && el.style('opacity') !== '0'), pad);
    cy.zoom({ level: cy.zoom() * r, renderedPosition: { x: 24, y: container.clientHeight - 24 } });
  }, [ratio, padding]);
  await page.waitForTimeout(800);
}

// Einzelbilder fuer docs/dashboard/energy.md: je Einstellung ein Ausschnitt
// statt einer ganzen Seite. Das Seed docs-screenshots bringt dafuer zwei
// Gruppen (Garage einzeln, Workshop als Ganzes) und eine eigene Kategorie mit.
async function element(locator, name) {
  await locator.screenshot({ path: path.join(args.out, `${name}.png`) });
  console.log('geschrieben:', name);
}

async function energyShowcase() {
  const names = ['dashboard-energy-plant', 'dashboard-energy-interpretation', 'dashboard-energy-roles', 'dashboard-energy-groups', 'dashboard-energy-categories'];
  if (!names.some(want)) return;
  const s = await session(1110, 1400);
  await tab(s.page, 'energy');
  if (want('dashboard-energy-plant')) await element(s.page.locator('.energy-plant'), 'dashboard-energy-plant');
  for (const section of ['interpretation', 'roles', 'groups', 'categories']) {
    const name = `dashboard-energy-${section}`;
    if (!want(name)) continue;
    const toggle = s.page.locator(`#energy-acc-${section}-toggle`);
    if (await toggle.getAttribute('aria-expanded') !== 'true') await toggle.click();
    await s.page.waitForTimeout(800);
    const box = await s.page.locator(`[data-energy-section="${section}"]`).boundingBox();
    // Die Rollentabelle ist lang, das Bild zeigt die Kacheln und die ersten Zeilen.
    const height = section === 'roles' ? Math.min(box.height, 640) : box.height;
    await s.page.evaluate(top => window.scrollTo(0, top), box.y + await s.page.evaluate(() => window.scrollY) - 8);
    await s.page.waitForTimeout(400);
    const fresh = await s.page.locator(`[data-energy-section="${section}"]`).boundingBox();
    await s.page.screenshot({ path: path.join(args.out, `${name}.png`), clip: { x: fresh.x, y: fresh.y, width: fresh.width, height } });
    console.log('geschrieben:', name);
  }
  await s.ctx.close();
}

// Das Geraete-Modal: breit mit Seitenleiste und Tabs, schmal als Akkordeon.
// Es zeigt das Geraet mit den meisten Entitaeten, damit Messwerte und
// Steuerung beide gefuellt sind. Ein Wert des Geraets (Inverter temperature) sendet
// nie, damit die Hinweisglocke im Kopf zu sehen ist.
async function deviceModalShowcase() {
  const names = ['dashboard-device-modal', 'dashboard-device-modal-narrow', 'dashboard-device-modal-manage'];
  if (!names.some(want)) return;
  for (const [name, width, height] of [['dashboard-device-modal', 1280, 900], ['dashboard-device-modal-narrow', 560, 900]]) {
    if (!want(name)) continue;
    const s = await session(width, height);
    await tab(s.page, 'devices');
    await s.page.locator('.compact-card:visible, .device-detail-trigger:visible').first().click();
    await s.page.waitForSelector('dialog#device-modal[open]');
    await s.page.waitForTimeout(2500);
    await element(s.page.locator('dialog#device-modal'), name);
    if (name === 'dashboard-device-modal' && want('dashboard-device-modal-manage')) {
      await s.page.locator('.device-modal-trigger').filter({ hasText: 'Analysis' }).first().click();
      await s.page.waitForTimeout(1200);
      // Das Fenster der Hinweisglocke ist offen und nennt den Hinweis in Kurzform.
      await s.page.locator('.device-modal-bell').click();
      await s.page.waitForTimeout(800);
      await element(s.page.locator('dialog#device-modal'), 'dashboard-device-modal-manage');
    }
    await s.ctx.close();
  }
}

// Der Layout-Editor im Einzelnen: Kartenoptionen als Ausschnitt, die Zielbreite als ganze Seite. Das Bild des Baustein-Fensters
// entsteht oben in `dashboard-layout-editor`.
async function layoutEditorShowcase() {
  const names = ['dashboard-layout-editor-options', 'dashboard-layout-editor-tablet'];
  if (!names.some(want)) return;
  const s = await session(1280, 900);
  await s.page.getByRole('button', { name: 'Edit', exact: true }).first().click();
  await s.page.waitForTimeout(2000);
  if (want('dashboard-layout-editor-tablet')) {
    await s.page.getByRole('button', { name: 'Tablet' }).first().click();
    await s.page.waitForTimeout(1200);
    await scrollToTabs(s.page);
    await shot(s.page, 'dashboard-layout-editor-tablet');
    await s.page.getByRole('button', { name: 'Editor width' }).first().click();
    await s.page.waitForTimeout(800);
  }
  if (want('dashboard-layout-editor-options')) {
    await s.page.locator('.layout-grid-item').first().hover();
    await s.page.locator('[data-role="options"]').first().click();
    await s.page.waitForTimeout(800);
    await element(s.page.locator('#layout-options-modal .layout-modal-sheet'), 'dashboard-layout-editor-options');
    await s.page.keyboard.press('Escape');
    await s.page.waitForTimeout(400);
  }
  await s.ctx.close();
}

async function deviceMapShowcase() {
  const names = ['dashboard-device-map-device-panel', 'dashboard-device-map-group-panel', 'dashboard-device-map-picker',
    'dashboard-device-map-view-menu', 'dashboard-device-map-filter-menu', 'dashboard-device-map-create-group', 'dashboard-device-map-category',
    'dashboard-device-map-balance', 'dashboard-device-map-dataflow', 'dashboard-device-map-switch-off',
    'dashboard-device-map-switch-channel', 'dashboard-device-map-sub-device'];
  if (!names.some(want)) return;
  const s = await session(1110, 928);
  await tab(s.page, 'devicemap');
  const map = (fn, arg) => s.page.evaluate(fn, arg);
  const stage = s.page.locator('#devicemap-panel .devicemap-stage');
  await scrollToTabs(s.page);
  if (want('dashboard-device-map-device-panel')) {
    await map(() => window.Alpine.$data(document.querySelector('#devicemap-panel')).openPanel('wallbox'));
    await s.page.waitForTimeout(1200);
    await frameMap(s.page, 0.75);
    await element(stage, 'dashboard-device-map-device-panel');
  }
  if (want('dashboard-device-map-group-panel') || want('dashboard-device-map-picker')) {
    await map(() => window.Alpine.$data(document.querySelector('#devicemap-panel')).openPanel('group:workshop'));
    await s.page.waitForTimeout(1200);
    await frameMap(s.page, 0.75);
    if (want('dashboard-device-map-group-panel')) await element(stage, 'dashboard-device-map-group-panel');
    if (want('dashboard-device-map-picker')) {
      await s.page.locator('.devicemap-panel[data-open="true"]').getByRole('button', { name: 'Add members' }).click();
      await s.page.waitForTimeout(800);
      await element(s.page.locator('#devicemap-panel dialog.device-picker'), 'dashboard-device-map-picker');
      await s.page.keyboard.press('Escape');
      await s.page.waitForTimeout(400);
    }
  }
  await map(() => window.Alpine.$data(document.querySelector('#devicemap-panel')).closePanel());
  await s.page.waitForTimeout(600);
  // Opens the wiring card of the edge between two nodes and frames both nodes.
  const openWiringCard = (a, b) => map(([a, b]) => {
    const panel = window.Alpine.$data(document.querySelector('#devicemap-panel'));
    const cy = document.querySelector('#devicemap-panel [x-ref="canvas"]')._cyreg.cy;
    const first = cy.getElementById(a);
    const second = cy.getElementById(b);
    const edge = first.edgesWith(second).filter('.devicemap-wiring')[0];
    panel.selectedEdge = {id: edge.id(), source: edge.data('source'), target: edge.data('target'), overrideId: edge.data('overrideId') || null, membership: edge.data('membership') || null};
    cy.edges().removeClass('devicemap-selected-edge');
    edge.addClass('devicemap-selected-edge');
    // The card opens to the right of the edge midpoint, so the labels on the
    // left of the pair stay uncovered.
    cy.fit(first.union(second), 120);
    panel.openWiringPopover(edge.renderedMidpoint());
  }, [a, b]);
  if (want('dashboard-device-map-switch-off')) {
    // Plug Balcony is switched off: the wiring card of its edge to the
    // inverter is open, the view is framed on that pair and its neighbours.
    await openWiringCard('plug_balkon', 'balkon_kraftwerk');
    await s.page.waitForTimeout(1200);
    await element(stage, 'dashboard-device-map-switch-off');
    await map(() => window.Alpine.$data(document.querySelector('#devicemap-panel')).clearEdgeSelection());
    await s.page.waitForTimeout(600);
  }
  if (want('dashboard-device-map-switch-channel')) {
    // Channel 2 of Cellar Relay is off: its edge to the dehumidifier is cut,
    // the card shows the switch state and the cause above the link.
    await openWiringCard('relais_keller', 'plug_entfeuchter');
    await s.page.waitForTimeout(1200);
    await element(stage, 'dashboard-device-map-switch-channel');
    await map(() => window.Alpine.$data(document.querySelector('#devicemap-panel')).clearEdgeSelection());
    await s.page.waitForTimeout(600);
  }
  if (want('dashboard-device-map-sub-device')) {
    // The sub-device Washing machine hangs on the power value of the dehumidifier
    // plug: its panel is open, the view is framed on the pair and the arrows are curved (local only, not saved).
    await map(() => {
      const panel = window.Alpine.$data(document.querySelector('#devicemap-panel'));
      const cy = document.querySelector('#devicemap-panel [x-ref="canvas"]')._cyreg.cy;
      window.__prevEdgeStyle = panel.view.edge_style;
      panel.setEdgeStyle('curved');
      panel.openPanel('sub:waschmaschine');
      // Frame the pair in the part of the stage the open panel leaves free.
      const bb = cy.getElementById('sub:waschmaschine').union(cy.getElementById('plug_entfeuchter')).boundingBox();
      const free = cy.width() - 400;
      const zoom = Math.min(free / (bb.w + 200), cy.height() / (bb.h + 260), 1.1);
      cy.zoom(zoom);
      cy.pan({x: (free - (bb.x1 + bb.x2) * zoom) / 2, y: (cy.height() - (bb.y1 + bb.y2) * zoom) / 2});
      panel.unsaved = false;
      panel.placedCount = 0;
    });
    await s.page.waitForTimeout(1200);
    await element(stage, 'dashboard-device-map-sub-device');
    await map(() => {
      const panel = window.Alpine.$data(document.querySelector('#devicemap-panel'));
      panel.closePanel();
      panel.setEdgeStyle(window.__prevEdgeStyle);
      panel.unsaved = false;
    });
    await s.page.waitForTimeout(600);
  }
  if (want('dashboard-device-map-view-menu') || want('dashboard-device-map-filter-menu')) {
    // The fixture map has no position for the own node yet, so the map places
    // it and marks the positions unsaved. The menus are shot without that hint.
    await map(() => {
      const panel = window.Alpine.$data(document.querySelector('#devicemap-panel'));
      panel.placedCount = 0;
      panel.unsaved = false;
    });
    await s.page.waitForTimeout(300);
  }
  if (want('dashboard-device-map-view-menu')) {
    await s.page.locator('#devicemap-view-menu-toggle').click();
    await s.page.waitForTimeout(600);
    const toolbar = await s.page.locator('#devicemap-panel .devicemap-toolbar').boundingBox();
    const menu = await s.page.locator('#devicemap-view-menu').boundingBox();
    const x = Math.min(toolbar.x, menu.x) - 8;
    const y = toolbar.y - 8;
    await s.page.screenshot({ path: path.join(args.out, 'dashboard-device-map-view-menu.png'),
      clip: { x, y, width: Math.max(toolbar.x + toolbar.width, menu.x + menu.width) + 8 - x, height: menu.y + menu.height + 8 - y } });
    console.log('geschrieben: dashboard-device-map-view-menu');
    await s.page.locator('#devicemap-view-menu-toggle').click();
    await s.page.waitForTimeout(400);
  }
  if (want('dashboard-device-map-filter-menu')) {
    await s.page.locator('#devicemap-filter-toggle').click();
    await s.page.waitForTimeout(600);
    const toolbar = await s.page.locator('#devicemap-panel .devicemap-toolbar').boundingBox();
    const menu = await s.page.locator('#devicemap-filter-menu').boundingBox();
    const x = Math.min(toolbar.x, menu.x) - 8;
    const y = toolbar.y - 8;
    await s.page.screenshot({ path: path.join(args.out, 'dashboard-device-map-filter-menu.png'),
      clip: { x, y, width: Math.max(toolbar.x + toolbar.width, menu.x + menu.width) + 8 - x, height: menu.y + menu.height + 8 - y } });
    console.log('geschrieben: dashboard-device-map-filter-menu');
    await s.page.locator('#devicemap-filter-toggle').click();
    await s.page.waitForTimeout(400);
  }
  if (want('dashboard-device-map-create-group')) {
    await map(() => window.Alpine.$data(document.querySelector('#devicemap-panel')).openGroupDialog());
    await s.page.waitForTimeout(500);
    await s.page.locator('#devicemap-panel dialog[open] input').fill('Garden');
    await element(s.page.locator('#devicemap-panel dialog[open]'), 'dashboard-device-map-create-group');
    await s.page.keyboard.press('Escape');
    await s.page.waitForTimeout(400);
  }
  if (want('dashboard-device-map-category')) {
    await map(() => window.Alpine.$data(document.querySelector('#devicemap-panel')).openCategoryDialog());
    await s.page.waitForTimeout(500);
    await s.page.locator('#devicemap-panel dialog[open] input').first().fill('Pool pump');
    await element(s.page.locator('#devicemap-panel dialog[open]'), 'dashboard-device-map-category');
    await s.page.keyboard.press('Escape');
    await s.page.waitForTimeout(400);
  }
  // Die Ebenen zuletzt: sie platzieren neue Knoten, gespeichert wird nur,
  // damit das Bild ohne den Hinweis auf ungespeicherte Positionen auskommt.
  for (const [name, layers] of [['dashboard-device-map-balance', ['balance']], ['dashboard-device-map-dataflow', ['data']]]) {
    if (!want(name)) continue;
    for (const [layer, label] of [['balance', 'Roles'], ['data', 'Data flow']]) {
      const on = await map(id => window.Alpine.$data(document.querySelector('#devicemap-panel')).view.layers[id], layer);
      if (on === layers.includes(layer)) continue;
      await s.page.locator('#devicemap-panel .devicemap-toolbar').getByRole('button', { name: label }).click();
      await s.page.waitForTimeout(2500);
    }
    await map(() => window.Alpine.$data(document.querySelector('#devicemap-panel')).save());
    await s.page.waitForTimeout(1000);
    await frameMap(s.page, 1, 64);
    await element(stage, name);
  }
  await s.ctx.close();
}

// Wartet auf den Anker eines Bildes. Fehlt er, bricht der Lauf mit dem Bildnamen ab.
// "attached" statt "visible", weil Lernwerte in eingeklappten Regeln verborgen sind.
async function need(locator, name, what) {
  await locator.first().waitFor({ state: 'attached', timeout: 20000 }).catch(() => { throw new Error(`${name}: ${what} fehlt`); });
}

// Eine Sitzung je Bild, die Sitzung schliesst auch bei einem Fehler.
async function learningShot(name, width, height, run) {
  if (!want(name)) return;
  const s = await session(width, height);
  // Warnmeldungen und die schwebende Aktionsleiste stoeren in allen Lernbildern.
  const hide = '.notification-toasts, .energy-actionbar-dock { display: none !important; }';
  await s.ctx.addInitScript((css) => {
    document.addEventListener('DOMContentLoaded', () => {
      const st = document.createElement('style');
      st.textContent = css;
      document.head.appendChild(st);
    });
  }, hide);
  await s.page.addStyleTag({ content: hide });
  try {
    await run(s.page, name);
  } finally {
    await s.ctx.close();
  }
}

// Schaltet die Ansicht ueber den Reiter mit dem data-tour-Anker (role="tab") um.
async function monitoringView(page, name, tourId) {
  const button = page.locator(`#monitoring-panel [data-tour="${tourId}"]`);
  await need(button, name, `[data-tour="${tourId}"]`);
  await button.click();
  await page.waitForTimeout(2000);
}

// Die sichtbare Ansicht des Monitorings (Meldungen, Lernwerte oder Prognose).
function monitoringContent(page) {
  return page.locator('#monitoring-panel .monitoring-view:visible');
}

async function settingsPage(page, id) {
  await tab(page, 'settings');
  await page.locator(`#settings-panel [role="tab"][aria-controls="${id}"]`).click();
  await page.waitForTimeout(2000);
  await page.mouse.move(1, 1);
}

// Die Bilder der Lernfunktionen fuer die dauerhafte Demo (demo/demo.sh --reset).
async function learning() {
  await learningShot('dashboard-monitoring-notices', 1280, 900, async (page, name) => {
    await tab(page, 'monitoring');
    const list = page.locator('[data-tour="monitoring-list"]');
    await need(list, name, '[data-tour="monitoring-list"]');
    await need(list.locator('.monitoring-li'), name, 'erste Meldung (.monitoring-li)');
    await list.locator('.monitoring-li').first().click();
    await page.waitForTimeout(1500);
    await page.mouse.move(1, 1);
    const box = monitoringContent(page);
    await need(box, name, '#monitoring-panel .monitoring-view');
    await element(box, name);
  });

  await learningShot('dashboard-monitoring-learned', 1280, 900, async (page, name) => {
    await tab(page, 'monitoring');
    await monitoringView(page, name, 'monitoring-learned');
    await page.mouse.move(1, 1);
    const box = monitoringContent(page);
    await need(box, name, '#monitoring-panel .monitoring-view:visible');
    await element(box, name);
  });

  await learningShot('dashboard-monitoring-forecast', 1280, 1100, async (page, name) => {
    await tab(page, 'monitoring');
    await monitoringView(page, name, 'monitoring-forecast');
    await page.mouse.move(1, 1);
    const box = monitoringContent(page);
    await need(box, name, '#monitoring-panel .monitoring-view:visible');
    await element(box, name);
  });

  await learningShot('dashboard-automation-suggestions', 1280, 900, async (page, name) => {
    await tab(page, 'automations');
    const band = page.locator('[data-tour="auto-learn-band"]');
    await need(band, name, '[data-tour="auto-learn-band"]');
    await need(band.locator('.auto-learn-tile'), name, 'erste Karte (.auto-learn-tile)');
    await band.locator('.auto-learn-tile').first().click();
    await page.waitForTimeout(1500);
    await page.mouse.move(1, 1);
    await element(band, name);
  });

  await learningShot('dashboard-automation-finding-popover', 1280, 900, async (page, name) => {
    // Die Demo bekommt die Lernregeln ueber die Konsole, danach die Seite neu laden.
    const inserted = await fetch(`${args.consoleUrl}/api/autolearn/insert_all`, {
      method: 'POST', headers: { 'content-type': 'application/json' }, body: '{}',
    });
    if (!inserted.ok) throw new Error(`Lernregeln einfuegen: HTTP ${inserted.status}`);
    await page.reload({ waitUntil: 'networkidle' });
    await page.waitForTimeout(2500);
    await tab(page, 'automations');
    await page.locator('#automations-tab-rules').click();
    await page.waitForTimeout(1000);
    // Nur die Marken der Regeln, sichtbar: Szenarien haben eigene Marken, die hier verborgen sind.
    const mark = page.locator('[data-tour="rule-item"] .auto-learn-mark:visible').first();
    await need(mark, name, '.auto-learn-mark');
    await mark.click();
    await page.waitForTimeout(1200);
    await page.mouse.move(1, 1);
    // Mehrere Popover tragen den Anker, das erste sichtbare ist das geoeffnete.
    const pop = page.locator('[data-tour="rule-finding-pop"]:visible').first();
    await need(pop, name, '[data-tour="rule-finding-pop"]');
    await element(pop, name);
  });

  await learningShot('dashboard-automation-learned-value', 1280, 900, async (page, name) => {
    await tab(page, 'automations');
    await page.locator('#automations-tab-rules').click();
    await page.waitForTimeout(1000);
    // Die Demo-Regel mit einem gelernten Zeitfenster. Aufgeklappt zeigt sie den Lernwert,
    // sonst wird ihr Bearbeiten-Modus geoeffnet.
    const item = page.locator('[data-tour="rule-item"]', { hasText: 'Balkonsteckdose zur üblichen Zeit aus' }).first();
    await need(item, name, 'Regel Balkonsteckdose zur üblichen Zeit aus');
    await item.locator('.automation-rule-head').first().click();
    await page.waitForTimeout(1200);
    const learned = item.locator('[data-tour="rule-learned-value"]');
    if (await learned.count() === 0 || !await learned.first().isVisible()) {
      const edit = item.getByRole('button', { name: 'Edit', exact: true }).first();
      if (await edit.count()) await edit.click();
      else await item.locator('.automation-rule-head button[aria-pressed]').first().click();
      await page.waitForTimeout(1500);
    }
    await need(learned, name, '[data-tour="rule-learned-value"] in der Regel');
    await page.mouse.move(1, 1);
    await element(item, name);
  });

  await learningShot('dashboard-efficiency', 1280, 1100, async (page, name) => {
    await tab(page, 'efficiency');
    await need(page.locator('[data-tour="efficiency-page"]'), name, '[data-tour="efficiency-page"]');
    const chain = page.locator('.efficiency-item', { hasText: 'Balkonspeicher' }).first();
    await need(chain, name, 'Kette Balkonspeicher (.efficiency-item)');
    await chain.click();
    await page.waitForTimeout(2500);
    await page.mouse.move(1, 1);
    await scrollToTabs(page);
    await shot(page, name);
  });

  await learningShot('dashboard-energy-chains', 1280, 900, async (page, name) => {
    await tab(page, 'energy');
    const toggle = page.locator('[data-tour="energy-chains-toggle"]');
    await need(toggle, name, '[data-tour="energy-chains-toggle"]');
    if (await toggle.getAttribute('aria-expanded') !== 'true') await toggle.click();
    await page.waitForTimeout(1200);
    await page.mouse.move(1, 1);
    const section = page.locator('[data-tour="energy-chains"]');
    await need(section, name, '[data-tour="energy-chains"]');
    await element(section, name);
  });

  await learningShot('dashboard-device-map-losses', 1280, 928, async (page, name) => {
    await tab(page, 'devicemap');
    const losses = page.locator('[data-tour="devicemap-layer-losses"]');
    await need(losses, name, '[data-tour="devicemap-layer-losses"]');
    if (await losses.getAttribute('aria-pressed') !== 'true') await losses.click();
    await page.waitForTimeout(2500);
    // Toasts schliessen und die Hinweise zu neuen Positionen ausblenden, wie bei den Ebenen-Bildern.
    await page.locator('.notification-toasts button').evaluateAll((bs) => bs.forEach((b) => b.click())).catch(() => {});
    await page.waitForTimeout(500);
    await page.evaluate(() => {
      const panel = window.Alpine.$data(document.querySelector('#devicemap-panel'));
      panel.placedCount = 0;
      panel.unsaved = false;
    });
    await page.mouse.move(1, 1);
    // Ausschnitt auf die Knoten, an denen Verluste stehen. Oben bleibt Platz fuer die Werkzeugleiste.
    const framed = await page.evaluate(() => {
      const cy = document.querySelector('#devicemap-panel [x-ref="canvas"]')._cyreg.cy;
      const nodes = cy.elements('.devicemap-loss').connectedNodes();
      if (nodes.length === 0) return 0;
      cy.fit(nodes, 110);
      cy.zoom({ level: Math.min(cy.zoom(), 1.6), renderedPosition: { x: cy.width() / 2, y: cy.height() / 2 } });
      cy.panBy({ x: 0, y: 40 });
      return nodes.length;
    });
    if (framed === 0) throw new Error(`${name}: keine Verlustkanten (.devicemap-loss)`);
    await page.waitForTimeout(800);
    await element(page.locator('#devicemap-panel .devicemap-stage'), name);
  });

  await learningShot('dashboard-settings-learning', 1280, 1000, async (page, name) => {
    await settingsPage(page, 'settings-general');
    // Der schwebende Speichern-Knopf verdeckt die Karte.
    const record = page.locator('[data-tour="learning-record"]');
    await need(record, name, '[data-tour="learning-record"]');
    await element(record, name);
  });

  await learningShot('dashboard-settings-network', 1280, 1000, async (page, name) => {
    await settingsPage(page, 'settings-network');
    const overview = page.locator('[data-tour="network-overview"]');
    await need(overview, name, '[data-tour="network-overview"]');
    await element(overview, name);
  });

  await learningShot('dashboard-settings-storage', 1280, 1100, async (page, name) => {
    await settingsPage(page, 'settings-storage');
    const overview = page.locator('[data-tour="storage-overview"]');
    await need(overview, name, '[data-tour="storage-overview"]');
    await element(overview, name);
  });

  await learningShot('dashboard-settings-performance', 1280, 1100, async (page, name) => {
    await settingsPage(page, 'settings-performance');
    await scrollToTabs(page);
    await shot(page, name);
  });

  await learningShot('dashboard-monitoring', 1280, 1000, async (page, name) => {
    await tab(page, 'monitoring');
    const items = page.locator('[data-tour="monitoring-list"] .monitoring-li');
    await need(items, name, 'erste Meldung (.monitoring-li)');
    await items.first().click();
    await page.waitForTimeout(1500);
    await overviewShot(page, name);
  });

  await learningShot('dashboard-learning-results', 1280, 900, async (page, name) => {
    await tab(page, 'monitoring');
    await page.locator('#monitoring-panel').getByRole('button', { name: /^\s*Results check/ }).first().click();
    await page.waitForTimeout(1000);
    const items = page.locator('[data-tour="monitoring-list"] .monitoring-li:visible');
    await need(items, name, 'Meldung der Ergebnispruefung');
    await items.first().click();
    await page.waitForTimeout(1500);
    await overviewShot(page, name);
  });

  await learningShot('dashboard-what-is-learned', 1280, 1000, async (page, name) => {
    await tab(page, 'monitoring');
    await monitoringView(page, name, 'monitoring-learned');
    // Eine Zeile oeffnet den Jahresverlauf.
    await monitoringContent(page).getByText('Plug Balcony', { exact: true }).first().click();
    await page.waitForTimeout(1500);
    await overviewShot(page, name);
  });

  for (const [name, id] of [['dashboard-settings', 'settings-display'], ['dashboard-settings-storage-page', 'settings-storage'],
    ['dashboard-settings-learning-page', 'settings-general'], ['dashboard-settings-network-page', 'settings-network']]) {
    await learningShot(name, 1280, 1000, async (page) => {
      await settingsPage(page, id);
      if (id === 'settings-storage') {
        // Die Demo laeuft nicht auf einer SD-Karte, die Karte zeigte nur "nicht verfuegbar".
        await page.locator('#settings-storage .setting-card', { has: page.getByRole('heading', { name: 'Storage health' }) })
          .evaluateAll((cards) => cards.forEach((c) => { c.style.display = 'none'; }));
      }
      await overviewShot(page, name);
    });
  }

  // Nach den Bildern ohne Zusatzregeln: das Einfuegen aendert die Demo.
  await learningShot('dashboard-automation-rules', 1280, 1000, async (page, name) => {
    await insertLearningRules(page);
    await overviewShot(page, name);
  });

  await learningShot('dashboard-automation-rule-check', 1280, 1100, async (page, name) => {
    await insertLearningRules(page);
    await scrollToTabs(page);
    const item = page.locator('[data-tour="rule-item"]', { has: page.locator('.auto-learn-mark:visible') }).first();
    const mark = item.locator('.auto-learn-mark:visible').first();
    await need(mark, name, '.auto-learn-mark');
    await mark.click();
    await page.waitForTimeout(1200);
    await page.mouse.move(1, 1);
    // Die Regelzeile mit der Marke und das ganze Popover, mit etwas Rand.
    const pop = page.locator('[data-tour="rule-finding-pop"]:visible').first();
    await need(pop, name, '[data-tour="rule-finding-pop"]');
    const row = await item.locator('.automation-rule-head').first().boundingBox();
    const box = await pop.boundingBox();
    const x = Math.min(row.x, box.x) - 16;
    const y = row.y - 16;
    const width = Math.max(row.x + row.width, box.x + box.width) + 16 - x;
    const height = box.y + box.height + 16 - y;
    await page.screenshot({ path: path.join(args.out, `${name}.png`), clip: { x, y, width, height } });
    console.log('geschrieben:', name);
  });

  await learningShot('dashboard-automation-learning', 1280, 1000, async (page, name) => {
    await tab(page, 'automations');
    const tiles = page.locator('[data-tour="auto-learn-band"] .auto-learn-tile');
    await need(tiles, name, 'erste Karte (.auto-learn-tile)');
    await tiles.first().click();
    await page.waitForTimeout(1500);
    await overviewShot(page, name);
  });

  await learningShot('dashboard-automation-learned-values', 1280, 1000, async (page, name) => {
    await insertLearningRules(page);
    const item = page.locator('[data-tour="rule-item"]', { hasText: 'Balkonsteckdose zur üblichen Zeit aus' }).first();
    await need(item, name, 'Regel Balkonsteckdose zur üblichen Zeit aus');
    await item.locator('.automation-rule-head').first().click();
    await page.waitForTimeout(1500);
    await page.mouse.move(1, 1);
    await page.evaluate((el) => window.scrollTo(0, el.getBoundingClientRect().top + window.scrollY - 12), await item.elementHandle());
    await page.waitForTimeout(600);
    await shot(page, name);
  });
}

// Fuegt die Lernregeln ueber die Konsole ein und oeffnet die Einzelregeln.
async function insertLearningRules(page) {
  const inserted = await fetch(`${args.consoleUrl}/api/autolearn/insert_all`, {
    method: 'POST', headers: { 'content-type': 'application/json' }, body: '{}',
  });
  if (!inserted.ok) throw new Error(`Lernregeln einfuegen: HTTP ${inserted.status}`);
  await page.reload({ waitUntil: 'networkidle' });
  await page.waitForTimeout(2500);
  await tab(page, 'automations');
  await page.locator('#automations-tab-rules').click();
  await page.waitForTimeout(1500);
}

// Eine Karte je Typ in ihrer Mindestbreite (min_span Spalten) auf einer
// eigenen Layout-Seite. Die Spalten werden auf das Rastermindestmass 18rem
// festgesetzt, Karten mit fills_height auf ihre Mindesthoehe. Karten ohne
// fills_height nehmen ihre Inhaltshoehe, mindestens min_height. Die
// Spannen werden fest gesetzt, sonst dehnt layout-fill.js eine Karte in
// eine Zeilenluecke.
async function cards() {
  args.recordMinutes ??= 16;
  const s = await session(1500, 1200);
  const api = `${args.url}/api/v1/layout`;
  const original = await (await s.ctx.request.get(api)).json();
  const csrf = (await (await s.ctx.request.get(`${args.url}/api/v1/auth/session`)).json()).csrf_token;
  const put = (doc) => s.ctx.request.put(api, { data: { version: doc.version, pages: doc.pages }, headers: { 'X-CSRF-Token': csrf } });
  const types = original.card_types;
  const entries = [
    ['energy_status', {}], ['energy_flow', {}], ['energy_ring', {}], ['energy_schema', {}],
    ['energy_band', {}], ['energy_day', {}], ['energy_board', {}], ['energy_stats', {}],
    ['battery_status', { display: 'column' }],
    ['battery_status:trajectory', { type: 'battery_status', display: 'trajectory' }],
    ['history_view', { title: 'PV and grid', history_range_hours: '1', history_series: ['role:pv', 'role:grid'] }],
    ['diagnostics', {}],
    ['entity_value', { ref: 'bank_a_voltage' }],
    ['entity_group', { title: 'Battery banks', entity_refs: ['bank_a_voltage', 'bank_b_voltage', 'bank_soc'] }],
    ['device', { ref: 'wallbox', display: 'detail' }],
    ['device:compact', { type: 'device', ref: 'wallbox', display: 'compact' }],
  ];
  const items = entries.map(([key, extra]) => ({
    id: `cards-${key.replace(':', '-')}`, type: key.split(':')[0], span: String(types[key].min_span), visible: true, ...extra,
  }));
  const page = { id: 'docs-cards', name: 'Cards', order: original.pages.length, groups: [{ id: 'docs-cards-all', name: 'Cards', items }] };
  const res = await put({ version: original.version, pages: [...original.pages, page] });
  if (!res.ok()) throw new Error(`Layout abgelehnt: ${res.status()} ${await res.text()}`);
  try {
    await s.page.goto(`${args.url}/`, { waitUntil: 'networkidle' });
    console.log(`zeichne den Verlauf ${args.recordMinutes} min auf ...`);
    await s.page.waitForTimeout(args.recordMinutes * 60 * 1000);
    await s.page.locator('button.tab.is-page', { hasText: 'Cards' }).first().click();
    await s.page.waitForTimeout(4000);
    await s.page.addStyleTag({ content: `
      #overview-panel .layout-grid { grid-template-columns: repeat(auto-fill, 18rem) !important; align-items: start !important; }
      #overview-panel .layout-grid-item[data-fills-height="true"] { height: var(--card-min-height); }
      #overview-panel .layout-grid-item-1 { grid-column: span 1 !important; }
      #overview-panel .layout-grid-item-2 { grid-column: span 2 !important; }` });
    await s.page.waitForTimeout(2500);
    for (const [key] of entries) {
      const name = `dashboard-card-${key.replace(/[:_]/g, '-')}`;
      const item = s.page.locator(`[data-layout-item-id="cards-${key.replace(':', '-')}"]`);
      await item.scrollIntoViewIfNeeded();
      await s.page.waitForTimeout(500);
      await element(item, name);
    }
  } finally {
    await put(original);
    await s.ctx.close();
  }
}

try {
  if (args.history) await history();
  else if (args.cards) await cards();
  else if (args.learning) await learning();
  else await all();
} finally {
  await browser.close();
}
