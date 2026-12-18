"""Oberflaeche des Reiters Form der Fake-Konsole (HTML-Fragment).

Gleiche Bausteine wie die anderen Reiter. form_html() setzt die Schaltflaechen
ein. Das Skript setzt window.tabs.form. Aktionen laufen ueber window.konsole.post.
Die Konsole fragt den Zustand alle paar Sekunden ab, so endet die Anzeige
"Wechsel läuft" von selbst.
"""

FORM_HTML = """<div id="tab-form">
<style>
#tab-form .form-buttons { display: flex; flex-wrap: wrap; gap: 6px; }
#tab-form .btn[aria-pressed="true"] { outline: 2px solid var(--accent); outline-offset: 2px; }
</style>

<div class="panel-head">
  <h2>Form</h2>
  <p class="panel-meta">Aktuelle Form: <span data-current>unbekannt</span></p>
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
<script>
(function () {
  const root = document.getElementById("tab-form");
  if (!root) return;

  const $ = (sel) => root.querySelector(sel);
  const LABELS = { pi: "Pi", addon: "Add-on", compose: "Compose" };

  function render(state) {
    root.querySelectorAll('[data-act="set"]').forEach((btn) => {
      btn.setAttribute("aria-pressed", String(btn.dataset.value === state.current));
    });
    $("[data-current]").textContent = LABELS[state.current] || state.current;
    $("[data-pending]").hidden = !state.pending;
    $("[data-pending-form]").textContent = LABELS[state.pending] || "";
  }

  root.addEventListener("click", (event) => {
    const btn = event.target.closest('[data-act="set"]');
    if (!btn || !root.contains(btn)) return;
    window.konsole.post("form", "set", { form: btn.dataset.value }, btn);
  });

  window.tabs = window.tabs || {};
  window.tabs.form = { render: render };
})();
</script>
</div>
"""

FORM_LABELS = {"pi": "Pi", "addon": "Add-on", "compose": "Compose"}


def _form_buttons(forms) -> str:
    return "\n".join(
        f'      <button type="button" class="btn" data-act="set" data-value="{name}" aria-pressed="false">{FORM_LABELS[name]}</button>'
        for name in forms
    )


def form_html(forms) -> str:
    """Fragment fuer den Reiter: eine Schaltflaeche je Form."""
    return FORM_HTML.replace("__FORM_BUTTONS__", _form_buttons(forms))
