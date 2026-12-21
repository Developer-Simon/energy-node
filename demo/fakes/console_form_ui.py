"""Oberflaeche des Reiters Container der Fake-Konsole (HTML-Fragment).

Gleiche Bausteine wie die anderen Reiter. form_html() setzt die Schaltflaechen
fuer Form und Geraetequelle ein. Das Skript setzt window.tabs.form. Aktionen
laufen ueber window.konsole.post.
Die Konsole fragt den Zustand alle paar Sekunden ab, so endet die Anzeige
"Wechsel läuft" von selbst.
"""

FORM_HTML = """<div id="tab-form">
<style>
#tab-form .form-buttons { display: flex; flex-wrap: wrap; gap: 6px; }
#tab-form .btn[aria-pressed="true"] { outline: 2px solid var(--accent); outline-offset: 2px; }
#tab-form .btn:disabled { opacity: 0.5; cursor: not-allowed; }
</style>

<div class="panel-head">
  <h2>Container</h2>
  <p class="panel-meta">Aktuelle Form: <span data-current>unbekannt</span>, Quelle: <span data-source>unbekannt</span></p>
</div>

<div class="grp" data-group="form">
  <h3>Form des Knotens</h3>
  <div class="list">
    <div class="row form-buttons">
__FORM_BUTTONS__
    </div>
  </div>
  <p class="note">Das Dashboard startet beim Wechsel neu, das dauert einige Sekunden.</p>
  <p class="note" data-pending hidden>Wechsel läuft ... Ziel: <span data-pending-form></span></p>
  <p class="grp-err"></p>
</div>

<div class="grp" data-group="source">
  <h3>Gerätequelle</h3>
  <div class="list">
    <div class="row form-buttons">
__SOURCE_BUTTONS__
    </div>
  </div>
  <p class="note">Die Quelle Home Assistant gibt es nur in der Form Add-on.</p>
  <p class="grp-err"></p>
</div>
<script>
(function () {
  const root = document.getElementById("tab-form");
  if (!root) return;

  const $ = (sel) => root.querySelector(sel);
  const LABELS = { pi: "Pi", addon: "Add-on", compose: "Compose" };
  const SOURCE_LABELS = { mqtt: "MQTT", ha: "Home Assistant" };

  function render(state) {
    root.querySelectorAll('[data-act="set"]').forEach((btn) => {
      btn.setAttribute("aria-pressed", String(btn.dataset.value === state.current));
    });
    root.querySelectorAll('[data-act="source"]').forEach((btn) => {
      btn.setAttribute("aria-pressed", String(btn.dataset.value === state.source));
      const effectiveForm = state.pending || state.current;
      if (btn.dataset.value === "ha") btn.disabled = effectiveForm !== "addon";
    });
    $("[data-current]").textContent = LABELS[state.current] || state.current;
    $("[data-source]").textContent = SOURCE_LABELS[state.source] || state.source;
    const targets = [LABELS[state.pending], SOURCE_LABELS[state.pending_source]].filter(Boolean);
    $("[data-pending]").hidden = targets.length === 0;
    $("[data-pending-form]").textContent = targets.join(", ");
  }

  root.addEventListener("click", (event) => {
    const btn = event.target.closest('[data-act="set"], [data-act="source"]');
    if (!btn || !root.contains(btn) || btn.disabled) return;
    if (btn.dataset.act === "source") {
      window.konsole.post("form", "set", { source: btn.dataset.value }, btn);
    } else {
      window.konsole.post("form", "set", { form: btn.dataset.value }, btn);
    }
  });

  window.tabs = window.tabs || {};
  window.tabs.form = { render: render };
})();
</script>
</div>
"""

FORM_LABELS = {"pi": "Pi", "addon": "Add-on", "compose": "Compose"}
SOURCE_LABELS = {"mqtt": "MQTT", "ha": "Home Assistant"}


def _buttons(values, labels, action) -> str:
    return "\n".join(
        f'      <button type="button" class="btn" data-act="{action}" data-value="{name}" aria-pressed="false">{labels[name]}</button>'
        for name in values
    )


def form_html(forms, sources) -> str:
    """Fragment fuer den Reiter: eine Schaltflaeche je Form und je Geraetequelle."""
    return (FORM_HTML
            .replace("__FORM_BUTTONS__", _buttons(forms, FORM_LABELS, "set"))
            .replace("__SOURCE_BUTTONS__", _buttons(sources, SOURCE_LABELS, "source")))
