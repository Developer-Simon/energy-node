(() => {
  // Prefixes an absolute in-app path with the reverse-proxy base path that
  // base.html publishes before any deferred script runs. Empty (and thus a
  // no-op) on direct access, so every generated URL stays byte-identical.
  const withBase = path => `${window.__DASHBOARD_BASE_PATH__ || ''}${path}`;
  // Falls back to the key when i18n.js is absent (unit tests load this file
  // alone), so a missing runtime shows a visible gap instead of throwing.
  const t = (key, params) => (window.I18n ? window.I18n.t(key, params) : key);
  const tn = (key, n, params) => (window.I18n ? window.I18n.tn(key, n, params) : key);
  const apiError = (body, fallbackKey) => (window.I18n ? window.I18n.error(body, fallbackKey) : (body && body.message) || fallbackKey || 'common.request_failed');

  // Welche SSE-Themen ein Kartentyp braucht. Die Namen sind zugleich die
  // Zweige im Rumpf (siehe events.go). Ein Typ ohne Eintrag braucht keins:
  // die Verlaufskachel liest den Browser-Speicher selbst.
  const LIVE_TOPICS_BY_KIND = {
    energy_flow: ['energy'], energy_band: ['energy'], energy_ring: ['energy'],
    energy_board: ['energy'], energy_day: ['energy'], energy_schema: ['energy'],
    energy_status: ['energy'], battery_status: ['energy'],
    entity_value: ['entities'], entity_group: ['entities'],
    diagnostics: ['diagnostics'],
    energy_stats: ['energy_stats'],
    device: ['devices', 'entities'],
  };

  // Der Bedarf eines Panels als sortierter, mit Komma verbundener String.
  // Ein verdecktes Panel abonniert nichts, darum zaehlt nur das aktive. Ohne
  // Themen kommen weiter Versionswechsel, an denen Automationen, Device Map
  // und Energie-Anlage ihren Takt haben.
  const liveTopicsFor = (panel, panelId) => {
    const topics = new Set();
    if (panel && panelId === 'overview-panel') {
      for (const item of panel.querySelectorAll('[data-layout-item-kind]')) {
        for (const topic of LIVE_TOPICS_BY_KIND[item.dataset.layoutItemKind] || []) topics.add(topic);
      }
    } else if (panel && panelId === 'devices-panel' && panel.querySelector('#devices-live')) {
      topics.add('entities');
      topics.add('devices');
    } else if (panelId === 'stats-panel') {
      topics.add('energy_stats');
    } else if (panelId === 'efficiency-panel') {
      topics.add('energy');
      topics.add('energy_stats');
    }
    return [...topics].sort().join(',');
  };

  // Welche Geraete das aktive Panel zeigt, fuer ?devices=. :auto heisst: die
  // Kachel waehlt ihre Zeilen automatisch und braucht rows. Steht ein Geraet
  // mehrfach im Raster, gewinnt :auto. Der Geraete-Tab zeigt alle (*).
  const liveDevicesFor = (panel, panelId) => {
    if (!panel) return '';
    if (panelId === 'devices-panel') {
      const live = panel.querySelector('#devices-live');
      if (!live) return '';
      return live.dataset.deviceViewMode === 'control' ? '*' : '*:auto';
    }
    if (panelId !== 'overview-panel') return '';
    const auto = new Map();
    for (const item of panel.querySelectorAll('[data-layout-item-kind="device"]')) {
      const id = item.dataset.layoutItemRef;
      if (!id) continue;
      const isAuto = item.dataset.display === 'compact' && item.dataset.compactConfigured !== 'true';
      auto.set(id, Boolean(auto.get(id)) || isAuto);
    }
    return [...auto.keys()].sort().map(id => (auto.get(id) ? `${id}:auto` : id)).join(',');
  };

  const NAV_MODE_KEY = 'dashboard.navMode';
  const readNavMode = () => {
    try { return window.localStorage.getItem(NAV_MODE_KEY) === 'menu' ? 'menu' : 'more'; } catch (error) { return 'more'; }
  };

  // Der Punkt am Reiter Effizienz zeigt sich, bis der Nutzer ihn einmal
  // geoeffnet hat. Ohne localStorage (privater Modus) bleibt er bei jedem
  // Laden stehen, die Seite funktioniert trotzdem.
  const EFFICIENCY_SEEN_KEY = 'efficiency.tab_seen';
  const efficiencyTabWasSeen = () => {
    try { return window.localStorage.getItem(EFFICIENCY_SEEN_KEY) === '1'; } catch (error) { return false; }
  };
  const rememberEfficiencyTabSeen = () => {
    try { window.localStorage.setItem(EFFICIENCY_SEEN_KEY, '1'); } catch (error) { /* private mode: the dot comes back on the next visit */ }
  };

  // Wie viele Tabs (Breiten in px) in der Zeile bleiben: alle, wenn sie passen,
  // sonst so viele, wie neben den Knopf "Weitere" passen. Gleiche Logik steht in
  // settings.page.js fuer die Unter-Tabs.
  const visibleTabCount = (widths, available, moreWidth, gap) => {
    const total = widths.reduce((sum, width) => sum + width, 0) + gap * Math.max(widths.length - 1, 0);
    if (total <= available) return widths.length;
    let used = moreWidth;
    let count = 0;
    for (const width of widths) {
      used += width + gap;
      if (used > available) break;
      count += 1;
    }
    return count;
  };

  // Lage und Breite der gleitenden Markierung unter dem aktiven Reiter, in px
  // relativ zur Leiste. Die Markierung ist 8 px kuerzer als der Reiter.
  const navIndicatorGeometry = (navLeft, targetLeft, targetWidth, scrollLeft, inset = 8) => ({
    x: targetLeft - navLeft + scrollLeft + inset,
    width: Math.max(targetWidth - 2 * inset, 8),
  });
  window.dashboardNav = { navIndicatorGeometry };

  // Text eines Reiters ohne versteckte Zusaetze (Punkt, "Neu", "Offene
  // Vorschlaege"): die stehen fuer Screenreader im Reiter, gehoeren aber
  // nicht in das Menue "Weitere" oder die Titelzeile.
  const tabLabel = (tab) => {
    const copy = tab.cloneNode(true);
    copy.querySelectorAll('.visually-hidden, [aria-hidden="true"]').forEach((node) => node.remove());
    return copy.textContent.trim();
  };

  // Reiter, die einen Hinweispunkt tragen koennen (siehe tabHasDot).
  const DOT_TABS = ['tab-efficiency', 'tab-monitoring', 'tab-energy', 'tab-automations', 'tab-settings', 'tab-devices'];

  const dashboardShell = () => ({
    activePanel: document.body.dataset.initialPanel || 'overview-panel',
    // Der Reiter Effizienz zeigt sich nur, solange es Messketten gibt. Der
    // Wert kommt vom Server und folgt danach den Rollenaenderungen.
    hasChains: document.body.dataset.hasChains === 'true',
    activePage: '',
    // Nur die Mobilansicht liest diesen Zustand: oberhalb 700px greift
    // keine CSS-Regel darauf zu, die Tab-Leiste rendert wie eh und je.
    navOpen: false,

    // Hauptmenue bei wenig Platz: "more" (eine Zeile, Rest unter "Weitere") oder
    // "menu" (Aufklappmenue unter 700px). Gilt pro Browser (localStorage, Schluessel
    // dashboard.navMode), geschaltet wird auf Einstellungen > Darstellung.
    navMode: readNavMode(),
    // Punkt am Reiter Effizienz, solange er nie geoeffnet wurde (siehe oben).
    efficiencyTabNew: !efficiencyTabWasSeen(),
    // Punkt am Reiter Energie, solange Messketten-Vorschlaege offen sind.
    energySuggestionsOpen: false,
    // Punkt am Reiter Automationen, solange Regel-Befunde oder offene Vorschlaege da sind.
    // automationFindingsOpen ergibt sich aus den beiden Teilen (siehe updateAutomationDot).
    automationFindingsOpen: false,
    automationFindingsHas: false,
    automationSuggestionsHas: false,
    // Punkt am Reiter Monitoring, solange neue Meldungen ohne Quittung da sind.
    monitoringNew: false,
    // Punkt am Reiter Einstellungen, solange neu aktive Lernfunktionen auf eine
    // Quittung warten. learningCanEdit kommt aus der Sitzung (null = noch nicht gefragt).
    learningNewOpen: false,
    learningCanEdit: null,
    // Tabs, die nicht in die Zeile passen, fuer die Liste "Weitere":
    // {key, label, el, active}.
    overflowNav: [],
    navMoreOpen: false,

    initNav() {
      const nav = document.getElementById('dashboard-tabs');
      if (!nav) return;
      // Zweiter Aufruf: Markierung und Beobachter gibt es schon, nicht doppelt anlegen.
      if (nav.querySelector('.nav-indicator')) return;
      this.trackNavIndicator(nav);
      const refit = () => this.$nextTick(() => this.fitNav());
      window.addEventListener('nav-mode-changed', (event) => {
        this.navMode = event.detail && event.detail.mode === 'menu' ? 'menu' : 'more';
        refit();
      });
      this.$watch('hiddenPages', refit);
      this.$watch('extraPages', refit);
      if (typeof ResizeObserver === 'function') new ResizeObserver(refit).observe(nav);
      // Die Liste "Weitere" zeichnet fitNav selbst neu. Zaehlte das als
      // Aenderung, liefe fitNav in einer Schleife ohne Ende.
      const inMore = (record) => {
        const node = record.target.nodeType === 1 ? record.target : record.target.parentElement;
        return Boolean(node && node.closest('.nav-more'));
      };
      if (typeof MutationObserver === 'function') {
        new MutationObserver((records) => { if (!records.every(inMore)) refit(); })
          .observe(nav, {childList: true, subtree: true, characterData: true});
      }
      document.fonts?.ready?.then(refit);
      refit();
    },

    // Eine Markierung, die unter dem aktiven Reiter gleitet (Modus "Weitere").
    // Beobachtet werden nur Klassen und der Modus, keine Kinder: Die Markierung
    // selbst und die Liste "Weitere" loesen so kein Neumessen aus. Alle Ausloeser
    // laufen in einem Frame, und style wird nur bei geaenderter Lage geschrieben.
    trackNavIndicator(nav) {
      const shell = nav.closest('.nav-shell');
      const ind = document.createElement('span');
      ind.className = 'nav-indicator';
      ind.setAttribute('aria-hidden', 'true');
      nav.appendChild(ind);
      let frame = 0;
      let placed = '';
      const place = () => {
        frame = 0;
        const target = nav.querySelector('button.tab.active:not(.is-overflow)') || nav.querySelector('.nav-more-toggle.active');
        if (!shell || shell.dataset.navMode !== 'more' || !target || !target.offsetWidth) {
          if (ind.style.opacity !== '0') ind.style.opacity = '0';
          return;
        }
        const n = nav.getBoundingClientRect();
        const r = target.getBoundingClientRect();
        const geo = window.dashboardNav.navIndicatorGeometry(n.left, r.left, r.width, nav.scrollLeft);
        const key = `${geo.x}|${geo.width}`;
        if (key !== placed) {
          placed = key;
          ind.style.width = `${geo.width}px`;
          ind.style.transform = `translateX(${geo.x}px)`;
        }
        if (ind.style.opacity !== '1') ind.style.opacity = '1';
      };
      const schedule = () => { if (!frame) frame = requestAnimationFrame(place); };
      new MutationObserver(schedule).observe(nav, { attributes: true, attributeFilter: ['class'], subtree: true });
      if (shell) new MutationObserver(schedule).observe(shell, { attributes: true, attributeFilter: ['data-nav-mode'] });
      if (typeof ResizeObserver === 'function') new ResizeObserver(schedule).observe(nav);
      document.fonts?.ready?.then(schedule);
      place();
      // Erst nach dem ersten Setzen weich, sonst gleitet sie beim Laden von links herein.
      requestAnimationFrame(() => requestAnimationFrame(() => ind.classList.add('is-ready')));
    },

    // Misst bei allen Tabs in der Zeile und blendet aus, was nicht passt. Laeuft in
    // einem Frame, die Zwischenstufe wird nie gemalt. Ein verborgenes Panel hat
    // keine Breite, dann kommt der ResizeObserver spaeter nochmal.
    fitNav() {
      const nav = document.getElementById('dashboard-tabs');
      if (!nav) return;
      const more = nav.querySelector('.nav-more');
      const tabs = [...nav.querySelectorAll('button.tab')];
      tabs.forEach((tab) => tab.classList.remove('is-overflow'));
      if (this.navMode !== 'more' || nav.clientWidth === 0) {
        this.overflowNav = [];
        if (more) more.hidden = true;
        return;
      }
      const shown = tabs.filter((tab) => getComputedStyle(tab).display !== 'none');
      more.hidden = false;
      const style = getComputedStyle(nav);
      const available = nav.clientWidth - (parseFloat(style.paddingLeft) || 0) - (parseFloat(style.paddingRight) || 0);
      const gap = parseFloat(style.columnGap) || 0;
      const keep = visibleTabCount(shown.map((tab) => tab.offsetWidth), available, more.offsetWidth, gap);
      const rest = shown.slice(keep);
      rest.forEach((tab) => tab.classList.add('is-overflow'));
      this.overflowNav = rest.map((tab, index) => ({
        key: tab.id || tab.dataset.pageId || `tab-${index}`,
        label: tabLabel(tab),
        el: tab,
        active: tab.classList.contains('active'),
      }));
      more.hidden = rest.length === 0;
      if (rest.length === 0) this.navMoreOpen = false;
    },

    // Hat der Reiter einen Hinweis? Eine Quelle fuer den Punkt am Reiter, in der
    // Liste "Weitere" und an den beiden Menueknoepfen.
    tabHasDot(id) {
      switch (id) {
        case 'tab-efficiency': return this.hasChains && this.efficiencyTabNew;
        case 'tab-monitoring': return this.monitoringNew;
        case 'tab-energy': return this.energySuggestionsOpen;
        case 'tab-automations': return this.automationFindingsOpen;
        case 'tab-devices': return this.haSelectDot();
        // Ein Punkt fuer beides: ungesehene Neuerungen und neue Lernfunktionen.
        // Der Wechsel zu Home Assistant zeigt hier und am Eintrag Home Assistant einen Punkt.
        case 'tab-settings': return this.learningNewOpen || Boolean(this.$store?.onboarding?.unseenCount) || this.switchDot();
        case 'settings-homeassistant': return this.switchDot();
        default: return false;
      }
    },

    // Punkt am Reiter Geraete: Home Assistant hat noch keine Auswahl, oder es gibt neue Geraete.
    // Waehrend HA neu startet bleibt er aus.
    haSelectDot() {
      const store = this.$store?.haSelection;
      if (!store || !store.loaded || !store.summary || store.status?.restarting) return false;
      return store.summary.initialized === false || store.summary.new > 0;
    },

    // Punkt des Wechsels zu Home Assistant: Angebot, zu dem der Nutzer etwas tun darf.
    // Die Auswertung liegt in HAModel.switchDot (ha-model.js, nur mit ha_switch geladen).
    switchDot() {
      const store = this.$store?.haSwitch;
      return Boolean(store && store.loaded && window.HAModel && window.HAModel.switchDot(store.sw));
    },

    get anyTabDot() {
      return DOT_TABS.some((id) => this.tabHasDot(id) && Boolean(document.getElementById(id)));
    },

    get overflowHasDot() {
      return this.overflowNav.some((item) => this.tabHasDot(item.key));
    },

    // Welcher Eintrag aktiv ist, steht in den Klassen der Tabs (Alpine setzt sie
    // nach dem Wechsel), darum liest das hier nach $nextTick neu.
    syncNavActive() {
      this.overflowNav = this.overflowNav.map((item) => ({...item, active: item.el.classList.contains('active')}));
    },

    // Aus dem DOM gelesen statt dupliziert: eine Tabelle panel-id -> Text
    // muesste bei jeder Tab-Umbenennung in base.html nachgezogen werden.
    get activeTabLabel() {
      const tab = document.querySelector(`[role="tab"][aria-controls="${this.activePanel}"]`);
      return tab ? tabLabel(tab) : '';
    },
    expandedEntities: {},
    panelRequests: {},
    editorAssetsPromise: null,
    panelErrors: {},
    liveSource: null,
    liveFallback: null,
    // Die Themen, mit denen liveSource geoeffnet ist. null heisst: noch nie
    // verbunden.
    liveTopics: null,
    liveDevices: '',

    // Tabs, die die volle Fensterbreite nutzen duerfen. Serverseitig ins
    // data-Attribut geschrieben, damit die Breite schon beim ersten Anstrich
    // stimmt - ein nachgeladener GET wuerde sichtbar springen.
    widePanels: [],

    // Im Editor mit "+ Seite" angelegte, noch nicht gespeicherte Seiten.
    // base.html rendert daraus zusaetzliche .tab.is-page-Knoepfe (x-for).
    // Nach echtem Speichern kommen die Seiten serverseitig und die Liste
    // wird beim naechsten Anstrich leer.
    // Enthaelt Objekte mit {id, name}.
    extraPages: [],

    // Server-gerenderte Seiten-Tabs, die der Editor inzwischen umbenannt oder
    // geloescht hat. Enthaelt Seiten-IDs.
    hiddenPages: [],
    // Genau ein Besitzer fuer das Uebersichts-Fragment: der
    // registry-updated-Zuhoerer in devicesPanel(). Der laedt ueber
    // refreshLiveFragment(), das sein Ziel aus $root.id ableitet und
    // view_mode an die URL haengt - beides fehlte dem Aufruf, der frueher
    // hier stand. Gemessen liefen dadurch zwei *verschiedene* Fragmente in
    // dieselbe Zielstelle, und die Reihenfolge der Antworten entschied.
    publishRegistryUpdate(detail = {}) {
      window.dispatchEvent(new CustomEvent('registry-updated', {detail}));
    },

    // Ein Reiter, den der Nutzer nicht sieht (fehlende Berechtigung), ist
    // kein Ziel: der Aufruf bleibt ohne Wirkung.
    hasTab(panel) {
      return Boolean(document.querySelector(`[role="tab"][aria-controls="${panel}"]`));
    },

    // Der Effizienz-Reiter gilt als gesehen, sobald der Nutzer ihn betritt.
    seeEfficiencyTab() {
      if (!this.efficiencyTabNew) return;
      this.efficiencyTabNew = false;
      rememberEfficiencyTabSeen();
    },

    // Punkt am Energie-Reiter, solange Messketten-Vorschlaege offen sind.
    // Fehler lassen den Punkt, wie er ist.
    async refreshEnergySuggestions() {
      if (!this.hasTab('energy-panel')) return;
      let body;
      try {
        body = await requestJSON('/api/v1/energy/chain-suggestions');
      } catch (error) {
        return;
      }
      this.energySuggestionsOpen = !(body && body.disabled) && Array.isArray(body && body.suggestions) && body.suggestions.length > 0;
    },

    // Punkt am Automationen-Reiter, solange Regel-Befunde offen sind.
    // Fehler lassen den Punkt, wie er ist.
    async refreshAutomationFindings() {
      if (!this.hasTab('automations-panel')) return;
      let body;
      try {
        body = await requestJSON('/api/v1/automations/findings');
      } catch (error) {
        return;
      }
      // Nur Befunde mit einer Regel zaehlen fuer den Punkt; die Verschattung hat keine Regel.
      this.automationFindingsHas = Array.isArray(body && body.findings) && body.findings.some((f) => (f.rule_ids || []).length > 0);
      this.updateAutomationDot();
    },

    // Punkt am Monitoring-Reiter, solange neue Meldungen ohne Quittung offen sind.
    // Fehler lassen den Punkt, wie er ist.
    async refreshMonitoring() {
      if (!this.hasTab('monitoring-panel')) return;
      let body;
      try {
        body = await requestJSON('/api/v1/monitoring');
      } catch (error) {
        return;
      }
      this.monitoringNew = Boolean(body) && Number(body.new_count) > 0;
    },

    // Offene Vorschlaege zaehlen fuer den Punkt am Automationen-Reiter, aber nur,
    // solange "Muster lernen" an ist. Fehler lassen den Punkt, wie er ist.
    async refreshAutomationSuggestions() {
      if (!this.hasTab('automations-panel')) return;
      let body;
      try {
        body = await requestJSON('/api/v1/automations/suggestions');
      } catch (error) {
        return;
      }
      this.automationSuggestionsHas = !!(body && body.enabled) && Array.isArray(body.suggestions) && body.suggestions.length > 0;
      this.updateAutomationDot();
    },

    updateAutomationDot() {
      this.automationFindingsOpen = this.automationFindingsHas || this.automationSuggestionsHas;
    },

    // Punkt am Reiter Einstellungen, solange neu aktive Lernfunktionen offen sind.
    // Nur mit edit_setup und fertiger Einrichtung. Fehlt view_automations, lehnt
    // der Status ab: das ist kein Fehler des Punkts, er bleibt, wie er ist.
    async refreshLearningNew() {
      if (!this.hasTab('settings-panel')) return;
      try {
        if (this.learningCanEdit === null) {
          // Ohne Konten oder ohne Rollenliste gilt wie auf der Einstellungsseite: erlaubt.
          const session = await requestJSON('/api/v1/auth/session').catch(() => null);
          this.learningCanEdit = !session || !Array.isArray(session.roles) || session.roles.includes('edit_setup');
        }
        if (!this.learningCanEdit) {
          this.learningNewOpen = false;
          return;
        }
        const status = await requestJSON('/api/v1/learning/status');
        const features = status.features || {};
        const fresh = Array.isArray(status.new) ? status.new : [];
        this.learningNewOpen = Boolean(status.setup_done) && fresh.some(key => Boolean(features[key] && features[key].on));
      } catch (error) {
        return;
      }
    },

    async setActivePanel(panel) {
      if (!this.hasTab(panel)) return;
      // Verlaesst der Nutzer die Uebersicht mit offenem Bearbeitungsmodus und
      // ungespeicherten Aenderungen, fragt erst der Waechter des Editors nach
      // (Themen-<dialog>, kein window.confirm). Sagt er ab, bleibt alles stehen.
      const editor = window.__layoutEditor__;
      if (editor && this.activePanel === 'overview-panel' && panel !== 'overview-panel'
          && editor.unsaved && !(await editor.confirmLeave('tab'))) return;
      this.navOpen = false;
      this.activePanel = panel;
      if (panel === 'efficiency-panel') this.seeEfficiencyTab();
      this.applyPageWidth();
      this.loadPanel(panel);
      this.syncLiveTopics();
      window.dispatchEvent(new CustomEvent('dashboard-panel-changed', {detail: {panel}}));
    },

    async setActivePage(id) {
      // Aendert die aktive Layout-Seite und zeigt die Uebersicht an. Ein
      // Seitenwechsel wirft den Editor-Inhalt ebenso um wie ein Tab-Wechsel -
      // darum derselbe Waechter.
      const editor = window.__layoutEditor__;
      if (editor && editor.unsaved && id !== this.activePage && !(await editor.confirmLeave('tab'))) return;
      this.activePage = id;
      this.setActivePanel('overview-panel');
      // Die Seite steckt im server-gerenderten Fragment, nicht in einer
      // CSS-Klasse: ohne diesen Anstoss bliebe nach dem Tab-Klick genau
      // dieselbe Seite stehen. devicesPanel() hoert darauf und laedt
      // #overview-live mit dem neuen page= nach.
      window.dispatchEvent(new CustomEvent('layout-page-changed', {detail: {page: id}}));
    },

    initWidePanels() {
      this.widePanels = (document.body.dataset.widePanels || '').split(',').filter(Boolean);
      this.applyPageWidth();
      // Die Einstellungsseite speichert ohne Neuladen; ohne das Ereignis
      // wuerde die Breite erst beim naechsten Seitenaufruf folgen.
      document.addEventListener('wide-panels-changed', event => {
        this.widePanels = event.detail?.panels || [];
        this.applyPageWidth();
      });
    },

    // Der Tab-Schluessel ist die Panel-ID ohne das Suffix -panel.
    applyPageWidth() {
      const key = String(this.activePanel || '').replace(/-panel$/, '');
      document.body.style.setProperty('--page-max', this.widePanels.includes(key) ? 'none' : '1180px');
    },

    async loadPanel(panel) {
      const container = document.getElementById(panel);
      if (!container || container.dataset.panelLoaded === 'true' || this.panelRequests[panel]) return;
      let source = container.dataset.panelSrc;
      if (!source) return;
      if (panel === 'config-panel') {
        const configName = new URLSearchParams(window.location.search).get('config');
        if (configName) source += `&config=${encodeURIComponent(configName)}`;
      }
      const request = new AbortController();
      this.panelRequests[panel] = request;
      delete this.panelErrors[panel];
      try {
        // data-panel-src is already prefixed by the template, so the loader
        // gets it verbatim (no dashboardPath() here).
        const loaded = await window.dashboardFragments.load(container, {
          src: source,
          css: container.dataset.panelCss,
          script: container.dataset.panelScript,
          swap: 'outer',
          signal: request.signal,
          isCurrent: () => this.activePanel === panel,
        });
        if (loaded) {
          loaded.dataset.panelLoaded = 'true';
          this.syncLiveTopics();
        }
      } catch (error) {
        if (error.name !== 'AbortError') this.panelErrors[panel] = error.message;
      } finally {
        delete this.panelRequests[panel];
      }
    },

    // Thin forwarders: the loader state lives at module level (see
    // dashboardFragments below), tests and the editor still call these here.
    loadAsset(source, type) {
      return loadAssetList(source, type);
    },

    loadSingleAsset(source, type) {
      return loadOneAsset(source, type);
    },

    // Die Editor-Abhaengigkeiten kommen erst beim ersten Druck auf Editieren.
    // overview-panel ist das einzige Panel ohne data-panel-src - es steht
    // inline in der Seite, und ohne diese Bremse zahlte jeder Aufruf der
    // Uebersicht Editor-Code und Choices mit. Das Promise wird gemerkt, damit
    // ein zweiter Klick nichts nachlaedt; bei Fehlschlag wird es verworfen,
    // sonst bliebe der Editor nach einem Netzausfall dauerhaft tot.
    editorAssetsReady() {
      if (!this.editorAssetsPromise) {
        const panel = document.getElementById('overview-panel');
        this.editorAssetsPromise = Promise.all([
          this.loadAsset(panel?.dataset.editorScript, 'script'),
          this.loadAsset(panel?.dataset.editorCss, 'style'),
        ]).catch(error => { this.editorAssetsPromise = null; throw error; });
      }
      return this.editorAssetsPromise;
    },

    init() {
      // Die serverseitig gerenderten Layout-Seiten-Tabs. Neue Seiten aus dem
      // Editor (layout-pages-changed) werden dagegen abgeglichen, damit nur
      // die wirklich neuen als extraPages erscheinen.
      this._basePages = [...document.querySelectorAll('.tab.is-page')].map(tab => tab.dataset.pageId).filter(Boolean);
      // Speichere die server-seitigen Namen der Basis-Seiten, um Umbenennungen zu erkennen.
      this._serverPageNames = new Map(
        [...document.querySelectorAll('.tab.is-page')]
          .map(tab => [tab.dataset.pageId, tab.dataset.pageName])
      );
      // Ohne Vorgabe rendert der Server die erste Seite (activePage() in
      // webui.go). Damit der zugehoerige Tab von Anfang an als aktiv erscheint
      // - und der erste Klick auf ihn nicht wirkungslos aussieht - steht sie
      // hier auch im Zustand.
      if (!this.activePage && this._basePages.length) this.activePage = this._basePages[0];
      document.addEventListener('layout-pages-changed', event => {
        const pages = event.detail?.pages || [];
        const pageIds = pages.map(p => p.id);
        // Eine server-seite ist "geaendert", wenn ihre ID fehlt ODER ihr Name
        // sich vom server-namen unterscheidet.
        const changedServerPages = pages.filter(page =>
          this._basePages.includes(page.id) && this._serverPageNames.get(page.id) !== page.name
        );
        // Neue Seiten: im Editor angelegt, nicht auf dem Server.
        const newPages = pages.filter(page => page.id && !this._basePages.includes(page.id));
        // extraPages: neue Seiten PLUS umbenannte server-seiten.
        this.extraPages = [...newPages, ...changedServerPages];
        // hiddenPages: server-seiten, die nicht in der Editor-Liste stehen ODER
        // die server-seiten, die umbenannt wurden (zeigt den alten Namen).
        this.hiddenPages = this._basePages.filter(id =>
          !pageIds.includes(id) || changedServerPages.some(p => p.id === id)
        );
        // Der Editor sagt, welche Seite gemeint ist. Ohne Angabe bleibt die
        // alte Vermutung "die zuletzt hinzugekommene".
        if (event.detail?.active) this.activePage = event.detail.active;
        else if (this.extraPages.length) this.activePage = this.extraPages[this.extraPages.length - 1].id;
      });

      // Die Device Map bittet die Huelle, einen Tab zu oeffnen (und dort
      // Rollenzeilen hervorzuheben). Die Energie-Seite kann noch nicht
      // geladen sein, darum liegt die Anfrage zusaetzlich auf window.
      window.addEventListener('dashboard-open-panel', async event => {
        const detail = event.detail || {};
        if (detail.energyFocus) window.__energyFocusRequest__ = detail.energyFocus;
        if (detail.configFocus) window.__configFocusRequest__ = detail.configFocus;
        if (detail.automationFocus) window.__automationFocusRequest__ = detail.automationFocus;
        if (detail.statsFocus) window.__statsFocusRequest__ = detail.statsFocus;
        if (detail.deviceFocus) window.__deviceFocusRequest__ = detail.deviceFocus;
        if (detail.chainFocus) window.__energyChainRequest__ = detail.chainFocus;
        if (detail.energyDraft) window.__energyDraftRequest__ = detail.energyDraft;
        await this.setActivePanel(detail.panel);
        if (detail.chainFocus) window.dispatchEvent(new CustomEvent('energy-focus-chain', {detail: {id: detail.chainFocus}}));
        if (detail.energyDraft) window.dispatchEvent(new CustomEvent('energy-apply-draft', {detail: detail.energyDraft}));
        if (detail.energyFocus) window.dispatchEvent(new CustomEvent('energy-focus-rows', {detail: {ids: detail.energyFocus}}));
        if (detail.configFocus) window.dispatchEvent(new CustomEvent('config-focus-item', {detail: detail.configFocus}));
        if (detail.automationFocus) window.dispatchEvent(new CustomEvent('automation-focus-rule', {detail: {id: detail.automationFocus}}));
        if (detail.deviceFocus) window.dispatchEvent(new CustomEvent('devices-focus-device', {detail: {id: detail.deviceFocus}}));
        if (detail.statsFocus && document.querySelector('#stats-panel .stats-page')) {
          // Ist die Seite schon geladen, nimmt sie das Ereignis. Sonst liest
          // stats.page.js die Anfrage beim Start von window.
          delete window.__statsFocusRequest__;
          window.dispatchEvent(new CustomEvent('energy-stats-focus', {detail: detail.statsFocus}));
        }
      });

      // Die Huelle muss auch ohne EventSource erreichbar sein (der Waechter
      // des Editors greift ueber window.__dashboardShell__ zu), darum vor dem
      // Fallback-Return.
      window.__dashboardShell__ = this;

      // Messketten angelegt oder geloescht: der Reiter folgt. Ohne Reiter
      // (kein Recht, kein Manager) gibt es keine Anfrage.
      window.addEventListener('energy-roles-changed', async () => {
        if (!this.hasTab('efficiency-panel')) return;
        let roles;
        try {
          roles = await requestJSON('/api/v1/energy/roles');
        } catch (error) {
          return;
        }
        this.hasChains = Object.keys((roles && roles.chains) || {}).length > 0;
        this.$nextTick(() => this.fitNav());
        if (!this.hasChains && this.activePanel === 'efficiency-panel') this.setActivePanel('energy-panel');
      });

      // Der Punkt am Energie-Reiter folgt den vorgeschlagenen Ketten: beim Start,
      // alle fuenf Minuten, nach Rollenaenderungen (eine Kette kann Vorschlaege
      // verdraengen) und nach Uebernehmen oder Verwerfen.
      if (this.hasTab('energy-panel')) {
        this.refreshEnergySuggestions();
        window.setInterval(() => this.refreshEnergySuggestions(), 5 * 60 * 1000);
      }
      window.addEventListener('energy-roles-changed', () => this.refreshEnergySuggestions());
      window.addEventListener('energy-chain-suggestions-changed', () => this.refreshEnergySuggestions());

      // Der Punkt am Automationen-Reiter folgt den Befunden: beim Start, alle
      // fuenf Minuten und nach jeder Aenderung an den Befunden.
      if (this.hasTab('automations-panel')) {
        this.refreshAutomationFindings();
        this.refreshAutomationSuggestions();
        window.setInterval(() => {
          this.refreshAutomationFindings();
          this.refreshAutomationSuggestions();
        }, 5 * 60 * 1000);
      }
      window.addEventListener('automation-findings-changed', () => {
        this.refreshAutomationFindings();
        this.refreshAutomationSuggestions();
      });

      // Der Punkt am Monitoring-Reiter folgt den Meldungen: beim Start, alle
      // fuenf Minuten und nach jeder Quittung.
      if (this.hasTab('monitoring-panel')) {
        this.refreshMonitoring();
        window.setInterval(() => this.refreshMonitoring(), 5 * 60 * 1000);
      }
      window.addEventListener('monitoring-changed', () => this.refreshMonitoring());

      // Ein Aufruf mit Filter oeffnet den Monitoring-Reiter. Das Panel liest die
      // Anfrage beim Start von window, ist es schon geladen, nimmt es das Ereignis.
      window.addEventListener('monitoring-open', async (event) => {
        const detail = event.detail || {};
        window.__monitoringOpenRequest__ = {filter: detail.filter || 'all'};
        await this.setActivePanel('monitoring-panel');
      });

      // Der Punkt am Einstellungen-Reiter folgt den Lernfunktionen: beim Start und
      // nachdem die Seite Lernfunktionen neue Funktionen quittiert hat.
      this.refreshLearningNew();
      window.addEventListener('learning-acknowledged', () => this.refreshLearningNew());

      const requestedPanel = new URLSearchParams(window.location.search).get('panel');
      const panelMap = {devices: 'devices-panel', history: 'history-panel', diagnostics: 'diagnostics-panel', config: 'config-panel', energy: 'energy-panel', devicemap: 'devicemap-panel', settings: 'settings-panel', automations: 'automations-panel', efficiency: 'efficiency-panel'};
      if (panelMap[requestedPanel] && this.hasTab(panelMap[requestedPanel])) this.activePanel = panelMap[requestedPanel];
      // Startet die Seite schon im Effizienz-Reiter, zaehlt das ebenso als Betreten.
      if (this.activePanel === 'efficiency-panel') this.seeEfficiencyTab();
      this.loadPanel(this.activePanel);
      if (!window.EventSource) {
        this.liveFallback = window.setInterval(() => this.publishRegistryUpdate({source: 'fallback'}), 30000);
        return;
      }
      // Ein Fragment-Tausch kann Kartentypen bringen oder nehmen (Seite
      // gewechselt, Layout gespeichert). Der Bedarf wird danach neu gelesen,
      // verbunden wird nur bei einer echten Aenderung.
      document.addEventListener('htmx:afterSettle', () => this.syncLiveTopics());
      this.syncLiveTopics();
    },

    // Oeffnet den Strom fuer genau diese Themen. Ein neuer Bedarf heisst
    // neu verbinden statt Stream-ID plus POST: so haelt der Server keinen
    // Zustand je Strom, und der volle Rumpf beim Verbinden faellt nur bei
    // Interaktion an.
    connectLive(topics, devices = '') {
      if (this.liveSource) this.liveSource.close();
      this.liveTopics = topics;
      this.liveDevices = devices;
      const query = `topics=${encodeURIComponent(topics)}${devices ? `&devices=${encodeURIComponent(devices)}` : ''}`;
      this.liveSource = new EventSource(withBase(`/api/v1/events?${query}`));
      this.liveSource.addEventListener('registry', event => {
        let detail = {};
        try {
          detail = JSON.parse(event.data || '{}');
        } catch (error) {
          detail = {source: 'event-stream'};
        }
        this.publishRegistryUpdate(detail);
      });
      this.liveSource.onerror = () => {
        if (this.liveSource) this.liveSource.close();
        this.liveSource = null;
        if (!this.liveFallback) this.liveFallback = window.setInterval(() => this.publishRegistryUpdate({source: 'fallback'}), 30000);
      };
    },

    // Liest den Bedarf des aktiven Panels. Im Rueckfall (kein EventSource
    // oder Strom gescheitert) bleibt es beim 30-Sekunden-Takt.
    syncLiveTopics() {
      if (!window.EventSource || this.liveFallback) return;
      const panel = document.getElementById(this.activePanel);
      const topics = liveTopicsFor(panel, this.activePanel);
      const devices = topics.split(',').includes('devices') ? liveDevicesFor(panel, this.activePanel) : '';
      if (this.liveSource && topics === this.liveTopics && devices === this.liveDevices) return;
      this.connectLive(topics, devices);
    },

    destroy() {
      if (this.liveSource) this.liveSource.close();
      if (this.liveFallback) window.clearInterval(this.liveFallback);
    },
  });

  const requestJSON = async (url, options) => {
    // withBase() is the single chokepoint for every URL literal below.
    const response = await fetch(withBase(url), options);
    const body = await response.json().catch(() => ({}));
    if (!response.ok) throw new Error(apiError(body));
    return body;
  };
  // Laedt ein Skript genau einmal nach (Erkennung ueber die exakte URL).
  const loadScript = src => new Promise((resolve, reject) => {
    if (!src) {
      reject(new Error(t('panel.asset_load_failed', {url: ''})));
      return;
    }
    if (document.querySelector(`script[src="${src}"]`)) {
      resolve();
      return;
    }
    const tag = document.createElement('script');
    tag.src = src;
    tag.onload = resolve;
    // Ein gescheitertes Tag muss weg, sonst hielte der naechste Versuch das
    // Skript fuer geladen.
    tag.onerror = () => {
      tag.remove();
      reject(new Error(t('panel.asset_load_failed', {url: src})));
    };
    document.head.append(tag);
  });
  const newID = prefix => `${prefix}-${Date.now()}-${Math.random().toString(16).slice(2)}`;

  const renderLocalTimestamps = root => {
    root.querySelectorAll('[data-local-timestamp]').forEach(node => {
      const timestamp = new Date(node.dateTime);
      if (Number.isNaN(timestamp.getTime())) return;
      node.textContent = window.I18n.formatDateTime(timestamp);
    });
  };

  const timestampValueToMilliseconds = value => {
    const numeric = Number(String(value).trim());
    if (Number.isFinite(numeric)) return Math.abs(numeric) < 1e12 ? numeric * 1000 : numeric;
    const timestamp = Date.parse(value);
    return Number.isNaN(timestamp) ? null : timestamp;
  };

  const formatRelativeTimestamp = timestamp => {
    const difference = Math.round((timestamp - Date.now()) / 1000);
    const absoluteDifference = Math.abs(difference);
    if (absoluteDifference < 1) return t('time.just_now');
    const units = absoluteDifference < 60 ? ['seconds', 1]
      : absoluteDifference < 3600 ? ['minutes', 60]
      : absoluteDifference < 86400 ? ['hours', 3600]
      : ['days', 86400];
    const amount = Math.round(absoluteDifference / units[1]);
    // i18n-keys: time.short.past.seconds, time.short.past.minutes, time.short.past.hours, time.short.past.days
    // i18n-keys: time.short.future.seconds, time.short.future.minutes, time.short.future.hours, time.short.future.days
    const direction = difference < 0 ? 'past' : 'future';
    return t(`time.short.${direction}.${units[0]}`, {n: window.I18n ? window.I18n.formatNumber(amount) : amount});
  };

  const renderRelativeTimestamps = root => {
    root.querySelectorAll('[data-relative-timestamp]').forEach(node => {
      const timestamp = timestampValueToMilliseconds(node.dataset.relativeTimestamp);
      if (timestamp === null) return;
      node.textContent = formatRelativeTimestamp(timestamp);
      node.title = window.I18n.formatDateTime(timestamp);
    });
  };

  const renderTimestamps = root => {
    renderLocalTimestamps(root);
    renderRelativeTimestamps(root);
  };

  document.addEventListener('DOMContentLoaded', () => renderTimestamps(document));
  document.addEventListener('htmx:afterSwap', event => renderTimestamps(event.target));
  setInterval(() => {
    if (document.visibilityState === 'visible') renderRelativeTimestamps(document);
  }, 1000);
  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState === 'visible') renderRelativeTimestamps(document);
  });

  // Auf schmalen Fenstern hängt ein Hilfe-Tooltip unter seinem Knopf und soll
  // die Fensterbreite mit festem Rand nutzen (base.css). Wo der Knopf steht,
  // weiß nur das Skript: es setzt den Versatz nach links und die Breite als
  // CSS-Variablen, sobald der Knopf Fokus oder den Zeiger bekommt.
  const FIELD_HELP_EDGE = 20;
  const placeFieldHelp = event => {
    const help = event.target && event.target.closest ? event.target.closest('.field-help') : null;
    if (!help || !window.matchMedia || !window.matchMedia('(max-width: 700px)').matches) return;
    const viewport = document.documentElement.clientWidth;
    help.style.setProperty('--help-tip-left', `${FIELD_HELP_EDGE - help.getBoundingClientRect().left}px`);
    help.style.setProperty('--help-tip-width', `${viewport - 2 * FIELD_HELP_EDGE}px`);
  };
  document.addEventListener('focusin', placeFieldHelp);
  document.addEventListener('pointerover', placeFieldHelp);

  // Reihenfolge der Detailzeilen. Eine Stoerung oben nimmt ihre Zeile weg,
  // und eine Zeile fehlt auch, wenn ihre Messwerte nicht da sind.
  const STATUS_ROWS = ['mqtt', 'cache', 'storage', 'uptime', 'version', 'cpu', 'ram', 'undervoltage'];
  const STATUS_ISSUE_ROW = {mqtt_disconnected: 'mqtt', cache_error: 'cache', storage_worn: 'storage', undervoltage: 'undervoltage', cpu_hot: 'cpu', ram_full: 'ram'};

  // Dezimalstellen der numerischen Werte in einer Stoerung. Der Server liefert
  // die Zahl roh, der Text soll das Locale-Dezimalzeichen zeigen.
  const STATUS_ISSUE_DECIMALS = {cpu_hot: 1, ram_full: 0};
  const localizedParams = issue => {
    const params = issue.params;
    const decimals = STATUS_ISSUE_DECIMALS[issue.key];
    if (!params || typeof params.value !== 'number' || decimals === undefined) return params;
    if (!window.I18n || typeof window.I18n.formatNumber !== 'function') return params;
    return {...params, value: window.I18n.formatNumber(params.value, decimals)};
  };

  const runtimeStatusPanel = () => ({
    open: false,
    enabled: true,
    status: null,
    loading: false,
    error: '',
    timer: null,
    settingChanged: null,

    // Die Texte kommen aus dem Katalog. Die Schluessel werden aus dem
    // issue-Schluessel gebaut, deshalb die Liste hier:
    // i18n-keys: status.issue.mqtt_disconnected.chip, status.issue.mqtt_disconnected.label, status.issue.mqtt_disconnected.value
    // i18n-keys: status.issue.cache_error.chip, status.issue.cache_error.label, status.issue.cache_error.value
    // i18n-keys: status.issue.storage_worn.chip, status.issue.storage_worn.label, status.issue.storage_worn.value
    // i18n-keys: status.issue.undervoltage.chip, status.issue.undervoltage.label, status.issue.undervoltage.value
    // i18n-keys: status.issue.cpu_hot.chip, status.issue.cpu_hot.label, status.issue.cpu_hot.value
    // i18n-keys: status.issue.ram_full.chip, status.issue.ram_full.label, status.issue.ram_full.value
    // i18n-keys: status.issue.service_down.chip, status.issue.service_down.label, status.issue.service_down.value
    get issues() {
      // Der Server liefert die Liste schon sortiert. Die Sortierung hier
      // (bad vor warn, sonst Reihenfolge) haelt den Chip auch bei anderer
      // Quelle richtig.
      return (this.status?.issues || [])
        .map(issue => {
          const params = localizedParams(issue);
          return {
            // Mehrere Dienste liefern denselben key, x-for braucht eine eigene id.
            id: issue.params?.service ? `${issue.key}:${issue.params.service}` : issue.key,
            key: issue.key,
            level: issue.level,
            chip: t(`status.issue.${issue.key}.chip`, params),
            label: t(`status.issue.${issue.key}.label`, params),
            value: t(`status.issue.${issue.key}.value`, params),
          };
        })
        .sort((a, b) => (a.level === 'bad' ? 0 : 1) - (b.level === 'bad' ? 0 : 1));
    },

    get level() {
      if (!this.status) return this.error ? 'bad' : 'loading';
      if (this.issues.some(issue => issue.level === 'bad')) return 'bad';
      return this.issues.length ? 'warn' : 'ok';
    },

    get chipLabel() {
      if (this.level === 'loading') return t('status.loading');
      if (!this.status) return t('status.unavailable');
      const list = this.issues;
      if (!list.length) return t('status.ok');
      if (list.length === 1) return list[0].chip;
      return this.level === 'bad'
        ? tn('status.count.bad', list.length)
        : tn('status.count.warn', list.length);
    },

    get chipShort() {
      return this.level === 'ok' ? t('status.ready_short') : this.chipLabel;
    },

    get rows() {
      const s = this.status;
      if (!s) return [];
      const flagged = new Set(this.issues.map(issue => STATUS_ISSUE_ROW[issue.key]).filter(Boolean));
      const telemetry = s.node?.telemetry;
      const rowOf = key => {
        switch (key) {
          case 'mqtt':
            return s.mqtt == null ? null : {
              label: t('status.label.mqtt'),
              value: s.mqtt.connected ? t('status.mqtt.connected') : t('status.mqtt.disconnected'),
            };
          case 'cache': {
            const cache = s.runtime_cache;
            if (cache == null) return null;
            let value = t('status.cache.not_loaded');
            if (cache.load_error || cache.write_error) value = t('status.cache.impaired');
            else if (cache.loaded) value = t('status.cache.loaded');
            return {label: t('status.label.cache'), value};
          }
          case 'storage': {
            const st = s.storage;
            if (!st || !st.available) return null;
            // i18n-keys: storage_health.remaining.days, storage_health.remaining.years, storage_health.life_time.range, storage_health.life_time.exceeded
            let value = '';
            if (st.remaining_key) value = t(st.remaining_key, this.storageParams(st.remaining_params));
            else if (st.life_time_key) value = t(st.life_time_key, this.storageParams(st.life_time_params));
            return value ? {label: t('status.label.storage'), value} : null;
          }
          case 'uptime':
            return {label: t('status.label.uptime'), value: this.formatUptime(s.uptime_seconds)};
          case 'version':
            return {label: t('status.label.version'), value: s.version || '-'};
          case 'cpu': {
            const temp = telemetry?.cpu_temp_c;
            const load = telemetry?.cpu_load_pct;
            if (temp === undefined && load === undefined) return null;
            const parts = [];
            if (temp !== undefined) parts.push(this.formatTemp(temp));
            if (load !== undefined) parts.push(this.formatPct(load));
            return {label: t('status.label.cpu'), value: parts.join(' · ')};
          }
          case 'ram':
            return telemetry?.ram_used_pct === undefined ? null : {label: t('status.label.ram'), value: this.formatPct(telemetry.ram_used_pct)};
          case 'undervoltage':
            return telemetry == null ? null : {
              label: t('status.label.voltage'),
              value: telemetry.undervoltage_now ? t('status.voltage.low') : t('status.voltage.ok'),
            };
          default:
            return null;
        }
      };
      return STATUS_ROWS
        .filter(key => !flagged.has(key))
        .map(key => {
          const row = rowOf(key);
          return row && {key, ...row};
        })
        .filter(Boolean);
    },

    get canDiagnose() {
      return Boolean(document.getElementById('tab-diagnostics'));
    },

    formatUptime(seconds) {
      const value = Number(seconds);
      if (!Number.isFinite(value)) return '-';
      const days = Math.floor(value / 86400);
      const hours = Math.floor((value % 86400) / 3600);
      const minutes = Math.floor((value % 3600) / 60);
      if (days) return t('status.uptime.days_hours', {days, hours});
      if (hours) return t('status.uptime.hours_minutes', {hours, minutes});
      return t('status.uptime.minutes', {minutes});
    },

    formatTemp(v) { return (v === null || v === undefined) ? '-' : `${window.I18n.formatNumber(v, 1)} °C`; },
    formatPct(v) { return (v === null || v === undefined) ? '-' : `${Math.round(v)} %`; },
    // Zahlen aus dem Speicherbericht (Jahre, Tage, Prozent) im Locale-Format.
    storageParams(params) {
      if (!params) return params;
      const out = {};
      for (const [k, v] of Object.entries(params)) {
        out[k] = typeof v === 'number' && window.I18n && typeof window.I18n.formatNumber === 'function'
          ? window.I18n.formatNumber(v, Number.isInteger(v) ? 0 : 1)
          : v;
      }
      return out;
    },

    async load() {
      this.loading = true;
      this.error = '';
      try {
        this.status = await requestJSON('/api/v1/health');
      } catch (error) {
        // Ohne Status zeigt der Chip "nicht verfuegbar" (level bad). Der
        // 30-s-Poll wuerde ohne die Entdopplung im Toast-Store die Liste
        // fluten - der Zaehler fasst ihn zu einem hochzaehlenden Toast zusammen.
        this.error = error.message;
        this.$store.toasts.push(error.message, 'critical');
      } finally {
        this.loading = false;
      }
    },

    init() {
      // Alpine ruft init() selbst; ein zusaetzliches x-init="init()" im
      // Template waere ein zweiter Aufruf und damit ein zweites
      // 30-Sekunden-Intervall. Auch ohne diese Ursache kann ein
      // Fragment-Nachladen oder ein Panel-Wechsel doppelt einsteigen.
      if (this.timer) return;
      this.enabled = this.$root.dataset.runtimeStatusEnabled !== 'false';
      this.settingChanged = event => {
        this.enabled = Boolean(event.detail.enabled);
        if (!this.enabled) {
          if (this.timer) window.clearInterval(this.timer);
          this.timer = null;
          this.status = null;
          this.error = '';
          return;
        }
        this.load();
        if (!this.timer) this.timer = window.setInterval(() => this.load(), 30000);
      };
      document.addEventListener('runtime-status-setting-changed', this.settingChanged);
      if (this.enabled) {
        this.load();
        this.timer = window.setInterval(() => this.load(), 30000);
      }
    },

    destroy() {
      if (this.timer) window.clearInterval(this.timer);
      if (this.settingChanged) document.removeEventListener('runtime-status-setting-changed', this.settingChanged);
    },
  });

  const devicesPanel = () => {
    const panel = {
      ...window.deviceTileMixin(),
      deviceViewModeChanged: null,
      registryUpdated: null,
      dialogClosed: null,
      viewMode: 'compact',
      viewModeSaving: false,
      viewModeMessage: '',
      selectedDeviceId: '',
      // Steht ein Geraete-Modal offen, verdeckt es das Raster. Bis es
      // schliesst, ruht das zeilenweise Nachziehen der Kacheln; dieser Marker
      // merkt sich, dass beim Schliessen einmal nachgeholt werden muss.
      livePatchStale: false,
      // Letzter bekannter Wert je Entity, aus den vollen und Delta-Ereignissen
      // gesammelt. Eine Zeile, die device-structure.js neu baut, malt daraus
      // ihren Wert, auch wenn er in einem frueheren Delta kam.
      liveValues: {},
      // Deklariert, damit Alpines mergeProxies() die Zuweisung nicht in den
      // aeusseren Bereich (dashboardShell) durchreicht - dort ueberlebte die
      // Kette jeden Fragment-Tausch.
      _liveQueue: null,
      // Anfragen je Kachel: Schluessel -> Strukturwunsch, der waehrend der
      // laufenden Anfrage kam (null = keiner). Angelegt in init().
      _tileRequests: null,
      csrfToken: '',
      canDeleteDiscovery: false,
      // Rechte des Geraete-Modals: Analyse-Tab (view_device_analysis) und
      // Darstellung wie Stern und Icon (edit_device_appearance).
      canViewAnalysis: false,
      canEditAppearance: false,
      // Untergeraete des Geraete-Modals: canEditEnergy nach edit_energy, subDevices
      // und subEdgeProps aus /api/v1/device/map, subForm der offene Dialog.
      canEditEnergy: false,
      // Das Geraete-Modal (device-modal.js) laedt erst beim ersten Oeffnen
      // eines Geraets. Bis dahin rendert sein Markup nicht (x-if).
      deviceModalReady: false,
      _deviceModalLoad: null,
      // Gehoert zum Modal, steht aber hier, damit init() die Zuweisung von
      // attachDeviceModal() nicht in den aeusseren Bereich durchreicht.
      clockTimer: null,



      async loadSession() {
        try {
          const session = await requestJSON('/api/v1/auth/session');
          this.csrfToken = session.csrf_token || '';
          this.canDeleteDiscovery = session.delete_device_discovery === true;
          this.canViewAnalysis = session.view_device_analysis === true;
          this.canEditAppearance = session.edit_device_appearance === true;
          this.canEditEnergy = session.edit_energy !== false;
        } catch (error) {
          this.csrfToken = '';
          this.canDeleteDiscovery = false;
          // Without a session API the instance runs unauthenticated, and the
          // server checks edit_energy on every write anyway.
          this.canEditEnergy = true;
          // Ohne Sitzungs-API laeuft die Instanz ohne Authentifizierung - dann
          // laesst der Server jede Schreibaktion durch.
          this.canViewAnalysis = true;
          this.canEditAppearance = true;
        }
      },

      mutationOptions(body) {
        const options = {method: 'POST', headers: {'X-CSRF-Token': this.csrfToken}};
        if (body !== undefined) {
          options.headers['Content-Type'] = 'application/json';
          options.body = JSON.stringify(body);
        }
        return options;
      },

      async refreshAfterMutation() {
        await this.refreshLiveFragment();
        window.dispatchEvent(new CustomEvent('registry-updated', {detail: {source: 'device-action'}}));
      },

      async unignoreDevice(deviceId) {
        if (!deviceId || !this.canDeleteDiscovery) return;
        try {
          await requestJSON(`/api/v1/devices/${encodeURIComponent(deviceId)}/unignore`, this.mutationOptions());
          await this.refreshAfterMutation();
        } catch (error) {
          this.$store.toasts.push(error.message, 'critical');
        }
      },

      // Schaltet die Dichte nur fuer die laufende Sitzung um - kein PUT auf
      // /api/v1/settings. Der gespeicherte Standard kommt allein aus
      // Einstellungen -> Darstellung; nach einem Reload seedet init() den
      // viewMode wieder aus data-device-view-mode.
      async setViewMode(mode) {
        if (!['control', 'compact'].includes(mode) || mode === this.viewMode || this.viewModeSaving) return;
        const previousMode = this.viewMode;
        this.viewMode = mode;
        this.viewModeSaving = true;
        this.viewModeMessage = '';
        try {
          await this.refreshLiveFragment(mode);
        } catch (error) {
          this.viewMode = previousMode;
          this.viewModeMessage = error.message;
        } finally {
          this.viewModeSaving = false;
        }
      },

      // Ein Fragment-Tausch nach dem anderen. Zwei schnelle Klicks auf zwei
      // Seiten-Tabs schickten sonst zwei GETs los, und wessen Antwort zuletzt
      // eintraf, entschied - nicht wer zuletzt geklickt hat. Seit die Aufrufe in
      // einer Kette haengen, liest jeder erst beim Start seine Seite aus
      // dashboardShell.activePage und der letzte Klick gewinnt immer.
      refreshLiveFragment(mode = this.viewMode) {
        // Laeuft nichts, startet der Tausch sofort - bis zum htmx-Aufruf synchron,
        // wie vor der Kette. Nur wer auf einen laufenden trifft, wartet.
        const next = this._liveQueue
          ? this._liveQueue.then(() => this.runLiveFragment(mode), () => this.runLiveFragment(mode))
          : this.runLiveFragment(mode);
        this._liveQueue = next;
        next.catch(() => {}).then(() => { if (this._liveQueue === next) this._liveQueue = null; });
        return next;
      },

      async runLiveFragment(mode = this.viewMode) {
        if (document.visibilityState !== 'visible') return;
        const queryMode = ['control', 'compact'].includes(mode) ? `&view_mode=${encodeURIComponent(mode)}` : '';
        const liveId = `${this.$root.id.replace(/-panel$/, '')}-live`;
        if (!window.htmx || !document.getElementById(liveId)) return;
        // Die Uebersicht rendert genau eine Layout-Seite (activePage in
        // webui.go). Ohne page= liefe jede Auffrischung auf die erste Seite
        // zurueck - und ein Klick auf einen Seiten-Tab zeigte weiter dieselbe.
        const activePage = liveId === 'overview-live' ? (window.__dashboardShell__?.activePage || '') : '';
        const queryPage = activePage ? `&page=${encodeURIComponent(activePage)}` : '';
        // Die Karten in #overview-live bekommen ihre Hoehe erst per JavaScript:
        // direkt nach dem outerHTML-Tausch sind sie zusammen rund 880px flacher
        // als fertig (gemessen faellt die Dokumenthoehe 4344px -> 3461px). Der
        // Browser klemmt scrollTop dann auf das kleinere Seitenmaximum und
        // behaelt den geklemmten Wert, wenn der Inhalt zurueckkommt - die
        // Scrollposition ist weg.
        //
        // $root bleibt beim Tausch stehen (ersetzt wird nur sein Kind
        // #overview-live). Haelt es seine Hoehe, faellt die Dokumenthoehe nie
        // und es gibt nichts zu klemmen. Bis 2026-08 stand hier stattdessen
        // eine Reparatur per window.scrollTo *nach* dem Tausch; die liess den
        // Sprung sichtbar, verwarf jedes Scrollen waehrend der Anfrage und
        // brach auf dem Handy den Touch-Schwung ab.
        const anchor = this.$root;
        anchor.style.minHeight = `${anchor.getBoundingClientRect().height}px`;
        try {
          await window.htmx.ajax('GET', withBase(`/?fragment=${liveId}${queryMode}${queryPage}`), {target: `#${liveId}`, swap: 'outerHTML'});
        } finally {
          // Nachgemessen: wenn htmx.ajax aufloest, stehen die Karten wieder auf
          // voller Hoehe (4344px bei der Freigabe, unveraendert danach). Die
          // Stuetze darf also sofort weg - kein requestAnimationFrame noetig.
          anchor.style.minHeight = '';
        }
      },

      // Laedt device-modal.js einmal, haengt das Mixin in diese Komponente ein
      // und wartet, bis Alpine das Modal-Markup gerendert hat.
      ensureDeviceModal() {
        if (this.deviceModalReady) return Promise.resolve();
        if (!this._deviceModalLoad) {
          this._deviceModalLoad = this.$nextTick()
            .then(() => (window.deviceModalMixin ? null : loadScript(this.$refs.deviceModalTemplate?.dataset.script)))
            .then(() => {
              this.installDeviceModal();
              this.deviceModalReady = true;
              return this.$nextTick();
            })
            .then(() => this.attachDeviceModal())
            .catch(error => {
              this._deviceModalLoad = null;
              throw error;
            });
        }
        return this._deviceModalLoad;
      },

      // Getter und Methoden des Mixins landen auf dem rohen Datenobjekt, das
      // Alpine reaktiv umhuellt - so sind sie wie eigene Felder erreichbar.
      installDeviceModal() {
        if (Object.prototype.hasOwnProperty.call(panel, 'openDevice')) return;
        Object.defineProperties(panel, Object.getOwnPropertyDescriptors(window.deviceModalMixin()));
      },

      async selectDevice(deviceId) {
        if (!deviceId) return;
        try {
          await this.ensureDeviceModal();
        } catch (error) {
          this.$store.toasts.push(error.message, 'critical');
          return;
        }
        await this.openDevice(deviceId);
      },


      // Die sieben Kartentypen, deren Zahlen aus dem Energie-Schnappschuss
      // Welcher Zweig des SSE-Ereignisses welchen Kartentyp bedient. Ein
      // Kartentyp, der hier nicht steht, holt seine Zahlen weiter aus
      // serverseitig gerendertem HTML - fuer ihn bleibt der Tausch noetig.
      //
      // Es reicht nicht, dass alle Karten push-faehig sind: der Push muss auch
      // die Zweige mitbringen. Faellt einer aus (Marshalling-Fehler im
      // Server, aeltere Fassung), ist der Tausch das Richtige - lieber ein
      // teurer Neuaufbau als eine Karte, die stumm alte Zahlen zeigt.
      //
      // Geraetekacheln bedient der Zweig devices. Ob device-structure.js alle
      // einspielen konnte, sagt devicesApplied.
      liveGridPushCovers(detail, devicesApplied = true) {
        const branchForKind = {
          energy_flow: 'energy', energy_band: 'energy', energy_ring: 'energy',
          energy_board: 'energy', energy_day: 'energy', energy_schema: 'energy',
          energy_status: 'energy',
          battery_status: 'energy',
          entity_value: 'entities', entity_group: 'entities',
          diagnostics: 'diagnostics',
          device: 'devices',
          // Die Statistik-Kachel laedt ihre Zahlen selbst. Der Zweig traegt
          // nur die Revision, energy-stats-card.js entscheidet, ob sie neu
          // laedt.
          energy_stats: 'energy_stats',
        };
        // Kacheln, die sich selbst versorgen: die Verlaufskachel liest den
        // Browser-Speicher in ihrem eigenen Takt (history-view-card.js) und
        // braucht keinen Push-Zweig. Ohne diesen Eintrag erzwaenge eine
        // einzige Verlaufskachel den teuren Tausch bei jedem Tick.
        // Die Device-Map-Karte hoert selbst auf registry-updated und behaelt dabei Cytoscape und Zoom.
        const selfServed = new Set(['history_view', 'device_map']);
        const items = [...this.$root.querySelectorAll('[data-layout-item-kind]')];
        // Leeres Raster heisst hier "nicht die Uebersicht" (das Geraete-Panel
        // benutzt dieselbe Komponente) oder "noch nichts geladen". Beide Male
        // ist der Tausch das Richtige.
        if (items.length === 0) return false;
        const covered = items.every(item => {
          if (selfServed.has(item.dataset.layoutItemKind)) return true;
          const branch = branchForKind[item.dataset.layoutItemKind];
          return branch !== undefined && detail?.[branch] !== undefined && detail[branch] !== null;
        });
        return covered && devicesApplied;
      },

      // Beide Panels teilen sich diese Komponente. Der Geraete-Tab braucht
      // die Werte und dass device-structure.js jede Karte einspielen konnte.
      livePushCovers(detail, devicesApplied) {
        if (this.$root.querySelector('#devices-live')) return Boolean(detail?.entities) && devicesApplied;
        return this.liveGridPushCovers(detail, devicesApplied);
      },

      // Holt genau eine Kachel neu, wenn sich ihre Struktur geaendert hat. Je
      // Kachel laeuft hoechstens eine Anfrage. htmx.ajax ersetzt den Traeger
      // per outerHTML, Alpine initialisiert die neue Kachel selbst. Haengt der
      // Traeger danach noch (404, Netzfehler), faellt es auf den Tausch des
      // ganzen Rasters zurueck.
      async replaceTile(host, wanted) {
        const itemId = host.dataset.layoutItemId;
        const key = itemId || host.dataset.deviceId;
        if (!key || !window.htmx) return;
        this._tileRequests = this._tileRequests || new Map();
        // Laeuft fuer diese Kachel schon eine Anfrage, merkt sich dieser Aufruf
        // den gewuenschten Stand. Nach deren Ende wird er einmal nachgeholt.
        if (this._tileRequests.has(key)) {
          this._tileRequests.set(key, wanted ?? host.dataset.structure);
          return;
        }
        this._tileRequests.set(key, null);
        let pending = null;
        const page = window.__dashboardShell__?.activePage || '';
        const url = itemId
          ? `/?fragment=layout-item&page=${encodeURIComponent(page)}&item=${encodeURIComponent(itemId)}`
          : `/?fragment=device-card&id=${encodeURIComponent(key)}&mode=${encodeURIComponent(this.viewMode)}`;
        // Die Hoehenstuetze gilt nur fuer diese Kachel. Das neue Element
        // bringt seine eigene Hoehe mit.
        host.style.minHeight = `${host.getBoundingClientRect().height}px`;
        try {
          await window.htmx.ajax('GET', withBase(url), {target: host, swap: 'outerHTML'});
        } catch (error) {
          // Unten entscheidet isConnected.
        } finally {
          pending = this._tileRequests.get(key);
          this._tileRequests.delete(key);
        }
        if (host.isConnected) {
          host.style.minHeight = '';
          this.refreshLiveFragment();
          return;
        }
        // Der Traeger wurde ersetzt. Weicht die neue Kachel vom waehrend der
        // Anfrage gemerkten Wunsch ab, holt genau diese Kachel einmal nach.
        if (pending === null) return;
        const fresh = [...this.$root.querySelectorAll(itemId ? '[data-layout-item-id]' : '[data-device-id]')]
          .find(el => (itemId ? el.dataset.layoutItemId : el.dataset.deviceId) === key);
        if (fresh && fresh.dataset.structure !== pending) this.replaceTile(fresh, pending);
      },

      init() {
        // registryUpdated ist bereits das Feld, an dem destroy() den Zuhoerer
        // wieder abmeldet - also der vorhandene Marker fuer "schon
        // eingerichtet". Ohne den Waechter kann derselbe Zuhoerer zweimal am
        // window haengen und jedes registry-updated zwei Fragmente ausloesen.
        if (this.registryUpdated) return;
        this.viewMode = this.$root.dataset.deviceViewMode === 'control' ? 'control' : 'compact';
        this._tileRequests = new Map();
        this.loadSession();
        this.configTileSettingChanged = () => this.refreshLiveFragment();
        this.deviceViewModeChanged = event => {
          const mode = event.detail?.mode === 'control' ? 'control' : 'compact';
          if (mode === this.viewMode) return;
          this.viewMode = mode;
          this.refreshLiveFragment(mode);
        };
        // The device map asks for a device in this tab (openDeviceInDevicesTab).
        // The shell leaves the request on window for a panel that starts later.
        // The overview runs the same component with its own hidden dialog, so
        // only the devices tab may react. A modal opened in a hidden panel
        // blocks every click on the page.
        const isDevicesTab = () => this.$root && this.$root.id === 'devices-panel';
        this.devicesFocusDevice = event => {
          if (!isDevicesTab()) return;
          const id = event.detail && event.detail.id;
          window.__deviceFocusRequest__ = null;
          if (id) this.selectDevice(id);
        };
        window.addEventListener('devices-focus-device', this.devicesFocusDevice);
        const pendingDevice = window.__deviceFocusRequest__;
        if (pendingDevice && isDevicesTab()) {
          window.__deviceFocusRequest__ = null;
          this.selectDevice(pendingDevice);
        }
        this.registryUpdated = event => {
          if (!this.$root.classList.contains('active')) return;
          const detail = event?.detail;
          // Das SSE-Ereignis traegt drei Zweige mit (eventCache in
          // httpapi.go): den Energie-Schnappschuss fuer die Federn der sieben
          // Energiegrafiken, die Entitaetswerte und die
          // Diagnose-Zusammenfassung. Alle drei entstehen aus einem einzigen
          // reg.Snapshot() je Registry-Aenderung - statt einem Aggregat-Lauf
          // je offenem Tab.
          if (detail?.energy) window.EnergyPresentation?.publish(detail.energy);
          // Wert-Cache fuer Zeilen, die device-structure.js neu baut: der Wert
          // einer neu gewaehlten Zeile kam meist in einem frueheren Delta. Er
          // wird auch bei offenem Modal fortgeschrieben, sonst ist er beim
          // Schliessen veraltet.
          if (detail?.entities) {
            const delta = Boolean(detail.entities_delta);
            this.liveValues = delta ? {...this.liveValues, ...detail.entities} : {...detail.entities};
          }
          // Verdeckt ein offenes Modal das Raster, faellt das Nachziehen der
          // (unsichtbaren) Kacheln und ein etwaiger Fragment-Tausch weg -
          // refreshSelectedDevice() haelt das Modal selbst aktuell. Beim
          // Schliessen holt closeDeviceDetail() das Raster in einem Zug nach.
          if (this.selectedDeviceId) {
            this.livePatchStale = true;
            this.refreshSelectedDevice();
            return;
          }
          if (detail?.entities) {
            const delta = Boolean(detail.entities_delta);
            // Zwei Nachzieh-Module, eine Abbildung von Statustexten: die
            // Uebersichtskarten und die Geraetekacheln koennen im selben
            // Raster stehen, ihre Rueckgaben ueberschneiden sich nicht.
            const messages = {
              ...(window.overviewValues?.applyEntityValues(this.$root, detail.entities, delta) || {}),
              ...(window.deviceTileValues?.applyDeviceTiles(this.$root, detail.entities, delta) || {}),
            };
            for (const [id, message] of Object.entries(messages)) this.commandStates[id] = message;
            // Die Kompakt-Karten des Geraete-Tabs: read-only, also keine
            // Statustexte - der Aufruf steht fuer sich, nicht im messages-Spread.
            window.compactCardValues?.applyCompactCards(this.$root, detail.entities, delta);
          }
          if (detail?.diagnostics) window.overviewValues?.applyDiagnostics(this.$root, detail.diagnostics);
          if (detail?.energy_stats) window.energyStatsCards?.applyRevision(this.$root, detail.energy_stats);
          // Der outerHTML-Tausch kostet gemessen 62 % der CPU-Zeit dieses
          // Tabs. Er faellt weg, sobald der Push jede Karte im Raster bedient
          // und die Struktur seit dem Rendern steht.
          const devicesApplied = window.deviceStructure
            ? window.deviceStructure.apply(this.$root, detail, {values: this.liveValues, replace: (host, structure) => this.replaceTile(host, structure)})
            : false;
          if (!this.livePushCovers(detail, devicesApplied)) this.refreshLiveFragment();
        };
        this.layoutSaved = () => this.refreshLiveFragment();
        this.pageChanged = () => this.refreshLiveFragment();
        document.addEventListener('config-tile-setting-changed', this.configTileSettingChanged);
        document.addEventListener('device-view-mode-changed', this.deviceViewModeChanged);
        window.addEventListener('registry-updated', this.registryUpdated);
        window.addEventListener('layout-saved', this.layoutSaved);
        window.addEventListener('layout-page-changed', this.pageChanged);
      },

      destroy() {
        if (this.configTileSettingChanged) document.removeEventListener('config-tile-setting-changed', this.configTileSettingChanged);
        if (this.deviceViewModeChanged) document.removeEventListener('device-view-mode-changed', this.deviceViewModeChanged);
        if (this.registryUpdated) window.removeEventListener('registry-updated', this.registryUpdated);
        if (this.devicesFocusDevice) window.removeEventListener('devices-focus-device', this.devicesFocusDevice);
        if (this.layoutSaved) window.removeEventListener('layout-saved', this.layoutSaved);
        if (this.pageChanged) window.removeEventListener('layout-page-changed', this.pageChanged);
        if (this.deviceModalReady) this.detachDeviceModal();
      },
    };
    return panel;
  };

  // Rangfolgen fuer die Diagnose: hoeher = dringender. Gruppen, Karten und
  // die Liste sortieren alle nach derselben Skala, damit das Dringendste
  // ueberall oben steht.
  const DIAGNOSTIC_SEVERITY_RANK = {critical: 3, warning: 2, info: 1};
  const DEVICE_HEALTH_RANK = {critical: 4, unhealthy: 3, degraded: 2, unknown: 1, healthy: 0};

  // Geraetekarten gleiten beim Umsortieren an den neuen Platz, statt dorthin zu
  // springen (FLIP). Vor dem Datenwechsel aufrufen, die zurueckgegebene Funktion
  // nach dem Rendern. Positionen zaehlen relativ zum Raster, damit Inhalt
  // darueber keine Scheinbewegung ausloest. Der Start liegt an der gerade
  // sichtbaren Stelle, auch mitten in einem laufenden Gleiten. Nur Transform und
  // Opacity, bei reduzierter Bewegung gar nicht.
  //
  // Alpine haengt umsortierte Karten im DOM um, und das bricht ihre
  // CSS-Transitions ab: Ring und Statusfarben springen sofort zum Zielwert,
  // waehrend die Karte noch gleitet. Fuer verschobene Karten laufen dieselben
  // Uebergaenge deshalb hier per WAAPI, mit Dauer und Kurve aus diagnostics.css.
  const cardGlides = new WeakMap();
  const prepareCardGlide = grid => {
    if (!grid || grid.offsetParent === null || prefersReducedMotion()) return null;
    const easing = 'cubic-bezier(0.23, 1, 0.32, 1)';
    const cards = () => [...grid.querySelectorAll('.diag-device')];
    const position = card => {
      const rect = card.getBoundingClientRect();
      const origin = grid.getBoundingClientRect();
      return {x: rect.left - origin.left, y: rect.top - origin.top};
    };
    const look = card => {
      const pill = getComputedStyle(card.querySelector('.diagnostics-health-status'));
      return {
        score: getComputedStyle(card.querySelector('.diag-ring')).getPropertyValue('--score').trim(),
        ring: getComputedStyle(card).getPropertyValue('--ring').trim(),
        color: pill.color,
        background: pill.backgroundColor,
      };
    };
    const replayValues = (card, from) => {
      const to = look(card);
      const replay = (el, property, start, end, curve) => {
        if (start !== end) el.animate([{[property]: start}, {[property]: end}], {duration: 300, easing: curve});
      };
      const pill = card.querySelector('.diagnostics-health-status');
      replay(card.querySelector('.diag-ring'), '--score', from.score, to.score, 'cubic-bezier(0.33, 1, 0.68, 1)');
      replay(card, '--ring', from.ring, to.ring, easing);
      replay(pill, 'color', from.color, to.color, easing);
      replay(pill, 'backgroundColor', from.background, to.background, easing);
    };
    const before = new Map(cards().map(card => [card, {...position(card), look: look(card)}]));
    if (before.size === 0) return null;
    return () => {
      for (const card of cards()) {
        cardGlides.get(card)?.cancel();
        const from = before.get(card);
        if (!from) {
          cardGlides.set(card, card.animate([{opacity: 0}, {opacity: 1}], {duration: 240, easing}));
          continue;
        }
        const to = position(card);
        const dx = from.x - to.x;
        const dy = from.y - to.y;
        if (Math.abs(dx) < 0.5 && Math.abs(dy) < 0.5) continue;
        cardGlides.set(card, card.animate(
          [{transform: `translate(${dx}px, ${dy}px)`}, {transform: 'none'}],
          {duration: 240, easing},
        ));
        replayValues(card, from.look);
      }
    };
  };

  const diagnosticsPanel = () => ({
    warnings: [],
    healthScores: [],
    // deviceCount/entityCount statt der ganzen Geraeteliste: das Panel hat
    // aus den 448 KB von /api/v1/discovery ohnehin nur diese beiden Zahlen
    // gelesen. Die Vollansicht bleibt unter /api/v1/discovery bestehen.
    discovery: {deviceCount: 0, entityCount: 0, discovery_errors: [], duplicate_ids: {}},
    severity: 'all',
    device: 'all',
    // 'grouped' fasst Meldungen nach Ursache zusammen (Ursache und Handlung
    // nur einmal), 'list' ist die flache, sortierbare Tabelle.
    view: 'grouped',
    // Auf/Zu je Gruppe, sobald der Nutzer sie einmal umgeschaltet hat. Ohne
    // Eintrag gilt der Standard aus groupOpenByDefault().
    openGroups: {},
    sortBy: 'severity',
    sortDirection: 'desc',
    loading: false,
    // Der Pfeil dreht jede Runde zu Ende, statt beim Ende des Ladens in die
    // Ausgangsstellung zurueckzuspringen. Deshalb eigener Zustand neben loading.
    spinning: false,
    loaded: false,
    checkedAt: null,
    discoveryError: '',

    finishSpin() {
      if (!this.loading) this.spinning = false;
    },

    async load() {
      this.loading = true;
      this.spinning = true;
      this.discoveryError = '';
      try {
        const [warnings, healthScores, discovery] = await Promise.allSettled([
          requestJSON('/api/v1/diagnostics'),
          requestJSON('/api/v1/diagnostics/health'),
          requestJSON('/api/v1/discovery/summary'),
        ]);
        if (warnings.status === 'rejected') throw warnings.reason;
        const glideCards = prepareCardGlide(this.$refs?.healthGrid);
        if (glideCards) this.$nextTick(glideCards);
        this.warnings = Array.isArray(warnings.value) ? warnings.value : [];
        this.healthScores = healthScores.status === 'fulfilled' && Array.isArray(healthScores.value) ? healthScores.value : [];
        if (discovery.status === 'fulfilled') {
          this.discovery = {
            deviceCount: Number(discovery.value?.device_count) || 0,
            entityCount: Number(discovery.value?.entity_count) || 0,
            discovery_errors: Array.isArray(discovery.value?.discovery_errors) ? discovery.value.discovery_errors : [],
            duplicate_ids: discovery.value?.duplicate_ids && typeof discovery.value.duplicate_ids === 'object' ? discovery.value.duplicate_ids : {},
          };
        } else {
          this.discoveryError = discovery.reason.message;
          this.discovery = {deviceCount: 0, entityCount: 0, discovery_errors: [], duplicate_ids: {}};
        }
        this.checkedAt = new Date();
      } catch (error) {
        this.$store.toasts.push(error.message, 'critical');
        this.warnings = [];
        this.healthScores = [];
        this.discovery = {deviceCount: 0, entityCount: 0, discovery_errors: [], duplicate_ids: {}};
      } finally {
        this.loading = false;
        this.loaded = true;
      }
    },

    get duplicateIDs() {
      return Object.entries(this.discovery.duplicate_ids || {}).sort(([left], [right]) => window.I18n.compare(left, right));
    },

    get discoveryHasIssues() {
      return Boolean(this.discoveryError) || this.discovery.discovery_errors.length > 0 || this.duplicateIDs.length > 0;
    },

    // Die Karten zeigen immer alle Geraete, das schlechteste zuerst. Der
    // Geraetefilter markiert nur eine Karte, statt die anderen zu verstecken,
    // damit man von dort aus direkt zum naechsten Geraet springen kann.
    get sortedHealthScores() {
      return [...this.healthScores].sort((left, right) =>
        (DEVICE_HEALTH_RANK[right.status] ?? 1) - (DEVICE_HEALTH_RANK[left.status] ?? 1) ||
        (Number(left.score) || 0) - (Number(right.score) || 0) ||
        window.I18n.compare(left.device_id, right.device_id)
      );
    },

    selectDevice(deviceID) {
      this.device = this.device === deviceID ? 'all' : deviceID;
    },

    healthStatusLabel(status) {
      // i18n-keys: diagnostics.health.healthy, diagnostics.health.degraded, diagnostics.health.unhealthy, diagnostics.health.critical, diagnostics.health.unknown
      const known = ['healthy', 'degraded', 'unhealthy', 'critical', 'unknown'];
      if (known.includes(status)) return t(`diagnostics.health.${status}`);
      return status || t('diagnostics.health.unknown');
    },

    // Signal von heute nur mit Uhrzeit, aelteres mit Datum. Ohne Signal ein
    // Satz statt eines nackten Strichs.
    formatHealthTime(value, now = new Date()) {
      const date = value ? new Date(value) : null;
      if (!date || Number.isNaN(date.getTime()) || date.getUTCFullYear() <= 1) return t('diagnostics.device.never_seen');
      if (date.toDateString() === now.toDateString()) return window.I18n.formatTime(date);
      return window.I18n.formatDateTime(date);
    },

    severityLabel(severity) {
      // i18n-keys: diagnostics.severity.critical, diagnostics.severity.warning, diagnostics.severity.info
      const key = `diagnostics.severity.${severity}`;
      return window.I18n.has(key) ? t(key) : (severity || '');
    },

    // Meldungen nach Geraetefilter, aber noch ohne Schweregradfilter: daraus
    // zaehlt der Schweregrad-Umschalter, damit seine Zahlen zeigen, was ein
    // Klick bringen wuerde.
    get deviceWarnings() {
      if (this.device === 'all') return this.warnings;
      return this.warnings.filter(item => item.device_id === this.device);
    },

    // Infos (etwa ein fremder Sensor ohne Einheit, der auch ein Textwert sein
    // kann) zeigt nur die eigene Filteroption. "Alle" heisst kritisch und Warnung.
    matchesSeverity(item, severity) {
      if (severity === 'all') return item.severity !== 'info';
      return item.severity === severity;
    },

    severityCount(severity) {
      return this.deviceWarnings.filter(item => this.matchesSeverity(item, severity)).length;
    },

    // Kopfzeile und Ton richten sich nur nach kritisch und Warnung.
    get relevantWarnings() {
      return this.warnings.filter(item => item.severity !== 'info');
    },

    get headline() {
      // i18n-keys: diagnostics.headline.critical.one, diagnostics.headline.critical.other, diagnostics.headline.warnings.one, diagnostics.headline.warnings.other, diagnostics.headline.info.one, diagnostics.headline.info.other
      if (!this.loaded) return t('diagnostics.headline.checking');
      const relevant = this.relevantWarnings;
      if (relevant.length === 0) return t('diagnostics.headline.ok');
      const count = severity => relevant.filter(item => item.severity === severity).length;
      const parts = [];
      for (const [severity, key] of [['critical', 'critical'], ['warning', 'warnings']]) {
        const n = count(severity);
        if (n > 0) parts.push(tn(`diagnostics.headline.${key}`, n));
      }
      const devices = new Set(relevant.map(item => item.device_id).filter(Boolean)).size;
      return t('diagnostics.headline.summary', {counts: parts.join(', '), devices: tn('diagnostics.headline.devices', devices)});
    },

    get headlineTone() {
      if (this.warnings.some(item => item.severity === 'critical')) return 'bad';
      if (this.relevantWarnings.length > 0) return 'warn';
      return this.loaded ? 'ok' : 'idle';
    },

    get checkedAtLabel() {
      return this.checkedAt ? t('diagnostics.checked_at', {time: window.I18n.formatTime(this.checkedAt)}) : '';
    },

    get filteredWarnings() {
      const result = this.deviceWarnings.filter(item => this.matchesSeverity(item, this.severity));
      result.sort((left, right) => {
        let comparison;
        if (this.sortBy === 'severity') {
          comparison = (DIAGNOSTIC_SEVERITY_RANK[left.severity] || 0) - (DIAGNOSTIC_SEVERITY_RANK[right.severity] || 0);
        } else {
          comparison = window.I18n.compare(left[this.sortBy] || '', right[this.sortBy] || '');
        }
        return this.sortDirection === 'asc' ? comparison : -comparison;
      });
      return result;
    },

    // Eine Gruppe je Ursache (Warning.key, sonst rule_id): Ursache und
    // Handlung stehen einmal, die betroffenen Entitaeten haengen je Geraet
    // darunter. Dringendste Gruppe zuerst, bei Gleichstand die groessere.
    get warningGroups() {
      const groups = new Map();
      for (const item of this.filteredWarnings) {
        const id = item.key || item.rule_id || '';
        let group = groups.get(id);
        if (!group) {
          group = {id, sample: item, severity: item.severity, count: 0, devices: new Map()};
          groups.set(id, group);
        }
        group.count += 1;
        if ((DIAGNOSTIC_SEVERITY_RANK[item.severity] || 0) > (DIAGNOSTIC_SEVERITY_RANK[group.severity] || 0)) group.severity = item.severity;
        const deviceID = item.device_id || '';
        if (!group.devices.has(deviceID)) group.devices.set(deviceID, []);
        if (item.entity_id) group.devices.get(deviceID).push(item.entity_id);
      }
      return [...groups.values()]
        .map(group => ({
          id: group.id,
          severity: group.severity,
          count: group.count,
          title: this.ruleTitle(group.sample),
          message: this.warningText(group.sample, 'message'),
          hint: this.warningText(group.sample, 'hint'),
          settingsPage: (group.sample.details && group.sample.details.settings_page) || '',
          devices: [...group.devices.entries()]
            .map(([deviceID, entities]) => ({deviceID, entities: [...new Set(entities)].sort(window.I18n.compare)}))
            .sort((left, right) => window.I18n.compare(left.deviceID, right.deviceID)),
        }))
        .sort((left, right) =>
          (DIAGNOSTIC_SEVERITY_RANK[right.severity] || 0) - (DIAGNOSTIC_SEVERITY_RANK[left.severity] || 0) ||
          right.count - left.count ||
          window.I18n.compare(left.title, right.title)
        );
    },

    // Kritische Gruppen stehen offen, ebenso eine einzelne Gruppe: dann gibt
    // es nichts zu ueberblicken und der Klick zum Aufklappen waere nur Arbeit.
    groupOpenByDefault(group) {
      return group.severity === 'critical' || this.warningGroups.length === 1;
    },

    isGroupOpen(group) {
      return Object.hasOwn(this.openGroups, group.id) ? this.openGroups[group.id] : this.groupOpenByDefault(group);
    },

    rememberGroup(group, open) {
      if (open === this.isGroupOpen(group)) return;
      this.openGroups[group.id] = open;
    },

    sort(field) {
      if (this.sortBy === field) {
        this.sortDirection = this.sortDirection === 'asc' ? 'desc' : 'asc';
        return;
      }
      this.sortBy = field;
      this.sortDirection = field === 'severity' ? 'desc' : 'asc';
    },

    sortState(field) {
      if (this.sortBy !== field) return 'none';
      return this.sortDirection === 'asc' ? 'ascending' : 'descending';
    },

    sortAria(field) {
      // i18n-keys: diagnostics.sort.severity, diagnostics.sort.severity_asc, diagnostics.sort.severity_desc, diagnostics.sort.device, diagnostics.sort.device_asc, diagnostics.sort.device_desc, diagnostics.sort.entity, diagnostics.sort.entity_asc, diagnostics.sort.entity_desc, diagnostics.sort.rule, diagnostics.sort.rule_asc, diagnostics.sort.rule_desc
      const columnMap = {severity: 'severity', device_id: 'device', entity_id: 'entity', rule_id: 'rule'};
      const column = columnMap[field];
      if (this.sortBy !== field) return t(`diagnostics.sort.${column}`);
      const direction = this.sortDirection === 'asc' ? 'asc' : 'desc';
      return t(`diagnostics.sort.${column}_${direction}`);
    },

    // Kurzer Name der Ursache fuer Gruppenkopf und Listenzeile. Ohne
    // Katalogtext bleibt die rohe rule_id stehen, damit neue Regeln aus dem
    // Backend sichtbar sind, bevor ihr Text nachgezogen ist.
    // i18n-keys: diagnostics.rule.duplicate_unique_id.title, diagnostics.rule.discovery_invalid_json.title, diagnostics.rule.discovery_mismatch.title, diagnostics.rule.discovery_not_retained.title, diagnostics.rule.missing_topic.title, diagnostics.rule.missing_availability.title, diagnostics.rule.missing_unit.title, diagnostics.rule.unit_unclassified.title, diagnostics.rule.no_state_update.title, diagnostics.rule.offline.title, diagnostics.rule.empty_state_payload.title, diagnostics.rule.invalid_discovery_payload.title, diagnostics.rule.ignored_device_discovery_stale.title, diagnostics.rule.configured_device_missing.title, diagnostics.rule.chain_drift.title, diagnostics.rule.chain_frozen.title, diagnostics.rule.chain_contradiction.title, diagnostics.rule.chain_sign.title, diagnostics.rule.chain_unit.title, diagnostics.rule.storage_drive_missing.title, diagnostics.rule.performance_over_budget.title
    ruleTitle(item) {
      const key = item && item.key ? `diagnostics.rule.${item.key}.title` : '';
      if (key && window.I18n && window.I18n.has(key)) return t(key);
      return (item && item.rule_id) || '';
    },

    // i18n-keys: diagnostics.rule.duplicate_unique_id.message, diagnostics.rule.duplicate_unique_id.hint, diagnostics.rule.discovery_invalid_json.message, diagnostics.rule.discovery_invalid_json.hint, diagnostics.rule.discovery_mismatch.message, diagnostics.rule.discovery_mismatch.hint, diagnostics.rule.discovery_not_retained.message, diagnostics.rule.discovery_not_retained.hint, diagnostics.rule.missing_topic.message, diagnostics.rule.missing_topic.hint, diagnostics.rule.missing_availability.message, diagnostics.rule.missing_availability.hint, diagnostics.rule.missing_unit.message, diagnostics.rule.missing_unit.hint, diagnostics.rule.unit_unclassified.message, diagnostics.rule.unit_unclassified.hint, diagnostics.rule.no_state_update.message, diagnostics.rule.no_state_update.hint, diagnostics.rule.offline.message, diagnostics.rule.offline.hint, diagnostics.rule.empty_state_payload.message, diagnostics.rule.empty_state_payload.hint, diagnostics.rule.invalid_discovery_payload.message, diagnostics.rule.invalid_discovery_payload.hint, diagnostics.rule.ignored_device_discovery_stale.message, diagnostics.rule.ignored_device_discovery_stale.hint, diagnostics.rule.configured_device_missing.message, diagnostics.rule.configured_device_missing.hint, diagnostics.rule.chain_drift.message, diagnostics.rule.chain_drift.hint, diagnostics.rule.chain_frozen.message, diagnostics.rule.chain_frozen.hint, diagnostics.rule.chain_contradiction.message, diagnostics.rule.chain_contradiction.hint, diagnostics.rule.chain_sign.message, diagnostics.rule.chain_sign.hint, diagnostics.rule.chain_unit.message, diagnostics.rule.chain_unit.hint, diagnostics.rule.performance_over_budget.message, diagnostics.rule.performance_over_budget.hint
    // Die Details kommen als Rohwerte vom Server. Zahlen bekommen das Format
    // der Oberflaeche, reason ist ein Katalogschluessel und wird uebersetzt
    // (ohne Text leer), damit kein Schluessel roh im Satz steht.
    warningParams(item) {
      const details = item && item.details;
      if (!details) return undefined;
      const params = {};
      for (const [name, value] of Object.entries(details)) {
        if (typeof value === 'number') {
          params[name] = window.I18n.formatNumber(value, Number.isInteger(value) ? 0 : 1);
        } else {
          params[name] = value;
        }
      }
      if (typeof details.reason === 'string') {
        params.reason = details.reason && window.I18n && window.I18n.has(details.reason) ? t(details.reason) : '';
      }
      return params;
    },

    warningText(item, part) {
      const key = item && item.key ? `diagnostics.rule.${item.key}.${part}` : '';
      if (key && window.I18n && window.I18n.has(key)) return t(key, this.warningParams(item));
      return (item && item[part]) || '';
    },

    // Der Knopf zur Unterseite steht nur, wenn der Befund eine nennt
    // (details.settings_page). Sonst ist der Link leer.
    settingsHref(group) {
      if (!group || !group.settingsPage) return '';
      return `${window.__DASHBOARD_BASE_PATH__ || ''}/?panel=settings&page=${encodeURIComponent(group.settingsPage)}`;
    },
  });

  const prefersReducedMotion = () =>
    typeof window.matchMedia === 'function' && window.matchMedia('(prefers-reduced-motion: reduce)').matches;

  // x-roll: laesst eine per x-text gesetzte Zahl wie ein Zaehler zum neuen
  // Wert laufen, statt hart umzuspringen (apple-design: sanfter Uebergang
  // statt Teleport). Reiner Text-Tween ueber requestAnimationFrame - es
  // gibt keinen CSS-Weg, angezeigten Text zu interpolieren. Waehrend des
  // eigenen Schreibens wird der MutationObserver getrennt, damit er nicht
  // rekursiv ausloest. Interruptierbar: ein neuer Zielwert startet von der
  // zuletzt *gezeigten* Zahl, nicht vom alten Ziel. Nicht-numerische Werte
  // ("Ja", "-") werden sofort gesetzt. Den Rohwert liest die Direktive aus
  // data-roll-value, weil der sichtbare Text schon im Zahlenformat steht
  // (Tausenderpunkt und Dezimalkomma sind nicht eindeutig rueckwaerts lesbar).
  // data-roll-format nennt optional einen Eintrag aus window.RollFormats, der
  // jeden Zwischenwert schreibt, fuer Werte mit eigener Einheit oder eigenem
  // Vorzeichen. Das Ziel bleibt in jedem Fall der von x-text gesetzte Text.
  const registerRollDirective = Alpine => {
    Alpine.directive('roll', (el, meta, { cleanup }) => {
      const observeOptions = {childList: true, characterData: true, subtree: true};
      const parse = raw => {
        const text = String(raw == null ? '' : raw).trim();
        if (!/^-?\d*\.?\d+$/.test(text)) return null;
        const number = Number(text);
        return Number.isFinite(number) ? number : null;
      };
      let committed = parse(el.dataset.rollValue);
      let displayed = committed;
      let frame = 0;
      const observer = new MutationObserver(() => {
        const text = el.textContent;
        const raw = el.dataset.rollValue;
        const target = parse(raw);
        if (prefersReducedMotion() || committed === null || target === null || target === committed) {
          committed = target;
          displayed = target;
          return;
        }
        const from = displayed === null ? committed : displayed;
        const precision = el.dataset.rollPrecision;
        const decimals = precision ? Number(precision) : (String(raw).split('.')[1] || '').length;
        const unit = el.dataset.rollUnit || '';
        const startedAt = performance.now();
        const duration = 300;
        cancelAnimationFrame(frame);
        const write = value => {
          observer.disconnect();
          el.textContent = value;
          observer.observe(el, observeOptions);
        };
        const step = now => {
          const progress = Math.min(1, (now - startedAt) / duration);
          const eased = 1 - Math.pow(1 - progress, 3);
          if (progress < 1) {
            const value = from + (target - from) * eased;
            displayed = value;
            const format = (window.RollFormats || {})[el.dataset.rollFormat];
            write(format ? format(value) : window.I18n.formatValue(value.toFixed(decimals), unit, precision));
            frame = requestAnimationFrame(step);
          } else {
            write(text);
            committed = target;
            displayed = target;
          }
        };
        frame = requestAnimationFrame(step);
      });
      observer.observe(el, observeOptions);
      cleanup(() => {
        cancelAnimationFrame(frame);
        observer.disconnect();
      });
    });
  };

  // x-fade-text: blendet einen per x-text gesetzten Text kurz auf, wenn er sich
  // aendert. Fuer alles, was x-roll nicht zaehlen kann: Uhrzeiten und Saetze
  // mit Zahl und Pluralform. Nur Opacity, deshalb auch bei reduzierter Bewegung
  // aktiv. Das erste Befuellen und ein gleich gebliebener Text blenden nicht.
  // Kommt eine Aenderung in ein laufendes Einblenden, geht es an der gerade
  // sichtbaren Deckkraft weiter, statt wieder abzudunkeln.
  const registerFadeTextDirective = Alpine => {
    Alpine.directive('fade-text', (el, meta, { cleanup }) => {
      let shown = el.textContent;
      let animation = null;
      const observer = new MutationObserver(() => {
        const text = el.textContent;
        if (text === shown) return;
        const first = shown === '';
        shown = text;
        if (first || typeof el.animate !== 'function') return;
        const running = animation && animation.playState === 'running';
        const from = running ? Number(getComputedStyle(el).opacity) : 0.25;
        if (animation) animation.cancel();
        animation = el.animate(
          [{opacity: from}, {opacity: 1}],
          {duration: 200, easing: 'cubic-bezier(0.23, 1, 0.32, 1)'},
        );
      });
      observer.observe(el, {childList: true, characterData: true, subtree: true});
      cleanup(() => observer.disconnect());
    });
  };

  // Gemeinsamer Lader fuer nachgeladene Fragmente (Panels, Settings-Unterseiten).
  // Auf Modulebene, damit settings.page.js und onboarding.js ihn schon
  // vorfinden, bevor Alpine startet. Jede Skript- und Style-URL laeuft pro
  // Seite nur einmal.
  const loadedScripts = new Set();
  const loadedStyles = new Set();
  const ARRIVAL_MS = 400;

  // No withBase() here: source is a data-panel-script/-css entry and therefore
  // already prefixed by the template.
  function loadOneAsset(source, type) {
    if ((type === 'style' ? loadedStyles : loadedScripts).has(source)) return Promise.resolve();
    // Kartenskripte (EnergyCardScripts) stehen als feste <script src> in
    // base.html und kennt loadedScripts nicht. Gleiche URL heisst gleiche
    // Datei - ein zweites Ausfuehren von ApexCharts waere nur teuer.
    if (type === 'script' && [...document.scripts].some(script => script.getAttribute('src') === source)) {
      loadedScripts.add(source);
      return Promise.resolve();
    }
    return new Promise((resolve, reject) => {
      const asset = document.createElement(type === 'style' ? 'link' : 'script');
      if (type === 'style') {
        asset.rel = 'stylesheet';
        asset.href = source;
      } else {
        asset.src = source;
        asset.defer = true;
      }
      asset.onload = () => {
        (type === 'style' ? loadedStyles : loadedScripts).add(source);
        resolve();
      };
      asset.onerror = () => reject(new Error(t('panel.asset_load_failed', {url: source})));
      document.head.append(asset);
    });
  }

  // Accepts a comma-separated list so dependent scripts (e.g. flatpickr
  // before its German locale, which registers itself on window.flatpickr)
  // load one after another instead of racing.
  function loadAssetList(source, type) {
    const sources = (source || '').split(',').map(part => part.trim()).filter(Boolean);
    return sources.reduce((chain, url) => chain.then(() => loadOneAsset(url, type)), Promise.resolve());
  }

  window.dashboardFragments = {
    // swap 'outer' ersetzt das Element durch das Fragment und liefert das neue
    // Element mit derselben id; 'inner' tauscht nur den Inhalt und liefert den
    // Container. isCurrent() false nach dem Fetch: nichts einhaengen, null.
    // Fehler werfen und in [data-panel-loading] anzeigen, ausser AbortError.
    async load(container, {src, css = '', script = '', swap = 'outer', signal, isCurrent = () => true} = {}) {
      const id = container.id;
      try {
        const response = await fetch(src, {headers: {'X-Requested-With': 'XMLHttpRequest'}, signal});
        if (!response.ok) throw new Error(t('panel.load_failed', {code: response.status}));
        const html = await response.text();
        if (!isCurrent()) return null;
        await loadAssetList(css, 'style');
        await loadAssetList(script, 'script');
        let result = container;
        if (swap === 'inner') {
          container.innerHTML = html;
        } else {
          container.outerHTML = html;
          result = id ? document.getElementById(id) : null;
        }
        if (!result) return null;
        result.removeAttribute('aria-busy');
        // Timer statt animationend: bei reduzierter Bewegung laeuft kein
        // Transform, und dann kaeme kein Ereignis.
        result.classList.add('is-arriving');
        setTimeout(() => result.classList.remove('is-arriving'), ARRIVAL_MS);
        return result;
      } catch (error) {
        if (error.name !== 'AbortError') {
          const message = container.querySelector('[data-panel-loading]');
          if (message) message.textContent = error.message;
          container.querySelector('.sk-layer')?.remove();
        }
        throw error;
      }
    },

    loadAsset(source, type) {
      return loadAssetList(source, type);
    },
  };

  // Stand des Wechsels zu Home Assistant (GET /api/v1/homeassistant/switch). Nur mit
  // der Funktion ha_switch registriert. Die Karte auf der Home-Assistant-Seite ruft
  // reload() nach jeder Aktion erneut auf.
  const haSwitchStore = () => ({
    sw: null,
    loaded: false,
    init() { this.reload(); },
    async reload() {
      try {
        this.sw = await requestJSON('/api/v1/homeassistant/switch');
        this.loaded = true;
      } catch (err) {
        // Der letzte Stand bleibt stehen, der naechste Aufruf versucht es erneut.
      }
    },
  });

  document.addEventListener('alpine:init', () => {
    registerRollDirective(Alpine);
    registerFadeTextDirective(Alpine);
    dashboardShell.liveTopicsFor = liveTopicsFor;
    dashboardShell.liveDevicesFor = liveDevicesFor;
    Alpine.data('dashboardShell', dashboardShell);
    Alpine.data('runtimeStatusPanel', runtimeStatusPanel);
    Alpine.data('diagnosticsPanel', diagnosticsPanel);
    Alpine.data('devicesPanel', devicesPanel);
    if (hasFeature('ha_switch')) Alpine.store('haSwitch', haSwitchStore());
  });
})();
