// Modell des Dialogs zur Geraeteauswahl aus Home Assistant. Reine Funktionen
// ohne DOM und ohne fetch: der Dialog liest den Katalog aus der API, haelt den
// Arbeitsstand in work und schickt den Request selbst ab.
//
// work ist { [key]: { on: boolean, off: string[] } }. off listet die
// abgewaehlten Entitaeten (Registry-IDs) und gilt nur, wenn on wahr ist.
// Die Funktionen, die work aendern (toggleDevice, toggleEntity, bulk), veraendern
// das Objekt und geben es zurueck.
(() => {
  // Suche ohne Gross/Klein und ohne Umlaut-Unterschied: ä und ö und ü werden
  // zu a, o, u, ß zu ss.
  const fold = (text) => String(text ?? '')
    .toLowerCase()
    .normalize('NFD')
    .replace(/[\u0300-\u036f]/g, '')
    .replace(/ß/g, 'ss');

  const entityIds = (device) => device.entities.map(e => e.id);

  // Entitaeten, die gespeichert nicht uebernommen sind.
  const savedOff = (device) => (device.state === 'taken' ? device.entities.filter(e => !e.taken).map(e => e.id) : []);

  // Ersteinrichtung und neue Geräte starten mit den Vorschlägen.
  const isFresh = (catalog, device) => !catalog.initialized || device.state === 'new';

  const sameSet = (a, b) => [...a].sort().join('\n') === [...b].sort().join('\n');

  function initialWork(catalog) {
    const work = {};
    for (const device of catalog.devices) {
      let on;
      let off = [];
      if (isFresh(catalog, device)) {
        on = !!device.suggested;
      } else {
        on = device.state === 'taken';
        off = on ? savedOff(device) : [];
      }
      if (on && device.entities.length > 0 && off.length >= device.entities.length) {
        on = false;
        off = [];
      }
      work[device.key] = { on, off };
    }
    return work;
  }

  function startFilter(catalog) {
    if (!catalog.initialized) return 'suggested';
    if (catalog.devices.some(d => !d.group && d.state === 'new')) return 'new';
    if (catalog.devices.some(d => !d.group && d.state === 'taken')) return 'taken';
    return 'suggested';
  }

  // Zaehlung nach gespeichertem Stand, ohne Gruppen.
  function counts(catalog) {
    const c = { new: 0, suggested: 0, taken: 0, ignored: 0, all: 0 };
    for (const d of catalog.devices) {
      if (d.group) continue;
      c.all++;
      if (d.suggested) c.suggested++;
      if (d.state === 'new') c.new++;
      if (d.state === 'taken') c.taken++;
      if (d.state === 'ignored') c.ignored++;
    }
    return c;
  }

  const matchesFilter = (device, filter) => {
    switch (filter) {
      case 'suggested': return !!device.suggested;
      case 'new': return device.state === 'new';
      case 'taken': return device.state === 'taken';
      case 'ignored': return device.state === 'ignored';
      case 'previous': return !!device.previous;
      default: return true;
    }
  };

  const matchesQuery = (device, query) => {
    if (!query) return true;
    const fields = [device.name, device.area, device.integration, ...device.entities.map(e => e.name)];
    return fields.some(field => fold(field).includes(query));
  };

  // Filter nach gespeichertem Stand, damit Zeilen beim Abwaehlen nicht verschwinden.
  function filterDevices(catalog, filter, query) {
    const q = fold(String(query ?? '').trim());
    return catalog.devices.filter(d => matchesFilter(d, filter) && matchesQuery(d, q));
  }

  // Abschnitte nach Bereich in Katalogreihenfolge. Geräte ohne Gerät bilden einen eigenen Abschnitt.
  // title ist null, wenn kein Bereich oder kein Gerät vorliegt. Der Dialog übersetzt dann selbst.
  function sections(devices) {
    const by = new Map();
    for (const device of devices) {
      const key = device.group ? '~group' : (device.area || '~none');
      if (!by.has(key)) {
        const area = device.group ? null : (device.area || null);
        by.set(key, { title: device.group ? null : area, area, group: !!device.group, devices: [] });
      }
      by.get(key).devices.push(device);
    }
    return [...by.values()];
  }

  function toggleDevice(work, device, on) {
    const entry = work[device.key] || (work[device.key] = { on: false, off: [] });
    entry.on = !!on;
    entry.off = [];
    return work;
  }

  // Die letzte abgewaehlte Entitaet schaltet das Geraet aus. Eine Entitaet
  // eines ausgeschalteten Geraets einzuschalten laesst nur diese an.
  function toggleEntity(work, device, id, on) {
    const entry = work[device.key] || (work[device.key] = { on: false, off: [] });
    const ids = entityIds(device);
    if (on) {
      if (!entry.on) {
        entry.on = true;
        entry.off = ids.filter(x => x !== id);
      } else {
        entry.off = entry.off.filter(x => x !== id);
      }
      return work;
    }
    if (!entry.on) return work;
    if (!entry.off.includes(id)) entry.off = [...entry.off, id];
    if (ids.length > 0 && entry.off.length >= ids.length) {
      entry.on = false;
      entry.off = [];
    }
    return work;
  }

  function bulk(work, devices, on) {
    for (const device of devices) toggleDevice(work, device, on);
    return work;
  }

  function tri(work, device) {
    const entry = work[device.key];
    if (!entry || !entry.on) return 'off';
    const n = device.entities.length;
    if (n > 0 && entry.off.length >= n) return 'off';
    return entry.off.length > 0 ? 'mixed' : 'on';
  }

  // Nur echte Unterschiede zum gespeicherten Stand. Neue Geräte zählen als nicht übernommen.
  function changes(catalog, work) {
    const out = [];
    for (const device of catalog.devices) {
      const entry = work[device.key];
      if (!entry) continue;
      const wasTaken = device.state === 'taken';
      const from = wasTaken ? 'taken' : 'ignored';
      const to = entry.on ? 'taken' : 'ignored';
      const nowOff = entry.on ? entry.off : [];
      const offChanged = to === 'taken' && !sameSet(nowOff, wasTaken ? savedOff(device) : []);
      if (from === to && !offChanged) continue;
      const removed = wasTaken
        ? device.entities.filter(e => e.taken && (to === 'ignored' || nowOff.includes(e.id)))
        : [];
      out.push({
        key: device.key,
        name: device.name,
        from,
        to,
        partial: to === 'taken' && nowOff.length > 0,
        warn: removed.some(e => (e.usage || []).length > 0),
      });
    }
    return out;
  }

  // Body fuer PUT /api/v1/homeassistant/devices. Geschickt werden die geaenderten
  // Schluessel und alle neuen Geraete. Neue Gruppen nur, wenn sie angehakt sind.
  function request(catalog, work, reenable) {
    const changed = new Set(changes(catalog, work).map(c => c.key));
    const devices = {};
    for (const device of catalog.devices) {
      const entry = work[device.key];
      if (!entry) continue;
      const fresh = isFresh(catalog, device);
      if (!(changed.has(device.key) || (fresh && !device.group))) continue;
      devices[device.key] = entry.on
        ? { state: 'taken', off: [...entry.off] }
        : { state: 'ignored' };
    }
    return { devices, reenable_rules: [...(reenable || [])] };
  }

  // Body, der den Stand vor dem PUT wiederherstellt. Ein neues Gerät geht zurück
  // auf ignoriert, weil es gespeichert nicht übernommen ist.
  function undoRequest(catalog, response) {
    const devices = {};
    for (const device of catalog.devices) {
      devices[device.key] = device.state === 'taken'
        ? { state: 'taken', off: savedOff(device) }
        : { state: 'ignored' };
    }
    const disabled = (response && response.disabled_rules) || [];
    return { devices, reenable_rules: disabled.map(r => r.id) };
  }

  // Zaehlung fuer den Text unter dem Dialog. partial zaehlt Geraete mit abgewaehlten Entitaeten.
  // Neue Geraete, die nicht angehakt sind, zaehlen als ignoriert, auch ohne Aenderung in changes.
  // Gruppen zaehlen nur, wenn sie angehakt sind.
  function summaryText(list, catalog, work) {
    const listed = new Set(list.map(c => c.key));
    const unticked = catalog
      ? catalog.devices.filter(d => !d.group && isFresh(catalog, d) && !listed.has(d.key) && !(work && work[d.key] && work[d.key].on)).length
      : 0;
    return {
      take: list.filter(c => c.to === 'taken' && c.from !== 'taken').length,
      ignore: list.filter(c => c.to === 'ignored').length + unticked,
      partial: list.filter(c => c.partial).length,
    };
  }

  // ---- Wechsel zu Home Assistant (Modus switch) ----

  // Die fünf Schritte des Laufs. label ist der Katalogschlüssel.
  const SWITCH_STEPS = [
    { key: 'backup', label: 'ha_switch.run.backup' },
    { key: 'rewrite', label: 'ha_switch.run.rewrite' },
    { key: 'source', label: 'ha_switch.run.source' },
    { key: 'read', label: 'ha_switch.run.read' },
    { key: 'values', label: 'ha_switch.run.values' },
  ];

  function switchSteps() {
    return SWITCH_STEPS.map(step => ({ ...step }));
  }

  // Index des laufenden Schritts zu einer Job-Phase oder einem Browser-Schritt.
  // 5 heißt: alle Schritte sind erledigt. Unbekannte Phasen zählen als erster Schritt.
  const SWITCH_PHASE_INDEX = { backup: 0, rewrite: 1, source: 2, restart: 3, values: 4, done: 5 };
  function switchStepIndex(phase) {
    return Object.prototype.hasOwnProperty.call(SWITCH_PHASE_INDEX, phase) ? SWITCH_PHASE_INDEX[phase] : 0;
  }

  // Zustand je Schritt: done, run oder wait.
  function switchRunStates(current) {
    return SWITCH_STEPS.map((_, i) => (i < current ? 'done' : i === current ? 'run' : 'wait'));
  }

  // Bereiche der Vorschau in fester Reihenfolge. Leere Bereiche fallen weg, außer
  // roles und rules. warn zeigt, wenn nicht alle Verweise übernommen werden.
  const PREVIEW_AREAS = ['roles', 'map_layout', 'chains', 'rules', 'favorites', 'history'];
  const PREVIEW_KEEP_EMPTY = ['roles', 'rules'];
  function previewAreas(report) {
    const areas = (report && report.areas) || {};
    const lines = (report && report.lines) || [];
    const out = [];
    for (const key of PREVIEW_AREAS) {
      const count = areas[key] || { ok: 0, total: 0 };
      if (count.total === 0 && !PREVIEW_KEEP_EMPTY.includes(key)) continue;
      out.push({
        key,
        label: `ha_switch.preview.area.${key}`,
        ok: count.ok,
        total: count.total,
        warn: count.ok < count.total,
        lines: lines.filter(line => line.area === key),
      });
    }
    return out;
  }

  // Arbeitsstand aus der Vorauswahl von POST …/switch/check (selection).
  function switchWork(selection, catalog) {
    const work = {};
    for (const device of catalog.devices) {
      const sel = (selection || {})[device.key];
      const on = !!sel && sel.state === 'taken';
      work[device.key] = { on, off: on ? [...(sel.off || [])] : [] };
    }
    return work;
  }

  // Body für POST …/switch/preview und …/switch: jedes Gerät mit Zustand.
  function switchDecisions(catalog, work) {
    const devices = {};
    for (const device of catalog.devices) {
      const entry = work[device.key];
      if (!entry) continue;
      devices[device.key] = entry.on ? { state: 'taken', off: [...entry.off] } : { state: 'ignored' };
    }
    return { devices };
  }

  window.HASelectModel = {
    initialWork,
    startFilter,
    counts,
    filterDevices,
    sections,
    toggleDevice,
    toggleEntity,
    bulk,
    tri,
    changes,
    request,
    undoRequest,
    summaryText,
    switchSteps,
    switchStepIndex,
    switchRunStates,
    previewAreas,
    switchWork,
    switchDecisions,
  };
})();
