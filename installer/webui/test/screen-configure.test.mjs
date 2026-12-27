import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import vm from 'node:vm';
import { fileURLToPath } from 'node:url';
import { normalizeSelector, outsideBlocks, parseCss, templateBlocks } from './helpers/css.mjs';
import { mountScreen, realCatalog, fakeShell } from './helpers/mount.mjs';
import { loadScripts } from './helpers/load.mjs';
import { until } from './helpers/until.mjs';
import { MANIFEST, SELECTION, MODULE_MANIFEST, MODULE_SELECTION } from './helpers/fixtures.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));

async function mount(options = {}) {
  const mounted = mountScreen('screen-configure.js', 'screenConfigure', Object.assign({
    scripts: ['services.js', 'polling-form.js'],
    catalog: realCatalog('de'),
    responses: {
      'GET /api/manifest': MANIFEST,
      'GET /api/selection': SELECTION,
      'PUT /api/selection': (body) => ({ source: 'node', steps: body.steps }),
      'POST /api/run': { run_id: 'run-1', seq: 3 },
    },
  }, options, { shell: Object.assign({ screen: 'configure', connected: true }, options.shell) }));
  await mounted.screen.init();
  return mounted;
}

function fillSecrets(screen) {
  screen.mqttPassword = 'mqtt-geheim';
  screen.adminPassword = 'admin-geheim';
}

test('init nimmt Vorgaben aus dem Manifest und die Auswahl vom Wirt', async () => {
  const { screen, shell } = await mount();
  assert.equal(screen.mqttUser, 'energynode');
  assert.equal(screen.targetUser, 'energynode');
  assert.equal(screen.targetBase, '/home/energynode');
  assert.equal(screen.steps['82'], false);
  assert.equal(shell.shared.manifest, MANIFEST);
  assert.equal(shell.shared.selection, SELECTION);
});

test('was die Shell schon kennt, wird nicht noch einmal geholt', async () => {
  const { calls } = await mount({ shell: { shared: { manifest: MANIFEST, selection: SELECTION } } });
  assert.deepEqual(calls, []);
});

test('ohne beide Passwoerter startet nichts', async () => {
  const { screen } = await mount();
  assert.equal(screen.canStart, false);
  screen.mqttPassword = 'x';
  assert.equal(screen.canStart, false);
  screen.adminPassword = 'y';
  assert.equal(screen.canStart, true);
});

test('Weiter reicht die Eingaben an das Dashboard weiter, ohne etwas zu schicken', async () => {
  const { screen, shell, calls } = await mount();
  fillSecrets(screen);
  screen.steps['40'] = false;
  screen.start();

  assert.deepEqual(calls.map((call) => call.key), ['GET /api/manifest', 'GET /api/selection']);
  assert.equal(shell.screen, 'dashboard');
  assert.equal(shell.installInput.steps['40'], false);
  assert.equal(shell.installInput.mqttPassword, 'mqtt-geheim');
  assert.equal(shell.installInput.adminPassword, 'admin-geheim');
  assert.equal(shell.installInput.targetBase, '/home/energynode');
  assert.equal(shell.mutating, false);
  assert.equal(JSON.stringify(shell.shared).includes('geheim'), false, 'kein Passwort in shared');
});

test('canStart bleibt wahr bei leerem Hotspot-Passwort', async () => {
  const { screen } = await mount();
  fillSecrets(screen);
  screen.hotspotPassword = '';
  assert.equal(screen.canStart, true);
});

test('canStart ist falsch bei 7 Zeichen im Hotspot-Passwort', async () => {
  const { screen } = await mount();
  fillSecrets(screen);
  screen.hotspotPassword = 'abcdefg';
  assert.equal(screen.canStart, false);
});

test('canStart ist wahr bei 8 Zeichen mit Leerzeichen im Hotspot-Passwort', async () => {
  const { screen } = await mount();
  fillSecrets(screen);
  screen.hotspotPassword = 'ab cd ef';
  assert.equal(screen.canStart, true);
});

test('canStart ist wahr bei 64 Hex-Ziffern und falsch bei 64 Nicht-Hex-Zeichen', async () => {
  const { screen } = await mount();
  fillSecrets(screen);
  screen.hotspotPassword = 'a'.repeat(64);
  assert.equal(screen.canStart, true);
  screen.hotspotPassword = 'z'.repeat(64);
  assert.equal(screen.canStart, false);
});

test('start gibt hotspotPassword in installInput weiter', async () => {
  const { screen, shell } = await mount();
  fillSecrets(screen);
  screen.hotspotPassword = 'hotspot-geheim';
  screen.start();
  assert.equal(shell.installInput.hotspotPassword, 'hotspot-geheim');
});

test('ohne beide Passwoerter geht Weiter nicht weiter', async () => {
  const { screen, shell } = await mount();
  screen.mqttPassword = 'x';
  screen.start();
  assert.equal(shell.screen, 'configure');
  assert.ok(!shell.installInput);
});

test('Zurueck vom Dashboard stellt Auswahl und Passwoerter wieder her', async () => {
  const kept = { steps: Object.assign({}, SELECTION.steps, { 40: false }), mqttPassword: 'mqtt-geheim', adminPassword: 'admin-geheim' };
  const { screen } = await mount({ shell: { installInput: kept } });
  assert.equal(screen.steps['40'], false);
  assert.equal(screen.mqttPassword, 'mqtt-geheim');
  assert.equal(screen.adminPassword, 'admin-geheim');
});

test('Zurueck vom Dashboard stellt das Hotspot-Passwort wieder her', async () => {
  const kept = { steps: Object.assign({}, SELECTION.steps), mqttPassword: 'mqtt-geheim', adminPassword: 'admin-geheim', hotspotPassword: 'hotspot-geheim' };
  const { screen } = await mount({ shell: { installInput: kept } });
  assert.equal(screen.hotspotPassword, 'hotspot-geheim');
});

test('Zurueck aus der Konfiguration verwirft die gemerkten Eingaben', async () => {
  const { screen, shell } = await mount({ shell: { installInput: { steps: {} } } });
  screen.back();
  assert.equal(shell.installInput, null);
});

test('im Nur-Dienste-Modus speichert apply und kehrt in die Vorschau zurueck', async () => {
  const { screen, shell, calls } = await mountModules({ shell: { entry: 'redeploy', shared: { servicesOnly: true } } });
  assert.equal(screen.servicesOnly, true);
  assert.equal(screen.canApply, true);
  screen.toggleModule(moduleOf(screen, '82'));
  await screen.apply();
  assert.equal(calls.at(-1).key, 'PUT /api/selection');
  assert.equal(calls.at(-1).body.steps['82'], true);
  assert.equal(shell.shared.selection.steps['82'], true);
  assert.equal(shell.shared.servicesOnly, false);
  assert.equal(shell.screen, 'preview');
  assert.equal(shell.dir, 'back');
});

test('Zurueck fuehrt je nach Modus in die Vorpruefung oder die Vorschau', async () => {
  const install = await mount();
  install.screen.back();
  assert.equal(install.shell.screen, 'precheck');

  const redeploy = await mount({ shell: { shared: { servicesOnly: true } } });
  redeploy.screen.back();
  assert.equal(redeploy.shell.screen, 'preview');
  assert.equal(redeploy.shell.shared.servicesOnly, false);
});

test('ein allgemeines Bundle ohne Ziel nimmt den SSH-Benutzer und sein Heimatverzeichnis', async () => {
  const generic = Object.assign({}, MANIFEST);
  delete generic.target_user;
  delete generic.target_base;
  const { screen } = await mount({
    responses: {
      'GET /api/manifest': generic,
      'GET /api/selection': SELECTION,
      'PUT /api/selection': (body) => ({ source: 'node', steps: body.steps }),
      'POST /api/run': { run_id: 'run-1', seq: 3 },
    },
    shell: { shared: { target: { host: 'knoten', user: 'orgelbau' } } },
  });
  assert.equal(screen.targetUser, 'orgelbau');
  assert.equal(screen.targetBase, '/home/orgelbau');
  assert.equal(screen.mqttUser, 'orgelbau');
});

test('der Shelly-Webhook folgt dem Shelly-Modul: nicht verfuegbar ohne Shelly, danach nicht ungefragt an', async () => {
  const { screen } = await mountModules();
  assert.equal(moduleOf(screen, '35').on, true, 'Ausgangslage: an');
  screen.toggleModule(moduleOf(screen, '83'));
  assert.equal(screen.steps['35'], false, 'ohne Shelly faellt der Webhook weg');
  assert.equal(moduleOf(screen, '35').available, false);

  screen.toggleModule(moduleOf(screen, '83'));
  assert.equal(moduleOf(screen, '35').available, true, 'wieder verfuegbar');
  assert.equal(screen.steps['35'], false, 'aber nicht ungefragt an');
});

