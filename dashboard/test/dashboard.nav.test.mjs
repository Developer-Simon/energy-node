// Die Tab-Leiste wird am Handy zum Aufklappmenue. Getestet wird nur die
// Logik in dashboardShell() - ob das Menue auch *aussieht* wie eines,
// entscheidet CSS und damit die Sichtpruefung. jsdom kennt kein Layout.
//
// dashboard.js registriert seine Komponenten erst im alpine:init-Event.
// Der Test stellt ein Alpine-Doppel bereit und loest das Event aus; so
// braucht der Produktivcode keine Test-Naht.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';
import { fileURLToPath } from 'node:url';
import path from 'node:path';
import { JSDOM } from 'jsdom';

const here = path.dirname(fileURLToPath(import.meta.url));
const source = fs.readFileSync(
  path.join(here, '..', 'internal', 'webui', 'static', 'js', 'dashboard.js'),
  'utf8',
);

const TABS = `
  <button id="tab-overview" class="tab" role="tab" aria-controls="overview-panel">Übersicht</button>
  <button id="tab-devices" class="tab" role="tab" aria-controls="devices-panel">Geräte</button>
  <button id="tab-automations" class="tab" role="tab" aria-controls="automations-panel">Automationen</button>
`;

// Alle Reiter, die Tests mit Bereichswechsel brauchen. Ohne Berechtigung fehlt
// ein Reiter; setActivePanel laesst den Bereich dann unberuehrt.
const ALL_TABS = `${TABS}
  <button id="tab-energy" class="tab" role="tab" aria-controls="energy-panel">Energie</button>
  <button id="tab-config" class="tab" role="tab" aria-controls="config-panel">Konfiguration</button>
  <button id="tab-settings" class="tab" role="tab" aria-controls="settings-panel">Einstellungen</button>
  <button id="tab-layout" class="tab" role="tab" aria-controls="layout-panel">Layout</button>
`;

function createShell(navHtml = TABS, { bodyAttrs = '', url = 'http://localhost/' } = {}) {
  const dom = new JSDOM(
    `<!doctype html><html><body ${bodyAttrs}><div class="nav-shell"><nav id="dashboard-tabs">${navHtml}</nav></div></body></html>`,
    { runScripts: 'outside-only', url },
  );
  const context = dom.getInternalVMContext();
  const factories = {};
  dom.window.Alpine = { data: (name, fn) => { factories[name] = fn; }, directive: () => {} };
  // dashboard.js startet beim Laden ein Modul-Level-setInterval (die
  // Zeitstempel-Aktualisierung) - ein echtes window.setInterval wuerde den
  // Testprozess sonst am Leben halten, gleiche Lösung wie notifications.test.mjs.
  dom.window.setInterval = () => 0;
  // devicesPanel mixes in helpers from these scripts, which load before it.
  for (const name of ['entity-values.js', 'device-tile.js', 'overview-values.js', 'device-tile-values.js', 'compact-card-values.js', 'device-structure.js']) {
    vm.runInContext(fs.readFileSync(path.join(here, '..', 'internal', 'webui', 'static', 'js', name), 'utf8'), context);
  }
  vm.runInContext(source, context);
  dom.window.document.dispatchEvent(new dom.window.Event('alpine:init'));
  return { component: factories.dashboardShell(), window: dom.window, factories };
}

test('das Menue startet geschlossen', () => {
  const { component } = createShell();
  assert.equal(component.navOpen, false);
});

test('Umschalten oeffnet und schliesst das Menue', () => {
  const { component } = createShell();
  component.navOpen = !component.navOpen;
  assert.equal(component.navOpen, true);
  component.navOpen = !component.navOpen;
  assert.equal(component.navOpen, false);
});

test('setActivePanel schliesst das Menue und setzt den aktiven Bereich', () => {
  const { component } = createShell();
  component.navOpen = true;
  component.setActivePanel('devices-panel');
  assert.equal(component.navOpen, false);
  assert.equal(component.activePanel, 'devices-panel');
});

test('activeTabLabel liefert die Beschriftung des aktiven Tabs', () => {
  const { component } = createShell();
  assert.equal(component.activeTabLabel, 'Übersicht');
  component.setActivePanel('automations-panel');
  assert.equal(component.activeTabLabel, 'Automationen');
});

