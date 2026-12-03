// Read-only plant view on the energy tab: the device map arrangement with
// the energy and balance layers fixed on, no dragging, no panel. Clicking a
// device flashes its rows in the role table, clicking a row highlights the
// device. Spec section "Energie-Tab". The renderer lives in devicemap-live.js,
// this file only configures it.
(() => {
  const LAYERS = Object.freeze({wiring: false, energy: true, balance: true, data: false});
  // Role edges are opt-in on the plant view, remembered per browser.
  const ROLE_EDGES_KEY = 'energy-plant-role-edges';
  const readRoleEdges = () => {
    try { return window.localStorage.getItem(ROLE_EDGES_KEY) === '1'; } catch (error) { return false; }
  };
  const writeRoleEdges = on => {
    try { window.localStorage.setItem(ROLE_EDGES_KEY, on ? '1' : '0'); } catch (error) { /* the choice lasts for this page only */ }
  };

  const PLANT_CONFIG = {
    layers: () => LAYERS,
    roleEdges: c => c.roleEdgesOn,
    automationLinks: () => undefined,
    edgeStyle: () => '',
    widthByPower: () => '',
    isActive: () => {
      const panel = document.getElementById('energy-panel');
      return Boolean(panel && panel.classList.contains('active')) && document.visibilityState === 'visible';
    },
    onNodeTap: (c, id) => {
      c.setFocus(id);
      const model = window.DeviceMapModel;
      if (model.isGroupId(id)) {
        window.dispatchEvent(new CustomEvent('energy-focus-group', {detail: {id: id.slice(model.GROUP_PREFIX.length)}}));
        return;
      }
      const device = c.devices.find(candidate => candidate.id === id);
      if (!device) return;
      const ids = (device.entities || []).filter(entity => model.isEligibleUnit(entity.unit_of_measurement)).map(entity => entity.unique_id);
      if (ids.length) window.dispatchEvent(new CustomEvent('energy-focus-rows', {detail: {ids}}));
    },
  };

  const method = fn => ({value: fn, writable: true, enumerable: true, configurable: true});

  const energyPlantView = () => {
    const core = window.DeviceMapLive.create(PLANT_CONFIG);
    const coreLoad = core.load;
    const coreDestroy = core.destroy;
    let offFocus = null;
    return Object.defineProperties({}, {
      ...Object.getOwnPropertyDescriptors(core),
      roleEdgesOn: {value: false, writable: true, enumerable: true, configurable: true},
      load: method(function load() {
        if (!offFocus) {
          const onFocus = event => this.focusEntity((event.detail || {}).entityId);
          window.addEventListener('energy-plant-focus', onFocus);
          offFocus = () => window.removeEventListener('energy-plant-focus', onFocus);
          this.roleEdgesOn = readRoleEdges();
        }
        return coreLoad.call(this);
      }),
      destroy: method(function destroy() {
        if (offFocus) { offFocus(); offFocus = null; }
        coreDestroy.call(this);
      }),
      // Switch in the plant head. The edges are rebuilt in place, the
      // arrangement and the flows stay as they are.
      toggleRoleEdges: method(function toggleRoleEdges(on) {
        this.roleEdgesOn = Boolean(on);
        writeRoleEdges(this.roleEdgesOn);
        this.applyEnergy();
      }),
      focusEntity: method(function focusEntity(entityId) {
        const device = this.devices.find(candidate => (candidate.entities || []).some(entity => entity.unique_id === entityId));
        if (device) this.setFocus(device.id);
      }),
    });
  };

  const register = () => {
    if (window.Alpine) window.Alpine.data('energyPlantView', energyPlantView);
  };
  if (window.Alpine) register(); else document.addEventListener('alpine:init', register, {once: true});
})();
