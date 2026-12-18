(() => {
  'use strict'; // i18n-ignore

  const t = (key, params) => (window.I18n ? window.I18n.t(key, params) : key);

  // Generic JSON-Schema form engine. Extracted from config.page.js so the
  // Systemkonfiguration on the Einstellungsseite renders the same widgets.
  // Everything config-specific (MQTT-Topic pickers, Shelly presets, battery
  // voltage helpers, *_json_key linking) is injected through ctx.hooks; a
  // plain caller passes { hooks: {} } and gets object/array/primitive fields.
  //
  // Supports JSON Schema 2020-12 if/then/else inside allOf: conditional fields
  // exist only in branch schemas, are rendered once and hidden until their
  // branch activates. readNode skips hidden fields, so they won't be saved
  // unless reactivated. This keeps a typed value ready in case the operator
  // switches back.
  //
  //   ctx = {
  //     motionOK: () => boolean,                       // optional
  //     hooks: {                                       // every entry optional
  //       control:         ({schema,key,required,displayedValue,node}) => Element | {control,datalist} | null,
  //       afterObject:     (objectNode, schema, value) => void,
  //       arrayItemHeader: (headerEl, {itemSchema,itemValue,itemEl,key,label}) => void,
  //       onDirty:         () => void,
  //     },
  //   }

  const defaultMotionOK = () =>
    typeof window !== 'undefined' &&
    typeof window.matchMedia === 'function' &&
    !window.matchMedia('(prefers-reduced-motion: reduce)').matches;

  const titleFor = (schema, fallback) => schema.title || schema.description || fallback;

  const numericStep = (schema) => {
    const multiple = Number(schema.multipleOf);
    if (Number.isFinite(multiple) && multiple > 0) {
      // HTML anchors `step` at `min`, JSON Schema anchors `multipleOf` at
      // zero - only pass it through when both agree.
      const bound = schema.minimum ?? schema.exclusiveMinimum;
      if (bound === undefined || Number.isInteger(bound / multiple)) return String(multiple);
      return 'any';
    }
    // Without step="any" the browser default step=1 rejects every decimal,
    // which silently blocked saving numbers such as 0.98.
    return schema.type === 'integer' ? '1' : 'any';
  };

  const exclusiveBound = (bound, type, direction) => {
    // HTML has no exclusive bounds. For integers the exclusive bound maps
    // exactly onto the neighbouring value; for decimals the bound itself
    // stays as a coarse hint and the server validator rejects the boundary.
    if (type !== 'integer') return bound;
    return direction > 0 ? Math.floor(bound) + 1 : Math.ceil(bound) - 1;
  };

  // A field the schema pins to exactly one value - const, a one-entry enum,
  // or a numeric range with minimum === maximum (e.g. schema_version). It is
  // rendered but locked: an editable box that can only hold one value is a
  // trap. Returns the pinned value, or undefined when the field is free.
  const singleValueOf = (schema) => {
    if (schema.const !== undefined) return schema.const;
    if (Array.isArray(schema.enum) && schema.enum.length === 1) return schema.enum[0];
    if ((schema.type === 'integer' || schema.type === 'number') &&
        schema.minimum !== undefined && schema.minimum === schema.maximum) {
      return schema.minimum;
    }
    return undefined;
  };

  function primitiveControl(ctx, schema, value, label, key, required) {
    const node = document.createElement('div');
    node.className = 'schema-node';
    node.dataset.schemaType = schema.type || 'string';
    if (key) node.dataset.schemaKey = key;
    node.dataset.schemaRequired = required ? 'true' : 'false';
    // The default a condition sees for a field left on it: saving omits the
    // field, and the service then applies this very value.
    if (schema.default !== undefined) node.dataset.schemaDefaultValue = JSON.stringify(schema.default);
    const defaulted = (value === undefined || value === null) && schema.default !== undefined;
    const locked = singleValueOf(schema);
    let displayedValue = defaulted ? schema.default : value;
    if (locked !== undefined && (displayedValue === undefined || displayedValue === null)) {
      displayedValue = locked;
    }
    const caption = document.createElement('label');
    caption.textContent = label;
    if (required) {
      const marker = document.createElement('span');
      marker.className = 'schema-required';
      marker.textContent = ' *';
      caption.append(marker);
    }
    node.append(caption);
    let control;
    let datalist = null;
    const hooked = ctx.hooks && ctx.hooks.control &&
      ctx.hooks.control({ schema, key, required, displayedValue, node });
    if (hooked) {
      control = hooked.control || hooked;
      datalist = hooked.datalist || null;
    } else if (Array.isArray(schema.enum)) {
      control = document.createElement('select');
      if (!required) control.add(new Option('', ''));
      schema.enum.forEach(item => control.add(new Option(String(item), String(item), false, item === displayedValue)));
    } else if (schema.type === 'boolean') {
      control = document.createElement('input');
      control.type = 'checkbox';
    } else {
      control = document.createElement('input');
      const numeric = schema.type === 'integer' || schema.type === 'number';
      control.type = numeric ? 'number' : 'text';
      if (numeric) control.step = numericStep(schema);
    }
    control.className = 'schema-control';
    if (locked !== undefined && schema.type !== 'boolean') {
      // readOnly keeps an <input> in the submitted form and readable by
      // readNode; <select> ignores readOnly, so lean on its single option.
      if (control.tagName === 'SELECT') control.setAttribute('aria-readonly', 'true');
      else control.readOnly = true;
      control.classList.add('schema-readonly');
      node.dataset.schemaLocked = 'true';
    }
    if (defaulted) {
      control.classList.add('schema-default');
      node.dataset.schemaDefault = 'true';
    }
    const clearDefault = () => {
      if (node.dataset.schemaDefault !== 'true') return;
      node.dataset.schemaDefault = 'false';
      control.classList.remove('schema-default');
    };
    control.addEventListener('input', clearDefault);
    control.addEventListener('change', clearDefault);
    if (required && schema.type !== 'boolean') control.required = true;
    if (schema.minLength !== undefined) control.minLength = schema.minLength;
    if (schema.minimum !== undefined) control.min = schema.minimum;
    else if (schema.exclusiveMinimum !== undefined) control.min = exclusiveBound(schema.exclusiveMinimum, schema.type, 1);
    if (schema.maximum !== undefined) control.max = schema.maximum;
    else if (schema.exclusiveMaximum !== undefined) control.max = exclusiveBound(schema.exclusiveMaximum, schema.type, -1);
    if (schema.type === 'boolean') {
      node.dataset.booleanUnset = displayedValue === undefined || displayedValue === null ? 'true' : 'false';
      control.checked = Boolean(displayedValue);
      const wrapper = document.createElement('div');
      wrapper.className = 'boolean-control';
      // Native checkbox stays the value carrier (readNode reads control.checked);
      // the look is the switch from base.css - it needs the wrapping <label>,
      // otherwise it renders but does not toggle.
      const toggle = document.createElement('label');
      toggle.className = 'settings-toggle';
      const track = document.createElement('span');
      track.className = 'settings-toggle-track';
      const thumb = document.createElement('span');
      thumb.className = 'settings-toggle-thumb';
      track.append(thumb);
      toggle.append(control, track);
      wrapper.append(toggle);
      if (!required) {
        const reset = document.createElement('button');
        reset.type = 'button';
        reset.className = 'boolean-reset';
        reset.textContent = t('schema_form.reset');
        reset.hidden = node.dataset.booleanUnset === 'true';
        reset.addEventListener('click', () => {
          control.checked = false;
          node.dataset.booleanUnset = 'true';
          reset.hidden = true;
          node.dispatchEvent(new Event('schema-reset', { bubbles: true }));
        });
        control.addEventListener('change', () => {
          node.dataset.booleanUnset = 'false';
          reset.hidden = false;
        });
        wrapper.append(reset);
      }
      node.append(wrapper);
    } else {
      if (displayedValue !== undefined && displayedValue !== null) control.value = displayedValue;
      node.append(control);
      if (datalist) node.append(datalist);
    }
    if (schema.description) {
      const help = document.createElement('p');
      help.className = 'schema-help';
      help.textContent = schema.description;
      node.append(help);
    }
    return node;
  }

  // --- Conditional entries (JSON Schema 2020-12 if/then/else, allOf) -----
  // A field that only exists in a then/else branch is rendered once and
  // hidden while its branch does not apply. readNode() skips hidden fields,
  // so they are not saved. Hiding instead of removing keeps a typed value
  // until the next save, in case the operator switches back.

  // Every then/else branch of an object schema, parents before children.
  function conditionalBranches(schema) {
    const branches = [];
    const visit = (node, parent) => {
      if (!node || typeof node !== 'object') return;
      (node.allOf || []).forEach(entry => visit(entry, parent));
      if (!node.if) return;
      [[node.then, true], [node.else, false]].forEach(([target, when]) => {
        if (!target) return;
        const branch = { condition: node.if, when, parent, properties: target.properties || {} };
        branches.push(branch);
        visit(target, branch);
      });
    };
    visit(schema, null);
    return branches;
  }

  // Root properties plus every branch's properties (first declaration wins).
  function allProperties(schema) {
    const merged = { ...(schema.properties || {}) };
    conditionalBranches(schema).forEach(branch => {
      Object.entries(branch.properties).forEach(([key, child]) => {
        if (!(key in merged)) merged[key] = child;
      });
    });
    return merged;
  }

  // The patternProperties schema for a key, or null. The pattern has to match
  // the whole key, so a key like "xha_x" does not count for "^ha_".
  function patternSchemaFor(schema, key) {
    const patterns = schema.patternProperties || {};
    const match = Object.keys(patterns).find(pattern => new RegExp(`^(?:${pattern})$`).test(key));
    return match === undefined ? null : patterns[match];
  }

  // Decides a condition like the server validator for the subset the
  // schemas use: required, const and enum. An absent value passes a
  // property rule, as JSON Schema's properties keyword does.
  function conditionHolds(condition, values) {
    const present = key => values[key] !== undefined && values[key] !== '';
    if ((condition.required || []).some(key => !present(key))) return false;
    return Object.entries(condition.properties || {}).every(([key, rule]) => {
      if (!present(key)) return true;
      if (rule.const !== undefined) return values[key] === rule.const;
      if (Array.isArray(rule.enum)) return rule.enum.includes(values[key]);
      return true;
    });
  }

  function branchActive(branch, values) {
    if (branch.parent && !branchActive(branch.parent, values)) return false;
    return conditionHolds(branch.condition, values) === branch.when;
  }

  // The field a branch depends on. Its conditional fields render behind it.
  const anchorKey = condition =>
    Object.keys(condition.properties || {})[0] || (condition.required || [])[0] || '';

  // The direct field nodes of an object node, including the collapsed
  // optional group.
  function objectFields(node) {
    const fields = [];
    [...node.children].forEach(child => {
      if (child.classList.contains('schema-node')) {
        fields.push(child);
      } else if (child.classList.contains('schema-optional-group')) {
        fields.push(...[...child.querySelector('.schema-optional-fields').children]
          .filter(entry => entry.classList.contains('schema-node')));
      }
    });
    return fields;
  }

  // What a primitive field stands for right now, defaults included.
  function currentValue(field) {
    const type = field.dataset.schemaType;
    if (type === 'object' || type === 'array') return undefined;
    const control = field.querySelector('.schema-control');
    if (!control) return undefined;
    if (type === 'boolean') {
      if (field.dataset.booleanUnset === 'true' && field.dataset.schemaDefaultValue !== undefined) {
        return JSON.parse(field.dataset.schemaDefaultValue);
      }
      return control.checked;
    }
    if (control.value === '') return undefined;
    if (type === 'integer' || type === 'number') return Number(control.value);
    return control.value;
  }

  // Expand/collapse of a conditional field. Height is animated (there is no
  // transform equivalent for pushing the fields below), together with opacity
  // and a small lift. The negative margin swallows the parent's grid gap, so
  // nothing jumps when the field finally leaves the layout. readNode() looks
  // at data-schema-inactive, which switches at once: a field on its way out
  // is already not saved.
  const CONDITION_MS = 240;

  function conditionEase(field) {
    const token = getComputedStyle(field).getPropertyValue('--config-ease').trim();
    return token || 'cubic-bezier(.32, .72, 0, 1)';
  }

  function setFieldVisible(field, visible, animate, motionOK) {
    const wasVisible = field.dataset.schemaInactive !== 'true';
    field.dataset.schemaInactive = visible ? 'false' : 'true';
    if (visible === wasVisible && !field.conditionAnimation) {
      field.hidden = !visible;
      return;
    }
    // A running animation is taken over from where it stands, not restarted.
    const running = field.conditionAnimation;
    const from = running ? field.getBoundingClientRect().height : null;
    const fromOpacity = running ? Number(getComputedStyle(field).opacity) : null;
    if (running) running.cancel();
    field.conditionAnimation = null;
    if (!animate || typeof field.animate !== 'function') {
      field.hidden = !visible;
      return;
    }
    field.hidden = false;
    const full = field.scrollHeight;
    const gap = parseFloat(getComputedStyle(field.parentElement).rowGap) || 0;
    const shown = { height: `${full}px`, opacity: 1, marginTop: '0px', transform: 'none' };
    const gone = { height: '0px', opacity: 0, marginTop: `${-gap}px`, transform: 'translateY(-0.35rem)' };
    const start = from === null ? (visible ? gone : shown)
      : { height: `${from}px`, opacity: fromOpacity, marginTop: `${-gap * (1 - from / (full || 1))}px`, transform: 'none' };
    let frames = [start, visible ? shown : gone];
    if (!motionOK()) {
      // Reduced motion: only a short fade, the layout change itself is instant.
      if (!visible) { field.hidden = true; return; }
      frames = [{ opacity: from === null ? 0 : fromOpacity }, { opacity: 1 }];
    }
    field.style.overflow = 'hidden';
    const animation = field.animate(frames, {
      duration: motionOK() ? CONDITION_MS : 150,
      easing: motionOK() ? conditionEase(field) : 'ease',
    });
    field.conditionAnimation = animation;
    animation.onfinish = () => {
      if (field.conditionAnimation !== animation) return; // superseded
      field.conditionAnimation = null;
      field.style.overflow = '';
      field.hidden = field.dataset.schemaInactive === 'true';
    };
  }

  function applyConditions(objectNode, branches, conditional, animate = false, motionOK = defaultMotionOK) {
    const values = {};
    objectFields(objectNode).forEach(field => { values[field.dataset.schemaKey] = currentValue(field); });
    const active = branches.map(branch => branchActive(branch, values));
    conditional.forEach((indices, field) => {
      setFieldVisible(field, indices.some(index => active[index]), animate, motionOK);
    });
  }

  function renderNode(ctx, schema, value, label, required = false, key = '') {
    schema = schema || { type: 'string' };
    const motionOK = ctx.motionOK || defaultMotionOK;
    if (schema.type === 'object') {
      const node = document.createElement('fieldset');
      node.className = 'schema-node schema-object'; // i18n-ignore
      node.dataset.schemaType = 'object';
      if (key) node.dataset.schemaKey = key;
      const legend = document.createElement('legend');
      legend.textContent = label;
      node.append(legend);
      const requiredFields = new Set(schema.required || []);
      const optionalFields = document.createElement('div');
      optionalFields.className = 'schema-optional-fields';
      const rendered = new Map();
      Object.entries(schema.properties || {}).forEach(([propertyKey, childSchema]) => {
        const child = renderNode(ctx, childSchema, value && value[propertyKey], titleFor(childSchema, propertyKey), requiredFields.has(propertyKey), propertyKey);
        rendered.set(propertyKey, child);
        if (requiredFields.has(propertyKey)) node.append(child); else optionalFields.append(child);
      });
      // Keys that only a patternProperties entry declares (e.g. ha_<name>
      // ports) render as plain children, so readNode writes them back.
      if (value && typeof value === 'object' && !Array.isArray(value)) {
        const declared = allProperties(schema);
        Object.keys(value).forEach(childKey => {
          if (Object.hasOwn(declared, childKey)) return;
          const patternSchema = patternSchemaFor(schema, childKey);
          if (patternSchema) node.append(renderNode(ctx, patternSchema, value[childKey], childKey, false, childKey));
        });
      }
      const branches = conditionalBranches(schema);
      const conditional = new Map();
      const lastBehind = new Map();
      branches.forEach((branch, index) => {
        Object.entries(branch.properties).forEach(([propertyKey, childSchema]) => {
          if (schema.properties && propertyKey in schema.properties) return; // root fields always show
          let child = rendered.get(propertyKey);
          if (!child) {
            child = renderNode(ctx, childSchema, value && value[propertyKey], titleFor(childSchema, propertyKey), false, propertyKey);
            const anchor = anchorKey(branch.condition);
            const behind = lastBehind.get(anchor) || rendered.get(anchor);
            if (behind) behind.after(child); else optionalFields.append(child);
            lastBehind.set(anchor, child);
            rendered.set(propertyKey, child);
          }
          if (!conditional.has(child)) conditional.set(child, []);
          conditional.get(child).push(index);
        });
      });
      if (optionalFields.children.length) {
        const optionalGroup = document.createElement('details');
        optionalGroup.className = 'schema-optional-group';
        const summary = document.createElement('summary');
        summary.textContent = t('schema_form.optional_properties');
        optionalGroup.append(summary, optionalFields);
        node.append(optionalGroup);
      }
      if (conditional.size) {
        const refresh = () => applyConditions(node, branches, conditional, true, motionOK);
        ['change', 'input', 'schema-reset'].forEach(type => node.addEventListener(type, refresh));
        applyConditions(node, branches, conditional);
      }
      if (ctx.hooks && ctx.hooks.afterObject) ctx.hooks.afterObject(node, schema, value);
      return node;
    }
    if (schema.type === 'array') {
      const node = document.createElement('fieldset');
      node.className = 'schema-node schema-array'; // i18n-ignore
      node.dataset.schemaType = 'array';
      if (key) node.dataset.schemaKey = key;
      const legend = document.createElement('legend');
      legend.textContent = label;
      node.append(legend);
      const items = document.createElement('div');
      items.className = 'array-items';
      node.append(items);
      const itemSchema = schema.items || { type: 'string' };
      const markDirty = () => { if (ctx.hooks && ctx.hooks.onDirty) ctx.hooks.onDirty(); };
      const appendItem = (itemValue, animateIn = false) => {
        const item = document.createElement('div');
        item.className = 'array-item';
        const header = document.createElement('div');
        header.className = 'array-item-header';
        const itemLabel = document.createElement('strong');
        itemLabel.textContent = `${label} ${items.children.length + 1}`;
        header.append(itemLabel);
        if (ctx.hooks && ctx.hooks.arrayItemHeader) {
          ctx.hooks.arrayItemHeader(header, { itemSchema, itemValue, itemEl: item, key, label });
        }
        const remove = document.createElement('button');
        remove.type = 'button';
        remove.textContent = t('schema_form.remove_entry');
        remove.addEventListener('click', () => {
          const finalize = () => {
            item.remove();
            [...items.children].forEach((entry, index) => entry.querySelector('strong').textContent = `${label} ${index + 1}`);
            markDirty();
          };
          if (!motionOK()) { finalize(); return; }
          let done = false;
          const finalizeOnce = () => { if (done) return; done = true; finalize(); };
          item.classList.add('is-leaving');
          item.addEventListener('animationend', finalizeOnce, { once: true });
          setTimeout(finalizeOnce, 400);
        });
        header.append(remove);
        item.append(header, renderNode(ctx, itemSchema, itemValue, t('schema_form.entry_label')));
        items.append(item);
        if (animateIn && motionOK()) {
          item.classList.add('is-entering');
          item.addEventListener('animationend', () => item.classList.remove('is-entering'), { once: true });
        }
      };
      (Array.isArray(value) ? value : []).forEach(entry => appendItem(entry));
      const addButton = document.createElement('button');
      addButton.type = 'button';
      addButton.textContent = t('schema_form.add_entry');
      addButton.addEventListener('click', () => {
        appendItem(undefined, true);
        markDirty();
      });
      node.append(addButton);
      return node;
    }
    return primitiveControl(ctx, schema, value, label, key, required);
  }

  function readNode(node) {
    const type = node.dataset.schemaType;
    if (type === 'object') {
      const result = {};
      objectFields(node).forEach(child => {
        if (child.hidden || child.dataset.schemaInactive === 'true') return;
        const value = readNode(child);
        if (value !== undefined) result[child.dataset.schemaKey] = value;
      });
      return result;
    }
    if (type === 'array') return [...node.querySelector('.array-items').children].map(item => readNode(item.querySelector('.schema-node')));
    const control = node.querySelector('.schema-control');
    if (node.dataset.schemaRequired !== 'true' && node.dataset.schemaDefault === 'true') return undefined;
    if (type === 'boolean') {
      if (node.dataset.schemaRequired !== 'true' && node.dataset.booleanUnset === 'true') return undefined;
      return control.checked;
    }
    if (control.value === '' && node.dataset.schemaRequired !== 'true') return undefined;
    if (type === 'integer') return Number.parseInt(control.value, 10);
    if (type === 'number') return Number(control.value);
    return control.value;
  }

  // Lists the dotted paths of keys present in `value` that the schema does
  // not declare at an object with additionalProperties or unevaluatedProperties
  // set to false. The form would silently drop those on save, so the caller can
  // fall back to a raw editor instead of quietly rewriting the file.
  function findUnknownKeys(schema, value, path = '') {
    if (!schema || value === null || typeof value !== 'object') return [];
    const found = [];
    if (schema.type === 'object' && !Array.isArray(value)) {
      const declared = allProperties(schema);
      const closed = schema.additionalProperties === false || schema.unevaluatedProperties === false;
      Object.keys(value).forEach(childKey => {
        if (Object.hasOwn(declared, childKey) || patternSchemaFor(schema, childKey)) return;
        if (closed) found.push(path ? `${path}.${childKey}` : childKey);
      });
      Object.entries(declared).forEach(([childKey, childSchema]) => {
        if (value[childKey] !== undefined) {
          found.push(...findUnknownKeys(childSchema, value[childKey], path ? `${path}.${childKey}` : childKey));
        }
      });
      Object.keys(value).forEach(childKey => {
        const patternSchema = Object.hasOwn(declared, childKey) ? null : patternSchemaFor(schema, childKey);
        if (patternSchema) {
          found.push(...findUnknownKeys(patternSchema, value[childKey], path ? `${path}.${childKey}` : childKey));
        }
      });
    } else if (schema.type === 'array' && Array.isArray(value)) {
      value.forEach((entry, index) => {
        found.push(...findUnknownKeys(schema.items || {}, entry, `${path}[${index}]`));
      });
    }
    return found;
  }

  window.SchemaForm = {
    renderNode,
    readNode,
    primitiveControl,
    numericStep,
    exclusiveBound,
    titleFor,
    singleValueOf,
    findUnknownKeys,
    conditionalBranches,
    conditionHolds,
    allProperties,
  };
})();