test('eine gespeicherte Auswahl mit Webhook, aber ohne Shelly wird beim Laden bereinigt', async () => {
  const steps = MANIFEST.steps.concat([{ id: '35', optional: true, default: false, requires: '83' }]);
  const { screen } = await mount({ responses: {
    'GET /api/manifest': Object.assign({}, MANIFEST, { steps }),
    'GET /api/selection': { source: 'node', steps: Object.assign({}, SELECTION.steps, { 35: true, 83: false }) },
  } });
  assert.equal(screen.steps['35'], false);
});

test('init records firstInstall from the first selection only', async () => {
  const { screen, shell } = await mount();
  assert.equal(shell.shared.firstInstall, true, 'erste Antwort manifest-default');
  shell.shared.selection = { source: 'pending', steps: {} };
  await screen.init();
  assert.equal(shell.shared.firstInstall, true, 'ein spaeteres Laden aendert es nicht');
});

// Module-Ansicht: das Manifest mit den Systemschritten 15, 17, 35, 41 und 89.
async function mountModules(options = {}) {
  return mount(Object.assign({ responses: {
    'GET /api/manifest': MODULE_MANIFEST,
    'GET /api/selection': MODULE_SELECTION,
    'PUT /api/selection': (body) => ({ source: 'node', steps: body.steps }),
    'POST /api/run': { run_id: 'run-1', seq: 3 },
  } }, options));
}

function moduleOf(screen, id) {
  const all = screen.mods.services.concat(screen.mods.tuning);
  return all.find((mod) => mod.id === id);
}

const DE = realCatalog('de');

test('ein Tipp auf ein Modul schaltet den Schritt, Feinabstimmung ohne Voraussetzung faellt weg', async () => {
  const { screen } = await mountModules();
  screen.toggleModule(moduleOf(screen, '83'));
  assert.equal(screen.steps['83'], false);
  assert.equal(screen.steps['35'], false, 'Webhook braucht Shelly');
  assert.equal(moduleOf(screen, '35').available, false);
});

test('der Hinweis beginnt bei Automation und Journal und folgt dem letzten Tipp', async () => {
  const { screen } = await mountModules();
  assert.equal(screen.hintText.services, DE['configure.hint.service.automation']);
  assert.equal(screen.hintText.tuning, DE['configure.hint.step.17']);
  screen.showHint(moduleOf(screen, '40'));
  assert.equal(screen.hintText.services, DE['configure.hint.step.40']);
  assert.equal(screen.hintText.tuning, DE['configure.hint.step.17'], 'Feinabstimmung unveraendert');
});

test('ohne Erstinstallation gibt es kein Beispiel, aber Feinabstimmung und Zaehler', async () => {
  const { screen } = await mountModules({ shell: { shared: { servicesOnly: true, firstInstall: false } } });
  assert.equal(screen.mods.example, null);
  assert.ok(screen.mods.tuning.length > 0);
  assert.equal(screen.mods.count.on, 7);
  assert.equal(screen.mods.count.total, 8);
});

test('der Beispielschalter ist gesperrt, wenn ein Dienst fehlt, und bleibt danach aus', async () => {
  const { screen, shell } = await mountModules();
  assert.equal(screen.mods.example.available, true);
  assert.equal(shell.t('configure.example.needs'), DE['configure.example.needs']);

  screen.toggleModule(moduleOf(screen, '81'));
  assert.equal(screen.steps['89'], false, 'APsystems aus nimmt das Beispiel weg');
  assert.equal(screen.mods.example.available, false);

  screen.toggleModule(moduleOf(screen, '81'));
  assert.equal(screen.steps['89'], false, 'nach dem Wiedereinschalten bleibt es aus');
  assert.equal(screen.mods.example.available, true);
});

