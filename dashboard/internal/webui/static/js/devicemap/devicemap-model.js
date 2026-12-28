// Pure helpers for the device map's energy view: which roles a device
// carries, what its node shows and which nodes belong to a focus. No DOM and
// no Cytoscape here, devicemap.page.js does the drawing. Spec:
// .docs/superpowers/specs/2026-10-07-devicemap-energie-datenfluss-design.md
(() => {
  const t = (key, params) => (window.I18n ? window.I18n.t(key, params) : key);
  const num = (value, decimals) => window.I18n.formatNumber(value, decimals);

  const DEFAULT_LAYERS = Object.freeze({wiring: true, energy: true, balance: false, data: false, losses: false});
  const DEFAULT_WIRING_TYPES = Object.freeze({energy: true, data: true, info: true});
  // No layer is pending any more. Kept as an empty list so the page's
  // isLayerPending() still works for a future layer.
  const PENDING_LAYERS = Object.freeze([]);

  // toward(v): signed power toward the device, consumption positive. The
  // snapshot has already applied scale/invert; each role's own sign is
  // documented in energy.go semanticsFor(). null = not a power role.
  // Role icons are catalogue icons (deviceicons.go), drawn from the
  // markup the page loads over /api/v1/device/icons.
  const ROLE_META = Object.freeze({
    pv: {color: 'flow-pv', icon: 'cat:energy-node:sun', toward: v => -Math.abs(v)},
    battery: {color: 'flow-battery', icon: 'cat:energy-node:battery', toward: v => v},
    battery_charge: {color: 'flow-battery', icon: 'cat:energy-node:battery', toward: v => Math.abs(v)},
    battery_discharge: {color: 'flow-battery', icon: 'cat:energy-node:battery', toward: v => -Math.abs(v)},
    grid: {color: 'flow-grid', icon: 'cat:energy-node:grid', toward: v => v},
    grid_import: {color: 'flow-grid', icon: 'cat:energy-node:grid', toward: v => Math.abs(v)},
    grid_export: {color: 'flow-grid', icon: 'cat:energy-node:grid', toward: v => -Math.abs(v)},
    load: {color: 'flow-load', icon: 'cat:energy-node:home', toward: v => Math.abs(v)},
    wallbox: {color: 'flow-wallbox', icon: 'cat:energy-node:wallbox', toward: v => Math.abs(v)},
    heat_pump: {color: 'flow-heatpump', icon: 'cat:energy-node:heat-pump', toward: v => Math.abs(v)},
    battery_soc: {color: 'flow-battery', icon: 'cat:energy-node:battery-level', toward: null},
    // A switch channel is not a power role: no colour, no ring segment.
    switch: {color: null, icon: 'cat:energy-node:switch', toward: null},
  });

  const BASE_TOWARD = Object.freeze({
    consumer: v => Math.abs(v),
    producer: v => -Math.abs(v),
    storage: v => v,
  });

  const roleMeta = (role, categories) => {
    if (ROLE_META[role]) return ROLE_META[role];
    if (!role || !role.startsWith('custom:')) return null;
    const def = (categories || {})[role.slice('custom:'.length)];
    if (!def) return null;
    return {color: `flow-${String(def.color || 'cat_1').replace('_', '-')}`, icon: `cat:${def.icon}`, toward: BASE_TOWARD[def.base] || BASE_TOWARD.consumer};
  };

  const POWER_ROLES = Object.freeze(['pv', 'battery', 'battery_charge', 'battery_discharge', 'grid', 'grid_import', 'grid_export', 'load', 'wallbox', 'heat_pump']);
  // The dashboard's own balance device, read back from discovery. The energy
  // page hides it from the role editor, the panel does the same.
  const OWN_ENERGY_DEVICE_ID = 'energy_node';

  const isEligibleUnit = unit => unit === 'W' || unit === 'kW' || unit === '%';
  // Only power entities can be measured as a sub-device.
  const isPowerUnit = unit => unit === 'W' || unit === 'kW';

  const roleLabel = role => (role ? t(`energy.role_label.${role}`) : t('energy.roles.no_role'));

  const roleOptions = (unit, categories = {}) => {
    if (unit === 'switch') return ['', 'switch'].map(value => ({value, label: roleLabel(value), group: 'standard'}));
    if (unit === '%') return ['', 'battery_soc'].map(value => ({value, label: roleLabel(value), group: 'standard'}));
    const standard = ['', ...POWER_ROLES].map(value => ({value, label: roleLabel(value), group: 'standard'}));
    const custom = Object.entries(categories)
      .sort(([, a], [, b]) => window.I18n.compare(a.label, b.label))
      .map(([id, def]) => ({value: `custom:${id}`, label: def.label, group: 'custom'}));
    return [...standard, ...custom];
  };

  // channel is the output number of a switch (1 when unset), 0 for every
  // other role.
  const normalizeAssignment = value => {
    const role = (value && value.role) || '';
    return {
      role,
      scale: Number(value && value.scale) || 1,
      invert: Boolean(value && value.invert),
      capacity_kwh: Number(value && value.capacity_kwh) || 0,
      channel: role === 'switch' ? Number(value && value.channel) || 1 : 0,
    };
  };

  const snapshotEntity = (snapshot, entityId) =>
    ((snapshot && snapshot.entities) || []).find(entity => entity.entity_id === entityId) || null;

  // What the server holds for one entity, before any draft: a saved
  // override wins, then a heuristic role from the live snapshot, then none.
  const baseAssignment = (entityId, saved, snapshot) => {
    if (saved && Object.prototype.hasOwnProperty.call(saved, entityId)) {
      return {...normalizeAssignment(saved[entityId]), source: 'override'};
    }
    const live = snapshotEntity(snapshot, entityId);
    if (live && live.role && live.role.source === 'heuristic') {
      return {...normalizeAssignment(live.role), source: 'heuristic'};
    }
    return {...normalizeAssignment(null), source: 'none'};
  };

  const isDraftChange = (base, draft) => {
    const next = normalizeAssignment(draft);
    const current = normalizeAssignment(base);
    if (draft && draft.pin && base.source === 'heuristic') return true;
    return next.role !== current.role || next.scale !== current.scale
      || next.invert !== current.invert || next.capacity_kwh !== current.capacity_kwh
      || next.channel !== current.channel;
  };

  // A switch has no saved override and no live role: a detected switch is
  // channel 1 with source heuristic, anything else is no role.
  const switchBase = (entityId, saved, info) => {
    if (saved && Object.prototype.hasOwnProperty.call(saved, entityId)) {
      return {...normalizeAssignment(saved[entityId]), source: 'override'};
    }
    if (info.heuristic) return {...normalizeAssignment({role: 'switch', channel: 1}), source: 'heuristic'};
    return {...normalizeAssignment(null), source: 'none'};
  };

  const valueText = entity => {
    const raw = entity.value;
    if (raw === '' || raw == null || !Number.isFinite(Number(raw))) return '';
    return `${window.I18n.formatValue(String(raw), entity.unit_of_measurement || '')} ${entity.unit_of_measurement || ''}`.trim();
  };

  // switchInfo: Map<entityId, {state, heuristic, channels}> for the switch
  // entities of the device. consequenceOf(entityId) gives the page's text
  // for what the switch takes away, '' when nothing does.
  // hidden: Set of entity ids the role table hides. A role row is dropped
  // only while it has no effective role, a draft or detected role shows it.
  // subDevices: the sub-devices of the map. A power row shows the one that
  // measures its entity as subDevice and offers canAddSub, a new one.
  const panelRows = ({device, snapshot, saved, drafts, switchInfo, consequenceOf, hidden, subDevices, chains}) => {
    const rows = [];
    const others = [];
    const shown = row => !(hidden && hidden.has(row.id) && !row.assignment.role);
    // Reference points of the measurement chains, by entity: their chain's label.
    const references = new Map();
    for (const chain of chains || []) {
      for (const point of chain.points) if (!point.counting) references.set(point.entity_id, chain.label);
    }
    const subs = new Map(((subDevices) || [])
      .filter(sub => sub && device && sub.device_id === device.id)
      .map(sub => [sub.entity_id, {id: sub.id, label: sub.label, icon: sub.icon}]));
    for (const entity of (device && device.entities) || []) {
      const id = entity.unique_id;
      const name = entity.name || entity.object_id || id;
      const info = switchInfo && switchInfo.get(id);
      if (info) {
        const row = switchRow({id, name, info, saved, drafts, consequenceOf});
        if (shown(row)) rows.push(row);
        continue;
      }
      if (!isEligibleUnit(entity.unit_of_measurement)) {
        others.push({id, name, valueText: valueText(entity)});
        continue;
      }
      const base = baseAssignment(id, saved, snapshot);
      const draft = drafts && drafts[id];
      const dirty = Boolean(draft) && isDraftChange(base, draft);
      const assignment = dirty ? normalizeAssignment(draft) : normalizeAssignment(base);
      let source = base.source;
      if (dirty) source = 'draft';
      else if (!base.role && base.source !== 'override') source = 'none';
      const row = {id, name, unit: entity.unit_of_measurement, valueText: valueText(entity), assignment, source, dirty,
        canPin: !dirty && base.source === 'heuristic' && Boolean(base.role),
        subDevice: subs.get(id) || null, canAddSub: isPowerUnit(entity.unit_of_measurement), chainReference: references.get(id) || ''};
      if (shown(row)) rows.push(row);
    }
    return {rows, others};
  };

  const switchStateText = state => t(`devicemap.panel.output.state.${state === 'on' || state === 'off' ? state : 'unknown'}`);

  const switchRow = ({id, name, info, saved, drafts, consequenceOf}) => {
    const base = switchBase(id, saved, info);
    const draft = drafts && drafts[id];
    const dirty = Boolean(draft) && isDraftChange(base, draft);
    const assignment = dirty ? normalizeAssignment(draft) : normalizeAssignment(base);
    const source = dirty ? 'draft' : base.source;
    return {id, name, unit: 'switch', valueText: switchStateText(info.state), assignment, source, dirty,
      channels: info.channels, consequence: (consequenceOf && consequenceOf(id)) || '',
      canPin: !dirty && base.source === 'heuristic', subDevice: null, canAddSub: false};
  };

  const rawFromDevice = (devices, entityId) => {
    for (const device of devices || []) {
      const entity = (device.entities || []).find(candidate => candidate.unique_id === entityId);
      if (!entity) continue;
      const value = Number(entity.value);
      if (!Number.isFinite(value)) return null;
      return {deviceId: device.id, raw: entity.unit_of_measurement === 'kW' ? value * 1000 : value, unit: entity.unit_of_measurement};
    }
    return null;
  };

  // Preview of unsaved panel drafts: the snapshot as it would look after
  // saving. The raw value is recovered from the live entity (undoing its
  // server-side scale and sign), so a live update keeps the preview current.
  // Like energy.Aggregate, the raw value is inverted first and scaled after.
  const applyDrafts = (snapshot, drafts, devices) => {
    const ids = Object.keys(drafts || {});
    if (!snapshot || ids.length === 0) return snapshot;
    const entities = ((snapshot.entities) || []).filter(entity => !ids.includes(entity.entity_id));
    for (const id of ids) {
      const draft = normalizeAssignment(drafts[id]);
      if (!draft.role) continue;
      const live = snapshotEntity(snapshot, id);
      let raw = null;
      let deviceId = live && live.device_id;
      let unit = live ? live.unit : '';
      if (live && live.role) {
        const scale = Number(live.role.scale) || 1;
        raw = live.role.role === 'battery_soc' ? Number(live.value) : (live.role.invert ? -1 : 1) * Number(live.value) / scale;
      } else {
        const fromDevice = rawFromDevice(devices, id);
        if (!fromDevice) continue;
        raw = fromDevice.raw;
        deviceId = fromDevice.deviceId;
        unit = fromDevice.unit === '%' ? '%' : 'W';
      }
      const value = draft.role === 'battery_soc' ? raw : (draft.invert ? -raw : raw) * draft.scale;
      entities.push({...(live || {}), entity_id: id, device_id: deviceId, unit, value,
        role: {role: draft.role, scale: draft.scale, invert: draft.invert, capacity_kwh: draft.capacity_kwh, source: 'override'}});
    }
    return {...snapshot, entities};
  };

  const assignmentPayload = draft => {
    const value = normalizeAssignment(draft);
    if (!value.role) return {role: ''};
    if (value.role === 'battery_soc') return {role: 'battery_soc', capacity_kwh: value.capacity_kwh};
    if (value.role === 'switch') return value.channel > 1 ? {role: 'switch', channel: value.channel} : {role: 'switch'};
    return {role: value.role, scale: value.scale, invert: value.invert};
  };

  // Draft wording: whole watts below 1 kW, one decimal above.
  const formatPower = watts => {
    const abs = Math.abs(watts);
    return abs >= 1000 ? `${num(abs / 1000, 1)} kW` : `${num(Math.round(abs), 0)} W`;
  };

  // Value of the balance node: the house meter reading when a meter role is
  // assigned, otherwise the house consumption of the balance. The net grid
  // power lives in the balance tile only.
  const balanceValueText = balance => {
    if (!balance) return '';
    const watts = balance.has_load_meter ? balance.load_meter : balance.load_total;
    return t('devicemap.value.house_load', {value: formatPower(Number(watts) || 0)});
  };

  const primaryRole = entry => {
    let best = null;
    let bestAbs = -1;
    for (const role of entry.roles) {
      if (!entry.meta[role].toward) continue;
      const abs = Math.abs(entry.byRole[role] || 0);
      if (abs > bestAbs) { best = role; bestAbs = abs; }
    }
    return best || entry.roles[0] || null;
  };

  const deviceEnergy = snapshot => {
    const byDevice = new Map();
    for (const entity of (snapshot && snapshot.entities) || []) {
      const role = entity.role && entity.role.role;
      const meta = role && roleMeta(role, snapshot && snapshot.categories);
      if (!meta || !meta.color) continue;
      let entry = byDevice.get(entity.device_id);
      if (!entry) {
        entry = {roles: [], heuristic: false, power: null, soc: null, byRole: {}, primaryRole: null, meta: {}};
        byDevice.set(entity.device_id, entry);
      }
      if (!entry.roles.includes(role)) entry.roles.push(role);
      entry.meta[role] = meta;
      if (entity.role.source === 'heuristic') entry.heuristic = true;
      const value = Number(entity.value) || 0;
      if (meta.toward) {
        entry.power = (entry.power || 0) + meta.toward(value);
        entry.byRole[role] = (entry.byRole[role] || 0) + value;
      } else {
        entry.soc = value;
      }
    }
    // Reference points of measurement chains show their value on the device,
    // but never a role: the roles and byRole above stay the entities' own.
    // A shared point shows its own reading, once, not the share of a chain.
    const sharedSeen = new Set();
    for (const chain of (snapshot && snapshot.chains) || []) {
      const counted = new Set(chain.points.filter(p => p.counting).map(p => p.device_id));
      const index = chain.points.findIndex(p => p.counting);
      const near = chain.points
        .map((point, i) => ({point, distance: Math.abs(i - index)}))
        .filter(({point}) => !point.counting && point.has_value && point.freshness === 'fresh')
        .sort((a, b) => a.distance - b.distance);
      for (const {point} of near) {
        if (counted.has(point.device_id)) continue;
        if (point.shared_with) {
          if (sharedSeen.has(point.entity_id)) continue;
          sharedSeen.add(point.entity_id);
        }
        counted.add(point.device_id);
        let entry = byDevice.get(point.device_id);
        if (!entry) {
          entry = {roles: [], heuristic: false, power: null, soc: null, byRole: {}, primaryRole: null, meta: {}};
          byDevice.set(point.device_id, entry);
        }
        const meta = chain.role && roleMeta(chain.role, snapshot.categories);
        const value = Number(point.shared_with ? point.measured_w : point.value) || 0;
        entry.power = (entry.power || 0) + (meta && meta.toward ? meta.toward(value) : value);
      }
    }
    // A counting point without a current value counts with the value of another
    // point. Its device says so, and from which device the value comes.
    for (const chain of (snapshot && snapshot.chains) || []) {
      if (!chain.substitute_from) continue;
      const counting = chain.points.find(point => point.counting);
      const source = chain.points.find(point => point.entity_id === chain.substitute_from);
      const entry = counting && byDevice.get(counting.device_id);
      if (entry && source) entry.substitute = {deviceId: source.device_id};
    }
    for (const entry of byDevice.values()) entry.primaryRole = primaryRole(entry);
    return byDevice;
  };

  // Same rule as the former statusClass(): only entities that publish an
  // availability topic count, everything else would make devices look degraded.
  const deviceHealth = device => {
    const tracked = ((device && device.entities) || []).filter(entity => entity.has_availability);
    if (tracked.length === 0) return 'unknown';
    const available = tracked.filter(entity => entity.available).length;
    if (available === tracked.length) return 'ok';
    if (available === 0) return 'down';
    return 'degraded';
  };

  const SUBSTITUTE_MARK = '≈';

  // The line under a node whose value comes from another chain point, or ''.
  const substituteNote = (entry, deviceName) => (entry && entry.substitute
    ? t('devicemap.value.substitute_from', {source: deviceName(entry.substitute.deviceId)})
    : '');

  const firstReading = device => {
    const entity = ((device && device.entities) || []).find(candidate =>
      candidate.unit_of_measurement && candidate.value !== '' && candidate.value != null && Number.isFinite(Number(candidate.value)));
    return entity ? `${window.I18n.formatValue(String(entity.value), entity.unit_of_measurement)} ${entity.unit_of_measurement}` : '';
  };

  const nodeValueText = (device, entry) => {
    const role = entry && entry.primaryRole;
    // A chain's reference point has live power but no role, the reading of the
    // device list would stand still.
    if (!role && entry && entry.power != null) return formatPower(entry.power);
    if (!role) return firstReading(device) || t('devicemap.value.no_values');
    if (role === 'battery_soc') return `${num(entry.soc, 0)} %`;
    const text = powerRoleText(role, entry);
    return entry.substitute ? `${SUBSTITUTE_MARK} ${text}` : text;
  };

  const powerRoleText = (role, entry) => {
    const total = entry.byRole[role] || 0;
    const value = formatPower(total);
    if (role === 'grid') return t(total >= 0 ? 'devicemap.value.grid_import' : 'devicemap.value.grid_export', {value});
    if (role === 'grid_import') return t('devicemap.value.grid_import', {value});
    if (role === 'grid_export') return t('devicemap.value.grid_export', {value});
    if (role === 'battery') return t(total >= 0 ? 'devicemap.value.battery_charging' : 'devicemap.value.battery_discharging', {value});
    return value;
  };

  // A substitute value is a state, not a role: it takes no role colour.
  const SUBSTITUTE_TOKEN = 'flow-substitute';

  const ringSpec = (entry, health, hasEntities, iconMarkup = {}) => {
    const role = entry && entry.primaryRole;
    const meta = role ? entry.meta[role] : null;
    const substitute = Boolean(entry && entry.substitute);
    const spec = {
      segments: entry ? entry.roles.map(r => (substitute ? SUBSTITUTE_TOKEN : entry.meta[r].color)) : [],
      dashed: substitute || Boolean(entry && entry.heuristic),
      icon: meta ? meta.icon : (hasEntities ? 'cat:energy-node:sensor' : 'box'),
      iconColor: substitute ? SUBSTITUTE_TOKEN : (meta ? meta.color : 'text-muted'),
      health,
    };
    if (spec.icon.startsWith('cat:')) spec.iconMarkup = iconMarkup[spec.icon.slice(4)] || '';
    return spec;
  };

  const relatedIds = (id, pairs) => {
    const set = new Set([id]);
    for (const {parent, child} of pairs || []) {
      if (parent === id) set.add(child);
      if (child === id) set.add(parent);
    }
    return set;
  };

  const MIN_FLOW_W = 1;
  const SPEED_SECONDS = Object.freeze({slow: 2.4, mid: 1.4, fast: 0.8});
  const DASH_PATTERN = Object.freeze([7, 9]);
  const DASH_CYCLE = 16;

  const childrenIndex = pairs => {
    const index = new Map();
    for (const {parent, child} of pairs || []) {
      if (!index.has(parent)) index.set(parent, []);
      index.get(parent).push(child);
    }
    return index;
  };

  // Spec: an edge parent -> child carries the child's own measurement,
  // otherwise the signed sum of its subtree. options.dirOf(parent, child)
  // turns each edge's value by its direction (devicemap-wiring.js), also
  // inside a sum. visited guards against cycles manual relations can create.
  // Power of the sub-devices directly below a node (leaves, so no recursion).
  // A sub-device edge is fixed_down, so its value is the absolute power, the
  // same as the sub-device's own edge gets from applyDirection().
  const subPower = (childId, energy, children) => (children.get(childId) || []).reduce((sum, next) => {
    const sub = window.DeviceMapSubDevices && window.DeviceMapSubDevices.isSubId(next) ? energy.get(next) : null;
    return sub && sub.power != null ? sum + window.DeviceMapWiring.applyDirection(sub.power, 'fixed_down') : sum;
  }, 0);

  const edgeFlow = (childId, energy, children, options = {}) => {
    const visited = options.visited || new Set();
    if (visited.has(childId)) return null;
    visited.add(childId);
    const turn = value => (options.dirOf && options.parentId != null
      ? window.DeviceMapWiring.applyDirection(value, options.dirOf(options.parentId, childId)) : value);
    const entry = energy.get(childId);
    if (entry && entry.power != null) {
      // A meter with sub-devices carries their power too: its own remaining
      // entities plus every sub-device below it.
      const subs = subPower(childId, energy, children);
      const power = entry.power + subs;
      return Math.abs(power) < MIN_FLOW_W ? null : {value: turn(power), sum: subs !== 0, ...(entry.substitute ? {substitute: true} : {})};
    }
    let total = null;
    for (const next of children.get(childId) || []) {
      const flow = edgeFlow(next, energy, children, {...options, visited, parentId: childId});
      if (flow) total = (total || 0) + flow.value;
    }
    return total == null || Math.abs(total) < MIN_FLOW_W ? null : {value: turn(total), sum: true};
  };

  const speedBucket = abs => (abs < 300 ? 'slow' : abs < 1200 ? 'mid' : 'fast');
  const flowWidth = (abs, byPower) => (byPower ? Number((1.8 + 3.6 * Math.min(1, abs / 2500)).toFixed(2)) : 2.6);
  const flowLabel = flow => `${flow.sum ? 'Σ ' : ''}${flow.value < 0 ? '↑' : '↓'} ${flow.substitute ? `${SUBSTITUTE_MARK} ` : ''}${formatPower(flow.value)}`;
  const flowColorToken = (flow, entry) => (flow.substitute ? SUBSTITUTE_TOKEN : flow.sum || !entry || !entry.primaryRole ? 'flow-rest' : entry.meta[entry.primaryRole].color);

  const GROUP_PREFIX = 'group:';
  const isGroupId = id => typeof id === 'string' && id.startsWith(GROUP_PREFIX);

  const membershipPairs = groups => {
    const pairs = [];
    for (const [id, group] of Object.entries(groups || {})) {
      const members = (group && group.members) || {};
      for (const device of members.devices || []) pairs.push({parent: GROUP_PREFIX + id, child: device});
      for (const child of members.groups || []) pairs.push({parent: GROUP_PREFIX + id, child: GROUP_PREFIX + child});
    }
    return pairs;
  };

  const groupValueText = flow => (flow ? t('devicemap.group.value', {value: formatPower(flow.value)}) : t('devicemap.group.no_value'));

  const TRANSLIT = {ä: 'ae', ö: 'oe', ü: 'ue', ß: 'ss'};
  const slugId = (label, existing) => {
    const base = String(label || '').toLowerCase()
      .replace(/[äöüß]/g, char => TRANSLIT[char])
      .replace(/[^a-z0-9]+/g, '_')
      .replace(/^_+|_+$/g, '') || 'gruppe';
    const taken = new Set(existing || []);
    if (!taken.has(base)) return base;
    for (let n = 2; ; n += 1) if (!taken.has(`${base}_${n}`)) return `${base}_${n}`;
  };

  const PLACE_STEP_X = 140;
  const PLACE_STEP_Y = 110;

  // Spec "Automatische Einordnung": a group sits centred above its members,
  // one row above the highest one, and moves right while the spot is taken.
  // Without members it goes right of the existing arrangement.
  const placeGroup = ({memberPositions, allPositions, snap}) => {
    const all = allPositions || [];
    let x = 0;
    let y = 0;
    if (memberPositions && memberPositions.length) {
      x = memberPositions.reduce((sum, p) => sum + p.x, 0) / memberPositions.length;
      y = Math.min(...memberPositions.map(p => p.y)) - PLACE_STEP_Y;
    } else if (all.length) {
      x = Math.max(...all.map(p => p.x)) + PLACE_STEP_X;
      y = Math.min(...all.map(p => p.y));
    }
    // A whole grid cell counts as taken: labels are wider than the node,
    // a smaller clearance put groups right under a neighbour's label.
    const taken = (px, py) => all.some(p => Math.abs(p.x - px) < PLACE_STEP_X && Math.abs(p.y - py) < PLACE_STEP_Y);
    let spot = {x: snap(x), y: snap(y)};
    while (taken(spot.x, spot.y)) spot = {x: snap(spot.x + PLACE_STEP_X), y: spot.y};
    return spot;
  };

  // Devices without a saved position go in rows below the existing
  // arrangement, at most eight per row. Without an arrangement to anchor
  // to there is nothing to place against, the caller lays out instead.
  const placeDevices = ({ids, allPositions, snap}) => {
    const all = allPositions || [];
    if (!all.length) return [];
    const minX = Math.min(...all.map(p => p.x));
    const maxX = Math.max(...all.map(p => p.x));
    const maxY = Math.max(...all.map(p => p.y));
    const columns = Math.max(1, Math.min(8, Math.round((maxX - minX) / PLACE_STEP_X) + 1));
    return (ids || []).map((id, index) => ({
      id,
      x: snap(minX + (index % columns) * PLACE_STEP_X),
      y: snap(maxY + PLACE_STEP_Y + Math.floor(index / columns) * PLACE_STEP_Y),
    }));
  };

  // Spot for a (?) tooltip inside the side panel, relative to the panel.
  // Centred under the trigger, pushed back inside near an edge, above the
  // trigger when it would run past the bottom. Rects are viewport based.
  const helpTipPosition = ({panel, trigger, tip, gap = 6, margin = 12}) => {
    const centre = trigger.left - panel.left + trigger.width / 2;
    const maxLeft = Math.max(margin, panel.width - tip.width - margin);
    const left = Math.min(Math.max(centre - tip.width / 2, margin), maxLeft);
    const below = trigger.top - panel.top + trigger.height + gap;
    const top = below + tip.height > panel.height - margin
      ? Math.max(margin, trigger.top - panel.top - gap - tip.height)
      : below;
    return {left: Math.round(left), top: Math.round(top)};
  };

  // Loss per device pair from the measurement chains, one entry per pair with
  // a < b. Two chains over the same pair add up. Segments inside one device
  // and unavailable segments carry no loss on the map.
  const segmentLosses = chains => {
    const sums = new Map();
    for (const chain of chains || []) {
      const deviceOf = new Map((chain.points || []).map(point => [point.entity_id, point.device_id]));
      for (const segment of chain.segments || []) {
        const from = deviceOf.get(segment.from);
        const to = deviceOf.get(segment.to);
        if (!segment.available || !from || !to || from === to) continue;
        const [a, b] = from < to ? [from, to] : [to, from];
        const key = `${a}::${b}`;
        sums.set(key, {a, b, lossW: (sums.get(key) ? sums.get(key).lossW : 0) + (Number(segment.loss_w) || 0)});
      }
    }
    return [...sums.values()];
  };

  // Findings of the measurement chains on the devices they touch. A finding
  // between two devices marks both and makes one pair (a < b). A frozen value
  // or a section inside one device marks that device only, no pair.
  const chainFindings = chains => {
    const byDevice = new Map();
    const pairs = new Map();
    for (const chain of chains || []) {
      const deviceOf = new Map((chain.points || []).map(point => [point.entity_id, point.device_id]));
      for (const finding of chain.findings || []) {
        const from = deviceOf.get(finding.from);
        if (!from) continue;
        const to = finding.to ? deviceOf.get(finding.to) : from;
        const item = {chain, finding};
        for (const id of new Set([from, to].filter(Boolean))) byDevice.set(id, [...(byDevice.get(id) || []), item]);
        if (to && to !== from) {
          const [a, b] = from < to ? [from, to] : [to, from];
          pairs.set(`${a}::${b}`, {a, b});
        }
      }
    }
    return {byDevice, pairs: [...pairs.values()]};
  };

  window.DeviceMapModel = {
    DEFAULT_LAYERS, DEFAULT_WIRING_TYPES, PENDING_LAYERS, ROLE_META, SPEED_SECONDS, DASH_PATTERN, DASH_CYCLE,
    formatPower, balanceValueText, deviceEnergy, deviceHealth, nodeValueText, substituteNote, ringSpec, relatedIds,
    childrenIndex, segmentLosses, chainFindings, edgeFlow, speedBucket, flowWidth, flowLabel, flowColorToken,
    POWER_ROLES, OWN_ENERGY_DEVICE_ID, isEligibleUnit, isPowerUnit, roleOptions, baseAssignment, isDraftChange,
    panelRows, applyDrafts, assignmentPayload, normalizeAssignment,
    roleMeta, GROUP_PREFIX, isGroupId, membershipPairs, groupValueText, slugId, placeGroup, placeDevices, helpTipPosition,
    PLACE_STEP_X, PLACE_STEP_Y,
  };
})();