test('activeTabLabel bleibt leer, wenn kein passender Tab im DOM steht', () => {
  // Der Gast-Instanz fehlen sieben Tabs; ausserdem kann ein Fragment-Nachladen
  // die Leiste kurz ohne den gesuchten Button hinterlassen.
  const { component } = createShell('');
  assert.equal(component.activeTabLabel, '');
});

test('freigegebene Tabs heben die Breitendeckelung auf, gedeckelte setzen sie zurueck', () => {
  const { component, window } = createShell(ALL_TABS);
  window.document.body.dataset.widePanels = 'overview,layout';
  component.initWidePanels();
  assert.equal(window.document.body.style.getPropertyValue('--page-max'), 'none');

  component.setActivePanel('settings-panel');
  assert.equal(window.document.body.style.getPropertyValue('--page-max'), '1180px');

  component.setActivePanel('layout-panel');
  assert.equal(window.document.body.style.getPropertyValue('--page-max'), 'none');
});

test('eine leere Freigabeliste deckelt jeden Tab', () => {
  const { component, window } = createShell();
  window.document.body.dataset.widePanels = '';
  component.initWidePanels();
  assert.equal(window.document.body.style.getPropertyValue('--page-max'), '1180px');
});

test('layout-pages-changed nimmt nur wirklich neue Seiten in extraPages auf', () => {
  const { component, window } = createShell(`
    <button class="tab is-page" data-page-id="p1" data-page-name="Zuhause">Zuhause</button>
    <button class="tab is-page" data-page-id="p2" data-page-name="Werkstatt">Werkstatt</button>
  `);
  component.init();
  window.document.dispatchEvent(new window.CustomEvent('layout-pages-changed', {
    detail: {pages: [{id: 'p1', name: 'Zuhause'}, {id: 'p2', name: 'Werkstatt'}, {id: 'Garten', name: 'Garten'}]},
  }));
  assert.equal(component.extraPages.length, 1);
  assert.equal(component.extraPages[0].id, 'Garten');
  assert.equal(component.extraPages[0].name, 'Garten');
  assert.equal(component.activePage, 'Garten');
});

test('eine umbenannte Seite ersetzt ihren Tab, statt einen zweiten zu erzeugen', () => {
  // Eine server-seite mit neuem Namen geht in extraPages (zeigt neuen Namen)
  // und hiddenPages (versteckt alten Namen).
  const { component, window } = createShell(`
    <button class="tab is-page" data-page-id="p1" data-page-name="Zuhause">Zuhause</button>
    <button class="tab is-page" data-page-id="p2" data-page-name="Werkstatt">Werkstatt</button>
  `);
  component.init();
  window.document.dispatchEvent(new window.CustomEvent('layout-pages-changed', {
    detail: {pages: [{id: 'p1', name: 'Keller'}, {id: 'p2', name: 'Werkstatt'}], active: 'p1'},
  }));

  assert.equal(component.extraPages.length, 1, 'eine umbenannte seite in extraPages');
  assert.equal(component.extraPages[0].id, 'p1');
  assert.equal(component.extraPages[0].name, 'Keller');
  assert.deepEqual([...component.hiddenPages], ['p1'], 'alter tab-name ist versteckt');
  assert.equal(component.activePage, 'p1');
});

test('layout-pages-changed folgt der gemeldeten aktiven Seite', () => {
  const { component, window } = createShell(`
    <button class="tab is-page" data-page-id="p1" data-page-name="Zuhause">Zuhause</button>
    <button class="tab is-page" data-page-id="p2" data-page-name="Werkstatt">Werkstatt</button>
  `);
  component.init();
  window.document.dispatchEvent(new window.CustomEvent('layout-pages-changed', {
    detail: {pages: [{id: 'p2', name: 'Werkstatt'}], active: 'p2'},
  }));

  assert.deepEqual([...component.hiddenPages], ['p1'], 'die geloeschte Seite verschwindet');
  assert.equal(component.activePage, 'p2');
});

