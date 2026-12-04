// Shared renderer core of the read-only device map arrangement. Used by the
// energy tab's plant view (energy-plant.js) and the device map card on the
// dashboard overview. window.DeviceMapLive.create(config) returns the state
// and methods of an Alpine.data component. The config decides what is drawn:
// layers, role edges, automation links, edge style, width by power. It also
// decides whether the component is active and what a node tap does. Every
// config function gets the component as its first argument. Spec section
// "Energie-Tab".
(() => {
  const t = (key, params) => (window.I18n ? window.I18n.t(key, params) : key);
  const requestJSON = async url => {
    const response = await fetch(`${window.__DASHBOARD_BASE_PATH__ || ''}${url}`);
    const body = await response.json().catch(() => ({}));
    if (!response.ok) throw new Error((body && body.message) || 'request failed');
    return body;
  };
  const REFRESH_MS = 1000;

  const create = config => {
    let cy = null;
    let labels = null;
    return {
      devices: [],
      deviceMap: {version: 2, nodes: [], edges: []},
      energy: null,
      groups: {},
      categories: {},
      iconMarkup: {},
      flows: null,
      focusId: null,
      empty: false,
      loading: false,
      _timer: null,
      _pending: false,
      _animator: null,
      _setTimeout: (fn, ms) => setTimeout(fn, ms),
      _offs: [],

      get view() {
        const stored = this.deviceMap.view || {};
        const view = {edge_style: 'curved', width_by_power: false, ...stored, layers: config.layers(this)};
        const edgeStyle = config.edgeStyle(this);
        if (edgeStyle) view.edge_style = edgeStyle;
        const widthByPower = config.widthByPower(this);
        if (widthByPower) view.width_by_power = widthByPower === 'on';
        const automation = config.automationLinks(this);
        if (automation !== undefined) view.hide_automation_links = !automation;
        return view;
      },

      async load() {
        if (!this._offs.length) {
          const on = (target, name, fn) => { target.addEventListener(name, fn); this._offs.push(() => target.removeEventListener(name, fn)); };
          on(window, 'registry-updated', () => this.onRegistryUpdated());
          on(window, 'energy-roles-changed', () => this.load());
          on(window, 'device-map-changed', () => this.load());
          const wake = () => setTimeout(() => this.flowAnimator().start(), 0);
          on(document, 'visibilitychange', wake);
          on(window, 'dashboard-panel-changed', () => {
            wake();
            // Back on the panel: the energy values went stale while it was hidden.
            if (this.isActive()) this.refreshEnergy();
          });
        }
        this.loading = true;
        try {
          const withFlows = Boolean(config.layers(this).data);
          const [devices, deviceMap, energy, roles, icons, flows] = await Promise.all([
            requestJSON('/api/v1/devices'),
            requestJSON('/api/v1/device/map').catch(() => null),
            requestJSON('/api/v1/energy').catch(() => null),
            requestJSON('/api/v1/energy/roles').catch(() => null),
            requestJSON('/api/v1/device/icons').catch(() => []),
            withFlows ? requestJSON('/api/v1/device/map/flows').catch(() => null) : null,
          ]);
          this.devices = devices || [];
          this.deviceMap = deviceMap || {version: 2, nodes: [], edges: []};
          this.energy = energy;
          this.groups = (roles && roles.groups) || {};
          this.categories = (roles && roles.categories) || {};
          this.iconMarkup = Object.fromEntries((Array.isArray(icons) ? icons : []).map(icon => [icon.name, icon.markup]));
          this.flows = flows;
          this.empty = this.devices.every(device => device.id === window.DeviceMapModel.OWN_ENERGY_DEVICE_ID);
          this.render();
        } finally {
          this.loading = false;
        }
      },

      destroy() {
        this._offs.forEach(off => off());
        this._offs = [];
        // A refresh still waiting in the window would fetch energy after the
        // map is gone.
        if (this._timer) { clearTimeout(this._timer); this._timer = null; }
        this._pending = false;
        this.flowAnimator().stop();
        if (labels) { labels.destroy(); labels = null; }
        if (cy) { cy.destroy(); cy = null; }
      },

      isActive() {
        return config.isActive(this);
      },

      onRegistryUpdated() {
        if (!this.isActive()) return;
        if (this._timer) { this._pending = true; return; }
        this.refreshEnergy();
        this._timer = this._setTimeout(() => {
          this._timer = null;
          if (this._pending) { this._pending = false; this.onRegistryUpdated(); }
        }, REFRESH_MS);
      },

      async refreshEnergy() {
        this.energy = await requestJSON('/api/v1/energy').catch(() => null);
        this.applyEnergy();
      },

      groupIds() {
        return Object.keys(this.groups).map(id => window.DeviceMapModel.GROUP_PREFIX + id);
      },

      balanceId() {
        return window.DeviceMapDataflow.balanceNodeId(new Set(this.devices.map(device => device.id)));
      },

      subDevices() {
        return window.DeviceMapSubDevices.list(this.deviceMap);
      },

      // Role edges from the devices (and sub-devices) to the balance node.
      roleEdgeList() {
        return window.DeviceMapDataflow.roleEdges(this.energy, this.balanceId(), this.deviceMap);
      },

      subIsOrphan(sub) {
        return window.DeviceMapSubDevices.isOrphan(sub, this.devices);
      },

      nodeIds() {
        return new Set([...this.devices.map(device => device.id), ...this.subDevices().map(sub => sub.id), ...this.groupIds(), this.balanceId()]);
      },

      // Also the nodes of the data flow layer (rules, services, stubs are
      // not in nodeIds, the flow edges end on them).
      baseNodeIds() {
        return new Set([...this.nodeIds(), ...this.flowNodes().map(node => node.id)]);
      },

      flowNodes() {
        return ((this.flows && this.flows.nodes) || []).map(node => ({
          id: node.virtual_id,
          kind: node.kind,
          name: node.label_key ? t(node.label_key) : node.label,
          node,
        }));
      },

      stubInfo() {
        return window.DeviceMapDataflow.stubs(this.flows, this.baseNodeIds());
      },

      // Entities with a sub-device are measured under the sub-device's ID, so
      // the meter keeps the ring of its other entities (as on the map page).
      energyByDevice() {
        return window.DeviceMapModel.deviceEnergy(window.DeviceMapSubDevices.remapSnapshot(this.energy, this.deviceMap));
      },

      // Value of a sub-device node: its entity's reading, or the hint when
      // the meter or the entity is gone.
      subValueText(sub, energy) {
        if (this.subIsOrphan(sub)) return t('devicemap.sub.missing');
        const device = this.devices.find(item => item.id === sub.device_id);
        const entities = ((device && device.entities) || []).filter(entity => entity && entity.unique_id === sub.entity_id);
        return window.DeviceMapModel.nodeValueText({entities}, energy.get(sub.id));
      },

      // Dashed ring in the colour of the first role, the sub-device icon, no
      // health dot (same spec as the map page).
      subSpec(sub, energy) {
        const entry = energy.get(sub.id);
        const role = entry && entry.primaryRole;
        return {
          segments: entry ? entry.roles.map(item => entry.meta[item].color) : [],
          icon: sub.icon ? `cat:${sub.icon}` : 'box',
          iconColor: role ? entry.meta[role].color : 'text-muted',
          health: 'unknown',
          subDevice: true,
          iconMarkup: this.iconMarkup[sub.icon] || '',
        };
      },

      wiringEdges() {
        const wiring = window.DeviceMapGraph.wiringElements({devices: this.devices, deviceMap: this.deviceMap, groups: this.groups, nodeIds: this.nodeIds(), energy: this.energyByDevice()});
        if (!this.view.hide_automation_links) return wiring;
        return wiring.filter(element => !window.DeviceMapDataflow.isAutomationLink({from: element.data.source, to: element.data.target}));
      },

      positions() {
        const model = window.DeviceMapModel;
        const df = window.DeviceMapDataflow;
        const snap = value => value;
        const positions = new Map((this.deviceMap.nodes || []).map(node => [node.device_id || node.virtual_id, {x: node.x, y: node.y}]));
        const all = () => [...positions.values()];
        // Same spots the device map would pick, so a device that is not yet
        // saved there does not land on the origin on top of another one.
        const anchors = this.devices.map(device => positions.get(device.id)).filter(Boolean);
        const balanceId = this.balanceId();
        const missing = this.devices.filter(device => !positions.has(device.id) && device.id !== balanceId).map(device => device.id);
        if (balanceId !== df.BALANCE_ID && !(this.deviceMap.nodes || []).some(node => node.device_id === balanceId) && positions.has(df.BALANCE_ID)) {
          positions.set(balanceId, positions.get(df.BALANCE_ID));
        }
        if (!positions.has(balanceId)) {
          const roleDevices = this.roleEdgeList().map(edge => positions.get(edge.from)).filter(Boolean);
          positions.set(balanceId, df.placeBalance({rolePositions: roleDevices, allPositions: all(), snap}));
        }
        for (const spot of model.placeDevices({ids: missing, allPositions: anchors, snap})) positions.set(spot.id, {x: spot.x, y: spot.y});
        // Sub-devices without a saved spot go right of their meter, or one step
        // right of the origin when the meter is gone (same rule as the map page).
        for (const sub of this.subDevices()) {
          if (positions.has(sub.id)) continue;
          const anchor = positions.get(sub.device_id) || {x: 0, y: 0};
          positions.set(sub.id, window.DeviceMapSubDevices.placeNew({anchor, taken: all(), snap: null}));
        }
        for (const [id, group] of Object.entries(this.groups)) {
          const nodeId = model.GROUP_PREFIX + id;
          if (positions.has(nodeId)) continue;
          const members = [...(group.members.devices || []), ...(group.members.groups || []).map(child => model.GROUP_PREFIX + child)];
          positions.set(nodeId, model.placeGroup({memberPositions: members.map(member => positions.get(member)).filter(Boolean), allPositions: all(), snap}));
        }
        // Data flow nodes and stubs, only while the data layer is on. Rules
        // hang under the automation device when it has a position.
        if (config.layers(this).data) {
          const edges = df.flowEdges(this.flows, this.baseNodeIds(), balanceId);
          const automation = positions.get('automation');
          const missingFlow = this.flowNodes().filter(node => !positions.has(node.id)).map(node => ({
            id: node.id,
            inputXs: edges.filter(edge => edge.to === node.id).map(edge => positions.get(edge.from)).filter(Boolean).map(position => position.x),
            anchor: node.kind === 'rule' && automation ? {x: automation.x, y: automation.y} : undefined,
          }));
          for (const spot of df.placeFlowNodes({nodes: missingFlow, allPositions: all(), snap})) positions.set(spot.id, {x: spot.x, y: spot.y});
          for (const stub of this.stubInfo().nodes) {
            const anchor = positions.get(stub.anchor);
            if (anchor) positions.set(stub.id, df.stubPosition(anchor, stub.unresolved.direction, stub.index));
          }
        }
        return positions;
      },

      // The note under a node on a substitute value, nothing for all others.
      substituteLabel(entry) {
        const nameOf = id => (this.devices.find(device => device.id === id) || {}).name || id;
        const note = window.DeviceMapModel.substituteNote(entry, nameOf);
        return note ? {note} : {};
      },

      colorOf() {
        const cache = {};
        return token => {
          if (!(token in cache)) cache[token] = window.DashboardTheme.color(token);
          return cache[token];
        };
      },

      // Data flow edges of the visible layers: role edges (switch on, see
      // the config), flow edges and stubs. Automation links follow the view.
      dataEdges() {
        const df = window.DeviceMapDataflow;
        const layers = config.layers(this);
        const nodeIds = this.nodeIds();
        const roles = config.roleEdges(this) ? this.roleEdgeList().filter(edge => nodeIds.has(edge.from)) : [];
        const flows = layers.data ? df.flowEdges(this.flows, this.baseNodeIds(), this.balanceId()) : [];
        const stubEdges = layers.data ? this.stubInfo().edges : [];
        // Role edges end at the balance node, so they show with the balance
        // or the data layer (the shared edgeVisible() rule covers balance only).
        const roleVisible = Boolean(layers.balance || layers.data);
        const edges = [...roles, ...flows, ...stubEdges].filter(edge => (edge.cat === 'role' ? roleVisible : df.edgeVisible(edge, layers)));
        return this.view.hide_automation_links ? edges.filter(edge => !df.isAutomationLink(edge)) : edges;
      },

      elements() {
        const model = window.DeviceMapModel;
        const graph = window.DeviceMapGraph;
        const df = window.DeviceMapDataflow;
        const layers = config.layers(this);
        const energy = this.energyByDevice();
        const colorOf = this.colorOf();
        const positions = this.positions();
        const withPosition = (element, id) => (positions.get(id) ? {...element, position: positions.get(id)} : element);
        const balanceId = this.balanceId();
        const devices = this.devices.map(device => withPosition({
          data: {id: device.id, name: device.name || device.id,
            svg: device.id === balanceId
              ? window.DeviceMapNodeSvg.virtualDataUri('balance', colorOf)
              : window.DeviceMapNodeSvg.dataUri(model.ringSpec(energy.get(device.id), model.deviceHealth(device), (device.entities || []).length > 0, this.iconMarkup), colorOf)},
        }, device.id));
        const subs = this.subDevices().map(sub => withPosition({
          data: {id: sub.id, name: sub.label || sub.id, svg: window.DeviceMapNodeSvg.dataUri(this.subSpec(sub, energy), colorOf)},
          classes: this.subIsOrphan(sub) ? 'devicemap-sub devicemap-sub-orphan' : 'devicemap-sub',
        }, sub.id));
        const groups = Object.entries(this.groups).map(([id, group]) => withPosition({
          data: {id: model.GROUP_PREFIX + id, name: group.label, svg: window.DeviceMapNodeSvg.groupDataUri(colorOf)}, classes: 'devicemap-group',
        }, model.GROUP_PREFIX + id));
        const virtualKinds = [
          ...(balanceId === df.BALANCE_ID && (layers.balance || layers.data) ? [{id: df.BALANCE_ID, kind: 'balance', name: t('devicemap.balance.name')}] : []),
          ...(layers.data ? this.flowNodes().map(node => ({id: node.id, kind: node.kind, name: node.name})) : []),
          ...(layers.data ? this.stubInfo().nodes.map(stub => ({id: stub.id, kind: 'stub', name: t('devicemap.stub.name')})) : []),
        ];
        const virtual = graph.virtualElements({kinds: virtualKinds, positions, colorOf});
        const wiring = this.wiringEdges();
        const flows = layers.energy ? graph.flowElements({pairs: graph.pairsOf(wiring), energy, view: this.view, edgeProps: this.deviceMap.edge_props}) : [];
        return [...devices, ...subs, ...groups, ...virtual, ...wiring, ...flows, ...graph.dataEdgeElements(this.dataEdges())];
      },

      labelItems() {
        const model = window.DeviceMapModel;
        const energy = this.energyByDevice();
        const {children, dirOf} = window.DeviceMapWiring.flowContext(window.DeviceMapGraph.pairsOf(this.wiringEdges()), this.deviceMap.edge_props, energy);
        const df = window.DeviceMapDataflow;
        const balanceId = this.balanceId();
        const balanceText = model.balanceValueText(this.energy && this.energy.balance);
        return [
          ...this.devices.map(device => ({id: device.id, name: device.name || device.id,
            value: device.id === balanceId ? balanceText : model.nodeValueText(device, energy.get(device.id)),
            ...this.substituteLabel(energy.get(device.id))})),
          ...this.subDevices().map(sub => ({id: sub.id, name: sub.label || sub.id, value: this.subValueText(sub, energy)})),
          ...Object.entries(this.groups).map(([id, group]) => ({id: model.GROUP_PREFIX + id, name: group.label, value: model.groupValueText(model.edgeFlow(model.GROUP_PREFIX + id, energy, children, {dirOf}))})),
          ...(balanceId === df.BALANCE_ID ? [{id: df.BALANCE_ID, name: t('devicemap.balance.name'), value: balanceText}] : []),
        ];
      },

      reducedMotion() {
        return Boolean(window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches);
      },

      graphStyle() {
        const theme = window.DashboardTheme.colors({line: 'border', accent: 'accent', labelStrong: 'text-strong', panel: 'panel', info: 'info-line', faint: 'text-faint', warn: 'warn-line', subtle: 'text-subtle'});
        const colorOf = this.colorOf();
        const style = window.DeviceMapGraph.style({view: this.view, theme, color: token => colorOf(token), reducedMotion: this.reducedMotion()});
        return config.extraStyle ? [...style, ...config.extraStyle(this, theme)] : style;
      },

      flowAnimator() {
        if (!this._animator) {
          this._animator = window.DeviceMapGraph.createFlowAnimator({
            getCy: () => cy,
            shouldAnimate: () => this.isActive() && !this.reducedMotion(),
            requestFrame: fn => (window.requestAnimationFrame ? window.requestAnimationFrame(fn) : null),
            cancelFrame: id => { if (window.cancelAnimationFrame) window.cancelAnimationFrame(id); },
          });
        }
        return this._animator;
      },

      render() {
        if (!this.$refs.canvas || typeof window.cytoscape !== 'function') return;
        if (cy) cy.destroy();
        const hasPositions = (this.deviceMap.nodes || []).length > 0;
        cy = window.cytoscape({
          container: this.$refs.canvas,
          elements: this.elements(),
          style: this.graphStyle(),
          layout: hasPositions ? {name: 'preset', fit: true, padding: 24} : {name: 'breadthfirst', directed: true, padding: 24},
          autoungrabify: true,
          userZoomingEnabled: false,
          userPanningEnabled: false,
          boxSelectionEnabled: false,
        });
        cy.on('tap', 'node', event => this.onNodeTap(event.target.id()));
        cy.on('tap', event => { if (event.target === cy) this.setFocus(null); });
        if (this.$refs.labels && !labels) labels = window.DeviceMapLabels.create(this.$refs.labels);
        if (labels) {
          labels.update(this.labelItems());
          cy.on('render', () => labels.sync(cy));
          labels.sync(cy);
        }
        this.flowAnimator().start();
        if (config.onRendered) config.onRendered(this, cy);
      },

      applyEnergy() {
        if (!cy) return;
        // A value change rebuilds the elements but keeps the instance, like
        // the device map's applyEnergy(): nodes get new images, flows and
        // role edges are replaced.
        const fresh = new Map(this.elements().map(element => [element.data.id, element]));
        cy.batch(() => {
          cy.nodes().forEach(node => { const next = fresh.get(node.id()); if (next && next.data.svg) node.data('svg', next.data.svg); });
          cy.edges('.devicemap-flow, .devicemap-data').remove();
          for (const element of fresh.values()) {
            if (element.classes && /devicemap-(flow|data)/.test(element.classes)) cy.add({group: 'edges', ...element});
          }
        });
        if (labels) { labels.update(this.labelItems()); labels.sync(cy); }
        if (this.focusId) this.setFocus(this.focusId);
        this.flowAnimator().start();
      },

      setFocus(id) {
        this.focusId = id;
        const df = window.DeviceMapDataflow;
        const layers = config.layers(this);
        // Same role edge rule as dataEdges(): balance or data shows them.
        const focusLayers = {...layers, balance: Boolean(layers.balance || layers.data)};
        const related = id ? df.relatedFocus(id, {wiringPairs: window.DeviceMapGraph.pairsOf(this.wiringEdges()), dataEdges: this.dataEdges(), layers: focusLayers}) : null;
        if (labels) labels.setDimmed(related ? related.nodes : null);
        if (!cy) return;
        cy.batch(() => {
          cy.elements().removeClass('devicemap-dimmed devicemap-focused');
          if (!related) return;
          cy.nodes().forEach(node => { if (!related.nodes.has(node.id())) node.addClass('devicemap-dimmed'); });
          cy.edges().forEach(edge => {
            if (!(related.nodes.has(edge.data('source')) && related.nodes.has(edge.data('target')))) edge.addClass('devicemap-dimmed');
          });
          cy.getElementById(id).addClass('devicemap-focused');
        });
      },

      onNodeTap(id) {
        config.onNodeTap(this, id);
      },

      // The rendered Cytoscape instance and the label overlay, null before
      // the first render and after destroy().
      cy() {
        return cy;
      },

      labels() {
        return labels;
      },
    };
  };

  window.DeviceMapLive = {create};
})();
