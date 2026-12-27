// Formularlogik der Karte "Abfragen" im Expertenmodus: welche Abfrage die
// normale Rate bestimmt, welche die Diagnose, und ob die Eingaben stimmen.
// Rein, ohne Oberflaeche. Ziele tragen den Praefix "coordinator:" fuer
// Klassen und "<where>:<key>" fuer Schluessel; gespeichert wird zusaetzlich
// die Einheit ("options:scan_interval:min").
(function () {
  'use strict';

  var FLOOR_S = 60;
  var ALL = 'coordinator:*';
  var COORDINATOR = 'coordinator:';
  var UNIT_SECONDS = { s: 1, min: 60, h: 3600 };

  function isCoordinator(target) {
    return target.indexOf(COORDINATOR) === 0;
  }

  // Trennt die Einheit ab, wenn ein Schluessel-Ziel sie mitfuehrt.
  function splitUnit(target) {
    var parts = (target || '').split(':');
    if (!isCoordinator(target) && parts.length === 3 && UNIT_SECONDS.hasOwnProperty(parts[2])) {
      return { target: parts[0] + ':' + parts[1], unit: parts[2] };
    }
    return { target: target || '', unit: '' };
  }

  function baseOf(target) {
    return splitUnit(target).target;
  }

  function isEmpty(value) {
    return value === null || value === undefined || value === '';
  }

  // Zahl aus Eingabe: Komma als Dezimaltrenner erlaubt. Unlesbar gibt NaN.
  function toNumber(value) {
    if (isEmpty(value)) {
      return NaN;
    }
    var text = String(value).trim().replace(',', '.');
    return text === '' ? NaN : Number(text);
  }

  function valueOr(value) {
    return isEmpty(value) ? '' : value;
  }

  function emptyForm() {
    return {
      interval: { target: '', unit: '', seconds: '' },
      diagnostic: { target: '', unit: '', factor: '' },
      replaced: false,
    };
  }

  function keyOf(hint, target) {
    var keys = (hint && hint.keys) || [];
    for (var i = 0; i < keys.length; i++) {
      if (keys[i].where + ':' + keys[i].key === target) {
        return keys[i];
      }
    }
    return null;
  }

  function optionValues(hint) {
    return options(hint).map(function (option) {
      return option.value;
    });
  }

  function fromSuggestion(hint) {
    var form = emptyForm();
    var suggestion = (hint && hint.suggestion) || {};
    if (suggestion.interval) {
      var interval = splitUnit(suggestion.interval.target);
      form.interval = { target: interval.target, unit: interval.unit, seconds: valueOr(suggestion.interval.default_s) };
    }
    if (suggestion.diagnostic) {
      var diagnostic = splitUnit(suggestion.diagnostic.target);
      form.diagnostic = { target: diagnostic.target, unit: diagnostic.unit, factor: valueOr(suggestion.diagnostic.default_multiplier) };
    }
    return form;
  }

  function fromSaved(saved) {
    var form = emptyForm();
    if (saved.interval) {
      var interval = splitUnit((saved.interval.targets && saved.interval.targets[0]) || '');
      form.interval = { target: interval.target, unit: interval.unit, seconds: valueOr(saved.interval.default_s) };
    }
    if (saved.diagnostic) {
      var diagnostic = splitUnit((saved.diagnostic.targets && saved.diagnostic.targets[0]) || '');
      form.diagnostic = { target: diagnostic.target, unit: diagnostic.unit, factor: valueOr(saved.diagnostic.default_multiplier) };
    }
    return form;
  }

  // Gespeicherter Block vor Vorschlag. Fehlt ein gespeichertes Ziel im
  // Hinweis, gilt der Vorschlag und replaced ist wahr.
  function initial(hint, saved) {
    if (!saved) {
      return fromSuggestion(hint);
    }
    var known = optionValues(hint);
    var parts = [saved.interval, saved.diagnostic];
    for (var i = 0; i < parts.length; i++) {
      var target = parts[i] && parts[i].targets && parts[i].targets[0];
      if (target && known.indexOf(baseOf(target)) === -1) {
        var suggested = fromSuggestion(hint);
        suggested.replaced = true;
        return suggested;
      }
    }
    return fromSaved(saved);
  }

  function options(hint) {
    var coordinators = (hint && hint.coordinators) || [];
    var keys = (hint && hint.keys) || [];
    var list = [{ value: '', label: window.I18n.t('configure.expert.polling.none'), kind: 'none' }];
    if (coordinators.length > 0) {
      list.push({ value: ALL, label: window.I18n.t('configure.expert.polling.all'), kind: 'all' });
    }
    coordinators.forEach(function (coordinator) {
      list.push({ value: COORDINATOR + coordinator.name, label: coordinator.name, kind: 'coordinator' });
    });
    keys.forEach(function (key) {
      list.push({ value: key.where + ':' + key.key, label: key.key, kind: 'key' });
    });
    return list;
  }

  // Setzt die Einheit einer Zeile. Ist die Sekundenzahl der Normalzeile leer,
  // fuellt sie sich aus der Vorgabe des Schluessels, angehoben auf 60 s.
  function withUnit(hint, form, row, unit) {
    var line = form[row];
    line.unit = unit;
    if (row === 'interval' && isEmpty(line.seconds)) {
      var key = keyOf(hint, line.target);
      if (key && !isEmpty(key.default) && UNIT_SECONDS.hasOwnProperty(unit)) {
        line.seconds = Math.max(FLOOR_S, Number(key.default) * UNIT_SECONDS[unit]);
      }
    }
    return form;
  }

  function targetOut(line) {
    if (isCoordinator(line.target) || !line.unit) {
      return line.target;
    }
    return line.target + ':' + line.unit;
  }

  function toPolling(form) {
    if (!form.interval.target) {
      return null;
    }
    var out = {
      interval: { default_s: toNumber(form.interval.seconds), targets: [targetOut(form.interval)] },
    };
    if (form.diagnostic.target) {
      out.diagnostic = { default_multiplier: toNumber(form.diagnostic.factor), targets: [targetOut(form.diagnostic)] };
    }
    return out;
  }

  function problem(form) {
    var iv = form.interval;
    var dg = form.diagnostic;
    if (!iv.target && !dg.target) {
      return '';
    }
    if ((iv.target && !isCoordinator(iv.target) && !iv.unit) || (dg.target && !isCoordinator(dg.target) && !dg.unit)) {
      return 'unit';
    }
    if (dg.target && !iv.target) {
      return 'interval_missing';
    }
    if (iv.target && isNaN(toNumber(iv.seconds))) {
      return 'seconds';
    }
    if (iv.target && toNumber(iv.seconds) < FLOOR_S) {
      return 'floor';
    }
    if (dg.target && !(toNumber(dg.factor) >= 1)) {
      return 'factor';
    }
    if (iv.target && dg.target && baseOf(iv.target) === baseOf(dg.target)) {
      return 'duplicate';
    }
    if (iv.target && dg.target && (baseOf(iv.target) === ALL || baseOf(dg.target) === ALL)) {
      return 'all_with_diagnostic';
    }
    return '';
  }

  window.PollingForm = {
    options: options,
    initial: initial,
    withUnit: withUnit,
    problem: problem,
    toPolling: toPolling,
  };
})();