test('Umbenennen einer server-Seite haelt activePage (die ID) und gibt event {id, name}', () => {
  const { component, window } = createShell(`
    <button class="tab is-page" data-page-id="p1" data-page-name="Zuhause">Zuhause</button>
  `);
  component.init();
  component.activePage = 'p1';
  window.document.dispatchEvent(new window.CustomEvent('layout-pages-changed', {
    detail: {pages: [{id: 'p1', name: 'Keller'}], active: 'p1'},
  }));

  assert.equal(component.activePage, 'p1', 'activePage bleibt die ID');
  assert.ok(component.extraPages.some(p => p.id === 'p1' && p.name === 'Keller'));
});

test('extraPages und hiddenPages arbeiten mit IDs', () => {
  const { component, window } = createShell(`
    <button class="tab is-page" data-page-id="server1" data-page-name="Alt">Alt</button>
    <button class="tab is-page" data-page-id="server2" data-page-name="Beibehalten">Beibehalten</button>
  `);
  component.init();
  // Eine neue Seite, eine umbenannte server-seite
  window.document.dispatchEvent(new window.CustomEvent('layout-pages-changed', {
    detail: {pages: [{id: 'server1', name: 'Neu'}, {id: 'server2', name: 'Beibehalten'}, {id: 'new1', name: 'Ganz neu'}]},
  }));

  assert.ok(component.extraPages.some(p => p.id === 'server1'), 'umbenannte server-seite in extra mit ID');
  assert.ok(component.extraPages.some(p => p.id === 'new1'), 'neue seite in extra mit ID');
  assert.ok(component.hiddenPages.includes('server1'), 'alter tab versteckt mit ID');
});


test('dashboard-open-panel switches the tab and asks the energy page to focus rows', async () => {
  const { component, window } = createShell(ALL_TABS);
  component.loadPanel = () => {};
  component.init();
  const focused = [];
  window.addEventListener('energy-focus-rows', event => focused.push(event.detail.ids));
  window.dispatchEvent(new window.CustomEvent('dashboard-open-panel', { detail: { panel: 'energy-panel', energyFocus: ['a'] } }));
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(component.activePanel, 'energy-panel');
  assert.deepEqual(JSON.parse(JSON.stringify(window.__energyFocusRequest__)), ['a']);
  assert.deepEqual(focused, [['a']]);
});

test('dashboard-open-panel forwards config and automation focus requests', async () => {
  const { component, window } = createShell(ALL_TABS);
  component.loadPanel = () => {};
  component.init();
  const seen = [];
  window.addEventListener('config-focus-item', event => seen.push(['config', event.detail]));
  window.addEventListener('automation-focus-rule', event => seen.push(['automation', event.detail]));

  window.dispatchEvent(new window.CustomEvent('dashboard-open-panel', { detail: { panel: 'config-panel', configFocus: { config: 'battery_soc_devices', item: 'bank' } } }));
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(component.activePanel, 'config-panel');
  assert.deepEqual(JSON.parse(JSON.stringify(window.__configFocusRequest__)), { config: 'battery_soc_devices', item: 'bank' });
  assert.deepEqual(JSON.parse(JSON.stringify(seen)), [['config', { config: 'battery_soc_devices', item: 'bank' }]]);

  window.dispatchEvent(new window.CustomEvent('dashboard-open-panel', { detail: { panel: 'automations-panel', automationFocus: 'r 1' } }));
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(component.activePanel, 'automations-panel');
  assert.equal(window.__automationFocusRequest__, 'r 1');
  assert.deepEqual(JSON.parse(JSON.stringify(seen.at(-1))), ['automation', { id: 'r 1' }]);
});

// Modus "more": was nicht in die Zeile passt, wandert in "Weitere". jsdom kennt
// kein Layout, darum liefern die Tabs hier feste Breiten.
function createRow({ navWidth, mode = 'more' }) {
  const html = `${TABS}<span class="nav-more" hidden></span>`;
  const { component, window } = createShell(html);
  const nav = window.document.getElementById('dashboard-tabs');
  Object.defineProperty(nav, 'clientWidth', { value: navWidth });
  nav.querySelectorAll('button.tab').forEach((tab) => Object.defineProperty(tab, 'offsetWidth', { value: 100 }));
  Object.defineProperty(nav.querySelector('.nav-more'), 'offsetWidth', { value: 80 });
  component.navMode = mode;
  // jsdom ohne Layout-Takt: Frames laufen als Timer, initNav braucht sie.
  window.requestAnimationFrame = (fn) => setTimeout(fn, 0);
  return { component, nav };
}
const overflowIds = (nav) => [...nav.querySelectorAll('button.tab.is-overflow')].map((tab) => tab.id);

