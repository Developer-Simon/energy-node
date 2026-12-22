(() => {
  const t = (key, params) => (window.I18n ? window.I18n.t(key, params) : key);
  const apiError = (body, fallbackKey) => (window.I18n ? window.I18n.error(body, fallbackKey) : (body && body.message) || fallbackKey || 'common.request_failed');

  const requestJSON = async (url, options) => {
    // The single chokepoint for every URL literal in this file: behind a
    // reverse-proxy subpath base.html puts the prefix into
    // __DASHBOARD_BASE_PATH__; on direct access it is empty.
    const response = await fetch(`${window.__DASHBOARD_BASE_PATH__ || ''}${url}`, options);
    const body = await response.json().catch(() => ({}));
    if (!response.ok) {
      const error = new Error(apiError(body));
      error.status = response.status;
      error.toolOutput = body.tool_output || '';
      throw error;
    }
    return body;
  };
  const tn = (key, n, params) => (window.I18n ? window.I18n.tn(key, n, params) : key);
  const storageText = (key, params) => {
    // Format numeric parameters with number formatting before translation
    if (!params) return t(key, params);
    const formattedParams = {};
    for (const [k, v] of Object.entries(params)) {
      formattedParams[k] = typeof v === 'number' && window.I18n ? window.I18n.formatNumber(v) : v;
    }
    return t(key, formattedParams);
  };

  // Schrittweite und Grenzen der Stepper auf den Einstellungs-Tabs (Allgemein
  // und Verlaeufe). Die Grenzen decken sich mit den min/max der Formularfelder
  // und mit dem, was valid() unten prueft - der Stepper kann also nie einen
  // Wert erzeugen, den das Speichern ablehnt.
  // Wie settings.DefaultDashboardTitle in Go.
  const DEFAULT_DASHBOARD_TITLE = 'Energy Node Dashboard';
  // A change of these shows the note that the page reloads after saving.
  const SAVE_RELOAD_KEYS = ['ui_language', 'number_format', 'number_grouping'];

  const STEP_FIELDS = {
    healthScoreThreshold: {min: 10, max: 3600, step: 1},
    sweepIntervalSeconds: {min: 30, max: 3600, step: 30},
    liveUpdateIntervalSeconds: {min: 1, max: 60, step: 1},
    historySampleIntervalSeconds: {min: 5, max: 3600, step: 5},
    historyRawWindowHours: {min: 1, max: 168, step: 1},
    historyMinuteWindowDays: {min: 1, max: 365, step: 1},
    historyRetentionHours: {min: 1, max: 8760, step: 1},
    historyBudgetMb: {min: 16, max: 8192, step: 16},
    learningProfileDays: {min: 14, max: 365, step: 7},
    learningMinutesDays: {min: 1, max: 365, step: 1},
  };

  const settingsPanel = () => ({
    healthScoreThreshold: 180,
    sweepIntervalSeconds: 300,
    showRuntimeStatus: true,
    deviceViewMode: 'compact',
    theme: 'mint',
    numberFormat: 'auto',
    numberGrouping: 'match',
    showConfigEntitiesOnTile: false,
    showDiagnosticEntitiesOnTile: false,
    liveUpdateIntervalSeconds: 3,
    // Rollen aus der Sitzung; null, solange keine Sitzung mit Rollenliste da ist.
    sessionRoles: null,
    // Darstellung (edit_settings) und Einrichtung (edit_setup) sind getrennte
    // Rechte. Speichern geht mit jedem der beiden, der Server prueft die Felder.
    get canEditSettings() {
      return this.sessionRoles === null || this.sessionRoles.includes('edit_settings');
    },
    get canEditSetup() {
      return this.sessionRoles === null || this.sessionRoles.includes('edit_setup');
    },
    get canSave() {
      return this.canEditSettings || this.canEditSetup;
    },
    widePanels: [],
    historySampleIntervalSeconds: 10,
    historyRetentionMode: 'time',
    historyRetentionHours: 6,
    historyBudgetMb: 512,
    historyRawWindowHours: 24,
    historyMinuteWindowDays: 7,
    historyExtraEntities: [],
    historyExchangeDisabled: false,
    chainSuggestionsDisabled: false,
    chainLearningDisabled: false,
    // Lernfunktionen der Automationen (Seite "Lernfunktionen"). Quittierungen
    // und Lernstufe gehoeren nicht zu dieser Seite, sie werden nur
    // durchgereicht, damit das Speichern sie nicht verwirft.
    automationPatternsDisabled: false,
    automationHabitsDisabled: false,
    automationReliabilityDisabled: false,
    automationEnergyDisabled: false,
    learningSeasonYearDisabled: false,
    learningExcludedDevices: [],
    learningProfileDays: 56,
    // Aufzeichnung der Minutenwerte: Modus auto/always/pause_with_companion/off, Ort auto/ram/drive/system, Tage 1 bis 365.
    learningMinutesMode: 'auto',
    learningMinutesLocation: 'auto',
    learningMinutesDays: 60,
    learningHaReconcileDisabled: false,
    learningAcknowledged: [],
    learningLevel: '',
    learningRoundSeconds: 0,
    energyStatsRecording: 'always',
    energyStats: null,
    energyStatsError: '',
    // Der Modus gilt nur fuer diesen Browser und steht in localStorage
    // (history-exchange.js), nicht in den Knoten-Einstellungen.
    historyExchangeMode: window.HistoryExchange && window.HistoryExchange.mode ? window.HistoryExchange.mode() : 'on-demand',
    // Hauptmenue bei wenig Platz, nur fuer diesen Browser (dashboard.js, fitNav).
    // Wirkt sofort, ohne "Speichern".
    navMode: (() => { try { return window.localStorage.getItem('dashboard.navMode') === 'menu' ? 'menu' : 'more'; } catch (error) { return 'more'; } })(),
    // Ob dieses Geraet seine Deckung anderen anbietet. Wie der Modus lokal.
    historyExchangeServe: window.HistoryExchange && window.HistoryExchange.serving ? window.HistoryExchange.serving() : false,
    // Strukturierter Zustand der Statuskachel: state ist on, off oder inactive.
    exchangeTile: {state: 'inactive', headline: '', peers: 0, rows: 0, source: ''},
    // Welche Zahl sich beim letzten Abgleich geaendert hat. Die Kachel
    // blendet nur diese kurz ein, damit Neues auffaellt, ohne zu blinken.
    exchangeFlash: {peers: false, rows: false, source: false},
    exchangeListening: false,
    historyViews: [],
    updateCheckDisabled: false,
    // Set on the versions page, which saves it on its own (changelog_history).
    changelogHistory: 'recent',
    languageSwitchHidden: false,
    // Leer heisst Vorgabe, die Felder zeigen sie als Platzhalter.
    dashboardTitle: '',
    dashboardSubtitle: '',
    dashboardTitleHidden: false,
    dashboardSubtitleHidden: false,
    // Die Sprache ist keine Knoten-Einstellung, sondern das Cookie dieses
    // Browsers (i18n.js). Die Kachel "Formatierung" zeigt sie trotzdem hier,
    // uebernommen wird sie wie alles auf der Seite erst mit "Speichern".
    uiLanguage: window.I18n ? window.I18n.lang : 'de',
    // Wird aus der IndexedDB nachgeladen; 6 ist die Zahl der Energie-Rollen
    // und damit der ehrliche Startwert, solange noch nichts aufgezeichnet ist.
    historySeriesCount: 6,
    historyBytesUsed: 0,
    historyEstimate: null,
    // Beschriftungen aus der Tab-Leiste (base.html), Schluessel ist die
    // Panel-ID ohne -panel. Labels are translation keys, translated in template.
    widePanelOptions: [
      {key: 'overview', label: 'nav.overview'},
      {key: 'devices', label: 'nav.devices'},
      {key: 'history', label: 'nav.history'},
      {key: 'config', label: 'nav.config'},
      {key: 'energy', label: 'nav.energy'},
      {key: 'layout', label: 'nav.layout'},
      {key: 'devicemap', label: 'nav.devicemap'},
      {key: 'diagnostics', label: 'nav.diagnostics'},
      {key: 'settings', label: 'nav.settings'},
      {key: 'automations', label: 'nav.automations'},
      {key: 'efficiency', label: 'nav.efficiency'},
      {key: 'monitoring', label: 'nav.monitoring'},
    ],
    loading: false,
    saving: false,
    // Last document the server sent (or saved) and the payload it stands for.
    // savedPayload stays null until load() succeeded, the bar is empty until then.
    savedDoc: null,
    savedPayload: null,
    storageHealth: null,
    storageHealthLoading: false,
    storageHealthError: '',
    widePanelsChoices: null,
    // Konto-Karte: Benutzername, Sitzungsflags und CSRF-Token aus der Sitzung.
    // Gaeste und Sitzungen ueber die Home-Assistant-Kopplung bekommen keine Karte.
    accountUsername: '',
    accountGuest: false,
    accountVia: '',
    accountRestricted: false,
    accountHTTPLogin: false,
    // Minimum length of an own password, from the session. 10 until it is loaded.
    passwordMin: ACCOUNT_MIN_PASSWORD,
    csrfToken: '',
    passwordForm: {old: '', next: '', repeat: ''},
    passwordError: '',
    httpPasswordDraft: '',
    accountBusy: false,

    get accountVisible() {
      return Boolean(this.accountUsername) && !this.accountGuest && this.accountVia !== 'companion';
    },

    get httpPasswordValid() {
      return this.httpPasswordDraft.length === 0 || codePoints(this.httpPasswordDraft) >= this.passwordMin;
    },

    setNavMode(mode) {
      this.navMode = mode === 'menu' ? 'menu' : 'more';
      try { window.localStorage.setItem('dashboard.navMode', this.navMode); } catch (error) { /* private mode: only for this page view */ }
      window.dispatchEvent(new CustomEvent('nav-mode-changed', {detail: {mode: this.navMode}}));
    },

    // Takes a saved document as the form state. load() and discard() use it.
    applySettings(value) {
      this.healthScoreThreshold = value.health_score_threshold;
      this.sweepIntervalSeconds = value.sweep_interval_seconds;
      this.showRuntimeStatus = value.show_runtime_status !== false;
      this.deviceViewMode = value.device_view_mode === 'control' ? 'control' : 'compact';
      this.theme = ['mint', 'stromblau', 'signalgelb', 'tageslicht'].includes(value.theme) ? value.theme : 'mint';
      this.numberFormat = ['auto', 'comma', 'point'].includes(value.number_format) ? value.number_format : 'auto';
      this.numberGrouping = ['match', 'thin'].includes(value.number_grouping) ? value.number_grouping : 'match';
      this.showConfigEntitiesOnTile = Boolean(value.show_config_entities_on_tile);
      this.showDiagnosticEntitiesOnTile = Boolean(value.show_diagnostic_entities_on_tile);
      this.liveUpdateIntervalSeconds = value.live_update_interval_seconds || 3;
      this.widePanels = Array.isArray(value.wide_panels) ? [...value.wide_panels] : [];
      this.historySampleIntervalSeconds = value.history_sample_interval_seconds || 10;
      this.historyRetentionMode = value.history_retention_mode === 'size' ? 'size' : 'time';
      this.historyRetentionHours = value.history_retention_hours || 6;
      this.historyBudgetMb = value.history_budget_mb || 512;
      this.historyRawWindowHours = value.history_raw_window_hours || 24;
      this.historyMinuteWindowDays = value.history_minute_window_days || 7;
      this.historyExtraEntities = Array.isArray(value.history_extra_entities) ? [...value.history_extra_entities] : [];
      this.historyExchangeDisabled = Boolean(value.history_exchange_disabled);
      this.chainSuggestionsDisabled = Boolean(value.chain_suggestions_disabled);
      this.chainLearningDisabled = Boolean(value.chain_learning_disabled);
      this.automationPatternsDisabled = Boolean(value.automation_patterns_disabled);
      this.automationHabitsDisabled = Boolean(value.automation_habits_disabled);
      this.automationReliabilityDisabled = Boolean(value.automation_reliability_disabled);
      this.automationEnergyDisabled = Boolean(value.automation_energy_disabled);
      this.learningSeasonYearDisabled = Boolean(value.learning_season_year_disabled);
      this.learningExcludedDevices = Array.isArray(value.learning_excluded_devices) ? [...value.learning_excluded_devices] : [];
      this.learningProfileDays = Number(value.learning_profile_days) || 56;
      this.learningMinutesMode = ['auto', 'always', 'pause_with_companion', 'off'].includes(value.learning_minutes_mode) ? value.learning_minutes_mode : 'auto';
      this.learningMinutesLocation = ['auto', 'ram', 'drive', 'system'].includes(value.learning_minutes_location) ? value.learning_minutes_location : 'auto';
      this.learningMinutesDays = Number(value.learning_minutes_days) || 60;
      this.learningHaReconcileDisabled = Boolean(value.learning_ha_reconcile_disabled);
      this.learningAcknowledged = Array.isArray(value.learning_acknowledged) ? [...value.learning_acknowledged] : [];
      this.learningLevel = typeof value.learning_level === 'string' ? value.learning_level : '';
      this.learningRoundSeconds = Number(value.learning_round_seconds) || 0;
      window.dispatchEvent(new CustomEvent('settings-learning-loaded', {detail: {ids: [...this.learningExcludedDevices]}}));
      this.energyStatsRecording = ['always', 'pause_with_companion', 'off'].includes(value.energy_stats_recording) ? value.energy_stats_recording : 'always';
      this.historyViews = Array.isArray(value.history_views) ? [...value.history_views] : [];
      this.updateCheckDisabled = Boolean(value.update_check_disabled);
      this.changelogHistory = ['recent', 'extended', 'all'].includes(value.changelog_history) ? value.changelog_history : 'recent';
      this.languageSwitchHidden = Boolean(value.language_switch_hidden);
      this.dashboardTitle = typeof value.dashboard_title === 'string' ? value.dashboard_title : '';
      this.dashboardSubtitle = typeof value.dashboard_subtitle === 'string' ? value.dashboard_subtitle : '';
      this.dashboardTitleHidden = Boolean(value.dashboard_title_hidden);
      this.dashboardSubtitleHidden = Boolean(value.dashboard_subtitle_hidden);
      this.uiLanguage = window.I18n ? window.I18n.lang : this.uiLanguage;
      this.setChoicesSelection(this.widePanelsChoices, this.widePanels);
    },

    async load() {
      this.loading = true;
      try {
        const [value, session] = await Promise.all([requestJSON('/api/v1/settings'), requestJSON('/api/v1/auth/session').catch(() => null), this.loadStorageHealth()]);
        // The saved state: what the server holds, and the payload it stands for.
        this.savedDoc = value;
        this.applySettings(value);
        this.savedPayload = this.currentPayload();
        this.loadHistoryUsage();
        this.followExchange();
        this.refreshExchangeStatus();
        this.sessionRoles = session && 'roles' in session ? (Array.isArray(session.roles) ? session.roles : []) : null;
        this.accountUsername = session && !session.guest ? (session.username || '') : '';
        this.accountGuest = Boolean(session && session.guest);
        this.accountVia = session && session.via ? session.via : '';
        this.accountRestricted = Boolean(session && session.restricted);
        this.accountHTTPLogin = Boolean(session && session.http_login);
        this.passwordMin = Number(session && session.password_min_length) || ACCOUNT_MIN_PASSWORD;
        this.csrfToken = (session && session.csrf_token) || '';
        this.loadEnergyStatsStatus();
      } catch (error) {
        this.$store.toasts.push(error.message, 'critical');
      } finally {
        this.loading = false;
      }
    },

    // Eigenes Passwort: das alte wird verlangt, die aktuelle Sitzung bleibt, alle
    // anderen enden. Fehler der Eingabe (Wiederholung, Laenge) gehen inline, ohne
    // Anfrage. Liefert true bei Erfolg.
    async changeOwnPassword() {
      if (this.accountBusy) return false;
      this.passwordError = '';
      const {old, next, repeat} = this.passwordForm;
      if (next !== repeat) {
        this.passwordError = t('settings.account.password_mismatch');
        return false;
      }
      if (codePoints(next) < this.passwordMin) {
        this.passwordError = t('users.password.too_short', {min: this.passwordMin});
        return false;
      }
      this.accountBusy = true;
      try {
        await this.accountRequest('PUT', '/api/v1/users/me/password', {old_password: old, password: next});
        this.passwordForm = {old: '', next: '', repeat: ''};
        this.$store.toasts.push(t('settings.account.password_toast'));
        return true;
      } catch (error) {
        this.$store.toasts.push(error.message, 'critical');
        return false;
      } finally {
        this.accountBusy = false;
      }
    },

    // Setzt das HTTP-Passwort des eigenen Kontos. Ein leerer Wert entfernt es.
    async saveHTTPPassword() {
      if (this.accountBusy || !this.httpPasswordValid) return false;
      const password = this.httpPasswordDraft;
      this.accountBusy = true;
      try {
        await this.accountRequest('PUT', '/api/v1/users/me/http-password', {password});
        this.httpPasswordDraft = '';
        this.$store.toasts.push(password
          ? t('users.http_warning.set_toast', {name: this.accountUsername})
          : t('users.http_warning.removed_toast'));
        return true;
      } catch (error) {
        this.$store.toasts.push(error.message, 'critical');
        return false;
      } finally {
        this.accountBusy = false;
      }
    },

    accountRequest(method, url, body) {
      return requestJSON(url, {
        method,
        headers: {'Content-Type': 'application/json', 'X-CSRF-Token': this.csrfToken},
        body: JSON.stringify(body),
      });
    },

    // Choices.js liest die Auswahl nur beim Erstellen aus dem <select>; spaetere
    // Aenderungen an widePanels (initiales load(), Revision
    // wiederherstellen) muessen daher explizit ueber die API nachgezogen werden.
    setChoicesSelection(instance, values) {
      if (!instance) return;
      instance.removeActiveItems();
      if (values.length) instance.setChoiceByValue(values);
    },

    // Die Choices-Felder haben eine eigene Oberflaeche, das disabled am <select>
    // erreicht sie nicht. Darum folgen sie dem Darstellungsrecht ueber die API.
    syncChoicesEnabled(enabled) {
      for (const instance of [this.widePanelsChoices]) {
        if (!instance) continue;
        if (enabled && typeof instance.enable === 'function') instance.enable();
        if (!enabled && typeof instance.disable === 'function') instance.disable();
      }
    },

    // Choices.js feuert bei Auswahlaenderungen ein eigenes "change" mit
    // detail={value: ...}; Alpines x-model liest bei CustomEvents mit
    // gesetztem detail dieses Feld direkt als neuen Modellwert (fuer
    // Web-Components gedacht) und ueberschreibt widePanels damit
    // mit einem einzelnen Objekt statt einem Array. Deshalb kein x-model auf
    // diesen <select>-Elementen, sondern x-on:change ruft dies hier auf und
    // fragt Choices direkt nach dem aktuellen Auswahlstand.
    syncFromChoices(instance, options) {
      const selected = instance.getValue(true);
      return options.map(option => option.key).filter(key => selected.includes(key));
    },

    // The automatic update check and the changelog history are switched on
    // the versions page, which saves them on its own. Follow those values so
    // save() here does not write stale ones back.
    // Der Picker der Seite Lernfunktionen meldet seine Auswahl hier an, damit
    // save() die ausgenommenen Geraete mitschickt.
    followLearningExcluded() {
      window.addEventListener('learning-excluded-changed', (event) => {
        this.learningExcludedDevices = Array.isArray(event.detail && event.detail.ids) ? [...event.detail.ids] : [];
      });
      // Quittungen der Seite Lernfunktionen (Hinweis "neu aktiv") gehen direkt
      // an den Server. save() schickt die Liste hier nicht veraltet zurueck.
      window.addEventListener('learning-acknowledged', (event) => {
        this.learningAcknowledged = Array.isArray(event.detail && event.detail.ids) ? [...event.detail.ids] : [];
        this.rememberSaved({learning_acknowledged: [...this.learningAcknowledged]});
      });
    },

    // These settings are saved on other pages. Keeping them in savedDoc lets
    // discard() restore them without undoing what the other page saved.
    rememberSaved(patch) {
      if (this.savedDoc) this.savedDoc = {...this.savedDoc, ...patch};
    },

    followUpdateCheckSetting() {
      document.addEventListener('update-check-setting-changed', (event) => {
        this.updateCheckDisabled = Boolean(event.detail && event.detail.disabled);
        this.rememberSaved({update_check_disabled: this.updateCheckDisabled});
      });
      document.addEventListener('changelog-history-setting-changed', (event) => {
        const value = event.detail && event.detail.value;
        this.changelogHistory = ['recent', 'extended', 'all'].includes(value) ? value : 'recent';
        this.rememberSaved({changelog_history: this.changelogHistory});
      });
    },

    initChoices() {
      if (!window.Choices) return;
      const options = {removeItemButton: true, searchEnabled: true, shouldSort: false, placeholderValue: t('settings.choices.placeholder'), noChoicesText: t('settings.choices.no_results')};
      if (this.$refs.widePanelsSelect && !this.widePanelsChoices) {
        this.widePanelsChoices = new Choices(this.$refs.widePanelsSelect, options);
        this.setChoicesSelection(this.widePanelsChoices, this.widePanels);
      }
    },

    async loadStorageHealth() {
      this.storageHealthLoading = true;
      this.storageHealthError = '';
      try {
        this.storageHealth = await requestJSON('/api/v1/health/storage');
      } catch (error) {
        this.storageHealth = null;
        this.storageHealthError = error.message;
      } finally {
        this.storageHealthLoading = false;
      }
    },

    storageText(key, params, fallback) {
      // Format numeric parameters with number formatting before translation,
      // then translate the key. Used for storage health remaining/consumed fields
      // that come from the server with numeric params needing locale formatting.
      if (!params) return t(key, params);
      const formattedParams = {};
      for (const [k, v] of Object.entries(params)) {
        formattedParams[k] = typeof v === 'number' && window.I18n ? window.I18n.formatNumber(v) : v;
      }
      return t(key, formattedParams) || fallback;
    },

    // Liest den tatsaechlichen Stand aus der Browser-Historie. Bewusst ohne
    // await im Aufrufer: die Seite soll nicht auf die IndexedDB warten, die
    // Zahlen tragen sich nach.
    async loadHistoryUsage() {
      if (!window.HistoryStore) return;
      try {
        const [series, bytes, estimate] = await Promise.all([
          window.HistoryStore.seriesNames(),
          window.HistoryStore.bytesUsed(),
          window.HistoryStore.estimate(),
        ]);
        if (series.length) this.historySeriesCount = series.length;
        this.historyBytesUsed = bytes;
        this.historyEstimate = estimate;
      } catch (error) {
        // Kein Toast: eine nicht lesbare Historie ist hier eine fehlende
        // Zusatzinformation, kein Fehler der Einstellungsseite.
        this.historyEstimate = null;
      }
    },

    // Der Austausch ist absichtlich sichtbar: der Nutzer soll erkennen,
    // woher Messwerte stammen, die er selbst nicht aufgezeichnet hat.
    refreshExchangeStatus() {
      const before = this.exchangeTile;
      let tile;
      if (!window.HistoryExchange) {
        tile = {state: 'inactive', headline: t('settings.history_exchange.not_active'), peers: 0, rows: 0, source: ''};
      } else {
        const status = window.HistoryExchange.status();
        if (!status.connected) {
          tile = {state: 'off', headline: status.reason || t('settings.history_exchange.disconnected'), peers: 0, rows: 0, source: ''};
        } else {
          tile = {
            state: 'on',
            headline: t('settings.history_exchange.tile.connected'),
            peers: status.peers.filter(peer => peer !== status.peerId).length,
            rows: status.addedRows || 0,
            source: status.lastSource || '',
          };
        }
      }
      // Beim Wechsel des Zustands blinkt nichts, sonst blinkte beim ersten
      // Laden jede Zahl.
      const comparable = before.state === 'on' && tile.state === 'on';
      this.exchangeFlash = {
        peers: comparable && before.peers !== tile.peers,
        rows: comparable && before.rows !== tile.rows,
        source: comparable && before.source !== tile.source,
      };
      this.exchangeTile = tile;
      clearTimeout(this.exchangeFlashTimer);
      this.exchangeFlashTimer = setTimeout(() => {
        this.exchangeFlash = {peers: false, rows: false, source: false};
      }, 700);
    },

    // Zustand der Energiestatistik. Die Antwort fuer den laufenden Tag
    // traegt status und companion mit, eine eigene Status-API braucht es
    // nicht.
    async loadEnergyStatsStatus() {
      try {
        this.energyStats = await requestJSON('/api/v1/energy/stats?period=day');
        this.energyStatsError = '';
      } catch (error) {
        this.energyStats = null;
        this.energyStatsError = error.message;
      }
    },

    // i18n-keys: settings.history.energy_stats.state.recording,
    // settings.history.energy_stats.state.paused,
    // settings.history.energy_stats.state.off,
    // settings.history.energy_stats.state.waiting_for_clock,
    // settings.history.energy_stats.ha.connected,
    // settings.history.energy_stats.ha.disconnected,
    // settings.history.energy_stats.ha.running
    get energyStatsLines() {
      if (!this.energyStats) return this.energyStatsError ? [this.energyStatsError] : [];
      const status = this.energyStats.status || {};
      const companion = this.energyStats.companion || {};
      const viaHA = window.hasFeature('ha_source');
      const lines = [t(`settings.history.energy_stats.state.${status.state || 'recording'}`)];
      if (companion.connected) {
        lines.push(t(viaHA ? 'settings.history.energy_stats.ha.connected' : 'settings.history.energy_stats.companion.connected'));
        if (companion.missing_days > 0 && companion.backfill_from) {
          const date = window.I18n.formatDate(companion.backfill_from, {day: '2-digit', month: '2-digit', year: 'numeric', timeZone: 'UTC'});
          if (viaHA) lines.push(t('settings.history.energy_stats.ha.running', {date}));
          else lines.push(tn('settings.history.energy_stats.backfill.running', companion.missing_days, {date}));
        } else {
          lines.push(t('settings.history.energy_stats.backfill.done'));
        }
      } else {
        lines.push(t(viaHA ? 'settings.history.energy_stats.ha.disconnected' : 'settings.history.energy_stats.companion.disconnected'));
      }
      if (status.write_error) lines.push(t('settings.history.energy_stats.write_error', {error: status.write_error}));
      if (status.corrupt_months && status.corrupt_months.length) {
        lines.push(t('settings.history.energy_stats.corrupt', {months: status.corrupt_months.join(', ')}));
      }
      return lines;
    },

    // Eine Lieferung aendert die Zahlen, ohne dass jemand den Knopf drueckt.
    followExchange() {
      if (this.exchangeListening) return;
      this.exchangeListening = true;
      window.addEventListener('dashboard-history-exchanged', () => this.refreshExchangeStatus());
      // Die Leistungsseite setzt die Live-Aktualisierung. Ohne den Wert hier würde
      // das nächste Speichern der allgemeinen Seite ihn zurücksetzen.
      window.addEventListener('performance-live-update-changed', (event) => {
        const value = Number(event.detail);
        if (Number.isFinite(value) && value > 0) {
          this.liveUpdateIntervalSeconds = value;
          this.rememberSaved({live_update_interval_seconds: value});
        }
      });
    },

    // Wirkt sofort und ohne "Speichern": der Modus gehoert diesem Geraet,
    // nicht dem Knoten, und laeuft deshalb nicht ueber payload().
    setExchangeMode(mode) {
      this.historyExchangeMode = mode === 'always' ? 'always' : 'on-demand';
      if (window.HistoryExchange && window.HistoryExchange.setMode) {
        window.HistoryExchange.setMode(this.historyExchangeMode).catch(() => {});
        // Beim Rueckwechsel auf on-demand gilt wieder die gespeicherte Wahl.
        if (window.HistoryExchange.serving) this.historyExchangeServe = window.HistoryExchange.serving();
      }
    },

    setExchangeServe(flag) {
      this.historyExchangeServe = Boolean(flag);
      if (window.HistoryExchange && window.HistoryExchange.setServe) {
        window.HistoryExchange.setServe(this.historyExchangeServe).catch(() => {});
      }
    },

    // Ein Klick auf - / + der Stepper. dir ist +1 oder -1; der Wert bleibt
    // in den Feldgrenzen aus STEP_FIELDS.
    stepField(name, dir) {
      const cfg = STEP_FIELDS[name];
      if (!cfg) return;
      const current = Number(this[name]);
      const base = Number.isFinite(current) ? current : cfg.min;
      const next = base + (dir < 0 ? -cfg.step : cfg.step);
      this[name] = Math.min(cfg.max, Math.max(cfg.min, next));
    },

    // Gedrueckt halten: der erste Schritt kommt ueber x-on:click (auch per
    // Tastatur), hier startet nur der Wiederholeinsatz - nach 400 ms alle
    // 80 ms ein weiterer Schritt, wie eine gehaltene Taste.
    startRepeat(name, dir) {
      this.releaseStep();
      this._holdTimer = setTimeout(() => {
        this._holdInterval = setInterval(() => this.stepField(name, dir), 80);
      }, 400);
    },

    releaseStep() {
      clearTimeout(this._holdTimer);
      clearInterval(this._holdInterval);
      this._holdTimer = null;
      this._holdInterval = null;
    },

    get historyBytesPerDay() {
      const rollup = window.HistoryRollup;
      const store = window.HistoryStore;
      if (!rollup) return 0;
      const estimate = rollup.estimateBytesPerDay({
        intervalSeconds: Number(this.historySampleIntervalSeconds) || 10,
        seriesCount: Number(this.historySeriesCount) || 1,
        rawBytes: store ? store.ROW_BYTES_RAW : 120,
        rollupBytes: store ? store.ROW_BYTES_ROLLUP : 160,
      });
      return estimate.raw + estimate.minute + estimate.fiveMinute;
    },

    get historyVolumeText() {
      return t('settings.history.volume_per_day', {bytes: this.formatBytes(this.historyBytesPerDay), series: this.historySeriesCount});
    },

    get historyBudgetText() {
      if (this.historyRetentionMode !== 'size') {
        return t('settings.history.budget_time', {hours: this.historyRetentionHours});
      }
      const perDay = this.historyBytesPerDay;
      if (!perDay) return t('settings.history.budget_size_only', {mb: this.historyBudgetMb});
      const days = Math.floor((Number(this.historyBudgetMb) * 1024 * 1024) / perDay);
      return t('settings.history.budget_size', {mb: this.historyBudgetMb, days});
    },

    get historyUsageText() {
      const own = t('settings.history.usage_own', {bytes: this.formatBytes(this.historyBytesUsed)});
      if (!this.historyEstimate) return own;
      // Der eigene Zaehler regelt, die Browser-Angabe ist die Gegenprobe:
      // sie zaehlt das ganze Origin und rundet grob.
      return t('settings.history.usage_browser', {own, usage: this.formatBytes(this.historyEstimate.usage), quota: this.formatBytes(this.historyEstimate.quota)});
    },

    formatBytes(bytes) {
      const value = Number(bytes) || 0;
      const n = window.I18n.formatNumber;
      if (value >= 1024 * 1024 * 1024) return `${n(value / (1024 * 1024 * 1024), 1)} GB`;
      if (value >= 1024 * 1024) return `${n(value / (1024 * 1024), 1)} MB`;
      if (value >= 1024) return `${n(value / 1024, 0)} kB`;
      return `${n(value, 0)} B`;
    },

    get storageHealthBadgeClass() {
      if (this.storageHealthLoading || !this.storageHealth) return 'storage-health-badge-unavailable';
      return this.storageHealth.available
        ? (this.storageHealth.mode === 'estimated' ? 'storage-health-badge-estimated' : 'storage-health-badge-measured')
        : 'storage-health-badge-unavailable';
    },

    get storageHealthBadgeLabel() {
      if (this.storageHealthLoading || !this.storageHealth) return t('storage_health.checking');
      if (!this.storageHealth.available) return t('storage_health.badge.unavailable');
      return this.storageHealth.mode === 'estimated' ? t('storage_health.badge.estimated') : t('storage_health.badge.measured');
    },

    formatStorageHealthTime(value) {
      return value ? window.I18n.formatDateTime(value) || '-' : '-';
    },

    formatStorageBytes(value) {
      const bytes = Number(value);
      if (!Number.isFinite(bytes)) return '-';
      const units = ['B', 'KB', 'MB', 'GB', 'TB'];
      let amount = bytes;
      let unit = 0;
      while (amount >= 1000 && unit < units.length - 1) { amount /= 1000; unit += 1; }
      return `${window.I18n.formatNumber(amount, unit > 1 ? 1 : 0)} ${units[unit]}`;
    },

    formatStorageDays(value) {
      const days = Number(value);
      return Number.isFinite(days) ? t('storage_health.days_format', {n: window.I18n.formatNumber(days, 1)}) : '-';
    },

    get valid() {
      return this.healthScoreThreshold >= 10 && this.healthScoreThreshold <= 3600 && this.sweepIntervalSeconds >= 1 &&
        this.liveUpdateIntervalSeconds >= 1 && this.liveUpdateIntervalSeconds <= 60 &&
        this.historySampleIntervalSeconds >= 5 && this.historySampleIntervalSeconds <= 3600 &&
        this.historyRetentionHours >= 1 && this.historyBudgetMb >= 16 &&
        this.learningProfileDays >= 14 && this.learningProfileDays <= 365 &&
        this.learningMinutesDays >= 1 && this.learningMinutesDays <= 365;
    },

    payload() {
      return {
        show_runtime_status: Boolean(this.showRuntimeStatus),
        device_view_mode: this.deviceViewMode,
        theme: this.theme,
        number_format: this.numberFormat,
        number_grouping: this.numberGrouping,
        show_config_entities_on_tile: Boolean(this.showConfigEntitiesOnTile),
        show_diagnostic_entities_on_tile: Boolean(this.showDiagnosticEntitiesOnTile),
        live_update_interval_seconds: Number(this.liveUpdateIntervalSeconds),
        wide_panels: [...this.widePanels],
        history_sample_interval_seconds: Number(this.historySampleIntervalSeconds),
        history_retention_mode: this.historyRetentionMode,
        history_retention_hours: Number(this.historyRetentionHours),
        history_budget_mb: Number(this.historyBudgetMb),
        history_raw_window_hours: Number(this.historyRawWindowHours),
        history_minute_window_days: Number(this.historyMinuteWindowDays),
        history_extra_entities: [...this.historyExtraEntities],
        history_exchange_disabled: Boolean(this.historyExchangeDisabled),
        chain_suggestions_disabled: Boolean(this.chainSuggestionsDisabled),
        chain_learning_disabled: Boolean(this.chainLearningDisabled),
        automation_patterns_disabled: Boolean(this.automationPatternsDisabled),
        automation_habits_disabled: Boolean(this.automationHabitsDisabled),
        automation_reliability_disabled: Boolean(this.automationReliabilityDisabled),
        automation_energy_disabled: Boolean(this.automationEnergyDisabled),
        learning_season_year_disabled: Boolean(this.learningSeasonYearDisabled),
        learning_excluded_devices: [...this.learningExcludedDevices],
        learning_profile_days: Number(this.learningProfileDays),
        learning_minutes_mode: this.learningMinutesMode,
        learning_minutes_location: this.learningMinutesLocation,
        learning_minutes_days: Number(this.learningMinutesDays),
        learning_ha_reconcile_disabled: Boolean(this.learningHaReconcileDisabled),
        learning_acknowledged: [...this.learningAcknowledged],
        learning_level: this.learningLevel,
        learning_round_seconds: this.learningRoundSeconds,
        history_views: [...this.historyViews],
        energy_stats_recording: this.energyStatsRecording,
        update_check_disabled: Boolean(this.updateCheckDisabled),
        changelog_history: this.changelogHistory,
        language_switch_hidden: Boolean(this.languageSwitchHidden),
        dashboard_title: String(this.dashboardTitle || '').trim(),
        dashboard_subtitle: String(this.dashboardSubtitle || '').trim(),
        dashboard_title_hidden: Boolean(this.dashboardTitleHidden),
        dashboard_subtitle_hidden: Boolean(this.dashboardSubtitleHidden),
      };
    },

    // Was die Kopfzeile zeigt: leer heisst Vorgabe wie im Server-Template.
    get mastheadPreviewTitle() {
      return String(this.dashboardTitle || '').trim() || DEFAULT_DASHBOARD_TITLE;
    },

    get mastheadPreviewSubtitle() {
      return String(this.dashboardSubtitle || '').trim() || t('masthead.subtitle');
    },

    // Zeigt die gespeicherte Kopfzeile ohne Neuladen.
    applyMasthead() {
      const title = this.mastheadPreviewTitle;
      const subtitle = this.mastheadPreviewSubtitle;
      document.title = title;
      document.querySelectorAll('[data-masthead-title]').forEach((node) => {
        node.textContent = title;
        node.hidden = Boolean(this.dashboardTitleHidden);
      });
      document.querySelectorAll('[data-masthead-subtitle]').forEach((node) => {
        node.textContent = subtitle;
        node.hidden = Boolean(this.dashboardSubtitleHidden);
      });
    },

    // Kept as a method so tests can replace it, jsdom cannot reload.
    reloadPage() {
      window.location.reload();
    },

    revisionConfig() {
      return {
        basePath: '/api/v1/settings',
        current: () => this.payload(),
        reload: () => this.load(),
        label: t('settings.revisions.label'),
      };
    },

    // The state of the shared save bar, see static/js/shared/save-bar.js.
    barSource() {
      const current = this.currentPayload();
      const changes = window.SettingsModel.changes(this.savedPayload, current);
      const error = window.SettingsModel.error(current);
      const reload = changes.some((change) => SAVE_RELOAD_KEYS.includes(change.key));
      const languageOnly = changes.every((change) => change.key === 'ui_language');
      return {
        changes,
        title: '',
        note: error || (reload ? t('save_bar.reload') : ''),
        bad: Boolean(error),
        // Language alone is never blocked: it is stored in the browser.
        blocked: Boolean(error) || (!this.canSave && !languageOnly),
        busy: this.saving || this.loading,
        hidden: !['general', 'display', 'history'].includes(this.activeSettingsPage),
        save: () => this.save(),
        discard: () => this.discard(),
      };
    },

    // The page state as payload(), plus the UI language that lives in the browser.
    currentPayload() {
      return {...this.payload(), ui_language: this.uiLanguage};
    },

    // Puts the saved state back into the form, the bar's discard.
    discard() {
      if (!this.savedDoc) return;
      this.applySettings(this.savedDoc);
      // savedDoc can differ from savedPayload (fields another browser changed).
      this.savedPayload = this.currentPayload();
    },

    async save() {
      if (this.savedPayload === null) return;
      if (this.barSource().blocked) return;
      // Hold the state that is sent. A change made while the request runs
      // stays in the bar afterwards.
      const sent = this.currentPayload();
      const patch = window.SettingsModel.patch(this.savedPayload, sent);
      this.saving = true;
      try {
        if (Object.keys(patch).length) {
          // saveSettingsFields reads the document again and keeps the fields this page does not show.
          this.savedDoc = await saveSettingsFields(patch, requestJSON);
        }
        this.savedPayload = sent;
        document.dispatchEvent(new CustomEvent('runtime-status-setting-changed', {detail: {enabled: this.showRuntimeStatus}}));
        document.dispatchEvent(new CustomEvent('device-view-mode-changed', {detail: {mode: this.deviceViewMode}}));
        document.documentElement.setAttribute('data-theme', this.theme);
        document.dispatchEvent(new CustomEvent('dashboard-theme-changed', {detail: {theme: this.theme}}));
        document.dispatchEvent(new CustomEvent('config-tile-setting-changed', {detail: {enabled: this.showConfigEntitiesOnTile}}));
        document.dispatchEvent(new CustomEvent('wide-panels-changed', {detail: {panels: [...this.widePanels]}}));
        document.dispatchEvent(new CustomEvent('history-settings-changed', {detail: {
          intervalSeconds: Number(this.historySampleIntervalSeconds),
          retentionMode: this.historyRetentionMode,
          retentionHours: Number(this.historyRetentionHours),
          budgetMB: Number(this.historyBudgetMb),
          rawWindowHours: Number(this.historyRawWindowHours),
          minuteWindowDays: Number(this.historyMinuteWindowDays),
          extraEntities: [...this.historyExtraEntities],
          exchangeDisabled: Boolean(this.historyExchangeDisabled),
        }}));
        document.dispatchEvent(new CustomEvent('language-switch-setting-changed', {detail: {visible: !this.languageSwitchHidden}}));
        window.dispatchEvent(new CustomEvent('energy-chain-suggestions-changed'));
        this.applyMasthead();
        this.$store.toasts.push(t('settings.saved'));
        this.loadEnergyStatsStatus();
        // Erst nach dem erfolgreichen Speichern: der Sprachwechsel laedt neu,
        // ungespeicherte Aenderungen gingen sonst verloren.
        if (window.I18n && this.uiLanguage !== window.I18n.lang) {
          window.I18n.setLanguage(this.uiLanguage);
        } else if ('number_format' in patch || 'number_grouping' in patch) {
          // Numbers are rendered by the server and by many scripts, a reload
          // applies a new format everywhere at once (like a language switch).
          this.reloadPage();
        }
      } catch (error) {
        this.$store.toasts.push(error.message, 'critical');
      } finally {
        this.saving = false;
      }
    },
  });

  // Sub pages a deep link (?page=) may open.
  const SETTINGS_PAGES = ['general', 'display', 'history', 'network', 'mqtt', 'homeassistant', 'tailscale', 'tiny-tuya', 'versions', 'system', 'users', 'checklist', 'backup', 'storage', 'performance'];
  // Mindestlaenge eines Passworts bis die Sitzung sie meldet (session.password_min_length),
  // danach gilt der Wert der Sitzung. Zeichen zaehlen als Codepunkte, wie auf dem Server.
  const ACCOUNT_MIN_PASSWORD = 10;
  const codePoints = (value) => [...(value || '')].length;

  // How far a finger has to travel sideways on the page picker before it
  // counts as a swipe to the neighbouring page instead of a tap.
  const PICKER_SWIPE_PX = 40;
  // How far the sheet has to be pulled down before it closes.
  const SHEET_DRAG_PX = 60;

  const settingsPage = () => ({
    activeSettingsPage: 'display',
    // Pro nachladbarer Unterseite die Ladezusage, damit ein laufendes oder
    // fertiges Laden wiederverwendet und ein Fehler erneut versucht wird.
    _subpageLoads: {},
    // The sub pages as the sidebar lists them: {page, icon, label, desc}. Read
    // once from the server-rendered sidebar, so the picker and the sheet show
    // exactly the same entries (installed services only, translated texts).
    pages: [],
    sheetOpen: false,
    swiped: false,
    swipeStartX: null,
    dragStartY: null,

    init() {
      const requested = new URLSearchParams(window.location.search).get('page');
      if (SETTINGS_PAGES.includes(requested)) this.activeSettingsPage = requested;
      // Ein Sprung von einer anderen Seite, etwa vom Monitoring zu den Lernfunktionen.
      const pending = window.__settingsPageRequest__;
      delete window.__settingsPageRequest__;
      if (SETTINGS_PAGES.includes(pending)) this.activeSettingsPage = pending;
      window.addEventListener('settings-page-open', (event) => {
        delete window.__settingsPageRequest__;
        const page = event.detail && event.detail.page;
        if (SETTINGS_PAGES.includes(page)) this.choosePage(page);
      });
      this.$watch('activeSettingsPage', (page) => this.ensureSubpage(page).catch(() => {}));
      this.ensureSubpage(this.activeSettingsPage).catch(() => {});
      this.$nextTick(() => {
        window.dashboardSettingsMasonry?.attach(this.$el);
        this.collectPages();
      });
    },

    // Laedt die Unterseite, deren Platzhalter noch data-subpage-src traegt, in
    // den Platzhalter. Ohne Platzhalter (Kernseiten, schon geladen) ist nichts
    // zu tun.
    ensureSubpage(page) {
      const wrapper = document.getElementById(`settings-sub-${page}`);
      if (!wrapper?.dataset.subpageSrc) return Promise.resolve();
      if (!this._subpageLoads[page]) {
        this._subpageLoads[page] = window.dashboardFragments.load(wrapper, {
          src: wrapper.dataset.subpageSrc,
          css: wrapper.dataset.subpageCss,
          script: wrapper.dataset.subpageScript,
          swap: 'inner',
        }).then(() => {
          wrapper.removeAttribute('data-subpage-src');
          window.dashboardSettingsMasonry?.attach(wrapper);
          window.dispatchEvent(new CustomEvent('settings-subpage-loaded', {detail: {page}}));
        }).catch((error) => {
          delete this._subpageLoads[page];
          throw error;
        });
      }
      return this._subpageLoads[page];
    },

    collectPages() {
      const list = this.$refs.subnav;
      if (!list) return;
      this.pages = [...list.querySelectorAll('[role="tab"]')].map((tab) => ({
        page: tab.getAttribute('aria-controls').replace(/^settings-/, ''),
        icon: (tab.querySelector('use')?.getAttribute('href') || '').replace(/^#/, ''),
        label: tab.querySelector('.settings-nav-title')?.textContent.trim() || '',
        desc: tab.querySelector('.settings-nav-desc')?.textContent.trim() || '',
      }));
    },

    currentIndex() {
      return Math.max(0, this.pages.findIndex((page) => page.page === this.activeSettingsPage));
    },

    currentPage() {
      return this.pages[this.currentIndex()] || {page: '', icon: '', label: '', desc: ''};
    },

    stepPage(delta) {
      const next = this.pages[this.currentIndex() + delta];
      if (next) this.activeSettingsPage = next.page;
    },

    openSheet() {
      // A swipe on the picker ends in a click as well; that one must not open
      // the sheet on top of the page the swipe just switched to.
      if (this.swiped) {
        this.swiped = false;
        return;
      }
      this.sheetOpen = true;
      this.$nextTick(() => document.querySelector('#settings-sheet .settings-nav-item.active')?.focus());
    },

    closeSheet() {
      if (!this.sheetOpen) return;
      this.sheetOpen = false;
      this.$refs.picker?.focus();
    },

    choosePage(page) {
      this.activeSettingsPage = page;
      this.closeSheet();
    },

    pickerSwipeStart(event) {
      this.swipeStartX = event.clientX;
    },

    pickerSwipeEnd(event) {
      if (this.swipeStartX === null) return;
      const dx = event.clientX - this.swipeStartX;
      this.swipeStartX = null;
      if (Math.abs(dx) < PICKER_SWIPE_PX) return;
      this.swiped = true;
      this.stepPage(dx < 0 ? 1 : -1);
    },

    // Pulling the grab handle down closes the sheet. Only the handle, never
    // the list: on touch the browser claims a vertical drag over the list for
    // scrolling and ends it with pointercancel. The capture keeps pointerup on
    // the handle even when the finger has left it.
    sheetDragStart(event) {
      this.dragStartY = event.clientY;
      event.currentTarget.setPointerCapture?.(event.pointerId);
    },

    sheetDragEnd(event) {
      if (this.dragStartY === null) return;
      const dy = event.clientY - this.dragStartY;
      this.dragStartY = null;
      if (dy > SHEET_DRAG_PX) this.closeSheet();
    },
  });

  const systemPanel = () => ({
    username: '',
    via: '',
    canSystemActions: false,
    csrfToken: '',
    loading: false,
    busy: false,

    async load() {
      this.loading = true;
      try {
        const session = await requestJSON('/api/v1/auth/session');
        this.username = session.username || '';
        this.via = session.via || '';
        this.canSystemActions = Boolean(session.system_actions);
        this.csrfToken = session.csrf_token || '';
      } catch (error) {
        this.$store.toasts.push(error.message, 'critical');
      } finally {
        this.loading = false;
      }
    },

    async logout() {
      this.loading = true;
      try {
        const logoutPath = window.apiIf('local_users', '/api/v1/auth/logout');
        if (logoutPath) await requestJSON(logoutPath, {method: 'POST'});
        window.location.assign(`${window.__DASHBOARD_BASE_PATH__ || ''}/`);
      } catch (error) {
        this.$store.toasts.push(error.message, 'critical');
        this.loading = false;
      }
    },

    async run(action, label) {
      if (!this.canSystemActions || this.busy) return;
      const confirmed = await this.$store.modal.confirm({
        title: t('settings.system_action.confirm_title', {action: label}),
        confirmLabel: label,
        danger: true,
      });
      if (!confirmed) return;
      this.busy = true;
      try {
        await requestJSON(`/api/v1/system/${action}`, {
          method: 'POST',
          headers: {'X-CSRF-Token': this.csrfToken},
        });
        this.$store.toasts.push(t('settings.system_action.started', {action: label}));
      } catch (error) {
        this.$store.toasts.push(error.message, 'critical');
      } finally {
        this.busy = false;
      }
    },
  });

  const tinyTuyaPanel = () => ({
    steps: [
      {id: 1, label: 'settings.tuya.step.access'},
      {id: 2, label: 'settings.tuya.step.device'},
      {id: 3, label: 'settings.tuya.step.dps'},
      {id: 4, label: 'settings.tuya.step.takeover'},
    ],
    get stepperLabel() {
      return t('settings.tuya.steps_label');
    },
    currentStep: 1,
    direction: 'forward',
    region: 'eu',
    accessID: '',
    accessSecret: '',
    savedCredentials: false,
    savedAccessIDHint: '',
    saveCredentials: false,
    devices: [],
    selectedDeviceID: '',
    device: {device_id: '', name: '', local_key: '', ip: '', version: 3.3},
    dps: [],
    rawStatus: '',
    switchDP: '',
    config: {id: '', name: '', device_type: 'valve'},
    loading: false,
    toolOutput: '',
    // Die ganze Einrichtung braucht setup_tiny_tuya. Ohne Sitzung (kein Konto)
    // bleibt sie offen, wie der Server es ohne Benutzer auch tut.
    canSetupTinyTuya: false,

    async init() {
      const session = await requestJSON('/api/v1/auth/session').catch(() => null);
      this.canSetupTinyTuya = session === null || Boolean(session.setup_tiny_tuya);
      try {
        const value = await requestJSON('/api/v1/tiny-tuya/credentials');
        this.savedCredentials = Boolean(value.configured);
        if (value.region) this.region = value.region;
        this.savedAccessIDHint = value.access_id_hint || '';
      } catch (error) {
        this.savedCredentials = false;
      }
    },

    get credentialsValid() {
      if (!this.region) return false;
      // A typed secret means explicit credentials, so an Access ID is required
      // too. Without a secret we rely on the saved credentials, regardless of
      // whatever the Access ID field currently holds (autofill or a leftover
      // value from an earlier query in this session).
      return this.accessSecret ? Boolean(this.accessID) : this.savedCredentials;
    },

    get deviceValid() {
      return Boolean(this.device.device_id && this.device.local_key && this.device.ip && Number(this.device.version) >= 3);
    },

    get configValid() {
      return Boolean(this.config.id && this.config.name && this.config.device_type && this.switchDP);
    },

    goToStep(id) {
      this.direction = id >= this.currentStep ? 'forward' : 'back';
      this.currentStep = id;
    },

    selectDevice() {
      const selected = this.devices.find(device => device.device_id === this.selectedDeviceID);
      if (!selected) return;
      this.device = {
        device_id: selected.device_id || '',
        name: selected.name || '',
        local_key: selected.local_key || '',
        ip: selected.ip || '',
        version: Number(selected.version || 3.3),
      };
      this.config.id = selected.device_id || '';
      this.config.name = selected.name || selected.device_id || '';
    },

    async loadDevices() {
      this.loading = true;
      this.toolOutput = '';
      try {
        this.devices = await requestJSON('/api/v1/tiny-tuya/devices', {
          method: 'POST',
          headers: {'Content-Type': 'application/json'},
          // Only send the Access ID alongside an explicitly typed secret;
          // otherwise let the backend fall back to the saved credentials.
          body: JSON.stringify({
            region: this.region,
            access_id: this.accessSecret ? this.accessID : '',
            access_secret: this.accessSecret,
          }),
        });
        if (!Array.isArray(this.devices) || this.devices.length === 0) throw new Error(t('settings.tuya.no_devices_found'));
        if (this.saveCredentials && this.accessSecret) {
          const saved = await requestJSON('/api/v1/tiny-tuya/credentials', {
            method: 'POST',
            headers: {'Content-Type': 'application/json'},
            body: JSON.stringify({region: this.region, access_id: this.accessID, access_secret: this.accessSecret}),
          });
          this.savedCredentials = Boolean(saved.configured);
          this.savedAccessIDHint = saved.access_id_hint || '';
          this.accessSecret = '';
        }
        this.selectedDeviceID = this.devices[0].device_id || '';
        this.selectDevice();
        this.goToStep(2);
      } catch (error) {
        this.$store.toasts.push(error.message, 'critical');
        this.toolOutput = error.toolOutput || error.message;
      } finally {
        this.loading = false;
      }
    },

    async testConnection() {
      this.loading = true;
      this.toolOutput = '';
      try {
        const result = await requestJSON('/api/v1/tiny-tuya/status', {
          method: 'POST',
          headers: {'Content-Type': 'application/json'},
          body: JSON.stringify(this.device),
        });
        this.dps = Array.isArray(result.dps) ? result.dps : [];
        this.rawStatus = JSON.stringify(result.raw || result, null, 2);
        this.switchDP = this.dps.some(item => String(item.id) === '1') ? '1' : (this.dps[0]?.id || '');
        this.goToStep(3);
      } catch (error) {
        this.$store.toasts.push(error.message, 'critical');
        this.toolOutput = error.toolOutput || error.message;
      } finally {
        this.loading = false;
      }
    },

    async saveDevice() {
      this.loading = true;
      this.toolOutput = '';
      try {
        const result = await requestJSON('/api/v1/tiny-tuya/configure', {
          method: 'POST',
          headers: {'Content-Type': 'application/json'},
          body: JSON.stringify({
            ...this.device,
            ...this.config,
            datapoints: {switch: String(this.switchDP)},
          }),
        });
        if (result.reload_failed) {
          this.$store.toasts.push(t('settings.tuya.save_error', {error: result.reload_error || t('common.unknown_error')}), 'critical');
        } else {
          this.$store.toasts.push(t('settings.tuya.save_success'));
        }
        this.accessSecret = '';
        this.device.local_key = '';
        this.goToStep(1);
      } catch (error) {
        this.$store.toasts.push(error.message, 'critical');
        this.toolOutput = error.toolOutput || error.message;
      } finally {
        this.loading = false;
      }
    },
  });

  const register = () => {
    if (!window.Alpine) return;
    Alpine.data('settingsPage', settingsPage);
    Alpine.data('settingsPanel', settingsPanel);
    Alpine.data('systemPanel', systemPanel);
    Alpine.data('tinyTuyaPanel', tinyTuyaPanel);
  };
  if (window.Alpine) register(); else document.addEventListener('alpine:init', register, {once: true});
})();
