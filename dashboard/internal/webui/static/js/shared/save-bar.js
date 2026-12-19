// The shared save bar: a dock at the bottom of a page that lists unsaved
// changes and offers save and discard. The page exposes barSource() on its
// Alpine component; the bar reads it through source() and mirrors it into its
// own fields with sync(). sync() must not read the bar's own reactive fields,
// or the x-effect that calls it would run again.
(() => {
  const t = (key, params) => (window.I18n ? window.I18n.t(key, params) : key);
  const tn = (key, n, params) => (window.I18n ? window.I18n.tn(key, n, params) : key);

  // A value as text for the change list: empty, on/off, or the plain value.
  const valueText = (value) => {
    if (value === undefined || value === null || value === '') return t('save_bar.empty');
    if (typeof value === 'boolean') return t(value ? 'save_bar.on' : 'save_bar.off');
    return String(value);
  };
  const listText = (names) => (names && names.length ? names.join(', ') : t('save_bar.empty'));

  window.SaveBar = { valueText, listText };

  const saveBar = () => ({
    open: false,
    shown: [],
    listOpen: false,
    heading: '',
    note: '',
    bad: false,
    blocked: false,
    busy: false,
    hidden: false,
    hasList: false,

    // The page's component is the data of the dock's parent element. Reading
    // it here, not from the bar's own scope, keeps the page fields apart from
    // the bar's fields of the same name.
    source() {
      return window.Alpine.$data(this.$root.parentElement).barSource();
    },

    // Copies the page state into the bar. When nothing is left to show the
    // bar closes, and shown, heading and note keep their last texts so the
    // closing animation does not jump.
    sync(source) {
      const changes = source.changes || [];
      const title = source.title || '';
      this.bad = Boolean(source.bad);
      this.blocked = Boolean(source.blocked);
      this.busy = Boolean(source.busy);
      this.hidden = Boolean(source.hidden);
      this.hasList = changes.length > 0 && !title;
      if (!changes.length) this.listOpen = false;
      if (!changes.length && !title) {
        this.open = false;
        return;
      }
      this.open = true;
      if (changes.length) this.shown = changes;
      this.heading = title || tn('save_bar.count', changes.length, { count: changes.length });
      this.note = source.note || t('save_bar.now');
    },
  });

  // The script loads lazily, often after Alpine has started, so alpine:init
  // may already be past. Register at once in that case.
  const register = () => { window.Alpine.data('saveBar', saveBar); };
  if (window.Alpine) register();
  else document.addEventListener('alpine:init', register, { once: true });
})();
