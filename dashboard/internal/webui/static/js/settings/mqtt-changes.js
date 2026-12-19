// Change model of the MQTT page for the save bar. broker() and bridge() list
// what differs from the saved state, each entry as {key, label, from, to}.
// A password only says that it changed, its text never appears in an entry.
// Pure data work, no DOM. Loaded before mqtt.page.js.
(() => {
  const t = (key, params) => (window.I18n ? window.I18n.t(key, params) : key);
  const valueText = (value) => window.SaveBar.valueText(value);
  const CHANGED = () => t('save_bar.changed');

  // Port as a number, so '1883' and 1883 count as the same value.
  const port = (value) => Number(value) || 0;
  const text = (value) => String(value || '');

  const broker = (saved, form) => {
    const was = saved || {};
    const now = form || {};
    const out = [];
    if (text(was.host) !== text(now.host)) {
      out.push({ key: 'broker.host', label: t('mqtt.broker.address.label'), from: valueText(was.host), to: valueText(now.host) });
    }
    if (port(was.port) !== port(now.port)) {
      out.push({ key: 'broker.port', label: t('mqtt.port.label'), from: valueText(port(was.port)), to: valueText(port(now.port)) });
    }
    if (text(was.username) !== text(now.username)) {
      out.push({ key: 'broker.username', label: t('mqtt.username.label'), from: valueText(was.username), to: valueText(now.username) });
    }
    if (now.password) {
      out.push({ key: 'broker.password', label: t('mqtt.password.label'), to: CHANGED() });
    }
    return out;
  };

  // The bridge fields in the order of the form: form field, label key, kind.
  const BRIDGE_FIELDS = [
    ['name', 'bridge.name.label', 'text'],
    ['address', 'bridge.address.label', 'text'],
    ['port', 'bridge.port.label', 'number'],
    ['remote_client_id', 'bridge.remote_client_id.label', 'text'],
    ['remote_username', 'bridge.remote_username.label', 'text'],
    ['restart_timeout', 'bridge.restart_timeout.label', 'number'],
    ['keepalive_seconds', 'bridge.keepalive.label', 'number'],
    ['enabled', 'bridge.enabled.label', 'bool'],
    ['try_private', 'bridge.try_private.label', 'bool'],
    ['start_type_auto', 'bridge.start_type_auto.label', 'bool'],
    ['cleansession', 'bridge.cleansession.label', 'bool'],
  ];

  const normal = (value, kind) => {
    if (kind === 'bool') return Boolean(value);
    if (kind === 'number') return Number(value) || 0;
    return text(value);
  };

  // Topics as the request sends them, so the order of the keys does not matter.
  const topicsKey = (topics) => JSON.stringify((topics || []).map((topic) => [
    text(topic.pattern), text(topic.direction), Number(topic.qos) || 0, text(topic.comment),
  ]));

  const bridge = (saved, form, password) => {
    const was = saved || {};
    const now = form || {};
    const out = [];
    for (const [field, labelKey, kind] of BRIDGE_FIELDS) {
      const before = normal(was[field], kind);
      const after = normal(now[field], kind);
      if (before === after) continue;
      out.push({ key: `bridge.${field}`, label: t(labelKey), from: valueText(before), to: valueText(after) });
    }

    const savedTopics = was.topics || [];
    const nowTopics = now.topics || [];
    if (savedTopics.length !== nowTopics.length) {
      out.push({ key: 'bridge.topics', label: t('bridge.topics.title'), from: String(savedTopics.length), to: String(nowTopics.length) });
    } else if (topicsKey(savedTopics) !== topicsKey(nowTopics)) {
      out.push({ key: 'bridge.topics', label: t('bridge.topics.title'), to: CHANGED() });
    }

    if (password) {
      out.push({ key: 'bridge.remote_password', label: t('bridge.remote_password.label'), to: CHANGED() });
    }
    return out;
  };

  window.MqttChanges = { broker, bridge };
})();