// Das echte Template, von Alpine gebunden: die Go-Platzhalter fallen weg, die
// Icons kommen aus icons.html. Alpine startet erst, wenn die Komponente
// registriert ist (deferLoadingAlpine), damit x-data sie findet.
function configureMarkup() {
  const templates = path.join(here, '..', 'templates');
  const icons = fs.readFileSync(path.join(templates, 'icons.html'), 'utf8');
  const parts = {};
  for (const match of icons.matchAll(/\{\{define "([^"]+)"\}\}([\s\S]*?)\{\{end\}\}/g)) {
    parts[match[1]] = match[2];
  }
  const source = fs.readFileSync(path.join(templates, 'screen-configure.html'), 'utf8');
  const html = source.replace(/\{\{template "([^"]+)"\}\}/g, (_, name) => parts[name] || '');
  return html.slice(html.indexOf('<div class="screen"'), html.lastIndexOf('</template>'));
}

async function mountTemplate(shared = {}) {
  const alpine = fs.readFileSync(path.join(here, '..', 'static', 'js-deps', 'alpine.min.js'), 'utf8');
  const dom = loadScripts(['i18n.js', 'format.js', 'api.js', 'services.js', 'polling-form.js', 'screen-configure.js'], {
    html: `<!doctype html><html><body><div class="app" x-data="harness">${configureMarkup()}</div></body></html>`,
  });
  const { window } = dom;
  window.I18n.lang = 'de';
  window.I18n.catalog = realCatalog('de');
  window.fetch = async () => { throw new Error('the template test fetches nothing'); };
  // jsdom kennt kein requestAnimationFrame, Alpines x-show-Uebergaenge brauchen es.
  window.requestAnimationFrame = (callback) => window.setTimeout(() => callback(Date.now()), 0);
  window.cancelAnimationFrame = (id) => window.clearTimeout(id);
  const shell = fakeShell(window, { shared: Object.assign({
    manifest: MODULE_MANIFEST, selection: MODULE_SELECTION, firstInstall: true,
  }, shared) });
  window.Installer = { shell };

  // Wie app.js: die Komponenten erst im Ereignis alpine:init registrieren.
  window.document.addEventListener('alpine:init', () => {
    window.Alpine.data('harness', () => ({ t: (key, params) => shell.t(key, params) }));
    window.Alpine.data('screenConfigure', window.Screens.screenConfigure);
  });
  vm.runInContext(alpine, dom.getInternalVMContext(), { filename: 'alpine.min.js' });
  await until(() => window.document.querySelector('.mod'), 'Alpine hat die Vorlage aufgebaut');
  return { window, document: window.document, shell };
}

test('jedes Modul ist ein Schalter mit eigener Beschreibung, der Hinweis ist verborgen', async () => {
  const { document, window } = await mountTemplate();
  const mods = [...document.querySelectorAll('.mod')];
  assert.equal(mods.length, 12, '8 Dienste und 4 Feinabstimmungen');
  for (const mod of mods) {
    assert.equal(mod.getAttribute('role'), 'switch');
    assert.equal(mod.getAttribute('aria-checked'), String(mod.classList.contains('on')));
    const target = document.getElementById(mod.getAttribute('aria-describedby'));
    assert.ok(target, 'aria-describedby zeigt auf ein Element');
    assert.equal(mod.querySelector('.sr-only'), target, 'die Beschreibung steckt im Modul');
    assert.ok(target.textContent.length > 0, 'mit Langtext');
  }
  assert.equal(document.getElementById('mod-hint-83').textContent, window.I18n.t('configure.hint.service.shelly'));
  const hints = [...document.querySelectorAll('.mod-hint')];
  assert.equal(hints.length, 2);
  assert.ok(hints.every((hint) => hint.getAttribute('aria-hidden') === 'true'));
});

test('ein Klick schaltet das Modul, und aria-checked folgt', async () => {
  const { document } = await mountTemplate();
  const shelly = document.querySelector('.mod[aria-describedby="mod-hint-83"]');
  assert.equal(shelly.getAttribute('aria-checked'), 'true');
  shelly.click();
  await until(() => shelly.getAttribute('aria-checked') === 'false', 'aria-checked folgt dem Klick');
  assert.equal(shelly.getAttribute('aria-checked'), 'false');
  assert.equal(shelly.classList.contains('on'), false);
});

test('im Nur-Dienste-Modus gibt es kein Beispiel, aber Feinabstimmung und Zaehler', async () => {
  const { document } = await mountTemplate({ servicesOnly: true, firstInstall: false });
  assert.equal(document.querySelector('label.ex'), null);
  assert.equal(document.querySelectorAll('.mods').length, 2);
  assert.equal(document.querySelector('.mods-count').textContent.trim(), '7 von 8 an');
});

// Bewegung: die Regeln stehen außerhalb der Vorlage, gelesen wie der Browser sie einsortiert:
// die letzte Regel mit gleichem Selektor und Kontext gewinnt.
const SCREENS_CSS = fs.readFileSync(path.join(here, '..', 'static', 'css', 'screens.css'), 'utf8');
const OUTSIDE = parseCss(outsideBlocks(SCREENS_CSS));
const MOD = '.app[data-screen="configure"] .mod';
const REDUCED = '@media (prefers-reduced-motion: reduce)';
const HOVER = '@media (hover: hover) and (pointer: fine)';
const squashContext = (context) => context.replace(/\s+/g, '');

function effective(selector, prop, context = '') {
  let value;
  for (const rule of OUTSIDE) {
    const selectors = rule.selector.split(',').map(normalizeSelector);
    if (squashContext(rule.context) === squashContext(context) && selectors.includes(normalizeSelector(selector)) && rule.decls.has(prop)) {
      value = rule.decls.get(prop);
    }
  }
  return value;
}

test('Bewegung: .mod wechselt Hintergrund und Rahmen in 150 ms, das Skalieren in 100 ms, und die Vorlage bleibt ungeaendert', () => {
  const draft = parseCss(templateBlocks(SCREENS_CSS).Konfiguration).find((rule) => rule.selector === MOD);
  assert.equal(draft.decls.get('transition'), 'background-color .15s ease,border-color .15s ease,transform .1s var(--ease)');
  assert.equal(effective(MOD, 'transition'), undefined, 'kein Ueberschreiben der Vorlage ausserhalb des Blocks');
});

test('Bewegung: bei reduzierter Bewegung skaliert das Modul beim Druck nicht mehr', () => {
  assert.equal(effective(`${MOD}:active`, 'transform', REDUCED), 'none');
});

test('Bewegung: Hover-Regeln fuer .mod gibt es nur in der Hover-Abfrage, nicht in der Vorlage', () => {
  const modHover = (rule) => /\.mod(?![\w-])/.test(rule.selector) && rule.selector.includes(':hover');
  const hovers = OUTSIDE.filter(modHover);
  assert.ok(hovers.length > 0, 'es gibt eine Hover-Regel');
  for (const rule of hovers) {
    assert.equal(squashContext(rule.context), squashContext(HOVER), rule.selector);
  }
  const template = parseCss(templateBlocks(SCREENS_CSS).Konfiguration);
  assert.equal(template.filter(modHover).length, 0, 'die Vorlage hat keine .mod-Hover-Regel');
});

test('Bewegung: Feinabstimmung blendet mit Deckkraft und leichtem Skalieren ein und aus', () => {
  assert.equal(effective('.app[data-screen="configure"] .mod-fade-enter', 'transition'), 'opacity .2s ease-out,transform .2s ease-out');
  assert.equal(effective('.app[data-screen="configure"] .mod-fade-enter-start', 'transform'), 'scale(.97)');
  assert.equal(effective('.app[data-screen="configure"] .mod-fade-enter-end', 'transform'), 'scale(1)');
  assert.equal(effective('.app[data-screen="configure"] .mod-fade-leave-end', 'opacity'), '0');
  assert.equal(effective('.app[data-screen="configure"] .mod-fade-leave-end', 'transform'), 'scale(.97)');
});

test('Bewegung: bei reduzierter Bewegung bleibt nur die Deckkraft, kein transform', () => {
  for (const cls of ['mod-fade-enter-start', 'mod-fade-enter-end', 'mod-fade-leave-start', 'mod-fade-leave-end']) {
    assert.equal(effective(`.app[data-screen="configure"] .${cls}`, 'transform', REDUCED), 'none', cls);
  }
  assert.equal(effective('.app[data-screen="configure"] .mod-fade-enter', 'transition', REDUCED), 'opacity .2s ease-out');
});

test('Bewegung: der Hinweis "Nicht verfuegbar" blendet 200 ms ein, nur per Deckkraft', () => {
  assert.equal(effective('.app[data-screen="configure"] .mods-na', 'animation'), 'cfg-mods-na-in .2s ease-out both');
  const frames = OUTSIDE.find((rule) => rule.selector === '@keyframes cfg-mods-na-in');
  assert.ok(frames, 'die Animation ist definiert');
  assert.equal(frames.decls.get('@frames'), 'from{opacity:0}to{opacity:1}');
});

test('Bewegung: die Feinabstimmung hat die x-transition-Klassen, der Hinweis keine Animation', () => {
  const html = configureMarkup();
  const tuning = html.match(/<button[^>]*x-show="mod\.available"[^>]*>/)[0];
  assert.ok(tuning.includes('x-transition:enter="mod-fade-enter"'));
  assert.ok(tuning.includes('x-transition:enter-start="mod-fade-enter-start"'));
  assert.ok(tuning.includes('x-transition:enter-end="mod-fade-enter-end"'));
  assert.ok(tuning.includes('x-transition:leave="mod-fade-leave"'));
  assert.ok(tuning.includes('x-transition:leave-start="mod-fade-leave-start"'));
  assert.ok(tuning.includes('x-transition:leave-end="mod-fade-leave-end"'));
  const hint = html.match(/<p class="mod-hint"[^>]*>/g);
  assert.equal(hint.length, 2);
  assert.ok(hint.every((tag) => !tag.includes('x-transition')));
});

// Der Expertenbereich braucht einen Port-Schritt im Manifest, sonst bleibt er unsichtbar.
const PORTS_MANIFEST = Object.assign({}, MODULE_MANIFEST, {
  steps: MODULE_MANIFEST.steps.concat([{ id: '87', optional: true, ha_ports: true }]),
});

test('Expertenbereich: ohne nutzbaren Modus sind Domain-Feld und Probebau aus, Vorschlaege leer', async () => {
  const { document, window } = await mountTemplate({ manifest: PORTS_MANIFEST });
  const data = () => window.Alpine.$data(document.querySelector('.expert-card').closest('[x-data]'));
  const input = document.querySelector('.expert-search input');
  const build = document.querySelector('.expert-build');
  const components = [{ domain: 'nordpool', curated: false }];
  for (const status of ['no_python', 'arch_unsupported', 'offline']) {
    data().expertView = { status, python: '', pretest: false, components, builds: {} };
    await until(() => input.disabled && document.querySelector('.expert-banner') && !document.querySelector('.expert-list li'), `${status}: gesperrt mit Banner`);
    assert.equal(input.disabled, true, `${status}: Domain-Feld aus`);
    assert.equal(build.disabled, true, `${status}: Probebau aus`);
    assert.equal(document.querySelectorAll('.expert-list li').length, 0, `${status}: keine Vorschlaege`);
    assert.ok(document.querySelector('.expert-banner'), `${status}: Banner`);
    assert.ok(document.querySelector('.expert-build').parentElement.nextElementSibling, `${status}: Grund unter dem Knopf`);
  }
  data().expertView = { status: 'ok', python: '3.13.1', pretest: true, components, builds: {} };
  await until(() => !input.disabled && document.querySelector('.expert-list li') && !document.querySelector('.expert-banner'), 'ok: offen mit Vorschlag');
  assert.equal(input.disabled, false, 'ok: Domain-Feld an');
  assert.equal(document.querySelectorAll('.expert-list li').length, 1, 'ok: der Vorschlag steht da');
  assert.equal(document.querySelector('.expert-banner'), null, 'ok: kein Banner');
});

test('Expertenbereich: der Knopf Fehlerbericht erscheint bei jedem Bericht mit issue_url, auch abgelehnt', async () => {
  const { document, window } = await mountTemplate({ manifest: PORTS_MANIFEST });
  const data = () => window.Alpine.$data(document.querySelector('.expert-card').closest('[x-data]'));
  data().expertView = { status: 'ok', python: '3.13.1', pretest: true, components: [], builds: {} };
  data().expertDomain = 'tesla_fleet';
  const report = (issueUrl) => ({
    status: 'rejected', reason: 'DEPENDENCIES', detail: 'needs other integrations', warnings: [],
    missing_names: [], pretest: 'skipped', issue_url: issueUrl, port_dir: null,
  });
  data().expertReports = { tesla_fleet: report('https://github.com/Developer-Simon/energy-node-ha-ports/issues/new?title=x') };
  await until(() => document.querySelector('.expert-issue button'), 'der Knopf Fehlerbericht steht da');
  const issue = document.querySelector('.expert-issue button');
  assert.ok(issue, 'der Knopf steht bei einem abgelehnten Bericht mit Link');
  assert.equal(issue.textContent, 'Fehlerbericht erstellen');
  assert.equal(document.querySelector('.expert-issue .hint').textContent, window.I18n.t('configure.expert.issue.hint'));
  data().expertReports = { tesla_fleet: report(null) };
  await until(() => !document.querySelector('.expert-issue'), 'der Knopf Fehlerbericht ist weg');
  assert.equal(document.querySelector('.expert-issue'), null, 'ohne Link kein Knopf');
});

// Der Hinweis der Komponente: die Felder stehen als Liste über der Geräteliste.
const HINT_REPORT = {
  status: 'ok', pretest: 'passed', warnings: [], missing_names: [], port_dir: null, issue_url: null,
  devices_hint: {
    keys: [
      { key: 'host', where: 'data', required: true, secret: false, default: null, label: 'Rechner', description: 'Adresse im Netz' },
      { key: 'token', where: 'options', required: false, secret: true, default: null, label: null, description: null },
    ],
    warnings: [],
  },
};

test('Expertenbereich: ein Bericht mit Hinweis zeigt die Felder und die Vorlage nimmt die Schluessel auf', async () => {
  const { document, window } = await mountTemplate({ manifest: PORTS_MANIFEST });
  const data = () => window.Alpine.$data(document.querySelector('.expert-card').closest('[x-data]'));
  data().expertView = { status: 'ok', python: '3.13.1', pretest: true, components: [], builds: {} };
  data().expertDomain = 'sample_sensor';
  data().expertReports = { sample_sensor: HINT_REPORT };
  await until(() => document.querySelector('.expert-hint'), 'die Liste der Felder steht da');
  const hint = document.querySelector('.expert-hint');
  assert.ok(hint, 'die Liste steht bei einem Bericht mit Hinweis');
  assert.ok(hint.textContent.includes(window.I18n.t('configure.expert.hint.heading')), 'Überschrift da');
  const rows = hint.querySelectorAll('.expert-field');
  assert.equal(rows.length, 2, 'ein Feld je Schluessel');
  assert.ok(rows[0].textContent.includes('host'), 'Schluessel host');
  assert.ok(rows[0].textContent.includes('Rechner'), 'Bezeichnung');
  assert.ok(!rows[0].textContent.includes(window.I18n.t('configure.expert.hint.optional')), 'host ist Pflicht');
  assert.ok(rows[1].textContent.includes(window.I18n.t('configure.expert.hint.optional')), 'token ist optional');
  assert.equal(rows[0].querySelector('input').type, 'text');
  assert.equal(rows[1].querySelector('input').type, 'password', 'geheime Werte sind verdeckt');
  const input = rows[0].querySelector('input');
  input.value = '10.0.0.5';
  input.dispatchEvent(new window.Event('change', { bubbles: true }));
  await until(() => document.querySelector('.expert-json').value.includes('10.0.0.5'), 'das Feld schreibt ins JSON');
  assert.ok(document.querySelector('.expert-json').value.includes('"host": "10.0.0.5"'), 'das Feld schreibt ins JSON');
  let copied = '';
  Object.defineProperty(window.navigator, 'clipboard', { configurable: true, value: { writeText: async (value) => { copied = value; } } });
  document.querySelector('.expert-prompt button').click();
  await until(() => copied, 'der Prompt ist kopiert');
  assert.ok(copied.includes('sample_sensor') && copied.includes('data.host'), 'Domain und Schluessel im Prompt');
  assert.ok(!copied.includes('10.0.0.5'), 'eingetragene Werte bleiben draussen');
  const text = document.querySelector('.expert-json').value;
  assert.ok(text.includes('"host"') && text.includes('"token"'), 'die Vorlage enthaelt beide Schluessel');
});

test('Expertenbereich: ohne Hinweis gibt es keine Liste und die Vorlage bleibt die alte', async () => {
  const { document, window } = await mountTemplate({ manifest: PORTS_MANIFEST });
  const data = () => window.Alpine.$data(document.querySelector('.expert-card').closest('[x-data]'));
  data().expertView = { status: 'ok', python: '3.13.1', pretest: true, components: [], builds: {} };
  data().expertDomain = 'sample_sensor';
  data().expertReports = { sample_sensor: Object.assign({}, HINT_REPORT, { devices_hint: null }) };
  await until(() => document.querySelector('.expert-json'), 'das JSON-Feld steht da');
  assert.equal(document.querySelector('.expert-hint'), null, 'keine Liste');
  assert.equal(document.querySelector('.expert-json').value, window.Services.expertTemplate);
});

test('Expertenbereich: der Zaehler meldet alles ausgefuellt, sobald alle Werte gesetzt sind', async () => {
  const { document, window } = await mountTemplate({ manifest: PORTS_MANIFEST });
  const data = () => window.Alpine.$data(document.querySelector('.expert-card').closest('[x-data]'));
  data().expertView = { status: 'ok', python: '3.13.1', pretest: true, components: [], builds: {} };
  data().expertDomain = 'sample_sensor';
  data().expertReports = { sample_sensor: HINT_REPORT };
  await until(() => document.querySelector('.expert-count'), 'der Zaehler steht da');
  const count = document.querySelector('.expert-count');
  assert.equal(count.textContent, window.I18n.t('configure.expert.hint.empty', { n: 2 }));
  data().setExpertText(JSON.stringify([{ id: '1', name: 'sample_sensor', data: { host: '10.0.0.5' }, options: { token: 'abc' } }]));
  await until(() => count.textContent === window.I18n.t('configure.expert.hint.complete'), 'der Zaehler meldet alles ausgefuellt');
  assert.equal(count.textContent, window.I18n.t('configure.expert.hint.complete'));
});

test('Expertenbereich: ein veralteter Bau zeigt den Hinweis mit Neu-bauen-Knopf und den Chip in der Poolzeile', async () => {
  const { document, window } = await mountTemplate({ manifest: PORTS_MANIFEST });
  const data = () => window.Alpine.$data(document.querySelector('.expert-card').closest('[x-data]'));
  data().expertView = { status: 'ok', python: '3.13.1', pretest: true, components: [], builds: {} };
  data().expertDomain = 'sample_sensor';
  const poolChip = () => [...document.querySelectorAll('.expert-row .expert-tag')]
    .find((tag) => tag.textContent === window.I18n.t('configure.expert.stale'));
  data().expertReports = { sample_sensor: Object.assign({}, HINT_REPORT, { stale: true }) };
  await until(() => document.querySelector('.expert-stale') && poolChip().style.display !== 'none', 'Hinweis und Poolchip sichtbar');
  const stale = document.querySelector('.expert-stale');
  assert.ok(stale, 'der Hinweis steht bei einem veralteten Bau');
  assert.equal(stale.querySelector('.expert-tag').textContent, window.I18n.t('configure.expert.stale'));
  assert.equal(stale.querySelector('.expert-build').textContent, window.I18n.t('configure.expert.rebuild'));
  assert.ok(poolChip(), 'der Chip steht in der Poolzeile');
  assert.notEqual(poolChip().style.display, 'none', 'Poolchip sichtbar bei veraltet');
  data().expertReports = { sample_sensor: Object.assign({}, HINT_REPORT, { stale: false }) };
  await until(() => !document.querySelector('.expert-stale') && poolChip().style.display === 'none', 'Hinweis und Poolchip weg');
  assert.equal(document.querySelector('.expert-stale'), null, 'aktueller Bau ohne Hinweis');
  assert.equal(poolChip().style.display, 'none', 'Poolchip weg bei aktuell');
});

test('Expertenbereich: ein zweiter Ladeauftrag startet keine zweite Anfrage, solange die erste laeuft', async () => {
  const { document, window } = await mountTemplate({ manifest: PORTS_MANIFEST });
  const data = () => window.Alpine.$data(document.querySelector('.expert-card').closest('[x-data]'));
  let gets = 0;
  let release;
  const gate = new Promise((resolve) => { release = resolve; });
  window.fetch = async (url) => {
    if (!String(url).endsWith('/api/ha-ports/expert')) {
      throw new Error(`unexpected ${url}`);
    }
    gets++;
    await gate;
    return { ok: true, status: 200, json: async () => ({ status: 'ok', python: '3.13.1', pretest: true, components: [], builds: {} }) };
  };
  data().expertView = null;
  data().loadExpert();
  data().toggleExpert();
  await until(() => gets > 0, 'die Anfrage ist gestellt');
  assert.equal(gets, 1, 'nur eine Anfrage, solange die erste aussteht');
  release();
  await until(() => data().expertView, 'die Antwort kommt an');
  assert.equal(data().expertView.status, 'ok', 'die Antwort kommt an');
});

test('Expertenbereich: ein geladenes Angebot ersetzt einen Bericht aus dem Bau nicht', async () => {
  const { document, window } = await mountTemplate({ manifest: PORTS_MANIFEST });
  const data = () => window.Alpine.$data(document.querySelector('.expert-card').closest('[x-data]'));
  const report = (status) => ({
    status, pretest: 'passed', warnings: [], missing_names: [], devices_hint: null, issue_url: null, port_dir: null,
  });
  window.fetch = async () => ({
    ok: true, status: 200,
    json: async () => ({ status: 'ok', python: '3.13.1', pretest: true, components: [], builds: { other_port: report('rejected'), sample_sensor: report('rejected') } }),
  });
  data().expertReports = { built_here: report('ok'), sample_sensor: report('ok') };
  await data().loadExpert();
  assert.equal(data().expertReports.built_here.status, 'ok', 'der Bericht aus dem Bau bleibt');
  assert.equal(data().expertReports.other_port.status, 'rejected', 'ein geladener Bericht kommt dazu');
  assert.equal(data().expertReports.sample_sensor.status, 'ok', 'der Bericht der Seite gewinnt');
});

// HACS (Projekt F): ein ok-Bericht aus einem Repository. Die Texte kommen fremd
// und werden nur als Text gezeigt, der Commit steht im Bericht.
const HACS_COMMIT = 'c'.repeat(40);
const HACS_REPORT = {
  status: 'ok', domain: 'nina', reason: null, detail: null, pretest: 'skipped', port_dir: null, issue_url: null,
  warnings: ['NO_RELEASE: Keine Version', 'ODD_CODE: <img src=x>'], missing_names: [], domains: [],
  devices_hint: null, stale: false,
  source: { kind: 'hacs', repo: 'o/nina', listed: true, ref: null, commit: HACS_COMMIT, release: false, archive_sha256: 'd'.repeat(64), license: null },
};
const HACS_VIEW = {
  status: 'ok', stale: false, fetched_at: '', builds: {}, updates: {},
  results: [{ repo: 'o/nina', domain: 'nina', name: 'Nina', description: '<b>Text</b>', stars: 3, last_version: '1.2.0', last_commit: '', topics: [] }],
};

test('HACS-Bereich: ein ok-Bericht braucht die Bestaetigung, Warnungen und Fremdtexte bleiben Text', async () => {
  const { document, window } = await mountTemplate({ manifest: PORTS_MANIFEST });
  const data = () => window.Alpine.$data(document.querySelector('.expert-card').closest('[x-data]'));
  data().expertView = { status: 'ok', python: '3.13.1', pretest: true, components: [], builds: {} };
  data().hacsView = structuredClone(HACS_VIEW);
  window.Api.post = async () => structuredClone(HACS_REPORT);
  data().hacsQuery = 'o/nina';
  await data().hacsBuild('o/nina', null);
  await until(() => document.querySelector('.expert-pane[data-source="hacs"] .expert-confirm input'), 'der HACS-Bericht steht da');
  const section = document.querySelector('.expert-pane[data-source="hacs"]');
  assert.ok(section, 'der HACS-Bereich steht im Expertenbereich');
  assert.equal(section.querySelector('.expert-list b'), null, 'die Beschreibung ist nur Text');
  assert.ok(section.querySelector('.expert-list').textContent.includes('Nina'));
  const warnings = [...section.querySelectorAll('.expert-warn li')].map((li) => li.textContent);
  assert.equal(warnings[0], window.I18n.t('configure.hacs.warning.NO_RELEASE'), 'bekannter Code zeigt den Katalogtext');
  assert.equal(warnings[1], 'ODD_CODE: <img src=x>', 'unbekannter Code zeigt den Text');
  assert.equal(section.querySelector('.expert-warn img'), null, 'kein HTML aus dem Bericht');
  assert.equal(section.querySelector('.expert-use input').disabled, true, 'ohne Bestaetigung kein Port');
  section.querySelector('.expert-confirm input').click();
  await until(() => !section.querySelector('.expert-use input').disabled, 'die Bestaetigung gibt den Port frei');
  assert.equal(section.querySelector('.expert-use input').disabled, false);
  section.querySelector('.expert-use input').click();
  await until(() => document.querySelector('.expert-selected .expert-tag'), 'der Port ist gewaehlt');
  assert.deepEqual(JSON.parse(JSON.stringify(data().expertPorts)), ['nina']);
  assert.deepEqual(JSON.parse(JSON.stringify(data().expertSourcesPayload())), {
    nina: { kind: 'hacs', repo: 'o/nina', commit: HACS_COMMIT, confirmed_commit: HACS_COMMIT },
  });
  assert.equal(document.querySelector('.expert-selected .expert-tag').textContent, window.I18n.t('configure.hacs.tag'), 'HACS-Kennzeichnung');
});

test('HACS-Bereich: ein neuer Commit nimmt den Port zurueck und loescht die Bestaetigung', async () => {
  const { document, window } = await mountTemplate({ manifest: PORTS_MANIFEST });
  const data = () => window.Alpine.$data(document.querySelector('.expert-card').closest('[x-data]'));
  data().expertView = { status: 'ok', python: '3.13.1', pretest: true, components: [], builds: {} };
  data().hacsView = structuredClone(HACS_VIEW);
  data().expertPorts = ['nina'];
  data().expertSources = { nina: { kind: 'hacs', repo: 'o/nina', commit: 'a'.repeat(40), confirmed_commit: 'a'.repeat(40) } };
  data().hacsQuery = 'o/nina';
  const rebuilt = structuredClone(HACS_REPORT);
  rebuilt.source.commit = 'b'.repeat(40);
  window.Api.post = async () => rebuilt;
  await data().hacsBuild('o/nina', null);
  await until(() => data().expertPorts.length === 0 && document.querySelector('.expert-pane[data-source="hacs"] .expert-use input').disabled, 'der Port ist zurueckgenommen');
  assert.deepEqual(JSON.parse(JSON.stringify(data().expertPorts)), [], 'nicht mehr gewaehlt');
  assert.equal(data().expertSources.nina.confirmed_commit, '', 'Bestaetigung geloescht');
  assert.equal(document.querySelector('.expert-pane[data-source="hacs"] .expert-use input').disabled, true);
});

test('HACS-Bereich: ein veralteter Bau wird gemeldet, ein neuer Bau nimmt den Hinweis weg', async () => {
  const { document, window } = await mountTemplate({ manifest: PORTS_MANIFEST });
  const data = () => window.Alpine.$data(document.querySelector('.expert-card').closest('[x-data]'));
  data().expertView = { status: 'ok', python: '3.13.1', pretest: true, components: [], builds: {} };
  data().hacsView = Object.assign(structuredClone(HACS_VIEW), {
    builds: { nina: Object.assign(structuredClone(HACS_REPORT), { stale: true }) },
  });
  data().expertPorts = ['nina'];
  data().expertSources = { nina: { kind: 'hacs', repo: 'o/nina', commit: 'a'.repeat(40), confirmed_commit: 'a'.repeat(40) } };
  const hint = () => [...document.querySelectorAll('.expert-hacs-stale')].filter((el) => el.style.display !== 'none');
  await until(() => hint().length === 1, 'der Hinweis auf den veralteten Bau steht da');
  assert.equal(data().expertStale('nina'), true);
  assert.equal(hint().length, 1, 'Hinweis mit Knopf');
  assert.ok(hint()[0].textContent.includes('nina'), 'der Hinweis nennt den Port');
  assert.ok(hint()[0].querySelector('.expert-build'), 'neu bauen');

  window.Api.post = async () => structuredClone(HACS_REPORT);
  await data().hacsBuild('o/nina', 'nina');
  await until(() => hint().length === 0, 'der Hinweis auf den veralteten Bau ist weg');
  assert.equal(data().expertStale('nina'), false, 'der Bau dieser Sitzung zaehlt');
  assert.equal(hint().length, 0);
});

test('ein Suchtreffer startet den Probebau auch bei leerem Adressfeld', async () => {
  const { screen } = await mount();
  screen.expertView = { status: 'ok' };
  screen.hacsQuery = '';
  assert.equal(screen.hacsReady, true);
  assert.equal(screen.hacsCanBuild, false);
});

test('ein Suchtreffer startet den Probebau auch bei leerem Suchfeld, der Suchtext bleibt', async () => {
  const { document, window } = await mountTemplate({ manifest: PORTS_MANIFEST });
  const data = () => window.Alpine.$data(document.querySelector('.expert-card').closest('[x-data]'));
  data().expertView = { status: 'ok', python: '3.13.1', pretest: true, components: [], builds: {} };
  data().hacsView = structuredClone(HACS_VIEW);
  data().expertSource = 'hacs';
  data().hacsQuery = '';
  let posted = null;
  window.Api.post = async (url, body) => { posted = body; return structuredClone(HACS_REPORT); };
  await until(() => document.querySelector('.expert-pane[data-source="hacs"] .expert-pick').disabled === false, 'der Suchtreffer ist waehlbar');
  document.querySelector('.expert-pane[data-source="hacs"] .expert-pick').click();
  await until(() => data().hacsReport, 'der Probebau ist fertig');
  assert.equal(posted.repo, 'o/nina', 'der Treffer baut sein Repository');
  assert.equal(data().hacsReport.domain, 'nina');
  assert.equal(data().hacsQuery, '', 'das leere Suchfeld bleibt leer');
});

test('HACS-Suche: der Knopf baut nur, wenn das Suchfeld ein Repository ist', async () => {
  const { document, window } = await mountTemplate({ manifest: PORTS_MANIFEST });
  const data = () => window.Alpine.$data(document.querySelector('.expert-card').closest('[x-data]'));
  data().expertView = { status: 'ok', python: '3.13.1', pretest: true, components: [], builds: {} };
  data().hacsView = structuredClone(HACS_VIEW);
  data().expertSource = 'hacs';
  await until(() => document.querySelector('.expert-pane[data-source="hacs"] .expert-pick'), 'die Suchtreffer stehen da');
  const button = () => document.querySelector('.expert-search .expert-build');
  data().hacsQuery = 'nina';
  await until(() => button().disabled, 'der Knopf ist gesperrt');
  assert.equal(button().disabled, true, 'ein Suchbegriff ist kein Repository');
  data().hacsQuery = 'https://github.com/o/nina';
  await until(() => !button().disabled, 'der Knopf ist frei');
  assert.equal(button().disabled, false, 'die GitHub-Adresse ist ein Repository');
});

test('Quellenschalter: beide Eingaben bleiben stehen, die Auswahl bleibt unberuehrt', async () => {
  const { document, window } = await mountTemplate({ manifest: PORTS_MANIFEST });
  const data = () => window.Alpine.$data(document.querySelector('.expert-card').closest('[x-data]'));
  data().expertView = { status: 'ok', python: '3.13.1', pretest: true, components: [], builds: {} };
  data().hacsView = structuredClone(HACS_VIEW);
  data().expertPorts = ['sample_sensor'];
  const input = () => document.querySelector('.expert-search input');
  const options = () => document.querySelectorAll('.expert-panel .segmented-option');
  const type = (text) => { input().value = text; input().dispatchEvent(new window.Event('input')); };
  await until(() => !input().disabled && options().length === 2, 'das Suchfeld ist offen');
  type('sample');
  options()[1].click();
  await until(() => data().expertSource === 'hacs' && input().value === '', 'HACS mit leerem Suchfeld');
  assert.equal(data().expertSource, 'hacs');
  assert.equal(input().value, '', 'HACS hat ein eigenes, leeres Suchfeld');
  type('o/nina');
  options()[0].click();
  await until(() => input().value === 'sample', 'der Core-Text steht wieder da');
  assert.equal(input().value, 'sample', 'zurueck zu Home Assistant steht der Core-Text');
  options()[1].click();
  await until(() => input().value === 'o/nina' && options()[1].getAttribute('aria-checked') === 'true', 'der HACS-Text steht wieder da');
  assert.equal(input().value, 'o/nina', 'HACS hat noch seinen Text');
  assert.deepEqual(JSON.parse(JSON.stringify(data().expertPorts)), ['sample_sensor'], 'die Auswahl ist unveraendert');
  assert.equal(options()[1].getAttribute('aria-checked'), 'true');
});

test('HACS-Suche: ein offline Verzeichnis sperrt das Feld und zeigt den Hinweis', async () => {
  const { document, window } = await mountTemplate({ manifest: PORTS_MANIFEST });
  const data = () => window.Alpine.$data(document.querySelector('.expert-card').closest('[x-data]'));
  data().expertView = { status: 'ok', python: '3.13.1', pretest: true, components: [], builds: {} };
  data().hacsView = { status: 'offline', stale: false, fetched_at: '', results: [], builds: {}, updates: {} };
  data().expertSource = 'hacs';
  await until(() => document.querySelector('.expert-search input').disabled, 'das Suchfeld ist gesperrt');
  assert.equal(document.querySelector('.expert-search input').disabled, true);
  assert.ok([...document.querySelectorAll('.expert-pane[data-source="hacs"] .hint')]
    .some((hint) => hint.textContent === window.I18n.t('configure.hacs.offline')));
});

test('Fehlschlag: das Detail steht unter dem Grund, needs_states ueber der Namensliste', async () => {
  const { document, window } = await mountTemplate({ manifest: PORTS_MANIFEST });
  const data = () => window.Alpine.$data(document.querySelector('.expert-card').closest('[x-data]'));
  data().expertView = { status: 'ok', python: '3.13.1', pretest: true, components: [], builds: {} };
  data().expertDomain = 'sample_sensor';
  data().expertReports = { sample_sensor: {
    status: 'failed', reason: 'DEPENDENCIES', detail: 'pip: Fehler 42', pretest: 'rejected', warnings: [],
    missing_names: ['helpers.event.async_track_state_change_event'], domains: [], devices_hint: null, issue_url: null, port_dir: null,
  } };
  await until(() => document.querySelector('.expert-pane[data-source="core"] .expert-warn'), 'der Bericht steht da');
  const core = document.querySelector('.expert-pane[data-source="core"]');
  const detail = [...core.querySelectorAll('.hint')].find((hint) => hint.textContent === 'pip: Fehler 42');
  assert.ok(detail, 'das Detail steht als Hinweis');
  assert.equal(detail.compareDocumentPosition(core.querySelector('.expert-reason')) & window.Node.DOCUMENT_POSITION_PRECEDING, window.Node.DOCUMENT_POSITION_PRECEDING, 'nach dem Grund');
  const needs = [...core.querySelectorAll('.hint')].find((hint) => hint.textContent === window.I18n.t('configure.expert.needs_states'));
  assert.ok(needs, 'der Hinweis auf Zustandsaenderungen steht da');
  const names = core.querySelector('.expert-warn');
  assert.equal(needs.compareDocumentPosition(names) & window.Node.DOCUMENT_POSITION_FOLLOWING, window.Node.DOCUMENT_POSITION_FOLLOWING, 'ueber der Namensliste');
});

test('Core-Warnungen laufen durch dieselbe Uebersetzung wie die HACS-Warnungen', async () => {
  const { document, window } = await mountTemplate({ manifest: PORTS_MANIFEST });
  const data = () => window.Alpine.$data(document.querySelector('.expert-card').closest('[x-data]'));
  data().expertView = { status: 'ok', python: '3.13.1', pretest: true, components: [], builds: {} };
  data().expertDomain = 'sample_sensor';
  data().expertReports = { sample_sensor: Object.assign({}, HINT_REPORT, { warnings: ['NO_RELEASE: Keine Version'] }) };
  await until(() => document.querySelector('.expert-pane[data-source="core"] .expert-warn li'), 'die Warnung steht da');
  const warning = document.querySelector('.expert-pane[data-source="core"] .expert-warn li');
  assert.equal(warning.textContent, window.I18n.t('configure.hacs.warning.NO_RELEASE'));
});

test('Quelle beim Start: ein gespeicherter HACS-Port oeffnet den Schalter auf HACS, sonst auf Home Assistant', async () => {
  const hacsSelection = Object.assign({}, SELECTION, {
    ha_ports_expert: ['nina'],
    ha_ports_expert_sources: { nina: { kind: 'hacs', repo: 'o/nina', commit: 'c'.repeat(40), confirmed_commit: 'c'.repeat(40) } },
  });
  const withHacs = await mount({ shell: { shared: { manifest: MANIFEST, selection: hacsSelection } } });
  assert.equal(withHacs.screen.expertSource, 'hacs');
  const plain = await mount();
  assert.equal(plain.screen.expertSource, 'core');
});

// Die Karte "Abfragen": Hinweis aus dem Probebau, gespeicherter Block, Problem und Payload.
const POLL_HINT = {
  coordinators: [{ name: 'LiveCoordinator', interval_s: 300 }, { name: 'FirmwareCoordinator', interval_s: null }],
  keys: [{ key: 'scan_interval', where: 'options', default: 5 }],
  suggestion: {
    interval: { target: 'coordinator:LiveCoordinator', default_s: 300 },
    diagnostic: { target: 'coordinator:FirmwareCoordinator', default_multiplier: 12 },
  },
};
const POLL_REPORT = {
  status: 'ok', pretest: 'passed', warnings: [], missing_names: [], port_dir: null, issue_url: null,
  devices_hint: null, domains: [], polling_hint: POLL_HINT,
};
const POLL_SAVED = {
  interval: { default_s: 300, targets: ['coordinator:LiveCoordinator'] },
  diagnostic: { default_multiplier: 12, targets: ['coordinator:FirmwareCoordinator'] },
};
const plain = (value) => JSON.parse(JSON.stringify(value));
const DEVICES_OK = '[{"id":"1","name":"sample","data":{},"options":{}}]';

async function mountPolling({ selected = ['sample'], saved = {}, reports = { sample: POLL_REPORT } } = {}) {
  const selection = Object.assign({}, SELECTION, { ha_ports_expert: selected, ha_ports_expert_polling: saved });
  const mounted = await mount({ shell: { shared: { manifest: MANIFEST, selection } } });
  mounted.screen.expertReports = reports;
  mounted.screen.expertDeviceText = { sample: DEVICES_OK, other: DEVICES_OK };
  mounted.screen.expertConfirm = true;
  return mounted;
}

test('Abfragen: ein Bericht ohne Hinweis hat keine Karte, sperrt nichts und sendet nichts', async () => {
  const report = Object.assign({}, POLL_REPORT, { polling_hint: null });
  const { screen, calls } = await mountPolling({ reports: { sample: report } });
  assert.equal(screen.pollingFormFor('sample'), null);
  assert.equal(screen.pollingProblem('sample'), '');
  assert.equal(screen.expertValid, true);
  await screen.apply();
  const put = calls.find((call) => call.key === 'PUT /api/selection');
  assert.deepEqual(put.body.ha_ports_expert_polling, {}, 'nichts fuer die Domain');
});

test('Abfragen: ein gespeicherter Block ohne Hinweis bleibt beim Speichern unveraendert', async () => {
  const report = Object.assign({}, POLL_REPORT, { polling_hint: null });
  const { screen, calls } = await mountPolling({ saved: { sample: POLL_SAVED }, reports: { sample: report } });
  await screen.apply();
  const put = calls.find((call) => call.key === 'PUT /api/selection');
  assert.deepEqual(put.body.ha_ports_expert_polling, { sample: POLL_SAVED });
});

test('Abfragen: ein Problem sperrt das Speichern und das Aufnehmen der Domain', async () => {
  const { screen } = await mountPolling({ selected: [] });
  screen.setPollingTarget('other', 'interval', 'coordinator:LiveCoordinator');
  screen.setPollingTarget('sample', 'interval', 'options:scan_interval');
  assert.equal(screen.pollingProblem('sample'), 'unit');
  screen.expertReports.other = POLL_REPORT;
  screen.toggleExpertPort('sample');
  assert.deepEqual(screen.expertPorts, [], 'die Domain bleibt aussen');
  screen.setPollingTarget('sample', 'interval', 'coordinator:*');
  screen.setPollingTarget('sample', 'diagnostic', 'coordinator:FirmwareCoordinator');
  assert.equal(screen.pollingProblem('sample'), 'all_with_diagnostic');
});

test('Abfragen: ein gewaehlter Port mit Problem macht die Auswahl ungueltig', async () => {
  const { screen } = await mountPolling();
  assert.equal(screen.expertValid, true, 'der Vorschlag ist nicht gewaehlt, Auswahl leer ist gueltig');
  screen.setPollingTarget('sample', 'interval', 'options:scan_interval');
  assert.equal(screen.expertValid, false);
  assert.equal(screen.canApply, false);
});

test('Abfragen: Auswahl und Einheit fuellen die Sekunden aus der Vorgabe, Speichern sendet Einheit und Ziel', async () => {
  const { screen, calls } = await mountPolling();
  screen.setPollingTarget('sample', 'interval', 'options:scan_interval');
  screen.setPollingUnit('sample', 'interval', 'min');
  assert.equal(screen.pollingFormFor('sample').interval.seconds, 300);
  assert.equal(screen.pollingProblem('sample'), '');
  await screen.apply();
  const put = calls.find((call) => call.key === 'PUT /api/selection');
  assert.deepEqual(put.body.ha_ports_expert_polling, {
    sample: { interval: { default_s: 300, targets: ['options:scan_interval:min'] } },
  });
});

test('Abfragen: eine leere Auswahl bleibt leer nach dem Laden und sendet nichts', async () => {
  const { screen, calls } = await mountPolling({ saved: {} });
  assert.equal(screen.pollingFormFor('sample').interval.target, '', 'gewaehlt ohne Eintrag heisst leer');
  await screen.apply();
  const put = calls.find((call) => call.key === 'PUT /api/selection');
  assert.deepEqual(put.body.ha_ports_expert_polling, {});
});

test('Abfragen: gespeichert kommt zurueck wie gespeichert, eine Domain ohne Auswahl wird nicht gesendet', async () => {
  const { screen, calls } = await mountPolling({ saved: { sample: POLL_SAVED }, selected: ['sample'] });
  assert.deepEqual(plain(screen.pollingPayload()), { sample: POLL_SAVED });
  screen.pollingFormFor('other');
  await screen.apply();
  const put = calls.find((call) => call.key === 'PUT /api/selection');
  assert.deepEqual(Object.keys(put.body.ha_ports_expert_polling), ['sample'], 'other ist nicht gewaehlt');
});

test('Abfragen: ein unbekannter Koordinator im gespeicherten Block setzt replaced und den Vorschlag', async () => {
  const saved = { sample: { interval: { default_s: 300, targets: ['coordinator:Gone'] } } };
  const { screen } = await mountPolling({ saved });
  assert.equal(screen.pollingFormFor('sample').replaced, true);
  assert.equal(screen.pollingFormFor('sample').interval.target, 'coordinator:LiveCoordinator');
});

test('Abfragen: der Vorschlag wird Live 300 s und Firmware mal 12 im Speicherblock', async () => {
  const { screen } = await mountPolling({ selected: [] });
  // Wie in der Oberflaeche: das Formular entsteht vor der Auswahl, also mit Vorschlag.
  screen.pollingFormFor('sample');
  screen.expertPorts = ['sample'];
  screen.setPollingTarget('sample', 'interval', 'coordinator:LiveCoordinator');
  screen.setPollingTarget('sample', 'diagnostic', 'coordinator:FirmwareCoordinator');
  assert.deepEqual(plain(screen.pollingPayload()), { sample: POLL_SAVED });
});

test('Abfragen: die Auswahl geht ueber Weiter ins Dashboard und zurueck', async () => {
  const saved = { sample: POLL_SAVED };
  const { screen, shell } = await mountPolling({ saved });
  fillSecrets(screen);
  screen.start();
  assert.deepEqual(plain(shell.installInput.expertPolling), { sample: POLL_SAVED });
  assert.equal(shell.installInput.pollingForms.sample.interval.target, 'coordinator:LiveCoordinator');
});

test('Abfragen Vorlage: die Karte steht im Probebau-Bericht, die Diagnose-Zeile zeigt die Rate', async () => {
  const { document, window } = await mountTemplate({ manifest: PORTS_MANIFEST });
  const data = () => window.Alpine.$data(document.querySelector('.expert-card').closest('[x-data]'));
  data().expertView = { status: 'ok', python: '3.13.1', pretest: true, components: [], builds: {} };
  data().expertDomain = 'sample';
  data().expertReports = { sample: POLL_REPORT };
  await until(() => document.querySelector('.expert-poll'), 'die Karte Abfragen steht da');
  const card = document.querySelector('.expert-poll');
  assert.ok(card, 'die Karte steht bei einem Bericht mit Hinweis');
  assert.ok(card.textContent.includes(window.I18n.t('configure.expert.polling.heading')));
  assert.ok(card.textContent.includes(window.I18n.t('configure.expert.polling.first_only')));
  assert.ok(card.textContent.includes('× 12'), 'die errechnete Diagnoserate');
  assert.equal(card.querySelector('select[aria-label="' + window.I18n.t('configure.expert.polling.unit') + '"]'), null, 'Koordinator ohne Einheit');
});

test('Abfragen Vorlage: ohne Bericht mit Hinweis steht keine Karte', async () => {
  const { document, window } = await mountTemplate({ manifest: PORTS_MANIFEST });
  const data = () => window.Alpine.$data(document.querySelector('.expert-card').closest('[x-data]'));
  data().expertView = { status: 'ok', python: '3.13.1', pretest: true, components: [], builds: {} };
  data().expertDomain = 'sample';
  data().expertReports = { sample: Object.assign({}, POLL_REPORT, { polling_hint: null }) };
  await until(() => document.querySelector('.expert-json'), 'der Bericht steht da');
  assert.equal(document.querySelector('.expert-poll'), null);
});

test('Abfragen Vorlage: der Hinweis unmapped erscheint, wenn ein Koordinator in keiner Zeile steckt', async () => {
  const { document, window } = await mountTemplate({ manifest: PORTS_MANIFEST });
  const data = () => window.Alpine.$data(document.querySelector('.expert-card').closest('[x-data]'));
  data().expertView = { status: 'ok', python: '3.13.1', pretest: true, components: [], builds: {} };
  data().expertDomain = 'sample';
  data().expertReports = { sample: POLL_REPORT };
  await until(() => document.querySelector('.expert-poll'), 'die Karte Abfragen steht da');
  const text = window.I18n.t('configure.expert.polling.unmapped');
  assert.equal(document.querySelector('.expert-poll').textContent.includes(text), false, 'Firmware steht in der Diagnose, also nicht unmapped');
  data().setPollingTarget('sample', 'diagnostic', '');
  await until(() => document.querySelector('.expert-poll').textContent.includes(text), 'der Hinweis unmapped steht da');
  assert.equal(document.querySelector('.expert-poll').textContent.includes(text), true, 'Firmware fehlt jetzt');
});

test('Abfragen Vorlage: der Schluessel einer Zeile ist im Geraeteformular gesperrt und zeigt Folgt der Abfragerate', async () => {
  const hint = { keys: [{ key: 'scan_interval', where: 'options', required: false, secret: false, default: 5, label: 'Abfrage', description: null }], warnings: [] };
  const report = Object.assign({}, POLL_REPORT, { devices_hint: hint, polling_hint: Object.assign({}, POLL_HINT, { keys: hint.keys }) });
  const { document, window } = await mountTemplate({ manifest: PORTS_MANIFEST });
  const data = () => window.Alpine.$data(document.querySelector('.expert-card').closest('[x-data]'));
  data().expertView = { status: 'ok', python: '3.13.1', pretest: true, components: [], builds: {} };
  data().expertDomain = 'sample';
  data().expertReports = { sample: report };
  data().setPollingTarget('sample', 'interval', 'options:scan_interval');
  data().setPollingUnit('sample', 'interval', 'min');
  await until(() => document.querySelector('.expert-field input').disabled, 'das Feld ist gesperrt');
  const field = document.querySelector('.expert-field input');
  assert.equal(field.disabled, true, 'gesperrt');
  assert.ok(document.querySelector('.expert-field').textContent.includes(window.I18n.t('configure.expert.polling.follows')));
});

const HACS_HINT = {
  coordinators: [{ name: 'HacsCoordinator', interval_s: 120 }],
  keys: [],
  suggestion: { interval: { target: 'coordinator:HacsCoordinator', default_s: 120 }, diagnostic: null },
};
const HACS_SOURCE = { kind: 'hacs', repo: 'o/sample', commit: 'd'.repeat(40), confirmed_commit: 'd'.repeat(40) };

test('Abfragen: der Hinweis kommt aus der Quelle der Domain, HACS nie aus dem Core-Bericht', async () => {
  const { screen } = await mountPolling({ selected: [], reports: { sample: POLL_REPORT } });
  screen.expertSources = { sample: HACS_SOURCE };
  screen.hacsReport = { status: 'ok', domain: 'sample', polling_hint: HACS_HINT, devices_hint: null };
  assert.deepEqual(plain(screen.pollingHintFor('sample')), plain(HACS_HINT), 'der Bericht dieser Sitzung');
  assert.equal(screen.pollingFormFor('sample').interval.target, 'coordinator:HacsCoordinator');
  screen.hacsReport = null;
  screen.hacsView = { builds: { sample: { status: 'ok', polling_hint: HACS_HINT } } };
  assert.deepEqual(plain(screen.pollingHintFor('sample')), plain(HACS_HINT), 'der Bau aus dem Cache');
  screen.expertSources = {};
  assert.deepEqual(plain(screen.pollingHintFor('sample')), plain(POLL_HINT), 'Core ohne HACS-Quelle');
});

test('Abfragen: die Form der HACS-Quelle kommt nicht aus dem Core-Bericht', async () => {
  const { screen } = await mountPolling({ selected: [] });
  assert.equal(screen.pollingFormFor('sample').interval.target, 'coordinator:LiveCoordinator');
  screen.expertSources = { sample: HACS_SOURCE };
  screen.hacsReport = { status: 'ok', domain: 'sample', polling_hint: HACS_HINT, devices_hint: null };
  assert.equal(screen.pollingFormFor('sample').interval.target, 'coordinator:HacsCoordinator');
  assert.equal(screen.pollingFormFor('sample').interval.seconds, 120);
});

test('Abfragen: nach einem Neubau bleiben die Werte, wenn alle Ziele im Hinweis stehen', async () => {
  const { screen } = await mountPolling({ selected: [] });
  screen.pollingFormFor('sample');
  screen.setPollingValue('sample', 'interval', 'seconds', 900);
  const bigger = Object.assign({}, POLL_HINT, { coordinators: POLL_HINT.coordinators.concat([{ name: 'ThirdCoordinator', interval_s: null }]) });
  screen.expertReports = { sample: Object.assign({}, POLL_REPORT, { polling_hint: bigger }) };
  const form = screen.pollingFormFor('sample');
  assert.equal(form.interval.target, 'coordinator:LiveCoordinator');
  assert.equal(form.interval.seconds, 900);
  assert.equal(form.replaced, false);
});

test('Abfragen: nach einem Neubau ohne das gewaehlte Ziel gilt der Vorschlag und replaced ist wahr', async () => {
  const { screen } = await mountPolling({ selected: [] });
  screen.pollingFormFor('sample');
  screen.setPollingValue('sample', 'interval', 'seconds', 900);
  screen.expertReports = { sample: Object.assign({}, POLL_REPORT, { polling_hint: HACS_HINT }) };
  const form = screen.pollingFormFor('sample');
  assert.equal(form.interval.target, 'coordinator:HacsCoordinator');
  assert.equal(form.interval.seconds, 120);
  assert.equal(form.replaced, true);
});

test('Abfragen: ein gewaehltes Nein bleibt nach einem Neubau ein Nein', async () => {
  const { screen } = await mountPolling({ selected: [] });
  screen.setPollingTarget('sample', 'interval', '');
  screen.setPollingTarget('sample', 'diagnostic', '');
  screen.expertReports = { sample: Object.assign({}, POLL_REPORT, { polling_hint: HACS_HINT }) };
  const form = screen.pollingFormFor('sample');
  assert.equal(form.interval.target, '');
  assert.equal(form.diagnostic.target, '');
  assert.equal(form.replaced, false);
});

test('Abfragen: die Karte kommt nach Dashboard und zurueck aus dem gemerkten Stand', async () => {
  const { screen, shell } = await mountPolling({ selected: [] });
  fillSecrets(screen);
  screen.pollingFormFor('sample');
  screen.setPollingValue('sample', 'interval', 'seconds', 900);
  screen.start();
  const kept = plain(shell.installInput);
  const selection = Object.assign({}, SELECTION, { ha_ports_expert: ['sample'], ha_ports_expert_polling: {} });
  const again = await mount({ shell: { shared: { manifest: MANIFEST, selection }, installInput: kept } });
  again.screen.expertReports = { sample: POLL_REPORT };
  assert.equal(again.screen.pollingFormFor('sample').interval.seconds, 900);
  assert.equal(again.screen.pollingFormFor('sample').interval.target, 'coordinator:LiveCoordinator');
});

test('Abfragen Vorlage: die Sekunden der Normalzeile tragen ihre Einheit neben dem Feld', async () => {
  const { document, window } = await mountTemplate({ manifest: PORTS_MANIFEST });
  const data = () => window.Alpine.$data(document.querySelector('.expert-card').closest('[x-data]'));
  data().expertView = { status: 'ok', python: '3.13.1', pretest: true, components: [], builds: {} };
  data().expertDomain = 'sample';
  data().expertReports = { sample: POLL_REPORT };
  await until(() => document.querySelector('.expert-poll-val'), 'das Sekundenfeld steht da');
  const value = document.querySelector('.expert-poll-val');
  assert.ok(value, 'das Sekundenfeld steht bei einem Vorschlag');
  assert.ok(value.textContent.includes(window.I18n.t('configure.expert.polling.seconds')));
});