test('fitNav haelt alle Tabs in der Zeile, wenn sie passen', () => {
  const { component, nav } = createRow({ navWidth: 400 });
  component.fitNav();
  assert.deepEqual(overflowIds(nav), []);
  assert.equal(component.overflowNav.length, 0);
  assert.equal(nav.querySelector('.nav-more').hidden, true);
});

test('fitNav schiebt die letzten Tabs in die Liste Weitere', () => {
  const { component, nav } = createRow({ navWidth: 250 });
  component.fitNav();
  assert.deepEqual(overflowIds(nav), ['tab-devices', 'tab-automations']);
  assert.deepEqual([...component.overflowNav.map((item) => item.label)], ['Geräte', 'Automationen']);
  assert.equal(nav.querySelector('.nav-more').hidden, false);
});

test('fitNav tut im Modus menu nichts und raeumt vorherige Ausblendungen auf', () => {
  const { component, nav } = createRow({ navWidth: 250 });
  component.fitNav();
  component.navMode = 'menu';
  component.fitNav();
  assert.deepEqual(overflowIds(nav), []);
  assert.equal(component.overflowNav.length, 0);
});

// Die Liste "Weitere" rendert fitNav selbst neu (x-for, x-text). Sieht der
// Beobachter der Leiste das als Aenderung, misst fitNav ohne Ende weiter, am
// Handy ruckelt dann das Scrollen.
function watchFits(component) {
  component.$nextTick = (fn) => fn();
  component.$watch = () => {};
  let fits = 0;
  const fitNav = component.fitNav;
  component.fitNav = function () { fits += 1; return fitNav.call(this); };
  return () => fits;
}
const flushObservers = () => new Promise((resolve) => setTimeout(resolve, 0));

test('ein Neuzeichnen der Liste Weitere loest kein erneutes Messen aus', async () => {
  const { component, nav } = createRow({ navWidth: 250 });
  const fits = watchFits(component);
  component.initNav();
  await flushObservers();
  const before = fits();
  const item = nav.ownerDocument.createElement('button');
  item.textContent = 'Geräte';
  nav.querySelector('.nav-more').appendChild(item);
  item.firstChild.replaceWith(nav.ownerDocument.createTextNode('Geräte'));
  await flushObservers();
  assert.equal(fits(), before);
});

test('eine geaenderte Tab-Beschriftung misst die Leiste neu', async () => {
  const { component, nav } = createRow({ navWidth: 250 });
  const fits = watchFits(component);
  component.initNav();
  await flushObservers();
  const before = fits();
  nav.querySelector('#tab-devices').textContent = 'Alle Geräte';
  await flushObservers();
  assert.equal(fits(), before + 1);
});

test('ein Klick auf einen Eintrag der Liste loest den Tab selbst aus', () => {
  const { component, nav } = createRow({ navWidth: 250 });
  component.fitNav();
  let clicked = 0;
  nav.querySelector('#tab-devices').addEventListener('click', () => { clicked += 1; });
  component.overflowNav[0].el.click();
  assert.equal(clicked, 1);
});

// Device panel stand-in for the deviceFocus tests: the real devicesPanel
// factory, with selectDevice replaced by a recorder.
function devicesPanelFor(window, factories, selected) {
  const panel = factories.devicesPanel();
  panel.$root = window.document.createElement('div');
  panel.$root.id = 'devices-panel';
  panel.$refs = {};
  panel.selectDevice = id => { selected.push(id); };
  return panel;
}

test('a deviceFocus event opens the devices tab and selects the device there', async () => {
  const { component, window, factories } = createShell();
  component.loadPanel = () => {};
  component.init();
  const selected = [];
  devicesPanelFor(window, factories, selected).init();
  window.dispatchEvent(new window.CustomEvent('dashboard-open-panel', { detail: { panel: 'devices-panel', deviceFocus: 'plug' } }));
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(component.activePanel, 'devices-panel');
  assert.deepEqual(selected, ['plug']);
});

