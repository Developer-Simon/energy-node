// Pure model of the system page. It converts config.json into the flat form
// and back, works out the change set, and lists the installed services and the
// path and program rows. Only keys and values here, no user text and no DOM.
(() => {
  const DEFAULT_BATTERY_SAVE_S = 300;
  const DEFAULT_WEBHOOK_PORT = 8082;

  // Seconds in the largest even unit, a remainder follows in seconds.
  const duration = (seconds) => {
    const n = Number(seconds);
    if (n >= 3600 && n % 3600 === 0) return [{ value: n / 3600, unit: 'h' }];
    if (n >= 60) {
      const minutes = Math.floor(n / 60);
      const rest = n % 60;
      return rest ? [{ value: minutes, unit: 'min' }, { value: rest, unit: 's' }] : [{ value: minutes, unit: 'min' }];
    }
    return [{ value: n, unit: 's' }];
  };

  // Flat form keys from the config. A key appears only when its value exists,
  // except the named defaults.
  const toForm = (config, timezone) => {
    const d = config.dashboard;
    const tls = d.tls || {};
    const form = {};
    const put = (key, value) => { if (value !== undefined) form[key] = value; };
    const text = (value) => (value === undefined ? undefined : String(value));

    put('system.timezone', timezone);
    put('logging.level', config.logging && config.logging.level);
    put('dashboard.bind_address', d.bind_address);
    put('dashboard.port', text(d.port));
    form['dashboard.companion_enabled'] = d.companion_enabled !== false;
    form['dashboard.https'] = Boolean(tls.cert_file || tls.key_file);
    put('dashboard.tls.cert_file', d.tls ? tls.cert_file : undefined);
    put('dashboard.tls.key_file', d.tls ? tls.key_file : undefined);
    put('dashboard.node_device_name', d.node_device_name);
    put('node.poll', d.node_poll_interval_s);
    put('node.diag', d.node_diagnostic_poll_multiplier);

    const services = config.services || {};
    for (const [id, s] of Object.entries(services)) {
      put(`${id}.poll`, s.poll_interval_s);
      put(`${id}.diag`, s.diagnostic_poll_multiplier);
      put(`${id}.timeout`, s.http_timeout_s);
    }
    if (services.battery_soc) {
      form['battery_soc.save'] = services.battery_soc.state_save_interval_s ?? DEFAULT_BATTERY_SAVE_S;
    }
    if (services.shelly) {
      form['shelly.webhook'] = Boolean(services.shelly.webhook_enabled);
      form['shelly.webhook_port'] = String(services.shelly.webhook_port ?? DEFAULT_WEBHOOK_PORT);
    }
    return form;
  };

  // Where each form key lives in config.json: [section path, field name, kind].
  const TARGETS = {
    'logging.level': [['logging'], 'level', 'text'],
    'dashboard.bind_address': [['dashboard'], 'bind_address', 'text'],
    'dashboard.port': [['dashboard'], 'port', 'number'],
    'dashboard.companion_enabled': [['dashboard'], 'companion_enabled', 'bool'],
    'dashboard.tls.cert_file': [['dashboard', 'tls'], 'cert_file', 'text'],
    'dashboard.tls.key_file': [['dashboard', 'tls'], 'key_file', 'text'],
    'dashboard.node_device_name': [['dashboard'], 'node_device_name', 'text'],
    'node.poll': [['dashboard'], 'node_poll_interval_s', 'number'],
    'node.diag': [['dashboard'], 'node_diagnostic_poll_multiplier', 'number'],
    'battery_soc.save': [['services', 'battery_soc'], 'state_save_interval_s', 'number'],
    'shelly.webhook': [['services', 'shelly'], 'webhook_enabled', 'bool'],
    'shelly.webhook_port': [['services', 'shelly'], 'webhook_port', 'number'],
  };
  const SERVICE_FIELDS = { poll: 'poll_interval_s', diag: 'diagnostic_poll_multiplier', timeout: 'http_timeout_s' };

  // The place of a key in config.json, or null when the key is not written.
  const targetOf = (key) => {
    if (TARGETS[key]) return TARGETS[key];
    const dot = key.indexOf('.');
    const field = dot > 0 ? SERVICE_FIELDS[key.slice(dot + 1)] : undefined;
    return field ? [['services', key.slice(0, dot)], field, 'number'] : null;
  };

  // Form values as config.json holds them: numbers as numbers, "8080" becomes 8080.
  const coerce = (value, kind) => {
    if (kind === 'number') return Number(value);
    if (kind === 'bool') return Boolean(value);
    return String(value);
  };

  // The HTTPS switch off empties both paths, on restores the saved paths.
  const withHttps = (form, saved, on) => ({
    ...form,
    'dashboard.https': on,
    'dashboard.tls.cert_file': on ? saved['dashboard.tls.cert_file'] : '',
    'dashboard.tls.key_file': on ? saved['dashboard.tls.key_file'] : '',
  });

  // A deep copy of config with only the fields that differ from saved. The
  // timezone is not part of config.json. Values compare as text, so "8080"
  // and 8080 count as no change.
  const applyChanges = (config, saved, form) => {
    const next = JSON.parse(JSON.stringify(config));
    for (const key of Object.keys(form)) {
      if (key === 'system.timezone' || key === 'dashboard.https') continue;
      if (String(form[key]) === String(saved[key])) continue;
      const target = targetOf(key);
      if (!target) continue;
      const [sections, field, kind] = target;
      let node = next;
      for (const section of sections) {
        node[section] = node[section] || {};
        node = node[section];
      }
      node[field] = coerce(form[key], kind);
    }
    return next;
  };

  // The services of the installation. Installed ones come first, on before
  // off, then by id. HA services count as on. Without a record every service is on.
  const installation = (config) => {
    const haOf = (id) => id.startsWith('ha_');
    const recorded = config.installed_services !== undefined;
    const map = new Map();
    if (recorded) {
      for (const [id, on] of Object.entries(config.installed_services)) map.set(id, { id, on: Boolean(on), ha: haOf(id) });
    }
    for (const id of Object.keys(config.services || {})) {
      if (!recorded || haOf(id)) map.set(id, { id, on: true, ha: haOf(id) });
    }
    const services = [...map.values()].sort((a, b) => (b.on - a.on) || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0));
    const mqtt = config.mqtt || {};
    return {
      services,
      recorded,
      broker: { host: mqtt.host, port: mqtt.port, username: mqtt.username },
      admin: config.dashboard.admin_username,
    };
  };

  const places = (config) => {
    const p = config.paths || {};
    const mqtt = config.mqtt || {};
    const d = config.dashboard;
    const path = (labelKey, value) => ({ labelKey, value, copy: true });
    const runtime = p.runtime_dir
      ? path('system.row.runtime_dir', p.runtime_dir)
      : { labelKey: 'system.row.runtime_dir', valueKey: 'system.row.runtime_dir_inside' };
    return [
      { key: 'folders', rows: [
        path('system.row.devices_dir', p.devices_dir),
        path('system.row.data_dir', p.data_dir),
        runtime,
      ] },
      { key: 'passwords', rows: [
        path('system.row.mqtt_password', mqtt.password_file),
        path('system.row.admin_password', d.admin_password_file),
      ] },
    ];
  };

  const programs = (config) => {
    const d = config.dashboard;
    const tailscale = config.tailscale || {};
    const tinytuya = config.tinytuya || {};
    const path = (labelKey, value) => ({ labelKey, value, copy: true });
    const wait = (labelKey, seconds) => ({ labelKey, seconds });
    return [
      { key: 'paths', rows: [
        path('system.row.action_helper', d.system_action_helper),
        path('system.row.tailscale_bin', tailscale.bin),
        path('system.row.tuya_python', tinytuya.probe_python),
        path('system.row.tuya_script', tinytuya.probe_script),
      ] },
      { key: 'waits', rows: [
        wait('system.row.tailscale', tailscale.status_timeout_s),
        wait('system.row.tuya_probe', tinytuya.probe_timeout_s),
      ] },
      { key: 'mqtt', rows: [
        path('system.row.client_id', d.client_id),
        path('system.row.bridge_file', d.mosquitto_bridge_target),
      ] },
    ];
  };

  window.SystemModel = { duration, toForm, applyChanges, withHttps, installation, places, programs };
})();
