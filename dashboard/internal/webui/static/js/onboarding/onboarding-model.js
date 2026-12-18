// Entscheidungskern der Ersteinrichtung, Neu erkunden und Begruessung. Reine
// Funktionen ohne DOM. Die Leiste (onboarding.js) holt Fortschritt, Rechte und
// Dienste und reicht sie herein. ctx = {role, can: Set, device, installed,
// t?}: can ist die Menge der Rechte der Sitzung, device 'phone' oder
// 'desktop', installed die Dienste, t der Uebersetzer (key, params). Alle
// Eyebrow-Texte kommen aus t, die Datei selbst enthaelt keine Texte.
(() => {
  const PHONE_MAX = 759;
  const ORDER = ['setup', 'explore', 'welcome'];

  // Ab wie vielen Pixeln Breite das Handy-Layout gilt.
  function deviceOf(width) {
    return width <= PHONE_MAX ? 'phone' : 'desktop';
  }

  // Minor einer Version: major.minor, aus 0.12.0 wird 0.12, aus v0.12.0 ebenfalls 0.12.
  function minorOf(version) {
    return String(version || '').replace(/^v/, '').split('.').slice(0, 2).join('.');
  }

  // Gilt der Schritt fuer das Geraet? Ohne device-Feld oder mit 'any' immer.
  function deviceFits(step, device) {
    return !step.device || step.device === 'any' || step.device === device;
  }

  // Rechte und Dienste, ohne Geraet.
  function rightsFit(step, ctx) {
    const need = !step.need || ctx.can.has(step.need);
    const service = !step.needs || ctx.installed.includes(step.needs);
    return need && service;
  }

  function stepAllowed(step, ctx) {
    return deviceFits(step, ctx.device) && rightsFit(step, ctx);
  }

  // Eyebrow-Texte nur aus dem Katalog ueber ctx.t.
  function text(ctx, key, params) {
    return ctx.t(key, params);
  }

  // Schritte eines Highlights, die fuer die Sitzung gelten. tour: false oder
  // fehlende Schritte heissen: nur Text, keine Tour.
  function tourSteps(item, ctx) {
    if (item.tour === false || !item.steps) return [];
    return item.steps.filter((s) => stepAllowed(s, ctx));
  }

  // Id der Vorstellung vor der Einrichtung. Sie steht in seen, wenn sie
  // verlassen wurde, und hat kein Ziel.
  const INTRO_ID = 'setup-intro';
  function introStep(ctx) {
    return {
      id: INTRO_ID, intro: true, panel: null, target: null,
      title: 'onboarding.setup.intro.title',
      text: 'onboarding.setup.intro.text',
      eyebrow: text(ctx, 'onboarding.eyebrow.setup_intro', {}),
      dot: 0, dots: 0,
    };
  }

  // from-Marke des Angebots auf der Startseite: wie ohne from gilt die Tour der
  // ungesehenen Neuerungen der aktuellen Version, mit vorgeschalteter Vorstellung.
  const NEWS_FROM = '@news';
  const EXPLORE_INTRO_ID = 'explore-intro';
  function exploreIntroStep(ctx, version) {
    return {
      id: EXPLORE_INTRO_ID, intro: true, newsIntro: true, panel: null, target: null,
      title: 'onboarding.explore.intro.title',
      text: 'onboarding.explore.intro.text',
      eyebrow: text(ctx, 'onboarding.eyebrow.explore_intro', { version }),
      dot: 0, dots: 0,
    };
  }

  // Baut die Schrittliste eines Laufs. from = Id, ab der es losgeht. all = true
  // (Wiederholen aus der Checkliste): jeder erlaubte Schritt, auch erledigte und
  // gesehene.
  function buildSteps({ mode, from = null, all = false, setup = [], explore = [], welcome = [], areas = [], seen = {}, status = {}, ctx }) {
    if (mode === 'setup') {
      if (ctx.role !== 'admin') return [];
      const stateOf = (id) => status[id] || 'open';
      // Schritte ohne bekannten Bereich entfallen, sonst fehlt das Eyebrow.
      const eligible = setup.filter((s) => stepAllowed(s, ctx) && areas.some((a) => a.id === s.area));
      const open = eligible.filter((s) => all || !['done', 'installer'].includes(stateOf(s.id)) || s.id === from);
      const start = from ? Math.max(0, open.findIndex((s) => s.id === from)) : 0;
      const steps = open.slice(start).map((s) => {
        const inArea = open.filter((o) => o.area === s.area);
        const areaIndex = areas.findIndex((a) => a.id === s.area);
        const label = areas[areaIndex].label;
        const eyebrow = text(ctx, 'onboarding.eyebrow.setup',
          { n: areaIndex + 1, total: areas.length, area: label });
        return { ...s, eyebrow, dot: inArea.indexOf(s), dots: inArea.length };
      });
      // Vorstellung vor dem ersten Schritt, nur beim ganzen Lauf und solange sie
      // nicht gesehen ist. Ohne Ziel: die Leiste zeigt nur den Text.
      if (!from && !seen[INTRO_ID] && steps.length) {
        return [introStep(ctx), ...steps];
      }
      return steps;
    }
    if (mode === 'change') {
      const step = setup.find((s) => s.id === from && stepAllowed(s, ctx));
      if (!step) return [];
      const eyebrow = text(ctx, 'onboarding.eyebrow.change', {});
      return [{ ...step, eyebrow, dot: 0, dots: 1 }];
    }
    if (mode === 'explore') {
      // Das Angebot der Startseite ist die Tour ohne from: die ungesehenen der aktuellen Version.
      const news = from === NEWS_FROM;
      if (news) { from = null; all = false; }
      // Ohne from: die ungesehenen der aktuellen Version, mit all alle. Mit from
      // (aus der Checkliste): genau dieses Highlight, auch aus aelteren Versionen.
      // from und all zusammen (Tour nachholen): jede Tour des Release von from.
      const version = from
        ? explore.find((v) => v.items.some((item) => item.id === from))
        : explore.find((v) => v.current);
      if (!version) return [];
      // Eine veraltete Tour laeuft nie, auch nicht aus der Checkliste.
      const items = version.items.filter((item) => !item.stale && (from && !all ? item.id === from : all || !seen[item.id]) && tourSteps(item, ctx).length);
      // Ohne v, und aus 0.12.0 wird 0.12 (Karten je Release, siehe onboarding.js).
      const short = version.version.replace(/^v/, '').replace(/^(\d+\.\d+)\.0$/, '$1');
      const flat = items.flatMap((item) => tourSteps(item, ctx)
        // Der Schritt zeigt seinen eigenen Titel und Text, nur ohne eigenen faellt er auf das Highlight zurueck.
        .map((s) => ({ ...s, id: item.id, title: s.title || item.title, check: 'leave',
          // Gilt die Bedingung des Schritts nicht, steht der Hinweis in der Statuszeile (hiddenNote), nicht im Text.
          text: s.text || item.text,
          hiddenNote: s.unmet ? text(ctx, `onboarding.unmet.${s.when}`, {}) : (s.unavailable || '') })));
      const steps = flat.map((s, i) => ({
        ...s,
        eyebrow: text(ctx, 'onboarding.eyebrow.explore', { version: short, i: i + 1, total: flat.length }),
        dot: i,
        dots: flat.length,
      }));
      // Angebot mit Neuerungen: die Vorstellung kommt davor, ohne Neuerungen gibt es nichts zu zeigen.
      return news && steps.length ? [exploreIntroStep(ctx, short), ...steps] : steps;
    }
    if (mode === 'welcome') {
      const steps = welcome.filter((s) => stepAllowed(s, ctx));
      return steps.map((s, i) => ({
        ...s,
        check: 'leave',
        eyebrow: text(ctx, 'onboarding.eyebrow.welcome', { i: i + 1, total: steps.length }),
        dot: i,
        dots: steps.length,
      }));
    }
    return [];
  }

  // Text eines Schritts beim Zeigen. Hat der Ort einen emptyText und trifft
  // emptyWhen zu (der Bereich ist leer), gilt der Leertext, sonst der Text.
  function pickText(step, empty) {
    return empty && step.emptyText ? step.emptyText : step.text;
  }

  // Wie viele aktuelle Highlights noch ungesehen sind und eine Tour fuer das Geraet haben.
  // Veraltete Touren zaehlen nicht.
  function unseenCount(explore, seen, ctx) {
    return explore.filter((v) => v.current)
      .flatMap((v) => v.items)
      .filter((item) => !item.stale && !seen[item.id] && tourSteps(item, ctx).length).length;
  }

  // Zustand eines Highlights fuer die Liste "Neu erkunden".
  function exploreState(item, seen, ctx) {
    const steps = item.tour === false ? [] : (item.steps || []);
    // Ohne Tour: gelesen oder nicht, mehr gibt es nicht zu zeigen.
    if (!steps.length) return seen[item.id] ? 'seen' : 'text';
    const allowedByRights = steps.filter((s) => rightsFit(s, ctx));
    if (!allowedByRights.length) return 'text';
    if (!allowedByRights.some((s) => deviceFits(s, ctx.device))) return 'other-device';
    // Veraltet gewinnt ueber gesehen: die Tour passt nicht mehr zur Oberflaeche.
    if (item.stale) return 'stale';
    return seen[item.id] ? 'seen' : 'new';
  }

  // Nach einem Groessenwechsel: erster Schritt ab index, der fuer device gilt, sonst -1.
  function nextAfterResize(steps, index, device) {
    for (let i = Math.max(0, index); i < steps.length; i += 1) {
      if (deviceFits(steps[i], device)) return i;
    }
    return -1;
  }

  // Warteschlange nach einem beendeten Lauf. welcome verdraengt explore.
  function queueAfter(queue, finishedMode) {
    const left = new Set(queue.filter((m) => m !== finishedMode && ORDER.includes(m)));
    if (left.has('welcome')) left.delete('explore');
    return ORDER.filter((m) => left.has(m));
  }

  window.obModel = {
    deviceOf,
    stepAllowed,
    buildSteps,
    unseenCount,
    exploreState,
    pickText,
    minorOf,
    nextAfterResize,
    queueAfter,
    NEWS_FROM,
  };
})();