test('a pending deviceFocus request is taken when the devices panel starts later', () => {
  const { window, factories } = createShell();
  window.__deviceFocusRequest__ = 'plug';
  const selected = [];
  devicesPanelFor(window, factories, selected).init();
  assert.deepEqual(selected, ['plug']);
  assert.equal(window.__deviceFocusRequest__, null);
});

test('the overview component ignores a deviceFocus request so no hidden dialog opens', async () => {
  const { component, window, factories } = createShell();
  component.loadPanel = () => {};
  component.init();
  const selected = [];
  const overview = devicesPanelFor(window, factories, selected);
  overview.$root.id = 'overview-panel';
  window.__deviceFocusRequest__ = 'plug';
  overview.init();
  window.dispatchEvent(new window.CustomEvent('devices-focus-device', { detail: { id: 'plug' } }));
  assert.deepEqual(selected, []);
  assert.equal(window.__deviceFocusRequest__, 'plug');
});

test('activePanel startet mit data-initial-panel des Bodys', () => {
  const { component } = createShell(TABS, { bodyAttrs: 'data-initial-panel="devices-panel"' });
  assert.equal(component.activePanel, 'devices-panel');
});

test('ohne data-initial-panel startet die Huelle auf der Uebersicht', () => {
  const { component } = createShell();
  assert.equal(component.activePanel, 'overview-panel');
});

test('?panel= fuer einen ausgeblendeten Tab wird ignoriert', () => {
  const { component } = createShell(TABS, {
    bodyAttrs: 'data-initial-panel="devices-panel"',
    url: 'http://localhost/?panel=history',
  });
  component.loadPanel = () => {};
  component.init();
  assert.equal(component.activePanel, 'devices-panel');
});

test('?panel= fuer einen sichtbaren Tab wird uebernommen', () => {
  const { component } = createShell(TABS, { url: 'http://localhost/?panel=devices' });
  component.loadPanel = () => {};
  component.init();
  assert.equal(component.activePanel, 'devices-panel');
});

test('dashboard-open-panel fuer einen ausgeblendeten Tab laesst den Bereich unveraendert', async () => {
  const { component, window } = createShell(`
    <button id="tab-devices" class="tab" role="tab" aria-controls="devices-panel">Geraete</button>
  `);
  component.init();
  let loads = 0;
  component.loadPanel = () => { loads += 1; };
  window.dispatchEvent(new window.CustomEvent('dashboard-open-panel', { detail: { panel: 'automations-panel' } }));
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(component.activePanel, 'overview-panel');
  assert.equal(loads, 0, 'loadPanel bleibt ungerufen');
});

// Versteckte Zusaetze (Punkt, "Neu", "Offene Vorschlaege") gehoeren nicht in
// Beschriftung der Liste Weitere oder der Titelzeile.
test('die Beschriftung im Menue Weitere laesst versteckte Zusaetze weg', () => {
  const html = `<button id="tab-energy" class="tab" role="tab" aria-controls="energy-panel">Energie<span class="efficiency-tab-dot" aria-hidden="true"></span><span class="visually-hidden">Offene Vorschläge</span></button>`
    + '<button id="tab-efficiency" class="tab" role="tab" aria-controls="efficiency-panel">Effizienz<span class="efficiency-tab-dot" aria-hidden="true"></span><span class="visually-hidden">Neu</span></button>'
    + '<span class="nav-more" hidden></span>';
  const { component, window } = createShell(html);
  const nav = window.document.getElementById('dashboard-tabs');
  Object.defineProperty(nav, 'clientWidth', { value: 150 });
  nav.querySelectorAll('button.tab').forEach((tab) => Object.defineProperty(tab, 'offsetWidth', { value: 100 }));
  Object.defineProperty(nav.querySelector('.nav-more'), 'offsetWidth', { value: 80 });
  component.navMode = 'more';
  component.fitNav();
  assert.deepEqual([...component.overflowNav.map((item) => item.label)], ['Energie', 'Effizienz']);
});

test('activeTabLabel laesst versteckte Zusaetze weg', () => {
  const html = '<button id="tab-energy" class="tab" role="tab" aria-controls="energy-panel" aria-selected="true">Energie<span class="visually-hidden">Offene Vorschläge</span></button>';
  const { component } = createShell(html, { bodyAttrs: 'data-initial-panel="energy-panel"' });
  component.activePanel = 'energy-panel';
  assert.equal(component.activeTabLabel, 'Energie');
});

