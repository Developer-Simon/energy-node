// Change model of the energy page. changes() lists what differs from the
// saved state for the save bar, using the same normalised values that
// payload() sends. merge() keeps a local edit unless the server has changed
// that unit since the page loaded. Pure data work, no DOM. Loaded before
// energy.page.js. The state is the page's own shape: assignments,
// interpretation, categories and groups.
(() => {
  const t = (key, params) => (window.I18n ? window.I18n.t(key, params) : key);
  const valueText = (value) => window.SaveBar.valueText(value);
  const listText = (names) => window.SaveBar.listText(names);
  // Locale number text, with as many decimals as the value has.
  const decimalsOf = (value) => (String(value).split('.')[1] || '').length;
  const num = (value) => (window.I18n ? window.I18n.formatNumber(value, decimalsOf(value)) : String(value));

  // Stable JSON with sorted keys, so two equal objects compare equal however
  // their keys were ordered.
  const stable = (value) => {
    if (Array.isArray(value)) return `[${value.map(stable).join(',')}]`;
    if (value && typeof value === 'object') {
      return `{${Object.keys(value).sort()
        .filter((key) => value[key] !== undefined)
        .map((key) => `${JSON.stringify(key)}:${stable(value[key])}`)
        .join(',')}}`;
    }
    return JSON.stringify(value ?? null);
  };

  const clone = (value) => (value === undefined ? undefined : JSON.parse(JSON.stringify(value)));
  const has = (object, key) => Object.prototype.hasOwnProperty.call(object, key);
  const sections = (state) => ({
    assignments: (state && state.assignments) || {},
    interpretation: (state && state.interpretation) || {},
    categories: (state && state.categories) || {},
    groups: (state && state.groups) || {},
  });

  const snapshot = (state) => {
    const s = sections(state);
    return { assignments: clone(s.assignments), interpretation: clone(s.interpretation), categories: clone(s.categories), groups: clone(s.groups) };
  };

  // Row kind as payload() writes it: a switch row, a battery with capacity,
  // or a power row with scale and invert.
  const kindOf = (id, row, names) => {
    if (names.isSwitch(id)) return 'switch';
    return row && row.role === 'battery_soc' ? 'soc' : 'power';
  };

  const normalRow = (kind, row) => {
    const r = row || {};
    const role = r.role || '';
    if (kind === 'soc') return { role, capacity: Number(r.capacity_kwh) || 0 };
    if (kind === 'switch') {
      const channel = Number(r.channel) || 1;
      return role === 'switch' && channel > 1 ? { role, channel } : { role };
    }
    return { role, scale: Number(r.scale) || 1, invert: Boolean(r.invert) };
  };

  // Row text: the role, then only the parts that differ from the usual row.
  const rowText = (id, row, names) => {
    const r = row || {};
    const kind = kindOf(id, r, names);
    const parts = [r.role ? names.role(r.role) : t('energy.roles.no_role')];
    if (kind === 'soc') {
      const capacity = Number(r.capacity_kwh) || 0;
      if (capacity) parts.push(`${num(capacity)} kWh`);
    } else if (kind === 'switch') {
      const channel = Number(r.channel) || 1;
      if (r.role === 'switch' && channel > 1) parts.push(`${t('energy.page.channel')} ${channel}`);
    } else {
      const scale = Number(r.scale) || 1;
      if (scale !== 1) parts.push(`×${num(scale)}`);
      if (r.invert) parts.push(t('energy.roles.invert_label'));
    }
    return parts.join(', ');
  };

  const sameIds = (a, b) => [...a].sort().join('\n') === [...b].sort().join('\n');

  // Names of a group's members: devices first, then groups.
  const memberNames = (group, names) => {
    const members = (group && group.members) || {};
    return [
      ...(members.devices || []).map((id) => names.member('device', id)),
      ...(members.groups || []).map((id) => names.member('group', id)),
    ];
  };

  const membersChanged = (was, now) => {
    const a = (was.members || {});
    const b = (now.members || {});
    return !sameIds(a.devices || [], b.devices || []) || !sameIds(a.groups || [], b.groups || []);
  };

  // A group as payload() sends it: a falsy role is dropped, so an empty role
  // and no role are the same group.
  const groupForCompare = (group) => (group && group.role ? group : (group && { label: group.label, members: group.members }));

  // Everything of a category or group except its name and, for groups, its members.
  const restOf = (item, isGroup) => {
    const { label, ...rest } = (isGroup ? groupForCompare(item) : item) || {};
    if (isGroup) delete rest.members;
    return stable(rest);
  };

  // One entry per category or group: new, removed, renamed, changed members,
  // or changed other data. A rename takes precedence over the rest.
  const collectionChanges = (prefix, saved, current, names, isGroup) => {
    const out = [];
    const ids = [...new Set([...Object.keys(saved), ...Object.keys(current)])];
    for (const id of ids) {
      const was = saved[id];
      const now = current[id];
      const key = `${prefix}:${id}`;
      if (!was && now) {
        out.push({ key, label: now.label, to: t('save_bar.added') });
      } else if (was && !now) {
        out.push({ key, label: was.label, to: t('save_bar.removed') });
      } else if (was && now) {
        if ((was.label || '') !== (now.label || '')) {
          out.push({ key, label: now.label, from: was.label, to: now.label });
        } else if (isGroup && membersChanged(was, now)) {
          out.push({ key, label: now.label, from: listText(memberNames(was, names)), to: listText(memberNames(now, names)) });
        } else if (restOf(was, isGroup) !== restOf(now, isGroup)) {
          out.push({ key, label: now.label, to: t('save_bar.changed') });
        }
      }
    }
    return out;
  };

  // Interpretation fields, in the order of the page. norm is the value
  // payload() sends, text is what the save bar shows for it.
  const number = (unit) => (value) => `${num(Number(value) || 0)} ${unit}`;
  const LOAD_MODE_TEXT = {
    auto: () => t('energy.roles.load_mode.auto_title'),
    calculated: () => t('energy.roles.load_mode.calculated_title'),
    measured: () => t('energy.measured_label'),
  };
  const TOLERANCE_MODE_TEXT = {
    absolute: () => t('energy.roles.tolerance.watt'),
    percent: () => t('energy.roles.tolerance.percent_label'),
  };
  const INTERPRETATION = [
    { key: 'gap_mode', label: 'energy.roles.gap.toggle_label',
      norm: (v) => v !== 'diagnostic', text: (v) => valueText(v !== 'diagnostic') },
    { key: 'load_mode', label: 'energy.role.consumption',
      norm: (v) => v || '', text: (v) => (LOAD_MODE_TEXT[v] ? LOAD_MODE_TEXT[v]() : valueText(v)) },
    { key: 'gap_tolerance_mode', label: 'energy.roles.tolerance.heading',
      norm: (v) => v || '', text: (v) => (TOLERANCE_MODE_TEXT[v] ? TOLERANCE_MODE_TEXT[v]() : valueText(v)) },
    { key: 'gap_tolerance_w', label: 'energy.roles.tolerance.heading',
      norm: (v) => Number(v) || 0, text: number('W') },
    { key: 'gap_tolerance_percent', label: 'energy.roles.tolerance.heading',
      norm: (v) => Number(v) || 0, text: number('%') },
    { key: 'surplus_threshold_w', label: 'energy.roles.status_thresholds.surplus_label',
      norm: (v) => Number(v) || 0, text: number('W') },
    { key: 'import_threshold_w', label: 'energy.roles.status_thresholds.import_label',
      norm: (v) => Number(v) || 0, text: number('W') },
    { key: 'battery_reserve_percent', label: 'energy.roles.status_thresholds.reserve_label',
      norm: (v) => Number(v) || 0, text: number('%') },
  ];

  // The changes of the page against the saved state. saved null means the
  // page has not loaded yet, so there is nothing to compare.
  const changes = (saved, current, names) => {
    if (saved === null || saved === undefined) return [];
    const before = sections(saved);
    const now = sections(current);
    const out = [];

    for (const id of Object.keys(now.assignments)) {
      const kind = kindOf(id, now.assignments[id], names);
      const savedKind = kindOf(id, before.assignments[id], names);
      const was = stable(normalRow(savedKind, before.assignments[id]));
      const next = stable(normalRow(kind, now.assignments[id]));
      if (was === next) continue;
      out.push({
        key: `entity:${id}`,
        label: names.entity(id),
        from: rowText(id, before.assignments[id], names),
        to: rowText(id, now.assignments[id], names),
      });
    }

    for (const field of INTERPRETATION) {
      const was = field.norm(before.interpretation[field.key]);
      const next = field.norm(now.interpretation[field.key]);
      if (was === next) continue;
      out.push({
        key: field.key,
        label: t(field.label),
        from: field.text(before.interpretation[field.key]),
        to: field.text(now.interpretation[field.key]),
      });
    }

    out.push(...collectionChanges('category', before.categories, now.categories, names, false));
    out.push(...collectionChanges('group', before.groups, now.groups, names, true));
    return out;
  };

  // Picks one unit (a row, a field, a category or a group). The local draft
  // wins only when it differs from the saved value and the server still
  // equals the saved value. Otherwise the server value counts.
  const pickUnit = (id, saved, draft, fresh, ids, result, norm = (value) => value) => {
    const valueOf = (source) => (has(source, id) ? norm(source[id]) : undefined);
    const localChanged = stable(valueOf(draft)) !== stable(valueOf(saved));
    const serverChanged = stable(valueOf(fresh)) !== stable(valueOf(saved));
    const source = localChanged && !serverChanged ? draft : fresh;
    if (has(source, id) && ids.includes(id)) result[id] = clone(source[id]);
  };

  // The page state after a reload: local edits survive where the server is
  // unchanged. Assignment rows follow the server rows only, so a row that is
  // gone on the server drops out. Interpretation fields, categories and
  // groups also keep local additions and deletions.
  const merge = (saved, draft, fresh) => {
    const before = sections(saved);
    const local = sections(draft);
    const server = sections(fresh);
    const result = { assignments: {}, interpretation: {}, categories: {}, groups: {} };
    const union = (a, b) => [...new Set([...Object.keys(a), ...Object.keys(b)])];

    for (const id of Object.keys(server.assignments)) {
      pickUnit(id, before.assignments, local.assignments, server.assignments, Object.keys(server.assignments), result.assignments);
    }
    const fieldIds = union(local.interpretation, server.interpretation);
    for (const id of fieldIds) {
      pickUnit(id, before.interpretation, local.interpretation, server.interpretation, fieldIds, result.interpretation);
    }
    const categoryIds = union(local.categories, server.categories);
    for (const id of categoryIds) {
      pickUnit(id, before.categories, local.categories, server.categories, categoryIds, result.categories);
    }
    const groupIds = union(local.groups, server.groups);
    for (const id of groupIds) {
      pickUnit(id, before.groups, local.groups, server.groups, groupIds, result.groups, groupForCompare);
    }
    return result;
  };

  window.EnergyChanges = { snapshot, changes, merge };
})();
