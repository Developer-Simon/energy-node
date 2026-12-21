// Pure change model of the settings page Home Assistant. No DOM, no fetch.
(() => {
  // Must stay word for word in sync with nodeagent.Metrics, see
  // webui.TestMetricKeysMatchNodeagent (it reads this file after Task 6).
  const METRIC_KEYS = ['cpu_temp', 'cpu_load', 'ram', 'disk', 'wifi_signal', 'undervoltage', 'throttled', 'last_boot', 'ip_address', 'mosquitto', 'tailscale', 'apt_updates'];

  const sorted = (list) => [...(list || [])].sort();
  const snapshot = (s) => ({
    httpActions: Boolean(s.httpActions),
    port: Boolean(s.port),
    energyDevice: Boolean(s.energyDevice),
    chains: Boolean(s.chains),
    sensors: { ...(s.sensors || {}) },
    metrics: { ...(s.metrics || {}) },
    presets: s.presets ? { admin: sorted(s.presets.admin), user: sorted(s.presets.user) } : null,
  });

  // changes lists what differs, in the order of the page. Values stay raw
  // (booleans, role lists), the page turns them into text.
  const changes = (base, now) => {
    if (!base || !now) return [];
    const out = [];
    const flag = (key, field) => { if (base[field] !== now[field]) out.push({ key, from: base[field], to: now[field] }); };
    flag('companion_http', 'httpActions');
    flag('companion_port', 'port');
    flag('energy_device', 'energyDevice');
    flag('chain_sensors', 'chains');
    for (const key of Object.keys(now.sensors)) {
      if (base.sensors[key] !== now.sensors[key]) out.push({ key: `sensor:${key}`, from: base.sensors[key], to: now.sensors[key] });
    }
    for (const key of METRIC_KEYS) {
      if (base.metrics[key] !== now.metrics[key]) out.push({ key: `metric:${key}`, from: base.metrics[key], to: now.metrics[key] });
    }
    if (base.presets && now.presets) {
      for (const id of ['admin', 'user']) {
        if (JSON.stringify(base.presets[id]) !== JSON.stringify(now.presets[id])) out.push({ key: `preset:${id}`, from: base.presets[id], to: now.presets[id] });
      }
    }
    return out;
  };

  // requests says which endpoints a save needs and with which body. stored is
  // what the server had at load time: energy_sensors and metrics keep keys the
  // page does not show.
  const requests = (base, now, stored) => {
    const keys = new Set(changes(base, now).map((c) => c.key.split(':')[0]));
    const out = {};
    if (keys.has('companion_http')) out.companionHTTP = { enabled: now.httpActions };
    if (keys.has('companion_port')) out.companionPort = now.port;
    if (keys.has('energy_device') || keys.has('chain_sensors') || keys.has('sensor')) {
      out.energyDevice = {
        publish_energy_device: now.energyDevice,
        publish_chain_sensors: now.chains,
        energy_sensors: { ...((stored && stored.energy_sensors) || {}), ...now.sensors },
      };
    }
    if (keys.has('metric')) out.metrics = { ...((stored && stored.metrics) || {}), ...now.metrics };
    if (keys.has('preset')) out.haRoles = { admin: now.presets.admin, user: now.presets.user };
    return out;
  };

  // switchOffer says what the switch to Home Assistant shows: 'offer' (with a
  // card and a dot), 'quiet' (dismissed, card without emphasis), 'switched'
  // (the device source is Home Assistant after a switch) or 'none'. A missing
  // broker brings the offer back even after a dismissal.
  const switchOffer = (sw) => {
    if (!sw) return 'none';
    if (sw.source === 'ha' && sw.switched_at) return 'switched';
    if (!sw.offered) return 'none';
    if (sw.broker_missing) return 'offer';
    if (sw.dismissed) return 'quiet';
    return 'offer';
  };

  // switchDot is the hint on the tab Einstellungen and on the Home Assistant
  // settings entry: an offer the user may act on.
  const switchDot = (sw) => switchOffer(sw) === 'offer' && Boolean(sw.may_switch);

  window.HAModel = { METRIC_KEYS, snapshot, changes, requests, switchOffer, switchDot };
})();