// Hinweispunkte der Reiterleiste: eine Quelle fuer Reiter, Liste "Weitere" und
// Menueknopf.
const DOT_FLAGS = {
  'tab-monitoring': 'monitoringNew',
  'tab-energy': 'energySuggestionsOpen',
  'tab-automations': 'automationFindingsOpen',
  'tab-settings': 'learningNewOpen',
};
const DOT_TABS = `${ALL_TABS}
  <button id="tab-monitoring" class="tab" role="tab" aria-controls="monitoring-panel">Monitoring</button>
  <button id="tab-efficiency" class="tab" role="tab" aria-controls="efficiency-panel">Effizienz</button>
`;
function quietShell(navHtml = DOT_TABS) {
  const shell = createShell(navHtml);
  shell.component.efficiencyTabNew = false;
  return shell;
}

test('jeder Hinweis setzt den Punkt genau an seinem Reiter', () => {
  for (const [id, flag] of Object.entries(DOT_FLAGS)) {
    const { component } = quietShell();
    assert.equal(component.tabHasDot(id), false, id);
    component[flag] = true;
    assert.equal(component.tabHasDot(id), true, id);
    assert.equal(component.tabHasDot('tab-devices'), false, id);
  }
});

test('der Einstellungs-Punkt steht auch fuer ungesehene Neuerungen der Checkliste', () => {
  const { component } = quietShell();
  component.$store = { onboarding: { unseenCount: 2 } };
  assert.equal(component.tabHasDot('tab-settings'), true);
  component.$store.onboarding.unseenCount = 0;
  assert.equal(component.tabHasDot('tab-settings'), false);
});

test('der Effizienz-Punkt braucht eine Messkette, sonst ist der Reiter verborgen', () => {
  const { component } = createShell(DOT_TABS);
  component.efficiencyTabNew = true;
  component.hasChains = false;
  assert.equal(component.tabHasDot('tab-efficiency'), false);
  component.hasChains = true;
  assert.equal(component.tabHasDot('tab-efficiency'), true);
});

test('der Menueknopf zeigt den Punkt fuer jeden vorhandenen Reiter mit Hinweis', () => {
  const { component } = quietShell();
  assert.equal(component.anyTabDot, false);
  component.monitoringNew = true;
  assert.equal(component.anyTabDot, true);
});

test('ein Hinweis ohne Reiter setzt keinen Punkt am Menueknopf', () => {
  const { component } = quietShell(TABS);
  component.$store = { onboarding: { unseenCount: 1 } };
  assert.equal(component.anyTabDot, false);
});

test('Weitere zeigt den Punkt nur, wenn ein versteckter Reiter einen Hinweis hat', () => {
  const { component } = createRow({ navWidth: 250 });
  component.efficiencyTabNew = false;
  component.fitNav();
  assert.equal(component.overflowHasDot, false);
  component.automationFindingsOpen = true;
  assert.equal(component.overflowHasDot, true);
  component.automationFindingsOpen = false;
  component.monitoringNew = true;
  assert.equal(component.overflowHasDot, false);
});

const webui = path.join(here, '..', 'internal', 'webui');
const baseTemplate = fs.readFileSync(path.join(webui, 'templates', 'base.html'), 'utf8');
const navShell = baseTemplate.slice(baseTemplate.indexOf('<div class="nav-shell"'), baseTemplate.indexOf('<div class="page-content">'));
const baseCss = fs.readFileSync(path.join(webui, 'static', 'css', 'base.css'), 'utf8');

test('alle Punkte der Reiterleiste nutzen tab-dot und haengen hinter der Beschriftung', () => {
  assert.doesNotMatch(navShell, /ob-marker|efficiency-tab-dot/);
  for (const id of [...Object.keys(DOT_FLAGS), 'tab-efficiency']) {
    const button = navShell.match(new RegExp(`<button id="${id}"[^\n]*?</button>`))[0];
    assert.equal(button.match(/class="tab-dot"/g).length, 1, id);
    assert.ok(button.includes(`x-show="tabHasDot('${id}')"`), id);
    assert.match(button, /\{\{t "nav\.[a-z_]+"\}\}<span class="tab-dot"/, id);
  }
  assert.match(navShell, /<span class="tab-dot" aria-hidden="true" x-show="anyTabDot" x-cloak><\/span>/);
  assert.match(navShell, /<span class="tab-dot" aria-hidden="true" x-show="overflowHasDot" x-cloak><\/span>/);
  assert.match(navShell, /<span x-text="item\.label"><\/span><span class="tab-dot" aria-hidden="true" x-show="tabHasDot\(item\.key\)" x-cloak><\/span>/);
});

