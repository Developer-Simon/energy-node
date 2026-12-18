// Zoom, Pan und Einpassen der Geraetekarte. Kein Alpine, kein DOM-Bau: die
// Karte reicht die Cytoscape-Instanz (getCy), den Reduced-Motion-Schalter und
// zwei Rueckrufe hinein. Die Rechenfunktionen oben sind einzeln testbar,
// create() bindet Gesten, Feder und Groessenaenderungen.
(() => {
  const FIT_PADDING = 24;        // px Rand beim Einpassen
  const RESPONSE = 0.4;          // s, Feder ohne Ueberschwingen (Daempfung 1.0)
  const THRESHOLD = 0.02;        // 2 % Abweichung von Zoom oder Pan
  const HINT_MS = 1500;          // Anzeigedauer des Hinweises, der Aufrufer setzt den Timer
  const SWIPE_MIN = 24;          // px, ab hier gilt ein Wisch als Wisch
  const SWIPE_RATIO = 2.5;       // fast waagerecht: |dx| > 2,5 * |dy|
  const MIN_ZOOM = 0.1;
  const MAX_ZOOM = 3;
  const MAX_STEP = 1 / 120;      // s, groesster Teilschritt der Feder
  const OMEGA = (2 * Math.PI) / RESPONSE;

  // Mausrad-Hinweis zeigt sich einmal pro Seitenaufruf, nicht pro Karte.
  let wheelHintShown = false;

  const clampZoom = zoom => Math.max(MIN_ZOOM, Math.min(MAX_ZOOM, zoom));
  const coarsePointer = () => Boolean(window.matchMedia && window.matchMedia('(pointer: coarse)').matches);
  const midOf = (a, b) => ({x: (a.x + b.x) / 2, y: (a.y + b.y) / 2});

  // Zoom und Pan, die alles Sichtbare mit 24 px Rand einpassen. null, wenn es
  // nichts zu zeigen gibt oder die Karte keine Groesse hat.
  const fitTarget = ({bb, width, height}) => {
    if (!bb || !bb.w || !bb.h || !width || !height) return null;
    const zoom = clampZoom(Math.min((width - 2 * FIT_PADDING) / bb.w, (height - 2 * FIT_PADDING) / bb.h));
    return {zoom, pan: {x: (width - zoom * (bb.x1 + bb.x2)) / 2, y: (height - zoom * (bb.y1 + bb.y2)) / 2}};
  };

  // Groesste Abweichung vom Einpass-Ziel, Zoom relativ, Pan in Anteilen der kleineren Seite.
  const deviation = ({zoom, pan}, target, {width, height}) => {
    const zoomOff = Math.abs(zoom / target.zoom - 1);
    const panOff = Math.hypot(pan.x - target.pan.x, pan.y - target.pan.y) / Math.max(1, Math.min(width, height));
    return Math.max(zoomOff, panOff);
  };

  // Ein Kanal der kritisch gedaempften Feder, semi-implizit in Teilschritten.
  const springStep = (channel, target, omega, dt) => {
    let left = dt;
    while (left > 0) {
      const h = Math.min(left, MAX_STEP);
      channel.v += (-omega * omega * (channel.p - target) - 2 * omega * channel.v) * h;
      channel.p += channel.v * h;
      left -= h;
    }
  };

  // Fast waagerecht und mindestens 24 px weit.
  const isHorizontalSwipe = (dx, dy) => Math.abs(dx) > SWIPE_MIN && Math.abs(dx) > SWIPE_RATIO * Math.abs(dy);

  const create = ({container, getCy, reducedMotion, onFitShown, onHint}) => {
    let destroyed = false;
    let attachedCy = null;
    let bbCache = null;
    let spring = null;     // {frame} solange die Feder laeuft
    let pinch = null;
    let swipe = null;
    let fitShown = false;
    const offs = [];

    const cy = () => (destroyed ? null : getCy());

    const boundingBox = c => {
      if (!bbCache) bbCache = c.elements(':visible').boundingBox();
      return bbCache;
    };
    const targetOf = c => fitTarget({bb: boundingBox(c), width: c.width(), height: c.height()});

    const setFitShown = value => {
      if (value === fitShown) return;
      fitShown = value;
      onFitShown(value);
    };

    const updatePill = () => {
      const c = cy();
      if (!c || spring) return;
      const target = targetOf(c);
      if (!target) return;
      setFitShown(deviation({zoom: c.zoom(), pan: c.pan()}, target, {width: c.width(), height: c.height()}) > THRESHOLD);
    };

    // Die Feder bricht ab, ohne Ueberschwingen bleibt die Ansicht stehen.
    const cancel = () => {
      if (!spring) return;
      cancelAnimationFrame(spring.frame);
      spring = null;
      updatePill();
    };

    // Einpassen als Feder ohne Ueberschwingen, vom aktuellen Wert aus. Drei
    // unabhaengige Kanaele: Mittelpunkt x/y in Kartenkoordinaten und der
    // Zoom logarithmisch, damit Rein- und Rauszoomen gleich schnell wirken.
    const fitAnimated = () => {
      const c = cy();
      if (!c) return;
      const target = targetOf(c);
      if (!target) return;
      cancel();
      setFitShown(false);
      if (reducedMotion()) { c.viewport(target); return; }
      const width = c.width();
      const height = c.height();
      const centerOf = ({zoom, pan}) => ({x: (width / 2 - pan.x) / zoom, y: (height / 2 - pan.y) / zoom});
      const from = centerOf({zoom: c.zoom(), pan: c.pan()});
      const to = centerOf(target);
      const channels = [{p: from.x, v: 0}, {p: from.y, v: 0}, {p: Math.log(c.zoom()), v: 0}];
      const goal = [to.x, to.y, Math.log(target.zoom)];
      const eps = [0.25 / target.zoom, 0.25 / target.zoom, 0.001];
      let last = null;
      const apply = () => {
        const zoom = Math.exp(channels[2].p);
        c.viewport({zoom, pan: {x: width / 2 - channels[0].p * zoom, y: height / 2 - channels[1].p * zoom}});
      };
      const step = now => {
        if (!spring) return;
        const dt = last === null ? 1 / 60 : Math.min(0.064, (now - last) / 1000);
        last = now;
        channels.forEach((channel, i) => springStep(channel, goal[i], OMEGA, dt));
        const settled = channels.every((channel, i) => Math.abs(channel.p - goal[i]) < eps[i] && Math.abs(channel.v) < eps[i] * 10);
        if (settled) {
          spring = null;
          c.viewport(target);
          updatePill();
          return;
        }
        apply();
        spring.frame = requestAnimationFrame(step);
      };
      spring = {frame: requestAnimationFrame(step)};
    };

    // --- Gesten am Container -------------------------------------------------
    const on = (target, name, fn, options) => {
      target.addEventListener(name, fn, options);
      offs.push(() => target.removeEventListener(name, fn, options));
    };

    const onWheel = event => {
      const c = cy();
      if (!c) return;
      if (!(event.ctrlKey || event.metaKey)) {
        // Normales Mausrad scrollt die Seite. Einmal sagen, wie Zoomen geht.
        if (!wheelHintShown && Math.abs(event.deltaY) > Math.abs(event.deltaX)) {
          wheelHintShown = true;
          onHint('wheel');
        }
        return;
      }
      // Strg/Cmd + Rad (und Trackpad-Pinch, das Chrome so meldet) zoomt um den Zeiger.
      event.preventDefault();
      cancel();
      const unit = event.deltaMode === 1 ? 0.05 : 0.002;
      const box = container.getBoundingClientRect();
      const level = clampZoom(c.zoom() * Math.exp(-event.deltaY * unit));
      c.zoom({level, renderedPosition: {x: event.clientX - box.left, y: event.clientY - box.top}});
    };

    const touchPoint = touch => {
      const box = container.getBoundingClientRect();
      return {x: touch.clientX - box.left, y: touch.clientY - box.top};
    };

    const onTouchStart = event => {
      cancel();
      const c = cy();
      if (!c) return;
      if (event.touches.length === 2) {
        const a = touchPoint(event.touches[0]);
        const b = touchPoint(event.touches[1]);
        const mid = midOf(a, b);
        const zoom = c.zoom();
        const pan = c.pan();
        // Der Kartenpunkt unter der Fingermitte bleibt unter der Fingermitte.
        pinch = {dist: Math.hypot(a.x - b.x, a.y - b.y) || 1, zoom, model: {x: (mid.x - pan.x) / zoom, y: (mid.y - pan.y) / zoom}};
        swipe = null;
      } else if (event.touches.length === 1) {
        pinch = null;
        swipe = {start: touchPoint(event.touches[0]), hinted: false};
      }
    };

    const onTouchMove = event => {
      const c = cy();
      if (!c) return;
      if (pinch && event.touches.length === 2) {
        event.preventDefault();
        const a = touchPoint(event.touches[0]);
        const b = touchPoint(event.touches[1]);
        const mid = midOf(a, b);
        const zoom = clampZoom(pinch.zoom * Math.hypot(a.x - b.x, a.y - b.y) / pinch.dist);
        c.viewport({zoom, pan: {x: mid.x - pinch.model.x * zoom, y: mid.y - pinch.model.y * zoom}});
        return;
      }
      // Ein Finger gehoert der Seite. Waagerecht wischen zeigt den Hinweis.
      if (swipe && !swipe.hinted && event.touches.length === 1) {
        const now = touchPoint(event.touches[0]);
        if (isHorizontalSwipe(now.x - swipe.start.x, now.y - swipe.start.y)) {
          swipe.hinted = true;
          onHint('two_fingers');
        }
      }
    };

    const onTouchEnd = event => {
      if (event.touches.length < 2) pinch = null;
      if (!event.touches.length) swipe = null;
    };

    on(container, 'pointerdown', () => cancel());
    on(container, 'wheel', onWheel, {passive: false});
    on(container, 'touchstart', onTouchStart, {passive: true});
    on(container, 'touchmove', onTouchMove, {passive: false});
    on(container, 'touchend', onTouchEnd, {passive: true});
    on(container, 'touchcancel', onTouchEnd, {passive: true});

    // Neue Groesse: war die Karte eingepasst, bleibt sie eingepasst. Gemessen
    // wird vor cy.resize(), solange Cytoscape noch die alte Groesse kennt.
    const ro = typeof ResizeObserver === 'function' ? new ResizeObserver(() => {
      const c = cy();
      if (!c) return;
      const before = targetOf(c);
      const wasFitted = Boolean(before) && !spring
        && deviation({zoom: c.zoom(), pan: c.pan()}, before, {width: c.width(), height: c.height()}) < THRESHOLD;
      c.resize();
      bbCache = null;
      const next = targetOf(c);
      if (wasFitted && next) c.viewport(next);
      updatePill();
    }) : null;
    if (ro) ro.observe(container);

    // Bindet eine Cytoscape-Instanz: Zoom- und Pan-Grenzen, Pill und Doppeltipp.
    const attach = c => {
      // Eine laufende Feder gehoert zur alten Instanz und stoppt vor dem Neubinden.
      cancel();
      // Mehrfach-Aufruf sicher: alte Bindungen abbauen, bevor neu gebunden wird.
      if (attachedCy) {
        attachedCy.off('viewport', updatePill);
        attachedCy.off('dbltap', fitAnimated);
      }
      attachedCy = c;
      bbCache = null;
      c.minZoom(MIN_ZOOM);
      c.maxZoom(MAX_ZOOM);
      // Maus: Ziehen verschiebt. Touch: ein Finger gehoert der Seite.
      c.userPanningEnabled(!coarsePointer());
      c.userZoomingEnabled(false);
      const target = targetOf(c);
      if (target) c.viewport(target);
      c.on('viewport', updatePill);
      c.on('dbltap', fitAnimated);
      updatePill();
    };

    const destroy = () => {
      if (destroyed) return;
      if (spring) { cancelAnimationFrame(spring.frame); spring = null; }
      destroyed = true;
      if (attachedCy) {
        attachedCy.off('viewport', updatePill);
        attachedCy.off('dbltap', fitAnimated);
      }
      offs.forEach(off => off());
      if (ro) ro.disconnect();
    };

    return {attach, fitAnimated, cancel, destroy};
  };

  window.DeviceMapViewport = {
    FIT_PADDING, RESPONSE, THRESHOLD, HINT_MS, SWIPE_MIN, SWIPE_RATIO, MIN_ZOOM, MAX_ZOOM,
    fitTarget, deviation, springStep, isHorizontalSwipe, create,
  };
})();
