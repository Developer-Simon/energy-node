// Aktionen der Tourschritte. Ein Schritt kann Eintraege haben, die vorher etwas
// aufklappen oder einen Reiter waehlen, damit das Ziel sichtbar wird. Diese
// Datei fuehrt sie aus und nimmt sie wieder zurueck, sobald der Schritt endet,
// aber nur, wenn der Zustand noch so ist, wie die Tour ihn hinterlassen hat.
//
// Ein Eintrag ist entweder eine data-tour-ID (Klick auf das Element) oder ein
// benannter Eintrag '@name', der ueber action() registriert ist. Ein benannter
// Eintrag setzt den Bereich (scope), in dem die folgenden IDs gesucht werden.
//
// Ein Lauf (Run) haelt die Eintraege, was schon ausgefuehrt wurde (records),
// den Bereich, ob der Nutzer selbst eingegriffen hat (takenOver) und die
// gerade laufende Ausfuehrung (pending).
//   Run = { entries, records: [{ entry, el, scope, revert }], scope, takenOver, pending }
(() => {
  const named = {};

  // Registriert eine benannte Aktion. run({ waitFor }) liefert { el, scope, revert }.
  const action = (name, def) => { named[name] = def; };

  // 'true' heisst offen, 'false' zu, alles andere zeigt keinen Zustand.
  const flag = (el, name) => {
    const v = el.getAttribute(name);
    if (v === 'true') return 'open';
    if (v === 'false') return 'closed';
    return null;
  };

  // Zustand eines Bedienelements. Ein Reiter zeigt seine Auswahl ueber
  // aria-selected, sonst gilt aria-expanded, aria-pressed oder das open
  // eines details-Elements. Ohne eines davon ist der Zustand null.
  const stateOf = (el) => {
    if (el.getAttribute('role') === 'tab') {
      const selected = flag(el, 'aria-selected');
      if (selected) return selected;
    }
    const expanded = flag(el, 'aria-expanded') || flag(el, 'aria-pressed');
    if (expanded) return expanded;
    if (el.tagName === 'DETAILS') return el.open ? 'open' : 'closed';
    return null;
  };

  // Erstes sichtbares Element mit der ID, zuerst im Bereich, dann im Dokument.
  const firstVisible = (root, id) => [...root.querySelectorAll(`[data-tour="${id}"]`)]
    .find((el) => window.obSpotlight.visibleRect(el)) || null;
  const find = (id, scope) => (scope && firstVisible(scope, id)) || firstVisible(document, id);

  // Anzahl gleicher Eintraege am Anfang beider Listen.
  const sharedPrefix = (a, b) => {
    let n = 0;
    while (n < a.length && n < b.length && a[n] === b[n]) n += 1;
    return n;
  };

  // Ein Klickeintrag. Ist das Element schon offen, wird nicht geklickt und
  // nichts zurueckgenommen. Bei einem Reiter merkt sich der Lauf den bisher
  // gewaehlten Reiter derselben Reiterleiste, der beim Zuruecknehmen wieder
  // gewaehlt wird. Die Zurueckname klickt nur, wenn der Zustand noch dem
  // entspricht, den der Lauf hinterlassen hat.
  const clickEntry = async (run, entry, { alive, show, waitFor }) => {
    const el = await waitFor(() => find(entry, run.scope), 1500);
    if (!el) return false;
    if (stateOf(el) === 'open') {
      run.records.push({ entry, el, scope: run.scope, revert: null });
      return true;
    }
    const tab = el.getAttribute('role') === 'tab';
    const list = tab ? el.closest('[role="tablist"]') : null;
    const before = list?.querySelector('[role="tab"][aria-selected="true"]') || null;
    await show(el);
    if (!alive()) return false;
    el.click();
    // Alpine setzt aria-* asynchron, deshalb erst nach einem Tick den Zustand lesen.
    await new Promise((resolve) => setTimeout(resolve, 0));
    const after = stateOf(el);
    const revert = () => {
      if (!el.isConnected || stateOf(el) !== after) return;
      if (!tab) el.click();
      else if (before?.isConnected) before.click();
    };
    run.records.push({ entry, el, scope: run.scope, revert });
    return true;
  };

  // Ein benannter Eintrag. Er setzt den Bereich fuer die folgenden Eintraege.
  const namedEntry = async (run, entry, { show, waitFor }) => {
    const name = entry.slice(1);
    const def = Object.hasOwn(named, name) ? named[name] : null;
    if (!def) return false;
    const rec = await def.run({ waitFor, show });
    if (!rec) return false;
    run.records.push({ entry, el: rec.el, scope: rec.scope, revert: rec.revert, always: Boolean(rec.always) });
    await show(rec.el);
    run.scope = rec.scope;
    return true;
  };

  // Fuehrt die Eintraege ab records.length aus. Der Lauf stoppt, wenn alive()
  // false wird oder ein Element fehlt.
  const runEntries = async (run, opts) => {
    for (let i = run.records.length; i < run.entries.length; i += 1) {
      if (!opts.alive()) return;
      const entry = run.entries[i];
      const ok = entry.startsWith('@')
        ? await namedEntry(run, entry, opts)
        : await clickEntry(run, entry, opts);
      if (!ok) return;
    }
  };

  // Setzt run.pending, solange die Eintraege laufen. Danach ist es wieder null.
  const apply = (run, opts) => {
    const work = runEntries(run, opts);
    run.pending = work;
    return work.finally(() => { if (run.pending === work) run.pending = null; });
  };

  // Merkt sich, ob der Nutzer selbst in der Tour klickt, tippt oder etwas
  // aendert. Klicks im Dock und nicht vertrauenswuerdige Ereignisse zaehlen
  // standardmaessig nicht. Gibt die Funktion zum Abmelden zurueck.
  const watchTakeover = (run, ignore = (event) => !event.isTrusted || event.target.closest?.('.ob-dock')) => {
    const onEvent = (event) => { if (!ignore(event)) run.takenOver = true; };
    const types = ['click', 'input', 'change'];
    for (const type of types) document.addEventListener(type, onEvent, true);
    return () => { for (const type of types) document.removeEventListener(type, onEvent, true); };
  };

  // Nimmt prev zurueck, soweit die neuen Eintraege ihn nicht mehr tragen. Der
  // gemeinsame Anfang bleibt offen. Vorher wird ein laufender apply abgewartet.
  // Hat der Nutzer eingegriffen, wird nichts zurueckgenommen und nichts behalten.
  const next = async (prev, entries) => {
    if (prev?.pending) await prev.pending;
    // Ein Dialog bleibt nicht stehen, auch wenn der Nutzer in der Tour etwas angeklickt hat.
    if (prev?.takenOver) prev.records.forEach((record) => { if (record.always) record.revert?.(); });
    if (!prev || prev.takenOver) return { entries, records: [], scope: null, takenOver: false, pending: null };
    const keep = Math.min(sharedPrefix(prev.entries, entries), prev.records.length);
    for (let i = prev.records.length - 1; i >= keep; i -= 1) prev.records[i].revert?.();
    const records = prev.records.slice(0, keep);
    const scope = keep > 0 ? records[keep - 1].scope : null;
    return { entries, records, scope, takenOver: false, pending: null };
  };

  window.obActions = { action, named, stateOf, find, sharedPrefix, apply, next, watchTakeover };

  // Oeffnet die erste Regel mit einer Bedingung des Typs im Bearbeiten-Modus.
  // Gibt es keine, legt der Lauf eine deaktivierte Beispielregel mit genau
  // dieser Bedingung an. Zuruecknehmen entfernt sie wieder, aber nur, solange
  // sie unveraendert ist. Mit edit: false oeffnet die Aktion die Regel nur in
  // der Ansicht, ohne den Bearbeiten-Modus. match ersetzt die Typpruefung.
  const rulesPage = () => window.Alpine.$data(document.getElementById('automations-panel'));
  // Wartet, bis die Seite ihr Dokument geladen hat. Der Lauf kann beginnen, bevor
  // die Automationen fertig geladen sind. waitFor taugt dafuer nicht, es erwartet ein Element.
  const rulesPageReady = async (timeout = 5000) => {
    const started = performance.now();
    for (;;) {
      const page = rulesPage();
      if (page?.document?.rules) return page;
      if (performance.now() - started > timeout) return null;
      await new Promise((resolve) => setTimeout(resolve, 50));
    }
  };
  const itemOf = (id) => [...document.querySelectorAll('li[data-rule-id]')]
    .find((li) => li.getAttribute('data-rule-id') === id) || null;
  const ruleAction = (type, makeCondition, { edit = true, match = null } = {}) => {
    const hasType = (rule) => (rule.conditions || []).some((c) => c.type === type);
    const test = match || hasType;
    return {
      run: async ({ waitFor }) => {
        const page = await rulesPageReady();
        if (!page) return null;
        const existing = page.document.rules.find(test);
        const created = !existing;
        const id = existing ? existing.id : `regel_${Date.now()}`;
        const before = { expanded: Boolean(page.expanded[id]), editing: Boolean(page.editing[id]) };
        if (existing) {
          if (edit) page.startEditing(existing);
          else page.expanded[id] = true;
        } else {
          page.insertEntry('rule', {
            id,
            name: window.I18n.t('onboarding.example_rule'),
            enabled: false,
            history_enabled: true,
            cooldown_seconds: 60,
            conditions: [makeCondition()],
            actions: [],
          });
          if (!edit) {
            page.stopEditing(page.document.rules.find((r) => r.id === id));
            page.expanded[id] = true;
          }
          page.undo = null;
        }
        const snapshot = JSON.stringify(page.document.rules.find((r) => r.id === id));

        const revert = () => {
          const rules = page.document.rules;
          const rule = rules.find((r) => r.id === id);
          if (!rule || JSON.stringify(rule) !== snapshot) return;
          if (created) {
            rules.splice(rules.findIndex((r) => r.id === id), 1);
            delete page.expanded[id];
            delete page.editing[id];
            delete page.newIds[id];
            return;
          }
          if (!edit) {
            if (!before.expanded && page.expanded[id] === true) page.expanded[id] = false;
            return;
          }
          if (!before.editing) page.discardEditing(rule);
          if (!before.expanded) page.expanded[id] = false;
        };

        const li = await waitFor(() => itemOf(id), 1500);
        if (!li) {
          revert();
          return null;
        }
        return { el: li.querySelector('.automation-rule-head') || li, scope: li, revert };
      },
    };
  };

  action('time-rule', ruleAction('time_window', () => ({ type: 'time_window', start: '08:00', end: '18:00', weekdays: [] })));
  action('sun-rule', ruleAction('sun_window', () => ({ type: 'sun_window', from: 'sunrise', from_offset_min: 0, to: 'sunset', to_offset_min: 0, weekdays: [] })));
  action('balance-rule', ruleAction('balance_threshold', () => ({ type: 'balance_threshold', field: 'grid_export', comparison: 'above', threshold: 800, hysteresis: 0, hold_seconds: 300 })));
  action('open-rule', ruleAction('time_window', () => ({ type: 'time_window', start: '08:00', end: '18:00', weekdays: [] }), { edit: false, match: () => true }));

  // Legt eine zweite gleiche Regel in den ungespeicherten Entwurf, damit die
  // Regelpruefung ihren Hinweis auf Doppelungen zeigt. Vorlage ist die erste
  // aktivierte Regel mit Bedingung und Aktion, sonst die erste mit beidem. Ohne
  // Vorlage kommen zwei gleiche Beispielregeln A und B dazu. Gespeichert wird
  // nichts. Zuruecknehmen entfernt die Regeln wieder, aber nur, solange sie
  // unveraendert sind.
  const hasConditionAndAction = (rule) => (rule.conditions || []).length > 0 && (rule.actions || []).length > 0;
  const uniqueCopyId = (rules, base) => {
    let id = `${base}_kopie`;
    for (let n = 2; rules.some((r) => r.id === id); n += 1) id = `${base}_kopie${n}`;
    return id;
  };
  action('duplicate-rule', {
    run: async ({ waitFor }) => {
      const page = await rulesPageReady();
      if (!page) return null;
      const rules = page.document.rules;
      const source = rules.find((r) => r.enabled && hasConditionAndAction(r)) || rules.find(hasConditionAndAction) || null;
      const inserted = [];
      const insert = (entry) => {
        page.insertEntry('rule', entry);
        page.stopEditing(entry);
        inserted.push({ id: entry.id, snapshot: JSON.stringify(entry) });
      };
      let markId;
      if (source) {
        const copy = JSON.parse(JSON.stringify(source));
        copy.id = uniqueCopyId(rules, source.id);
        copy.name = window.I18n.t('onboarding.rule_copy', { name: source.name });
        copy.enabled = true;
        insert(copy);
        markId = copy.id;
      } else {
        const base = `regel_${Date.now()}`;
        const name = window.I18n.t('onboarding.example_rule');
        for (const suffix of ['A', 'B']) {
          const title = `${name} ${suffix}`;
          insert({
            id: `${base}_${suffix.toLowerCase()}`,
            name: title,
            enabled: true,
            history_enabled: true,
            cooldown_seconds: 60,
            conditions: [{ type: 'balance_threshold', field: 'grid_export', comparison: 'above', threshold: 800, hysteresis: 0, hold_seconds: 300 }],
            actions: [{ type: 'notification', severity: 'info', title, message: title }],
          });
        }
        markId = inserted[1].id;
      }
      page.undo = null;
      for (const { id } of inserted) page.expanded[id] = id === markId;

      const revert = () => {
        for (const { id, snapshot } of inserted) {
          const rule = page.document.rules.find((r) => r.id === id);
          if (!rule || JSON.stringify(rule) !== snapshot) continue;
          page.document.rules.splice(page.document.rules.indexOf(rule), 1);
          delete page.expanded[id];
          delete page.editing[id];
          delete page.newIds[id];
        }
      };

      const li = await waitFor(() => itemOf(markId), 1500);
      if (!li) {
        revert();
        return null;
      }
      return { el: li.querySelector('.automation-rule-head') || li, scope: li, revert };
    },
  });

  // Oeffnet die Loeschabfrage einer Regel, den globalen Dialog der App. Die Regel
  // geht dafuer in den Bearbeiten-Modus, dort steht der Loeschen-Knopf. Die Tour
  // zeigt den Dialog nur, geloescht wird nichts. Zuruecknehmen schliesst ihn und
  // nimmt den Bearbeiten-Modus zurueck.
  const openRule = ruleAction('time_window', () => ({ type: 'time_window', start: '08:00', end: '18:00', weekdays: [] }), { match: () => true });
  action('delete-dialog', {
    run: async (context) => {
      const rec = await openRule.run(context);
      if (!rec) return null;
      const button = await context.waitFor(() => find('rule-delete', rec.scope), 1500);
      if (!button) {
        rec.revert();
        return null;
      }
      await context.show(button);
      button.click();
      const dialog = await context.waitFor(() => document.querySelector('dialog[data-tour="app-dialog"][open]'), 3000);
      const modal = () => window.Alpine.store('modal');
      const revert = () => {
        if (modal().open) modal().resolve(false);
        rec.revert();
      };
      if (!dialog) {
        revert();
        return null;
      }
      // Ein modaler Dialog macht alles ausserhalb unbedienbar, auch die Leiste der Tour.
      // Deshalb steht er fuer die Tour ohne Modalitaet da, der Zustand im Store bleibt.
      dialog.close();
      dialog.show();
      return { el: dialog, scope: dialog, always: true, revert };
    },
  });

  // Oeffnet den Dialog zur Geraeteauswahl aus Home Assistant, denselben wie der
  // Knopf im Geraetebereich. Die Tour zeigt ihn nur, gespeichert wird nichts.
  // Zuruecknehmen schliesst ihn ohne Rueckfrage, auch bei ungespeicherten
  // Aenderungen. Ohne den Dialog, etwa ohne Add-on, kommt null zurueck.
  action('ha-select-dialog', {
    run: async ({ waitFor }) => {
      window.dispatchEvent(new CustomEvent('ha-select-open', { detail: {} }));
      const dialog = await waitFor(() => document.querySelector('dialog#ha-select-dialog[open]'), 3000);
      if (!dialog) return null;
      const revert = () => {
        if (dialog.open) window.Alpine.$data(dialog).close(true);
      };
      // Ein modaler Dialog macht die Leiste der Tour unbedienbar, deshalb ist er nur offen.
      dialog.close();
      dialog.show();
      return { el: dialog, scope: dialog, always: true, revert };
    },
  });

  // Stellt im Monitoring den Filter Erfolgskontrolle ein. Ein Klick auf den Knopf
  // setzt nur, schaltet nicht um, deshalb nimmt Zuruecknehmen den alten Filter
  // (meist Alle) selbst wieder ein.
  action('effect-filter', {
    run: async ({ waitFor }) => {
      const panel = document.getElementById('monitoring-panel');
      const page = panel && window.Alpine ? window.Alpine.$data(panel) : null;
      if (!page || typeof page.setFilter !== 'function') return null;
      const old = page.filter;
      page.setFilter('effect');
      const chip = await waitFor(() => find('monitoring-effect', panel), 1500);
      if (!chip) {
        page.setFilter(old);
        return null;
      }
      return { el: chip, scope: null, revert: () => { if (page.filter === 'effect') page.setFilter(old); } };
    },
  });

  // Oeffnet den Vorlagen-Assistenten. Zuruecknehmen schliesst ihn, auch wenn er
  // nach einem Klick auf den Knopf nicht wieder zu schliessen waere.
  action('assistant', {
    run: async ({ waitFor }) => {
      const page = await rulesPageReady();
      if (!page) return null;
      await page.openAssistant();
      const dialog = await waitFor(() => document.querySelector('dialog.auto-assist[open]'), 3000);
      if (!dialog) return null;
      return { el: dialog, scope: dialog, always: true, revert: () => { if (dialog.open) page.closeAssistant(); } };
    },
  });

  // Regel fuer die Verlaufs-Tour: am liebsten eine mit Eintraegen, sonst eine
  // mit eingeschaltetem Verlauf, sonst die Beispielregel. Die Eintraege werden
  // vorab aufgebaut, damit der Klick auf den Knopf den Verlauf sofort oeffnet
  // und die Tour ihn wieder schliessen kann.
  action('history-rule', {
    run: async (context) => {
      const page = await rulesPageReady();
      if (!page) return null;
      const recorded = page.document.rules.filter((rule) => rule.history_enabled);
      const chosen = recorded.find((rule) => (page.liveHistory?.[rule.id] || []).length) || recorded[0] || null;
      if (chosen && page.historyRendered) page.historyRendered[chosen.id] = true;
      const open = ruleAction('time_window', () => ({ type: 'time_window', start: '08:00', end: '18:00', weekdays: [] }), {
        edit: false,
        match: (rule) => rule.id === chosen?.id,
      });
      return open.run(context);
    },
  });

  // Der Konfigurationsbereich mit dem Dienst Batteriestand. Der Lauf setzt den
  // Dienst in den Daten der Seite (selectedName) und laedt das Formular neu.
  // Ein DOM-Wechsel am Auswahlfeld reicht nicht, Alpine uebernimmt ihn nicht.
  // Zuruecknehmen setzt den alten Dienst wieder, aber nur, solange die Seite
  // noch beim Batteriestand steht.
  const CONFIG_SOC = 'battery_soc_devices';
  const configPage = () => {
    const panel = document.getElementById('config-panel');
    return panel && window.Alpine ? window.Alpine.$data(panel) : null;
  };
  action('battery-soc', {
    run: async ({ waitFor }) => {
      const select = document.getElementById('config-name');
      if (!select) return null;
      const page = await waitFor(() => {
        const data = configPage();
        return data && (data.configs || []).some((c) => c.name === CONFIG_SOC) ? data : null;
      }, 3000);
      if (!page) return null;
      const old = page.selectedName;
      const revert = () => {
        if (!select.isConnected || page.selectedName !== CONFIG_SOC) return;
        page.selectedName = old;
        page.loadConfig();
      };
      page.selectedName = CONFIG_SOC;
      await page.loadConfig();
      const form = await waitFor(() => {
        const el = document.getElementById('schema-form');
        return el && el.children.length > 0 ? el : null;
      }, 1500);
      if (!form) {
        revert();
        return null;
      }
      return { el: select, scope: null, revert };
    },
  });

  // Oeffnet das erste sichtbare Geraet im Detaildialog. Nur die Detailansicht der
  // Geraete hat den Ausloeser, die Tour schaltet sie vorher ueber
  // device-density-toggle ein. Der Dialog kommt aus einem nachgeladenen Skript,
  // deshalb wartet der Lauf laenger. Zuruecknehmen schliesst den Dialog, wenn er
  // noch offen ist.
  action('device-modal', {
    run: async ({ waitFor, show }) => {
      // Nach dem Umschalten auf die Detailansicht kommt das Raster erst nach einem Moment.
      const trigger = await waitFor(() => [...document.querySelectorAll('.device-detail-trigger')]
        .find((el) => window.obSpotlight.visibleRect(el)) || null, 3000);
      if (!trigger) return null;
      const close = () => {
        if (!document.querySelector('#device-modal[open]')) return;
        window.Alpine.$data(document.getElementById('devices-panel')).closeDeviceDetail();
      };
      await show(trigger, { slow: true });
      trigger.click();
      const dialog = await waitFor(() => document.querySelector('#device-modal[open]'), 3000);
      if (!dialog) {
        close();
        return null;
      }
      return { el: dialog, scope: dialog, revert: close };
    },
  });

  // Sorgt dafuer, dass die Hinweis-Glocke im offenen Geraetedialog zu sehen ist.
  // Hat das Geraet keine Betriebshinweise, zeigt der Dialog einen Beispielhinweis.
  // Zuruecknehmen entfernt ihn wieder. Erscheint die Glocke nicht, entfaellt
  // der Beispielhinweis ebenfalls.
  action('device-hint-demo', {
    run: async ({ waitFor }) => {
      const dialog = document.querySelector('#device-modal[open]');
      const panel = dialog ? window.Alpine.$data(document.getElementById('devices-panel')) : null;
      if (!panel) return null;
      // Die Details kommen nach dem Oeffnen, erst dann steht fest, ob es echte Hinweise gibt.
      // waitFor sucht Elemente, deviceDetail ist ein Objekt: eigene Wartezeit.
      const end = Date.now() + 3000;
      while (!panel.deviceDetail && Date.now() < end) await new Promise((resolve) => setTimeout(resolve, 50));
      if (!panel.deviceDetail) return null;
      const revert = () => { panel.tourDemoHint = ''; };
      if (!panel.operationalWarnings.length) panel.tourDemoHint = window.I18n.t('onboarding.demo_hint');
      const bell = await waitFor(() => find('device-hints-bell', dialog), 1500);
      if (!bell) {
        revert();
        return null;
      }
      return { el: dialog, scope: dialog, revert };
    },
  });

  // Zeigt einen Demo-Toast, solange der Schritt laeuft. Zuruecknehmen blendet
  // ihn wieder aus. Erscheint das Element nicht, wird der Toast ebenfalls ausgeblendet.
  action('demo-toast', {
    run: async ({ waitFor }) => {
      const store = window.Alpine.store('toasts');
      const id = store.push(window.I18n.t('onboarding.demo_toast'), 'info');
      if (id === null || id === undefined) return null;
      store.hold(id, 'tour');
      const revert = () => store.dismiss(id);
      const el = await waitFor(() => {
        const all = document.querySelectorAll('.notification-toast');
        return all.length > 0 ? all[all.length - 1] : null;
      }, 1500);
      if (!el) {
        revert();
        return null;
      }
      return { el, scope: null, revert };
    },
  });
})();
