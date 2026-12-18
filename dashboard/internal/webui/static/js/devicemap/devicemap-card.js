// Geraetekarte auf der Uebersicht. Alpine-Komponente deviceMapCard: sie
// liest ihre Optionen aus den data-map-*-Attributen ihres <section>, baut
// den gemeinsamen Renderer (devicemap-live.js) und legt Zoom, Pan und das
// Einpassen (devicemap-viewport.js) darueber. Jede Karte hat eigene Optionen
// und eigenen Zustand, die Konfiguration entsteht pro Instanz.
(() => {
  const t = (key, params) => (window.I18n ? window.I18n.t(key, params) : key);
  const HINT_MS = 1500;          // Anzeigedauer des Hinweises
  const DIMMED_OPACITY = 0.25;   // Abgedunkelte Knoten neben dem Fokus

  // "on" ist an, alles andere aus. Fehlt ein Attribut, bleibt die Ebene aus.
  const optionsOf = c => {
    const data = (c.$el && c.$el.dataset) || {};
    const on = value => value === 'on';
    return {
      layers: {wiring: on(data.mapWiring), energy: on(data.mapEnergy), balance: on(data.mapBalance), data: on(data.mapData)},
      roleEdges: on(data.mapRoleEdges),
      automationLinks: on(data.mapAutomationLinks),
      edgeStyle: data.mapEdgeStyle || '',
      width: data.mapWidth || '',
      tap: data.mapTap || 'none',
    };
  };

  // Antippbar: im Hervorheben jeder Knoten, im Modal nur echte Geraete. Keine
  // Gruppen, keine Bilanz, keine Unter-Geraete und keine Regel- oder Stub-Knoten.
  const tappable = (c, id) => {
    const {tap} = optionsOf(c);
    if (tap === 'highlight') return true;
    if (tap !== 'modal') return false;
    const isBalance = id === c.balanceId() || id === window.DeviceMapDataflow.BALANCE_ID;
    return !isBalance
      && !window.DeviceMapModel.isGroupId(id)
      && !window.DeviceMapSubDevices.isSubId(id)
      && c.devices.some(device => device.id === id);
  };

  const onNodeTap = (c, id) => {
    const {tap} = optionsOf(c);
    if (tap === 'highlight') { c.setFocus(c.focusId === id ? null : id); return; }
    if (tap !== 'modal' || !tappable(c, id)) return;
    const panel = document.getElementById('overview-panel');
    const scope = panel && window.Alpine.$data(panel);
    if (scope && typeof scope.selectDevice === 'function') scope.selectDevice(id);
  };

  // Druck-Rueckmeldung und Handzeiger nur bei antippbaren Knoten.
  const bindPointer = (c, cy) => {
    cy.on('tapstart', 'node', event => {
      if (tappable(c, event.target.id())) event.target.addClass('devicemap-pressed');
    });
    cy.on('tapend tapdragout', 'node', event => event.target.removeClass('devicemap-pressed'));
    cy.on('mouseover', 'node', event => { if (tappable(c, event.target.id())) cy.container().style.cursor = 'pointer'; });
    cy.on('mouseout', 'node', () => { cy.container().style.cursor = ''; });
  };

  const wheelKey = () => (/Mac|iPhone|iPad/.test((window.navigator && window.navigator.platform) || '') ? 'device_map.hint.wheel_mac' : 'device_map.hint.wheel');

  const method = fn => ({value: fn, writable: true, enumerable: true, configurable: true});

  const deviceMapCard = () => {
    // Pro Karte: Viewport-Controller, Sichtbarkeitsbeobachter, Hinweis-Timer.
    let viewport = null;
    let io = null;
    let hintTimer = null;

    const core = window.DeviceMapLive.create({
      layers: c => optionsOf(c).layers,
      roleEdges: c => optionsOf(c).roleEdges,
      automationLinks: c => optionsOf(c).automationLinks,
      edgeStyle: c => optionsOf(c).edgeStyle,
      widthByPower: c => optionsOf(c).width,
      isActive: c => {
        const panel = document.getElementById('overview-panel');
        return Boolean(panel && panel.classList.contains('active')) && document.visibilityState === 'visible' && c.inView;
      },
      onNodeTap,
      extraStyle: (c, theme) => [
        {selector: 'node.devicemap-pressed', style: {'outline-width': 2, 'outline-color': theme.accent, 'outline-opacity': 0.6}},
        {selector: '.devicemap-dimmed', style: {opacity: DIMMED_OPACITY}},
      ],
      onRendered: (c, cy) => {
        if (viewport) viewport.attach(cy);
        bindPointer(c, cy);
      },
    });
    const coreDestroy = core.destroy;

    const card = {
      fitShown: false,
      hintShown: false,
      hintText: '',
      inView: true,

      async start() {
        viewport = window.DeviceMapViewport.create({
          container: this.$refs.canvas,
          getCy: () => this.cy(),
          reducedMotion: () => this.reducedMotion(),
          onFitShown: value => { this.fitShown = value; },
          onHint: kind => this.showHint(kind),
        });
        // Flussanimation nur, solange die Karte im Bild ist.
        io = new IntersectionObserver(entries => {
          this.inView = entries.some(entry => entry.isIntersecting);
          if (this.inView) this.flowAnimator().start();
        });
        io.observe(this.$el);
        await this.load();
      },

      fit() {
        if (viewport) viewport.fitAnimated();
      },

      showHint(kind) {
        this.hintText = kind === 'two_fingers' ? t('device_map.hint.two_fingers') : t(wheelKey());
        this.hintShown = true;
        clearTimeout(hintTimer);
        hintTimer = setTimeout(() => { this.hintShown = false; }, HINT_MS);
      },

      destroy() {
        if (io) { io.disconnect(); io = null; }
        clearTimeout(hintTimer);
        if (viewport) { viewport.destroy(); viewport = null; }
        coreDestroy.call(this);
      },
    };

    return Object.defineProperties({}, {
      ...Object.getOwnPropertyDescriptors(core),
      ...Object.getOwnPropertyDescriptors(card),
    });
  };

  const register = () => {
    if (window.Alpine) window.Alpine.data('deviceMapCard', deviceMapCard);
  };
  if (window.Alpine) register(); else document.addEventListener('alpine:init', register, {once: true});
})();
