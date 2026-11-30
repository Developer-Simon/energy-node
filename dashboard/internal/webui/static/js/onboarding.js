// Begleitende Leiste fuer Ersteinrichtung, Neu erkunden und Begruessung.
// Ein Store ($store.onboarding) haelt Fortschritt und Warteschlange, die
// Komponente obBar() zeigt den aktuellen Schritt, oeffnet seinen Ort auf der
// echten Seite und richtet das Spotlight darauf. Am Handy ist die Leiste ein
// Glasblatt unten, das man per Wischen auf eine schmale Kante einklappt, am
// Desktop ein Panel rechts, das zur anderen Seite ausweicht, wenn es das Ziel
// verdecken wuerde. Nichts blockiert: jeder Schritt hat Spaeter, die Leiste
// hat einen Weg hinaus, die Seite bleibt bedienbar.
//
// Fortschritt liegt serverseitig (/api/v1/onboarding). Gelesen wird einmal
// beim Start, geschrieben bei jeder Aenderung. Fehler sind still: einmal
// wiederholen, dann aufgeben. Die Leiste bleibt dabei bedienbar und offen
// bleibt, was offen war.
(() => {
  const PHONE = '(max-width: 759px)';
  const PEEK_PX = 84;
  const SLOP_PX = 6;
  const HISTORY = 5;
  const FIND_TIMEOUT_MS = 4000;

  const PROGRESS = '/api/v1/onboarding';
  const STEP = '/api/v1/onboarding/step';
  const ME = '/api/v1/onboarding/me';
  const SETUP_COMPLETE = '/api/v1/onboarding/setup/complete';
  const SESSION = '/api/v1/auth/session';
  // Begruessung eines Gastes gilt fuer die Dauer der Browsersitzung.
  const WELCOME_DONE_KEY = 'ob-welcome-done';
  // Neuerungen: die Zahl ungesehener Neuerungen, bei der das Angebot weggeklickt wurde.
  const NEWS_NOTE_KEY = 'ob-news-note-dismissed';

  const t = (key, params) => window.I18n.t(key, params);

  // Speicher der Browsersitzung. Ohne Zugriff (gesperrt, privates Fenster)
  // bleibt die Begruessung des Gastes offen, sie kommt beim naechsten Laden wieder.
  const welcomeDoneHere = () => {
    try { return window.sessionStorage.getItem(WELCOME_DONE_KEY) === '1'; } catch { return false; }
  };
  const rememberWelcomeDone = () => {
    try { window.sessionStorage.setItem(WELCOME_DONE_KEY, '1'); } catch { /* siehe welcomeDoneHere */ }
  };
  // null: nicht weggeklickt (oder kein Zugriff auf den Speicher).
  const newsNoteDismissedHere = () => {
    try {
      const raw = window.sessionStorage.getItem(NEWS_NOTE_KEY);
      return raw === null ? null : Number(raw);
    } catch { return null; }
  };
  const rememberNewsNoteDismissed = (count) => {
    try { window.sessionStorage.setItem(NEWS_NOTE_KEY, String(count)); } catch { /* ohne Speicher bleibt die Notiz offen */ }
  };

  const isPhone = () => window.matchMedia(PHONE).matches;
  const reduced = () => window.obMotion.reducedMotion();

  // --- Netz -----------------------------------------------------------------

  // Ein Aufruf gegen den Dashboard-Pfad (Reverse-Proxy-Praefix aus base.html).
  async function request(url, options = {}) {
    const response = await fetch(`${window.__DASHBOARD_BASE_PATH__ || ''}${url}`, options);
    if (!response.ok) throw new Error(`HTTP ${response.status}`);
    return response.json().catch(() => ({}));
  }

  // Hoechstens zwei Versuche. Danach null: die Leiste laeuft ohne diesen Wert weiter.
  async function attempt(fn) {
    for (let i = 0; i < 2; i += 1) {
      try { return await fn(); } catch { /* naechster Versuch */ }
    }
    return null;
  }

  // Liest die Sitzung. Sie liefert das CSRF-Token fuer Schreibzugriffe und die
  // Rechte, die canOf() daraus baut. null, wenn der Aufruf scheitert.
  let csrfToken = '';
  async function readSession() {
    const session = await attempt(() => request(SESSION));
    csrfToken = session?.csrf_token || '';
    return session;
  }

  // Schreibt mit CSRF-Token. Das Token kommt aus der Sitzung und wird beim
  // Fehlschlag verworfen, damit der zweite Versuch ein frisches holt.
  async function send(method, url, body) {
    const ok = await attempt(async () => {
      try {
        if (!csrfToken) await readSession();
        if (!csrfToken) throw new Error('csrf'); // i18n-ignore
        const headers = { 'X-CSRF-Token': csrfToken };
        if (body !== undefined) headers['Content-Type'] = 'application/json';
        await request(url, { method, headers, body: body === undefined ? undefined : JSON.stringify(body) });
        return true;
      } catch (error) {
        csrfToken = '';
        throw error;
      }
    });
    return ok === true;
  }

  // Wartet, bis find() ein sichtbares Element liefert (Panels laden ihr
  // Fragment erst beim ersten Oeffnen). null nach Ablauf: der Schritt
  // entfaellt, statt zu haengen.
  function waitFor(find, timeout = FIND_TIMEOUT_MS) {
    const started = performance.now();
    return new Promise((resolve) => {
      const poll = () => {
        let el = null;
        try { el = find(); } catch { el = null; }
        if (el && window.obSpotlight.visibleRect(el)) return resolve(el);
        if (performance.now() - started > timeout) return resolve(null);
        requestAnimationFrame(poll);
      };
      poll();
    });
  }

  // Wartet, bis ein Element nicht mehr waechst (Karte klappt auf,
  // Fragment rendert nach), hoechstens 900 ms.
  function settle(el, timeout = 900) {
    const started = performance.now();
    let last = '';
    let calm = 0;
    return new Promise((resolve) => {
      const check = () => {
        const r = el.getBoundingClientRect();
        const key = `${Math.round(r.width)}x${Math.round(r.height)}`;
        calm = key === last ? calm + 1 : 0;
        last = key;
        if (calm >= 4 || performance.now() - started > timeout) return resolve();
        requestAnimationFrame(check);
      };
      check();
    });
  }

  // Ein Selektor kann mehrfach treffen (versteckte Kopien in anderen
  // Ansichten). Das erste sichtbare Element gewinnt.
  // Mit scope werden zuerst die sichtbaren Treffer im Bereich einer Aktion gesucht,
  // der Bereich selbst eingeschlossen: ist er das Ziel (die aufgeklappte Regel), gilt er
  // und nicht das erste gleichartige Element der Seite.
  const resolveTarget = (target, scope = null) => {
    if (typeof target === 'function') return target();
    const inScope = scope ? [scope, ...scope.querySelectorAll(target)].find((el) => el.matches(target) && window.obSpotlight.visibleRect(el)) : null;
    if (inScope) return inScope;
    const all = [...document.querySelectorAll(target)];
    return all.find((el) => window.obSpotlight.visibleRect(el)) || all[0] || null;
  };

  // Oeffnet den Ort eines Schritts ueber dieselben Wege wie ?panel=&page=:
  // Tab anklicken, Einstellungsseite setzen, dann prepare() (Karte aufklappen).
  async function openPlace(step) {
    if (step.panel) {
      // Mehrere Tabs koennen dasselbe Panel steuern (Layout-Seiten, Liste
      // unter "Mehr"). Der sichtbare gewinnt.
      const tabs = [...document.querySelectorAll(`[role="tab"][aria-controls="${step.panel}"]`)];
      const tab = tabs.find((t) => t.getBoundingClientRect().width > 0) || tabs[0];
      if (!tab) return false;
      // Seiten-Tabs melden aria-selected fuer ihre Seite, auch wenn ein
      // anderes Panel offen ist. Massgeblich ist .active.
      if (!tab.classList.contains('active')) tab.click();
    }
    if (step.page) {
      const panel = await waitFor(() => document.querySelector('#settings-panel .settings-side-list')?.closest('#settings-panel'));
      if (!panel) return false;
      const data = window.Alpine.$data(panel);
      data.activeSettingsPage = step.page;
      // Eine nachladbare Unterseite muss da sein, bevor prepare() das Ziel sucht.
      try {
        await data.ensureSubpage?.(step.page);
      } catch {
        return false;
      }
    }
    // prepare oeffnet, was das Ziel verdeckt (Reiter, Karte, Akkordeon).
    if (step.prepare) await step.prepare();
    return true;
  }

  // Rechte der Sitzung (Rechtenamen aus auth). Die Steps kennen einen Namen,
  // den es als Recht nicht gibt: edit_users ist user_management. Sonst gewaehrt
  // nichts etwas, was die Sitzung nicht hat.
  const NEED_RIGHT = { edit_users: 'user_management' };
  const canOf = (rights) => ({ has: (need) => rights.includes(NEED_RIGHT[need] || need) });

  const store = {
    role: 'guest',
    loaded: false,
    setupDone: false,
    status: {},
    // Einrichtungsschritte aus dem Server (setup.items), in Reihenfolge.
    items: [],
    // Highlights aus dem Server (explore), so wie /api/v1/onboarding sie liefert.
    exploreData: { current_version: '', items: [] },
    seen: {},
    welcomed: false,
    run: null,
    queue: [],
    checklistMode: 'setup',
    // TEMP bis Task 9, dann aus der API: welche Dienste der Installer eingerichtet hat.
    installed: ['tailscale'],
    // Rechte aus der Sitzung, leer solange sie nicht gelesen ist.
    rights: [],
    // Zaehlt jeden Start. Ein neuer Lauf bei offener Leiste aendert weder
    // active noch zwingend index, nur dieser Zaehler.
    runId: 0,
    active: false,
    steps: [],
    index: 0,
    finished: null,
    // Die Begruessung fragt vor dem Schliessen, ob sie spaeter wiederkommen soll.
    askWelcome: false,
    // Zahl ungesehener Neuerungen beim Wegklicken der Start-Notiz, null solange nicht weggeklickt.
    newsNoteDismissed: newsNoteDismissedHere(),

    // Liest den Fortschritt des angemeldeten Kontos. Gelingt es nicht, bleibt
    // der Store leer und die Leiste startet nichts.
    async load() {
      const [progress, session] = await Promise.all([attempt(() => request(PROGRESS)), readSession()]);
      this.rights = Array.isArray(session?.roles) ? session.roles : [];
      if (!progress) return false;
      this.role = progress.role || 'guest';
      this.setupDone = Boolean(progress.setup?.done);
      // Die Checkliste startet bei Neu erkunden, sobald die Einrichtung erledigt ist.
      // Ein mode= in der Adresse (Deep Link) gewinnt, auch wenn der Store spaeter laedt.
      const deepMode = new URLSearchParams(window.location.search).get('mode');
      if (deepMode !== 'setup' && deepMode !== 'explore') this.checklistMode = this.setupDone ? 'explore' : 'setup';
      this.items = progress.setup?.items || [];
      this.exploreData = { current_version: progress.explore?.current_version || '', items: progress.explore?.items || [] };
      // Gespeichert und erkannt zusammen. Erkannt steht nur in den Items.
      this.status = { ...(progress.setup?.steps || {}), ...Object.fromEntries(
        this.items.filter((item) => item.state).map((item) => [item.id, item.state])) };
      this.seen = Object.fromEntries((progress.user?.seen || []).map((id) => [id, true]));
      this.welcomed = Boolean(progress.user?.welcomed);
      this.run = progress.user?.run || null;
      this.queue = progress.user?.queue || [];
      // Die Sitzungswarteschlange nennt Einrichtung und Begruessung, solange sie offen sind.
      // Sie wird wie enqueue() ans Konto geschrieben, startet aber erst die Leiste.
      if ((progress.queue || []).includes('setup') && !this.run && !this.queue.includes('setup')) {
        this.queue = [...this.queue, 'setup'];
        void this.persistQueue();
      }
      // Ein Gast hat kein Konto, sein Stand kommt nur aus dem Browser. Der Server
      // meldet die Begruessung bei jedem Laden neu, deshalb gilt das Merkmal der Sitzung.
      const guestDone = this.role === 'guest' && welcomeDoneHere();
      if ((progress.queue || []).includes('welcome') && !guestDone && !this.run && !this.queue.includes('welcome')) {
        this.queue = [...this.queue, 'welcome'];
        void this.persistQueue();
      }
      // Das Angebot der Neuerungen startet nach Einrichtung und Begruessung. Es steht
      // nur in der Sitzung, nie am Konto (persistQueue filtert es heraus).
      if (!this.queue.length && !this.run && this.newsOfferWanted) this.queue = ['news'];
      this.loaded = true;
      return true;
    },

    // Kontext fuer obModel: Rolle, Rechte, Geraet, Dienste und Uebersetzer.
    ctx() {
      return {
        role: this.role,
        can: canOf(this.rights),
        device: window.obModel.deviceOf(window.innerWidth),
        installed: this.installed,
        t,
      };
    },

    get isAdmin() { return this.role === 'admin'; },
    get step() { return this.steps[this.index] || null; },
    get mode() { return this.run?.mode || null; },

    // Zustand eines Einrichtungspunkts fuer Leiste und Checkliste.
    stateOf(id) { return this.status[id] || 'open'; },
    // Einrichtungsschritte des Servers. Dienste, die nicht installiert sind,
    // fehlen schon in der Liste. Der Ort kommt aus obSteps.setup, Titel und
    // Text aus dem Katalog.
    get setupItems() {
      return this.items.flatMap((item) => {
        const place = window.obSteps.setup.find((s) => s.id === item.id);
        if (!place) return [];
        return [{
          ...place, area: item.area, installer: item.installer,
          title: `onboarding.setup.${item.id}.title`, text: `onboarding.setup.${item.id}.text`,
        }];
      });
    },
    get setupCounts() {
      const items = [...window.obSteps.installerOnly, ...this.setupItems];
      const done = items.filter((item) => ['done', 'installer'].includes(this.stateOf(item.id))).length;
      return { done, total: items.length };
    },
    // Neu erkunden: die Highlights des Servers, eine Karte je Release
    // (item.version, der Server liefert neueste zuerst). Die erste Karte ist die
    // aktuelle. sections gruppiert die Highlights einer Karte nach Komponente
    // (Reihenfolge wie empfangen), items ist die flache Liste fuer obModel. Titel
    // und Texte in der Seitensprache (sonst der englische Text). Schritte tragen
    // literal, build() uebersetzt sie nicht mehr. archive markiert Highlights
    // einer frueheren Version (item.archive vom Server), sie bleiben zu, bis man sie zeigt.
    get exploreVersions() {
      const localized = (map, fallback) => window.I18n.localized(map, fallback);
      const versions = [];
      for (const item of this.exploreData.items) {
        const minor = item.minor || window.obModel.minorOf(item.version);
        let version = versions.find((v) => v.release === item.version);
        if (!version) {
          version = { version: item.version, minor, release: item.version, current: versions.length === 0, archive: false, items: [], sections: [] };
          versions.push(version);
        }
        // Eine frueher archivierte Version: ihre Karte bleibt zu, bis man sie zeigt.
        if (item.archive) version.archive = true;
        const component = item.component || 'dashboard';
        let section = version.sections.find((s) => s.id === component);
        if (!section) {
          section = { id: component, label: item.component_label || '', version: item.component_version || '', items: [] };
          version.sections.push(section);
        }
        const text = localized(item.i18n, item.text);
        const entry = {
          id: item.id,
          pr: item.pr,
          title: text,
          text,
          // i18n und details wie vom Server: die Checkliste zeigt damit das
          // gemeinsame Template highlight-details.html.
          i18n: item.i18n,
          details: item.details || null,
          detail: item.details ? localized(item.details.text, item.details.text?.en) : '',
          // tour null heisst: nur Text, keine Tour.
          tour: item.tour ? undefined : false,
          // tour_limited: der Nutzer hat die Rechte fuer alle Schritte nicht, die Tour fehlt deshalb.
          tourLimited: Boolean(item.tour_limited),
          // Veraltet: die Tour passt nicht mehr zur Oberflaeche (Server, Ziele fehlen).
          stale: Boolean(item.tour?.stale),
          // Ersatz einer veralteten Tour: Highlight und Schritt (Index unter den erlaubten Schritten).
          replacement: item.tour?.replacement || null,
          archive: Boolean(item.archive),
          steps: (item.tour?.steps || []).map((s) => ({
            panel: s.panel,
            page: s.page,
            target: `[data-tour="${s.target}"]`,
            device: s.device,
            need: s.need,
            // Bedingung des Schritts und ob sie nicht gilt: der Schritt zeigt dann nur Text und Hinweis.
            when: s.when,
            unmet: Boolean(s.unmet),
            // Eintraege, die der Schritt oeffnet (Regeln, Zeitfenster), als Strings aus dem Server.
            open: Array.isArray(s.open) ? s.open : [],
            title: localized(s.title, s.title?.en),
            text: localized(s.text, s.text?.en),
            unavailable: s.unavailable ? localized(s.unavailable, s.unavailable.en) : '',
            literal: true,
          })),
        };
        version.items.push(entry);
        section.items.push(entry);
      }
      return versions;
    },
    get unseenCount() {
      return window.obModel.unseenCount(this.exploreVersions, this.seen, this.ctx());
    },
    // Gibt es in der aktuellen Version eine Tour fuer dieses Geraet und Recht (wie die Checkliste).
    get newsTourAvailable() {
      const current = this.exploreVersions.find((v) => v.current);
      return Boolean(current?.items.some((item) => !item.stale && this.tourSteps(item).length));
    },
    // Bietet die Startseite die Neuerungen an: ungesehen mit Tour, kein Lauf offen und nicht
    // weggeklickt, bis mehr ungesehen ist als beim Wegklicken. Der Admin erst nach der Einrichtung.
    get newsOfferWanted() {
      if (this.active || this.run || this.finished) return false;
      if (this.role === 'admin' && !this.setupDone) return false;
      const unseen = this.unseenCount;
      if (!unseen || !this.newsTourAvailable) return false;
      return this.newsNoteDismissed === null || unseen > this.newsNoteDismissed;
    },
    // Merkt die Zahl ungesehener Neuerungen beim Wegklicken. Erst mehr ungesehene zeigen wieder.
    dismissNews() {
      this.newsNoteDismissed = this.unseenCount;
      rememberNewsNoteDismissed(this.newsNoteDismissed);
    },
    // Schritte eines Highlights, die fuer Rolle und Geraet gelten (wie in obModel).
    tourSteps(item) {
      if (item.tour === false || !item.steps) return [];
      return item.steps.filter((s) => window.obModel.stepAllowed(s, this.ctx()));
    },
    // Merkt ein Highlight als gesehen, ohne Tour (Checkliste), und schreibt es ans Konto.
    save(id) {
      if (!id) return Promise.resolve(false);
      this.seen = { ...this.seen, [id]: true };
      return send('PUT', ME, { seen_add: [id] });
    },

    // Baut die Schrittliste eines Laufs. from = Id, ab der es losgeht. Das
    // Modell liefert Katalogschluessel, hier werden Titel und Texte uebersetzt.
    // Schritte mit literal (Neu erkunden) sind schon Text und bleiben so.
    // all: Wiederholen aus der Checkliste, jeder erlaubte Schritt, auch erledigte.
    build(mode, from, all = false) {
      const { welcome } = window.obSteps;
      const areas = window.obSteps.areas.map((a) => ({ ...a, label: t(a.label) }));
      const steps = window.obModel.buildSteps({
        mode, from, all: Boolean(all), setup: this.setupItems, explore: this.exploreVersions, welcome, areas, seen: this.seen, status: this.status, ctx: this.ctx(),
      });
      const translate = (s, value) => (s.literal ? value || '' : (value ? t(value) : ''));
      return steps.map((s) => ({ ...s, title: translate(s, s.title), text: translate(s, s.text), emptyText: s.emptyText ? t(s.emptyText) : '' }));
    },

    start(mode, from = null, { index = 0, all = false } = {}) {
      // Das Angebot der Startseite ist ein Neu-erkunden-Lauf ueber die ungesehenen Neuerungen.
      if (mode === 'news') return this.start('explore', window.obModel.NEWS_FROM);
      const steps = this.build(mode, from, all);
      if (!steps.length) {
        // Ein Lauf ohne Schritte wird nicht bei jedem Laden wieder versucht.
        this.run = null;
        void send('PUT', ME, { run: null });
        return this.advanceQueue();
      }
      this.steps = steps;
      this.index = Math.min(index, steps.length - 1);
      this.run = { mode, from, index: this.index, all: Boolean(all) };
      this.finished = null;
      this.askWelcome = false;
      this.active = true;
      this.runId += 1;
      this.persistRun();
      return true;
    },
    // Warteschlange: nie zwei Leisten gleichzeitig. Admin erst Einrichten,
    // dann Neu erkunden.
    enqueue(...modes) {
      this.queue = [...this.queue, ...modes.filter((m) => !this.queue.includes(m))];
      if (!this.active) this.advanceQueue();
      void this.persistQueue();
    },
    advanceQueue() {
      let started = false;
      while (this.queue.length && !started) {
        const mode = this.queue.shift();
        started = this.start(mode) === true;
      }
      void this.persistQueue();
      return started;
    },
    // Schreibt die Warteschlange ans Konto, ohne das Angebot der Neuerungen (nur Sitzung).
    persistQueue() {
      return send('PUT', ME, { queue: this.queue.filter((m) => m !== 'news') });
    },

    // Schreibt den Lauf mit aktuellem Schritt, damit Neuladen oder Login
    // beim selben Schritt weitergehen. null beendet den Lauf.
    persistRun() {
      if (this.run) this.run = { ...this.run, index: this.index };
      // Einrichtung merkt sich den aktuellen Schritt als from. Die Vorstellung
      // zaehlt im Index, nach dem Neuladen ist sie oft schon gesehen.
      const from = this.mode === 'setup' && this.index > 0 ? (this.step?.id || '') : (this.run?.from || '');
      // all steht nur im Lauf, wenn es gilt: so bleibt der Stand normaler Laeufe unveraendert.
      const run = this.run ? { mode: this.run.mode, from, index: this.index, ...(this.run.all ? { all: true } : {}) } : null;
      void send('PUT', ME, { run });
    },

    // Schreibt den Schritt. Einrichtungsschritte gehen an den Installations-
    // Fortschritt (nur Admin), Neu erkunden und Begruessung an das Konto.
    markStep(state) {
      const step = this.step;
      if (!step) return Promise.resolve(false);
      // Die Vorstellung des Angebots schreibt nichts: die Neuerungen gelten erst mit ihrer Tour als gesehen.
      if (step.newsIntro) return Promise.resolve(false);
      // Die Vorstellung hat kein Ziel und keinen Status, sie gilt mit Weiter als gesehen.
      if (step.intro) {
        this.seen = { ...this.seen, [step.id]: true };
        return send('PUT', ME, { seen_add: [step.id] });
      }
      if (this.mode === 'setup' || this.mode === 'change') {
        if (!this.isAdmin) return Promise.resolve(false);
        // Erledigt bleibt erledigt, auch wenn es spaeter vorgemerkt wird.
        if (this.stateOf(step.id) === 'done' && state !== 'done') return Promise.resolve(false);
        this.status = { ...this.status, [step.id]: state };
        return send('PUT', STEP, { id: step.id, state });
      }
      // Neu erkunden und Begruessung kennen nur gesehen. Vorgemerkt gibt es
      // dort nicht, der Schritt bleibt offen.
      if (state !== 'done') return Promise.resolve(false);
      this.seen = { ...this.seen, [step.id]: true };
      return send('PUT', ME, { seen_add: [step.id] });
    },

    // Begruessung abgeschlossen: das Konto merkt es am Server, der Gast nur in der Sitzung.
    markWelcomed() {
      this.welcomed = true;
      if (this.role === 'guest') rememberWelcomeDone();
      void send('PUT', ME, { welcomed: true });
    },
    // Groessenwechsel mitten im Lauf. Bleibt der Schritt fuer das neue Geraet, geschieht
    // nichts. Sonst springt der Lauf zum naechsten passenden Schritt, gibt es keinen, endet er.
    resize(device) {
      if (!this.active || !this.steps.length) return;
      const next = window.obModel.nextAfterResize(this.steps, this.index, device);
      if (next < 0) { this.finish(); return; }
      if (next !== this.index) this.index = next;
    },

    // Einrichtung beim Server als abgeschlossen melden (nur Admin).
    completeSetup() {
      if (!this.isAdmin) return Promise.resolve(false);
      return send('POST', SETUP_COMPLETE);
    },

    finish() {
      const mode = this.mode;
      if (mode === 'setup') {
        this.setupDone = true;
        // Abgeschlossen: die Checkliste zeigt danach Neu erkunden.
        this.checklistMode = 'explore';
        void this.completeSetup();
        const items = this.setupItems;
        this.finished = {
          mode,
          title: t('onboarding.finish.setup.title'),
          text: t('onboarding.finish.setup.text', {
            done: items.filter((s) => this.stateOf(s.id) === 'done').length,
            later: items.filter((s) => this.stateOf(s.id) === 'later').length,
          }),
        };
      } else if (mode === 'explore') {
        this.finished = { mode, title: t('onboarding.finish.explore.title'), text: t('onboarding.finish.explore.text') };
      } else if (mode === 'welcome') {
        this.finished = { mode, title: t('onboarding.finish.welcome.title'), text: t('onboarding.finish.welcome.text') };
        // Nur das vollstaendige Ende zaehlt. Weg hinaus (skip) und Spaeter lassen die Begruessung offen.
        this.markWelcomed();
      } else {
        this.finished = null;
        this.close();
        return;
      }
      this.run = null;
      this.persistRun();
    },
    // Weg hinaus, ohne Rueckfrage: alles bleibt in der Checkliste erreichbar.
    skip() {
      // Weg hinaus aus dem Angebot: gemerkt, ohne Abschlussmeldung.
      if (this.step?.newsIntro) {
        this.dismissNews();
        this.close();
        return;
      }
      const mode = this.mode;
      // Die Begruessung laesst sich nirgends wiederholen. Vor dem Schliessen fragt die
      // Leiste, ob sie wiederkommen soll. Ein zweites Schliessen gilt als spaeter.
      if (mode === 'welcome') {
        if (this.askWelcome) this.welcomeLater();
        else this.askWelcome = true;
        return;
      }
      if (mode === 'setup') {
        this.setupDone = true;
        void this.completeSetup();
      }
      this.close();
      const key = mode === 'setup' ? 'onboarding.toast.setup_skipped' : 'onboarding.toast.tour_ended';
      window.Alpine.store('toasts')?.push(t(key), 'info');
    },
    // Antworten auf die Frage der Begruessung. Spaeter: nichts gemerkt, sie beginnt beim
    // naechsten Laden von vorn. Nicht mehr: gilt wie das vollstaendige Ende.
    welcomeLater() {
      this.close();
    },
    welcomeNever() {
      this.markWelcomed();
      this.close();
    },
    // Leiste schliessen, ohne den Lauf am Server zu loeschen. Er startet beim Neuladen wieder.
    postpone() {
      this.active = false;
      this.askWelcome = false;
      this.finished = null;
      this.steps = [];
    },
    close() {
      this.active = false;
      this.askWelcome = false;
      this.run = null;
      this.finished = null;
      this.steps = [];
      void send('PUT', ME, { run: null });
      setTimeout(() => this.advanceQueue(), 450);
    },
  };

  // Der Store wird beim Start einmal gelesen. obBar wartet darauf, bevor es
  // einen Lauf aus dem Fortschritt wieder aufnimmt.
  let ready = Promise.resolve(false);

  // Lage des n-ten Punkts im Punktfeld (offsetLeft/offsetTop relativ zu .ob-dots).
  // Ohne Messung rechnet der Daumen mit dem festen Abstand von 12 px.
  function dotOffset(cells, index) {
    const cell = Array.isArray(cells) ? cells[index] : null;
    if (!cell || !Number.isFinite(cell.left) || !Number.isFinite(cell.top)) return { x: index * 12, y: 0 };
    return { x: cell.left, y: cell.top };
  }

  const obBar = () => ({
    spot: null,
    sheet: null,
    target: null,
    revealedAgain: false,
    collapsed: false,
    left: false,
    done: false,
    lost: false,
    hidden: false,
    direction: 1,
    drag: null,
    cleanup: [],
    // Lauf der Aktionen des aktuellen Schritts (window.obActions), null ohne Tour.
    actions: null,
    // Gemessene Punkte des Punktfelds und Freigabe der Daumen-Animation.
    dotCells: [],
    dotReady: false,
    // Sprachwahl in der Vorstellung, nur solange kein lang-Cookie gesetzt ist.
    langPick: !/(?:^|;\s*)lang=/.test(document.cookie),

    init() {
      this.spot = window.obSpotlight.create(this.$refs.spot);
      this.sheet = window.obMotion.createSpring({
        response: 0.35,
        damping: 1,
        onUpdate: ({ y }) => { this.$refs.bar.style.transform = y ? `translate3d(0, ${y}px, 0)` : ''; },
      });
      this.$watch('$store.onboarding.active', (on) => { if (!on) this.hideAll(); });
      this.$watch('$store.onboarding.runId', () => { this.direction = 1; this.show(); this.$nextTick(() => this.measureDots()); });
      this.$watch('$store.onboarding.index', (next, prev) => {
        this.direction = next >= prev ? 1 : -1;
        this.$nextTick(() => this.measureDots());
        if (this.$store.onboarding.active) {
          this.show();
          this.s.persistRun();
        }
      });
      this.$watch('$store.onboarding.finished', (fin) => {
        if (!fin) return;
        this.spot.hide();
        this.setCollapsed(false);
        this.swapIn();
        void window.obActions.next(this.actions, []);
        this.actions = null;
      });
      // Die Frage der Begruessung steht ohne Ziel: Spotlight weg, Leiste offen.
      this.$watch('$store.onboarding.askWelcome', (asking) => {
        if (!asking) return;
        this.spot.hide();
        this.setCollapsed(false);
        this.swapIn();
      });
      window.matchMedia(PHONE).addEventListener('change', () => { this.sheet.set({ y: 0 }); this.collapsed = false; this.left = false; });
      // Die Fensterbreite aendert den Umbruch der Punkte, deshalb neu messen.
      window.addEventListener('resize', () => this.measureDots());
      if (typeof ResizeObserver !== 'undefined' && this.$refs.dots) {
        new ResizeObserver(() => this.measureDots()).observe(this.$refs.dots);
      }
      ready.then((loaded) => {
        if (!loaded) return;
        const s = this.$store.onboarding;
        if (s.run) {
          const { mode, from, index, all } = s.run;
          // Nach Neuladen oder Login: beim selben Schritt weiter.
          // Einrichtung startet beim gemerkten Schritt, dort ist der Index 0.
          setTimeout(() => s.start(mode, from || null, { index: mode === 'setup' && from ? 0 : index, all: Boolean(all) }), 600);
        } else if (s.queue.length) {
          setTimeout(() => s.advanceQueue(), 600);
        }
      });
    },

    get s() { return this.$store.onboarding; },
    get step() { return this.s.step; },
    get last() { return this.s.index >= this.s.steps.length - 1; },
    get primaryLabel() {
      if (this.step?.intro) return t('onboarding.bar.start');
      return this.last ? t('onboarding.bar.finish') : t('onboarding.bar.next');
    },
    get checklistLabel() { return this.s.mode === 'explore' ? t('onboarding.bar.checklist_explore') : t('onboarding.bar.checklist_setup'); },
    get closeLabel() { return this.s.mode === 'setup' ? t('onboarding.bar.skip_setup') : t('onboarding.bar.end_tour'); },
    get dotTransform() {
      const { x, y } = dotOffset(this.dotCells, this.step?.dot || 0);
      return `translate(${x}px, ${y}px)`;
    },
    // Lage aller Punkte aus dem DOM. Versteckt (x-show) wird nicht gemessen,
    // der ResizeObserver misst wieder, sobald das Feld sichtbar ist.
    measureDots() {
      const el = this.$refs.dots;
      if (!el || !el.offsetParent) return;
      this.dotCells = Array.from(el.querySelectorAll('i'), (dot) => ({ left: dot.offsetLeft, top: dot.offsetTop }));
      // Erste Lage ohne Gleiten: die Animation erst im naechsten Frame freigeben.
      if (!this.dotReady) requestAnimationFrame(() => { this.dotReady = true; });
    },
    dotState(i) {
      const step = this.step;
      if (!step || (this.s.mode !== 'setup')) return '';
      const peer = this.s.steps.filter((x) => x.area === step.area)[i];
      return peer ? this.s.stateOf(peer.id) : '';
    },

    async show() {
      const step = this.step;
      if (!step) return;
      this.done = this.s.mode !== 'explore' && this.s.mode !== 'welcome' && this.s.stateOf(step.id) === 'done' && this.s.mode !== 'change';
      this.lost = false;
      this.hidden = false;
      this.revealedAgain = false;
      // Neuer Schritt: Blatt wieder aufziehen, damit der Text zu lesen ist.
      // Verdeckt es danach das Ziel, klappt avoid() es erneut ein.
      if (this.collapsed) this.setCollapsed(false);
      this.swapIn();
      this.detach();
      // Ein Schritt, dessen Bedingung nicht gilt (when), zeigt nur Text und Hinweis, ohne Ziel.
      if (step.intro || step.unmet) {
        // Vorstellung ohne Ziel: das Blatt bleibt offen, kein Spotlight, kein Ort.
        // Die Klicks des vorigen Schritts werden trotzdem zurueckgenommen.
        this.actions = await window.obActions.next(this.actions, []);
        if (step !== this.step) return;
        this.target = null;
        this.spot.hide();
        this.hidden = Boolean(step.unmet);
        return;
      }
      this.spot.hold();
      // Vor dem Ort: die Klicks des vorigen Schritts werden in seinem Bereich zurueckgenommen.
      this.actions = await window.obActions.next(this.actions, step.open || []);
      if (step !== this.step) return;
      const placed = await openPlace(step);
      await window.obActions.apply(this.actions, {
        alive: () => step === this.step,
        show: (el, opts) => this.pressOn(el, opts),
        waitFor,
      });
      if (step !== this.step) return;
      this.cleanup.push(window.obActions.watchTakeover(this.actions));
      let el = placed ? await waitFor(() => resolveTarget(step.target, this.actions?.scope)) : null;
      if (el) await settle(el);
      if (step !== this.step) return;
      // Waehrend des Wartens kann ein Live-Tausch das Element ersetzt haben.
      if (el && !el.isConnected) el = await waitFor(() => resolveTarget(step.target, this.actions?.scope), 1500);
      if (step !== this.step) return;
      if (!el) {
        this.spot.hide();
        // Ein Schritt einer Neuerung bleibt stehen: Text und Hinweis, dass das Ziel gerade
        // nicht zu sehen ist. So geht nichts verloren und die Tour springt nicht von selbst.
        if (step.literal) {
          this.target = null;
          this.hidden = true;
          this.watchTarget(step);
          return;
        }
        // Ziel fehlt (anderer Dienst, Recht, Layout): Schritt ueberspringen.
        if (!this.last) this.s.index += 1; else this.s.finish();
        return;
      }
      this.target = el;
      // Leerer Bereich: Leertext statt Erklärung, erst jetzt sind die Karten da.
      const empty = typeof step.emptyWhen === 'function' && step.emptyWhen();
      this.s.steps[this.s.index].text = window.obModel.pickText(step, empty);
      this.reveal(el);
      this.spot.show(el, {
        onLost: () => { this.lost = true; },
        onFound: () => { this.lost = false; },
        resolve: () => resolveTarget(step.target, this.actions?.scope),
      });
      this.watchDone(el, step);
      this.avoidWhenStill(step);
    },

    // Ziel in den freien Bereich holen: am Handy oberhalb der Leiste.
    reveal(el) {
      const rect = el.getBoundingClientRect();
      const bar = this.$refs.bar.getBoundingClientRect();
      // Abstand zur Leiste inklusive Ring (8 px) und etwas Luft.
      const bottom = isPhone() ? window.innerHeight - bar.height - 28 : window.innerHeight - 16;
      const top = 72;
      if (rect.top >= top && rect.bottom <= bottom) return;
      el.style.scrollMarginTop = `${top}px`;
      el.style.scrollMarginBottom = isPhone() ? `${bar.height + 36}px` : '24px';
      el.scrollIntoView({ block: rect.height > bottom - top ? 'start' : 'nearest', behavior: reduced() ? 'auto' : 'smooth' });
    },

    // Zeigt das Ziel einer Aktion und laesst es kurz pulsen, bevor geklickt wird.
    // Bei reduzierter Bewegung entfaellt die Wartezeit vor dem Puls.
    // opts.slow laesst langsamere Aktionen (Geraetedialog) laenger stehen.
    async pressOn(el, opts = {}) {
      const calm = window.matchMedia('(prefers-reduced-motion: reduce)').matches;
      const slow = Boolean(opts.slow) && !calm;
      this.reveal(el);
      this.spot.show(el);
      if (!calm) await new Promise((resolve) => setTimeout(resolve, slow ? 750 : 280));
      this.spot.press();
      await new Promise((resolve) => setTimeout(resolve, slow ? 320 : (calm ? 120 : 140)));
    },

    // Erst entscheiden, wenn Scrollen und Feder zur Ruhe gekommen sind.
    avoidWhenStill(step) {
      let last = null;
      let calm = 0;
      const started = performance.now();
      const check = () => {
        if (step !== this.step) return;
        const r = this.spot.rect();
        const key = r ? `${Math.round(r.top)}:${Math.round(r.left)}` : '';
        calm = key === last ? calm + 1 : 0;
        last = key;
        if (calm >= 6 || performance.now() - started > 2000) return this.avoid();
        requestAnimationFrame(check);
      };
      requestAnimationFrame(check);
    },

    // Verdeckt die Leiste das Ziel, weicht sie aus: am Desktop zur anderen
    // Seite, am Handy klappt sie auf die Kante ein.
    avoid() {
      const target = this.spot.rect();
      if (!target) return;
      // Ein Live-Tausch kann das Ziel nach dem Scrollen an den Rand
      // geschoben haben (neues Element ohne Scroll-Marge): einmal nachholen.
      if (target.top < 48 && !this.revealedAgain) {
        this.revealedAgain = true;
        this.reveal(this.spot.element());
        this.avoidWhenStill(this.step);
        return;
      }
      const bar = this.$refs.bar.getBoundingClientRect();
      const overlaps = !(target.right < bar.left || target.left > bar.right || target.bottom < bar.top || target.top > bar.bottom);
      if (isPhone()) {
        if (overlaps && !this.collapsed) this.setCollapsed(true);
      } else if (overlaps) {
        this.left = !this.left;
      }
    },

    watchDone(el, step) {
      if (step.check !== 'change') return;
      // watch: groesserer Bereich als das Ziel (Rollen: Ziel ist die erste
      // Zeile, abgehakt wird bei jeder Zuordnung).
      const area = step.watch ? resolveTarget(step.watch) || el : el;
      const handler = () => {
        if (this.done) return;
        this.done = true;
        this.s.markStep('done');
        this.spot.done();
        navigator.vibrate?.(8);
      };
      area.addEventListener('change', handler, true);
      this.cleanup.push(() => area.removeEventListener('change', handler, true));
    },
    detach() { this.cleanup.splice(0).forEach((fn) => fn()); },

    // Inhalt wechselt: neuer Text gleitet in Laufrichtung herein.
    swapIn() {
      const body = this.$refs.body;
      if (!body?.animate) return;
      const from = reduced() ? { opacity: 0 } : { opacity: 0, transform: `translateX(${14 * this.direction}px)` };
      body.animate([from, { opacity: 1, transform: 'none' }], { duration: reduced() ? 160 : 240, easing: 'cubic-bezier(0.23, 1, 0.32, 1)' });
    },

    next() {
      if (this.s.finished) return this.s.close();
      this.s.markStep('done');
      if (this.last) return this.s.finish();
      this.s.index += 1;
    },
    later() {
      // Tour (Neu erkunden, Begruessung): nichts schreiben, der Schritt bleibt
      // offen. Am letzten Schritt endet die Tour ohne Abschlusskarte, wie beim
      // Ueberspringen.
      if (this.s.mode === 'explore' || this.s.mode === 'welcome') {
        if (this.last) return this.s.skip();
        this.s.index += 1;
        return;
      }
      this.s.markStep('later');
      if (this.last) return this.s.finish();
      this.s.index += 1;
    },
    // Vorstellung auf spaeter legen: die Leiste geht zu, der gespeicherte Lauf bleibt
    // unveraendert (close() wuerde ihn loeschen). Beim naechsten Neuladen startet die Tour.
    // Beim Angebot der Neuerungen: gemerkt und zu. Es kommt erst wieder, wenn mehr ungesehen ist.
    nextTime() {
      if (this.step?.newsIntro) {
        this.s.dismissNews();
        this.s.close();
        return;
      }
      this.s.postpone();
    },
    back() { if (this.s.index > 0) this.s.index -= 1; },
    again() { this.lost = false; this.show(); },
    // Fehlt das Ziel eines Neuerungs-Schritts, sieht die Tour jede Sekunde nach
    // und zeigt den Schritt neu, sobald es da ist. Schrittwechsel beendet das.
    watchTarget(step) {
      const timer = setInterval(() => {
        if (step !== this.step) return clearInterval(timer);
        const el = resolveTarget(step.target, this.actions?.scope);
        if (el && window.obSpotlight.visibleRect(el)) { clearInterval(timer); this.show(); }
      }, 1000);
      this.cleanup.push(() => clearInterval(timer));
    },
    checklist() {
      const mode = this.s.mode === 'setup' || this.s.mode === 'change' || this.s.finished?.mode === 'setup' ? 'setup' : 'explore';
      this.s.checklistMode = this.s.isAdmin ? mode : 'explore';
      if (this.s.finished) this.s.close();
      this.setCollapsed(true);
      void openPlace({ panel: 'settings-panel', page: 'checklist' });
    },
    hideAll() {
      this.detach();
      this.spot.hide();
      void window.obActions.next(this.actions, []);
      this.actions = null;
      this.collapsed = false;
      this.left = false;
      this.sheet.set({ y: 0 });
    },

    // --- Blatt am Handy: Ziehen mit 1:1-Verfolgung, Gummiband an beiden
    // Enden, beim Loslassen entscheidet der projizierte Endpunkt.
    collapsedY() { return Math.max(0, this.$refs.bar.offsetHeight - PEEK_PX); },
    setCollapsed(on, velocity = 0) {
      this.collapsed = on;
      if (!isPhone()) return;
      this.sheet.to({ y: on ? this.collapsedY() : 0 }, { velocity: { y: velocity } });
    },
    toggleCollapsed() { if (!this.drag?.moved) this.setCollapsed(!this.collapsed); },
    dragStart(event) {
      if (!isPhone() || event.button > 0) return;
      this.sheet.stop();
      const y = this.sheet.values?.y || 0;
      this.drag = { startY: event.clientY, base: y, y, moved: false, history: [{ v: event.clientY, t: event.timeStamp }] };
      event.currentTarget.setPointerCapture?.(event.pointerId);
    },
    dragMove(event) {
      const d = this.drag;
      if (!d) return;
      const dy = event.clientY - d.startY;
      if (!d.moved && Math.abs(dy) < SLOP_PX) return;
      d.moved = true;
      const max = this.collapsedY();
      const height = this.$refs.bar.offsetHeight || 400;
      let y = d.base + dy;
      if (y < 0) y = window.obMotion.rubberband(y, height);
      else if (y > max) y = max + window.obMotion.rubberband(y - max, height);
      d.y = y;
      d.history = [...d.history, { v: event.clientY, t: event.timeStamp }].slice(-HISTORY);
      this.sheet.set({ y });
    },
    dragEnd() {
      const d = this.drag;
      if (!d) return;
      setTimeout(() => { this.drag = null; }, 0);
      if (!d.moved) return;
      const velocity = window.obMotion.releaseVelocity(d.history);
      const landing = d.y + window.obMotion.project(velocity);
      this.setCollapsed(landing > this.collapsedY() / 2, velocity);
    },
  });

  document.addEventListener('alpine:init', () => {
    window.Alpine.store('onboarding', store);
    window.Alpine.data('obBar', obBar);
    ready = window.Alpine.store('onboarding').load();
    // Groessenwechsel mitten im Lauf. Einmal beim Start registriert, nicht pro Schritt.
    window.matchMedia?.(PHONE)?.addEventListener('change', (event) => window.Alpine.store('onboarding').resize(event.matches ? 'phone' : 'desktop'));
  });

  // Marker am Einstellungs-Tab, solange es ungesehene Neuerungen gibt. Das
  // Element steht im Template, hier schaltet nur seine Sichtbarkeit.
  document.addEventListener('alpine:initialized', () => {
    const marker = document.querySelector('#tab-settings .ob-marker--tab');
    if (!marker) return;
    window.Alpine.effect(() => { marker.hidden = !window.Alpine.store('onboarding').unseenCount; });
  });

  window.obOnboarding = { openPlace, waitFor, resolveTarget, dotOffset };
})();