test('vor dem Start von Alpine blitzt kein Punkt auf', () => {
  const dots = navShell.match(/<span class="tab-dot"[^>]*>/g);
  assert.equal(dots.length, 8);
  for (const dot of dots) assert.ok(dot.includes(' x-cloak'), dot);
});

test('der Punkt sitzt oben rechts, nur in den senkrechten Listen hinter dem Text', () => {
  assert.match(baseCss, /\n\.tab-dot \{ position: absolute; top: \.55rem; right: \.3rem; width: 7px; height: 7px; border-radius: 50%; background: var\(--accent\); \}/);
  assert.match(baseCss, /\n\.nav-more-list \.tab-dot \{ position: static;/);
  assert.match(baseCss, /\.nav-shell\[data-nav-mode="menu"\] nav#dashboard-tabs \.tab-dot \{ position: static;/);
  assert.match(baseCss, /\.nav-menu-toggle \{ position: relative;/);
});

// Duerfen Reiter schrumpfen, misst fitNav zu schmale Breiten, laesst zu viele
// in der Zeile und "Device-Map" bricht um.
test('im Modus Weitere behalten die Reiter beim Messen ihre volle Breite', () => {
  assert.match(baseCss, /\n\.nav-shell\[data-nav-mode="more"\] nav#dashboard-tabs \.tab \{ flex-shrink: 0; \}/);
});

// Die Reiterleiste bricht in Zeilen um (flex-wrap: wrap). Senkrecht wird daraus
// eine zweite Spalte, sobald die Liste hoeher ist als ihre Obergrenze.
test('das Aufklappmenue bleibt einspaltig und erreicht jeden Eintrag', () => {
  const list = baseCss.match(/\n  \.nav-shell\[data-nav-mode="menu"\] nav#dashboard-tabs \{([^}]*)\}/)[1];
  assert.match(list, /flex-wrap: nowrap;/);
  const open = baseCss.match(/\n  \.nav-shell\[data-nav-mode="menu"\] nav#dashboard-tabs\.nav-open \{([^}]*)\}/)[1];
  assert.match(open, /max-height: 60rem;/);
  assert.match(open, /overflow-y: auto;/);
});

// Gleitende Markierung im Modus "Weitere" (dashboard.js, trackNavIndicator).
const plain = (value) => JSON.parse(JSON.stringify(value));

test('navIndicatorGeometry legt die Markierung um den Reiter, 8 px kuerzer', () => {
  const { window } = createShell();
  const { navIndicatorGeometry } = window.dashboardNav;
  assert.deepEqual(plain(navIndicatorGeometry(100, 180, 90, 0)), { x: 88, width: 74 });
  assert.deepEqual(plain(navIndicatorGeometry(0, 0, 10, 0)), { x: 8, width: 8 });
  assert.equal(navIndicatorGeometry(100, 180, 90, 20).x, 108);
});

test('initNav zweimal aufgerufen legt nur eine Markierung an', () => {
  const { component, nav } = createRow({ navWidth: 250 });
  const window = nav.ownerDocument.defaultView;
  component.$nextTick = (fn) => fn();
  component.$watch = () => {};
  component.initNav();
  component.initNav();
  assert.equal(nav.querySelectorAll('.nav-indicator').length, 1);
});

test('ein Wechsel des aktiven Reiters misst die Leiste nicht neu', async () => {
  const { component, nav } = createRow({ navWidth: 250 });
  const window = nav.ownerDocument.defaultView;
  const fits = watchFits(component);
  component.initNav();
  await flushObservers();
  const before = fits();
  nav.querySelector('#tab-devices').classList.add('active');
  await flushObservers();
  assert.equal(fits(), before);
});
