#!/usr/bin/env bash
#
# Erzeugt <komponente>/CHANGELOG.md aus den Conventional-Commit-Prefixes
# (feat, fix, refactor, perf, docs, test, style, chore, dev, build, ci) der
# Commits, die die jeweilige Komponente betreffen.
#
# Jede Komponente hat ihre eigene VERSION-Datei, deren Patch-Level auf dem
# PR-Branch vom `Version bump`-Workflow hochgezaehlt wird (scripts/version/bump-patch.sh)
# - Major/Minor werden von Hand gepflegt. Ein neuer Abschnitt im Changelog
# entsteht deshalb nur, wenn sich Major oder Minor aendert, oder wenn der
# Commit selbst getaggt ist; reine Patch-Bumps bleiben im selben Abschnitt.
#
# Usage: ./generate_changelog.sh [--freeze-before <version>] [--rebuild] [<target>|all]
#   <target>: dashboard | common | battery_soc_core | ha-integration
#             | installer | installer-webui | bootstrap
#             | service:<dir>  (apsystems_ez1, automation, battery_soc, shelly,
#                               trucki, tuya_mqtt)
#
# Ohne Zielangabe (oder mit "all") werden alle Targets nacheinander generiert.
#
# Was zu einer Komponente zaehlt:
#   Der History-Walk laeuft ueber die Pfade der Komponente, ABER ohne ihre
#   eigene CHANGELOG.md und ohne eine reine VERSION-Datei. Beides ist
#   Buchhaltung, keine Arbeit: ein Squash-Merge traegt die Bot-Commits des
#   PR-Branches mit sich ("docs(changelog): ...", "chore(release): bump
#   component versions") und fasst damit JEDE <komponente>/CHANGELOG.md und
#   JEDE <komponente>/VERSION an - ohne diesen Ausschluss landet jeder PR in
#   jedem Changelog. Eine manifest.json bleibt drin: sie traegt neben
#   "version" auch echte Konfiguration.
#   Weil der reine Bump-Commit damit aus dem Walk faellt, kommt die
#   Ueberschrift des offenen Abschnitts aus der Versionsdatei im
#   Arbeitsverzeichnis (version_in_worktree).
#
# Versionen pro Dienst (ab services v0.4.0):
#   Jeder Dienst unter services/ ist eine eigene Komponente mit eigener
#   CHANGELOG.md und eigener Version im "version"-Feld seiner manifest.json
#   (nackte Semver, wie bei der HA-Integration). Fuer Commits von vor der
#   Umstellung faellt die Versionssuche auf services/VERSION zurueck, damit
#   die aelteren Abschnitte ihre Ueberschriften behalten.
#
# Duplikate:
#   1. Innerhalb eines Abschnitts (dedup_block_entries, laeuft ueber jeden
#      Abschnitt - auch die eingefrorenen): gibt es zu einem Eintragstext eine
#      Zeile mit "(#NN)", faellt die gleichlautende Zeile ohne "(#NN)" weg -
#      der In-PR-Commit, dessen Titel der Squash-Merge wiederholt. Zwei
#      verschiedene PRs mit gleichem Titel bleiben beide stehen. Das ist rein
#      entfernend, Handarbeit in einem Abschnitt bleibt sonst unberuehrt.
#   2. Ueber Abschnitte hinweg beim Zusammenfuehren, siehe
#      merge_section_blocks und die Release-Cap-Zusammenfuehrung unten.
#
# Reihenfolge:
#   Zum Schluss werden alle Abschnitte absteigend nach Version sortiert und
#   direkt benachbarte Abschnitte mit identischer Version zusammengefuehrt.
#   Abschnitte ohne "## vX.Y.Z"-Ueberschrift bleiben oben ("## [Unreleased]")
#   bzw. unten ("## Unversioniert ..."), je nachdem wo sie vorher standen.
#
# ha-integration (integrations/homeassistant/, die HACS-Integration) liest
# ihre Version aus custom_components/battery_soc/manifest.json ("version",
# nackte Semver ohne "v" - HACS/hassfest-Pflicht) statt aus einer
# VERSION-Datei; die Changelog-Ueberschriften nutzen trotzdem "vX.Y.Z" wie
# ueberall sonst, siehe scripts/release/publish_mirror.sh.
#
# Auto-Freeze (Standardverhalten):
#   Die bestehende CHANGELOG.md wird in Abschnitte zerlegt. Vom ersten
#   Abschnitt an (von oben), den die aktuelle Commit-Historie nicht mehr
#   hergibt - also mind. eine "(hash)"-Referenz, die "git log" fuer diese
#   Komponente nicht mehr kennt, oder ein Abschnitt ganz ohne Hashes -, wird
#   der Rest der Datei unveraendert uebernommen ("eingefroren"). Alles
#   darueber (was Git noch reproduzieren kann) wird wie gehabt neu aus der
#   Commit-Historie gebaut und oben angefuegt. So kann kein Lauf von Hand
#   gepflegte bzw. aus dem Vorgaenger-Repo uebernommene Alt-Historie mehr
#   plattmachen (History-freier Fork), und wiederholte Laeufe sind idempotent.
#   Ohne solchen Abschnitt (frische Datei, oder Git kennt noch alles) ist
#   Auto-Freeze wirkungslos und es wird komplett neu gebaut.
#
# Release-Cap-Zusammenfuehrung (immer, zusaetzlich zu Auto-Freeze):
#   Der unveroeffentlichte Stand bekommt genau EINEN Abschnitt. "Veroeffentlicht"
#   ist die hoechste Version dieser Komponente, die zu einem von HEAD
#   erreichbaren Repo-Tag gehoerte (ihre VERSION-/manifest.json-Datei an diesem
#   Tag, ueber Umbenennungen hinweg) - der Release-Cap. Jeder gebaute wie
#   eingefrorene "## vX.Y.Z"-Block echt oberhalb des Caps und <= der offenen
#   Version wird in den offenen (neuesten) Abschnitt gezogen - auch ueber einen
#   von Hand gesetzten Minor-/Major-Bump hinweg (der "chore: bump minor"-Commit
#   erzeugt sonst einen fast leeren "## vX.(Y+1).0" ueber dem "## vX.Y.Z", das
#   die eigentliche Arbeit haelt). Zusaetzlich wird ein eingefrorener Block mit
#   exakt der Version eines noch vorhandenen gebauten Abschnitts in diesen
#   gemergt. Vereinigung der Eintraege, dedupliziert ueber "(#NN)" oder den
#   Eintragstext ohne den angehaengten Hash - und zusaetzlich ueber den Text
#   ohne Hash UND ohne "(#NN)": hat eine Zeile dort ein Gegenstueck, dessen
#   "(hash)" die aktuelle Commit-Historie dieser Komponente noch kennt, faellt
#   jede gleichlautende Zeile mit einem Git nicht mehr bekannten Hash weg (z.B.
#   der In-Branch-Commit vor einem Squash-Merge, dessen Titel der neue
#   "(#NN)"-Eintrag der Merge-Referenz wiederholt). Bloecke <= Cap (getaggte
#   und vor einem Tag geschriebene aeltere), "## Unversioniert" und
#   Nicht-"vX.Y.Z"-Ueberschriften bleiben unberuehrt. Ausnahme: ein gebauter
#   Abschnitt, dessen Version an keinem Tag stand, wandert in den gebauten
#   Abschnitt des naechsthoeheren getaggten Release, mit dem er erschienen ist
#   (Minor-Bump und Tag im selben Commit: v0.7.26 -> v0.8.0), sofern er nicht
#   schon eingefroren in der Datei steht. Gibt es keinen
#   erreichbaren Tag (tagloses Repo), gilt der alte Fallback: nur derselbe Minor
#   wie der offene Abschnitt, neuer als der naechste getaggte Release darunter.
#
# --rebuild:
#   Auto-Freeze aus. Die CHANGELOG.md wird komplett aus der Commit-Historie
#   neu aufgebaut (nur noch --freeze-before / die Komponenten-Untergrenze
#   min_freeze frieren dann Abschnitte ein). Bewusster Voll-Neuaufbau.
#
# --freeze-before <version>:
#   Abschnitte mit Major.Minor < <version> werden unveraendert aus der
#   bestehenden CHANGELOG.md uebernommen (z.B. von Hand nachbearbeitete
#   Eintraege bleiben so erhalten) statt aus der Commit-Historie neu gebaut
#   zu werden. Ab <version> (inklusive) wird wie gewohnt aus der
#   Commit-Historie neu generiert, damit der aktuell offene Abschnitt neue
#   Commits aufnimmt. <version> akzeptiert "vX.Y", "X.Y" oder "vX.Y.Z".
#   Wirkt zusaetzlich zu Auto-Freeze: friert hoechstens mehr Abschnitte ein
#   (auch solche, die Git noch reproduzieren koennte), nie weniger.

set -euo pipefail

# Short hashes are always 7 characters. Git sizes %h by the object count, so a
# large local clone would otherwise rewrite every entry CI wrote. Appended as an
# environment config entry, so it wins over repo config and keeps the caller's.
_abbrev_n="${GIT_CONFIG_COUNT:-0}"
export "GIT_CONFIG_KEY_${_abbrev_n}=core.abbrev" "GIT_CONFIG_VALUE_${_abbrev_n}=7"
export GIT_CONFIG_COUNT=$((_abbrev_n + 1))
unset _abbrev_n

ALL_TARGETS=(
  dashboard common battery_soc_core ha-integration ha-icons ha-energy-node-companion
  installer installer-webui bootstrap
  service:apsystems_ez1 service:automation service:battery_soc
  service:shelly service:trucki service:tuya_mqtt
)

usage() {
  echo "Usage: $(basename "$0") [--freeze-before <version>] [--rebuild] [$(IFS='|'; echo "${ALL_TARGETS[*]}")|all]" >&2
}

declare -A LABELS=(
  [feat]="Features" [fix]="Fixes" [refactor]="Refactors" [perf]="Performance"
  [docs]="Documentation" [test]="Tests" [style]="Style" [chore]="Chores"
  [dev]="Dev" [build]="Build" [ci]="CI" [other]="Other"
)
TYPE_ORDER=(feat fix refactor perf docs test style chore dev build ci other)
# Reverse of LABELS: "### <Heading>" text -> type key, for re-parsing an
# already-rendered section back into buckets (merge_section_blocks).
declare -A LABEL_TO_TYPE=()
for _t in "${TYPE_ORDER[@]}"; do LABEL_TO_TYPE["${LABELS[$_t]}"]="$_t"; done
unset _t
VERSION_RE='^v([0-9]+)\.([0-9]+)\.([0-9]+)(-pre\.[0-9]+)?$'
FREEZE_VERSION_RE='^v?([0-9]+)\.([0-9]+)(\.[0-9]+)?$'
# The optional "!" before the colon is the Conventional-Commits breaking-change
# marker (feat!:, fix(scope)!:). It must not defeat type detection - the commit
# still belongs in its normal bucket - so it is captured as its own group and
# turned into a "⚠ Breaking" prefix in classify_and_append.
COMMIT_RE_SCOPED='^([a-zA-Z]+)\(([^)]*)\)(!?):[[:space:]](.*)$'
COMMIT_RE_PLAIN='^([a-zA-Z]+)(!?):[[:space:]](.*)$'

repo_root="$(git -C "$(dirname "$0")" rev-parse --show-toplevel)"

# Meldet (Exit 0), ob ein Commit an den Dateien der Komponente nur Kommentare
# und Leerzeilen aendert. Solche Commits bekommen keinen Changelog-Eintrag: ein
# Leser kann daraus nichts ableiten. Gelesen wird der Diff des Commits, begrenzt
# auf den Pathspec der Komponente (Argumente nach dem Hash). Konservativ: nur
# Dateitypen mit bekanntem Kommentarzeichen zaehlen, Binaer- und Modus-
# aenderungen, Umbenennungen (ohne -M zeigt git sie als Loeschen + Anlegen
# echter Zeilen) und ein Diff ohne eine einzige geaenderte Zeile gelten als
# echte Aenderung. Mehrzeilige Bloecke gelten nur, wenn jede Zeile mit dem
# Kommentarzeichen (bei Block-Kommentaren "*") beginnt.
comment_only_commit() {
  local hash="$1"; shift
  git -C "$repo_root" show --format= -U0 --no-renames --no-color "$hash" "$@" 2>/dev/null | awk '
    function slash(l) { return l ~ /^\/\// && l !~ /^\/\/go:/ || l ~ /^\/\*/ || l ~ /^\*(\/| |$)/ }
    function hash(l)  { return l ~ /^#/ && l !~ /^#!/ }
    function html(l)  { return l ~ /^<!--.*-->$/ }
    /^diff --git / {
      file = substr($0, index($0, " b/") + 3)
      base = file; sub(/.*\//, "", base)
      ext = base; if (ext ~ /\./) sub(/.*\./, "", ext); else ext = ""
      style = ""
      if (ext ~ /^(go|js|mjs|cjs|ts|css|c|h|java)$/) style = "slash"
      else if (ext ~ /^(py|sh|bash|yml|yaml|toml|service|timer|path|sudoers|conf)$/ || base ~ /^(Caddyfile|Dockerfile)$/) style = "hash"
      else if (ext == "html") style = "html"
      next
    }
    /^(old mode|new mode|Binary files|GIT binary patch)/ { bad = 1; next }
    /^(\+\+\+|---) / { next }
    /^[+-]/ {
      line = substr($0, 2); sub(/^[ \t]+/, "", line); sub(/[ \t]+$/, "", line)
      lines++
      if (line == "") next
      if (style == "slash" && slash(line)) next
      if (style == "hash" && hash(line)) next
      if (style == "html" && html(line)) next
      bad = 1
    }
    END { exit (lines > 0 && !bad) ? 0 : 1 }'
}

# Numerischer Semver-Vergleich auf zwei (major minor patch)-Tripeln:
# 0 (wahr), wenn das erste Tripel groesser ist als das zweite.
ver_gt() {
  (( 10#$1 > 10#$4
     || (10#$1 == 10#$4 && 10#$2 > 10#$5)
     || (10#$1 == 10#$4 && 10#$2 == 10#$5 && 10#$3 > 10#$6) ))
}

# Version einer Komponente (ueber die uebergebene Kandidatenliste) an einer
# beliebigen Git-Ref, normalisiert als "vX.Y.Z". Rueckgabe 1, wenn dort keine
# der Kandidatendateien existiert. Kapselt den manifest.json-Sonderfall
# (nackte Semver im "version"-Feld) genau wie der History-Walk in generate_one.
version_at_ref() {
  local ref="$1"; shift
  local vf raw
  for vf in "$@"; do
    raw="$(git -C "$repo_root" show "${ref}:${vf}" 2>/dev/null)" || continue
    if [[ "$vf" == *.json ]]; then
      local jv
      jv="$(python3 -c 'import json,sys
try:
    print(json.load(sys.stdin).get("version", ""))
except Exception:
    pass' <<< "$raw")"
      [[ -n "$jv" ]] && { printf 'v%s\n' "$jv"; return 0; }
    else
      raw="$(tr -d '[:space:]' <<< "$raw")"
      [[ -n "$raw" ]] && { printf '%s\n' "$raw"; return 0; }
    fi
  done
  return 1
}

# Aktuelle Version einer Komponente aus dem Arbeitsverzeichnis (nicht aus der
# Commit-Historie), normalisiert als "vX.Y.Z". Rueckgabe 1, wenn keine der
# Kandidatendateien existiert oder leer ist. Gegenstueck zu version_at_ref:
# der Bump-Commit steht nicht mehr im Pathspec des History-Walks, also kommt
# die Ueberschrift des offenen Abschnitts aus dieser Datei.
version_in_worktree() {
  local vf raw
  for vf in "$@"; do
    [[ -f "${repo_root}/${vf}" ]] || continue
    if [[ "$vf" == *.json ]]; then
      local jv
      jv="$(python3 -c 'import json,sys
try:
    print(json.load(open(sys.argv[1])).get("version", ""))
except Exception:
    pass' "${repo_root}/${vf}")"
      [[ -n "$jv" ]] && { printf 'v%s\n' "$jv"; return 0; }
    else
      raw="$(tr -d '[:space:]' < "${repo_root}/${vf}")"
      [[ -n "$raw" ]] && { printf '%s\n' "$raw"; return 0; }
    fi
  done
  return 1
}

# resolve_pre_version <hash>: Version eines Commits, dessen Versionsdatei ein
# "-pre.N"-Suffix traegt. Ergebnis in RESOLVED_PRE_VERSION: die Version am
# kleinsten finalen Tag (vX.Y.Z ohne Suffix), der den Commit enthaelt, sonst
# die Version im Arbeitsverzeichnis. Pro Lauf gecached (Schluessel comp:hash).
# Liest comp und version_file_candidates per dynamischem Scope aus generate_one.
declare -A PRE_VERSION_CACHE=()
RESOLVED_PRE_VERSION=""
resolve_pre_version() {
  local hash="$1" key="${comp}:$1"
  if [[ -n "${PRE_VERSION_CACHE[$key]:-}" ]]; then
    RESOLVED_PRE_VERSION="${PRE_VERSION_CACHE[$key]}"
    return 0
  fi
  local tag tv=""
  tag="$(git -C "$repo_root" tag --contains "$hash" 2>/dev/null \
    | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$' | sort -V | sed -n 1p || true)"
  if [[ -n "$tag" ]]; then
    tv="$(version_at_ref "$tag" "${version_file_candidates[@]}")" || tv=""
  fi
  if [[ ! "$tv" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
    tv="$(version_in_worktree "${version_file_candidates[@]}")" || tv=""
  fi
  RESOLVED_PRE_VERSION="$tv"
  PRE_VERSION_CACHE[$key]="$tv"
}

# in_open_span M m p: gehoert die Version (M.m.p) in den einen offenen
# Abschnitt? Liest per dynamischem Scope die Locals des Aufrufers (generate_one):
#   * mit Release-Cap (cap_major gesetzt): alles echt oberhalb des Caps bis
#     einschliesslich der offenen Version - auch ueber einen von Hand gesetzten
#     Minor-/Major-Bump hinweg;
#   * ohne Cap: nur derselbe Minor wie der offene Abschnitt und Patch > lb_patch
#     (das alte Same-Minor-Verhalten, damit taglose Repos unveraendert bleiben).
in_open_span() {
  local M="$1" m="$2" p="$3"
  $open_ok || return 1
  ver_gt "$M" "$m" "$p" "$open_major" "$open_minor" "${open_patch:-0}" && return 1
  if [[ -n "$cap_major" ]]; then
    ver_gt "$M" "$m" "$p" "$cap_major" "$cap_minor" "$cap_patch"
  else
    [[ "$M" == "$open_major" && "$m" == "$open_minor" ]] && (( 10#$p > lb_patch ))
  fi
}

freeze_before=""
rebuild=false
target=""

while [[ $# -gt 0 ]]; do
  case "$1" in
    --freeze-before)
      [[ $# -ge 2 ]] || { usage; exit 1; }
      freeze_before="$2"
      shift 2
      ;;
    --freeze-before=*)
      freeze_before="${1#*=}"
      shift
      ;;
    --rebuild)
      rebuild=true
      shift
      ;;
    dashboard|common|battery_soc_core|ha-integration|ha-icons|ha-energy-node-companion|installer|installer-webui|bootstrap|all|service:*)
      if [[ -n "$target" ]]; then
        usage
        exit 1
      fi
      target="$1"
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      usage
      exit 1
      ;;
  esac
done
target="${target:-all}"

freeze_major=""
freeze_minor=""
if [[ -n "$freeze_before" ]]; then
  if [[ "$freeze_before" =~ $FREEZE_VERSION_RE ]]; then
    freeze_major="${BASH_REMATCH[1]}"
    freeze_minor="${BASH_REMATCH[2]}"
  else
    echo "Ungueltige --freeze-before Version: '$freeze_before' (erwartet z.B. v1.2 oder 1.2.0)" >&2
    exit 1
  fi
fi

reset_bucket() {
  GBUCKET=()
  local t
  for t in "${TYPE_ORDER[@]}"; do GBUCKET[$t]=""; done
}

# Baut den akkumulierten GBUCKET-Inhalt der laufenden Gruppe zu einem
# Markdown-Abschnitt zusammen und haengt ihn (samt Major/Minor-Metadaten
# fuer --freeze-before) an SECTIONS an.
flush_group() {
  [[ -z "$group_date" ]] && return

  # Ueberschrift immer aus der KOMPONENTEN-Version (group_version), nicht aus dem
  # Tag-Namen: die Repo-Tags (vX.Y.Z) tragen den Dashboard-Stand, der fuer
  # services/common/... nichts bedeutet - ein "## v0.5.18" im services-Changelog
  # (Stand v0.2.x) waere schlicht falsch. Der Tag-Name greift nur, wenn die
  # Komponente an diesem Commit gar keine gueltige vX.Y.Z-Version hatte.
  local heading
  if [[ -n "$group_unversioned" ]]; then
    heading="## Unversioniert (bis ${group_date})"
  elif [[ "$group_version" =~ $VERSION_RE ]]; then
    heading="## ${group_version} (${group_date})"
  elif [[ -n "$group_tag" ]]; then
    heading="## ${group_tag} (${group_date})"
  else
    heading="## ${group_version} (${group_date})"
  fi

  local block="${heading}"$'\n\n'
  local t any=false
  for t in "${TYPE_ORDER[@]}"; do
    if [[ -n "${GBUCKET[$t]}" ]]; then
      any=true
      block+="### ${LABELS[$t]}"$'\n\n'"${GBUCKET[$t]}"$'\n'
    fi
  done
  [[ "$any" == true ]] || block+="_No changes yet._"$'\n\n'

  SECTIONS+=("$block")
  SECTION_MAJOR+=("$group_major")
  SECTION_MINOR+=("$group_minor")
  SECTION_UNVER+=("$group_unversioned")
  SECTION_VER+=("$group_version")
}

# 0, wenn $1 ein Target-Name ist (siehe ALL_TARGETS, plus service:<dir>).
is_target() {
  local t
  [[ "$1" == service:* ]] && return 0
  for t in "${ALL_TARGETS[@]}"; do [[ "$t" == "$1" ]] && return 0; done
  return 1
}

# Eigene Highlight-Zeile einer Commit-Nachricht ($2) fuer die Komponente $1.
# Der Block beginnt mit einer Zeile "Highlights:" und endet an der ersten
# Zeile, die nicht mit "- " beginnt; jede Zeile darin ist "- <target>: Text"
# (nur diese Komponente) oder "- Text" (jede Komponente ohne eigene Zeile).
# Gibt den Text aus, oder nichts, wenn es fuer diese Komponente keine Zeile gibt.
custom_highlight() {
  local comp="$1" body="$2" line text fallback="" in_block=false
  while IFS= read -r line; do
    line="${line%$'\r'}"
    if ! $in_block; then
      [[ "$line" =~ ^[[:space:]]*Highlights:[[:space:]]*$ ]] && in_block=true
      continue
    fi
    [[ "$line" =~ ^[[:space:]]*-[[:space:]]+(.*[^[:space:]])[[:space:]]*$ ]] || break
    text="${BASH_REMATCH[1]}"
    if [[ "$text" =~ ^([a-z_:-]+):[[:space:]]+(.+)$ ]] && is_target "${BASH_REMATCH[1]}"; then
      if [[ "${BASH_REMATCH[1]}" == "$comp" ]]; then
        printf '%s' "${BASH_REMATCH[2]}"
        return 0
      fi
    elif [[ -z "$fallback" ]]; then
      fallback="$text"
    fi
  done <<< "$body"
  printf '%s' "$fallback"
}

# PR-Kontext aus dem Version-bump-Workflow (.github/workflows/version-bump.yml).
# Auf dem PR-Branch gibt es den Squash-Commit noch nicht; mit diesen Werten
# bekommt der offene Abschnitt den Eintrag, den der Squash tragen wird -
# "Titel (#NN)" bzw. die eigene Highlight-Zeile aus dem PR-Text. Ohne
# CHANGELOG_PR_NUMBER (lokaler Lauf) passiert nichts.
PR_NUMBER="${CHANGELOG_PR_NUMBER:-}"
PR_TITLE="${CHANGELOG_PR_TITLE:-}"
PR_BODY_FILE="${CHANGELOG_PR_BODY_FILE:-}"
PR_BASE="${CHANGELOG_PR_BASE:-}"

# classify_and_append <hash> <subject> [<body>]
# <hash> leer: der Eintrag des offenen PRs (ohne Hash, den gibt es noch nicht).
# <body>: Commit-Nachricht ohne Betreff, Quelle einer eigenen Highlight-Zeile;
# fehlt sie, wird sie fuer einen Squash-Commit ("(#NN)") aus Git gelesen.
classify_and_append() {
  local hash="$1" subject="$2" body="${3-}"
  local type="other" scope="" rest="$subject" raw_type="" breaking=""
  if [[ "$subject" =~ $COMMIT_RE_SCOPED ]]; then
    raw_type="${BASH_REMATCH[1],,}"
    scope="${BASH_REMATCH[2]}"
    breaking="${BASH_REMATCH[3]}"
    rest="${BASH_REMATCH[4]}"
    [[ -n "${LABELS[$raw_type]:-}" ]] && type="$raw_type"
  elif [[ "$subject" =~ $COMMIT_RE_PLAIN ]]; then
    raw_type="${BASH_REMATCH[1],,}"
    breaking="${BASH_REMATCH[2]}"
    rest="${BASH_REMATCH[3]}"
    [[ -n "${LABELS[$raw_type]:-}" ]] && type="$raw_type"
  fi
  # Commit-Trailer, die in die Betreffzeile gerutscht sind (ein "git commit -m"
  # ohne Leerzeile vor dem Trailer-Block), gehoeren nicht in den Changelog.
  rest="$(sed -E 's/[[:space:]]*(Co-[Aa]uthored-[Bb]y|Signed-off-by|Reviewed-by|🤖 Generated with):?.*$//' <<< "$rest")"
  rest="${rest%"${rest##*[![:space:]]}"}"

  # Ein Squash-Commit (PR-Nummer am Ende) kann eine eigene Highlight-Zeile
  # mitbringen; sie ersetzt den PR-Titel, die PR-Nummer bleibt.
  if [[ "$rest" =~ ^(.*[^[:space:]])[[:space:]]+(\(#[0-9]+\))$ ]]; then
    local pr_ref="${BASH_REMATCH[2]}" custom
    if [[ $# -lt 3 && -n "$hash" ]]; then
      body="$(git -C "$repo_root" log -1 --format=%b "$hash")"
    fi
    custom="$(custom_highlight "$comp" "$body")"
    [[ -n "$custom" ]] && rest="${custom} ${pr_ref}"
  fi

  local entry="- "
  if [[ -n "$breaking" && -n "$scope" ]]; then
    entry+="**⚠ Breaking — ${scope}:** "
  elif [[ -n "$breaking" ]]; then
    entry+="**⚠ Breaking:** "
  elif [[ -n "$scope" ]]; then
    entry+="**${scope}:** "
  fi
  entry+="${rest}"
  [[ -n "$hash" ]] && entry+=" (${hash})"
  GBUCKET[$type]+="${entry}"$'\n'
}

# "(hash)"-Referenzen aus einem Markdown-Block ziehen (7-40 Hex in Klammern).
block_hashes() {
  grep -oE '\([0-9a-f]{7,40}\)' <<< "$1" | tr -d '()'
}

# 0, wenn der Block mind. eine "(hash)"-Referenz hat und Git jede davon in der
# aktuellen Historie dieser Komponente noch kennt (HIST_HASHES) - der Block
# laesst sich dann aus der Commit-Historie neu bauen. Sonst 1 (einfrieren).
# HIST_HASHES wird von generate_one als 'local -A' bereitgestellt.
block_reproducible() {
  local h had=false
  while IFS= read -r h; do
    [[ -z "$h" ]] && continue
    had=true
    [[ -n "${HIST_HASHES[$h]:-}" ]] || return 1
  done < <(block_hashes "$1")
  $had
}

# 0, wenn jede "(hash)"-Referenz des neu gebauten Abschnitts ($1) bereits im
# eingefrorenen Text ($2) steht (dann nicht noch einmal voranstellen).
section_covered_by() {
  local h had=false
  while IFS= read -r h; do
    [[ -z "$h" ]] && continue
    had=true
    grep -qF "($h)" <<< "$2" || return 1
  done < <(block_hashes "$1")
  $had
}

# Text eines Eintrags ($1, ohne das fuehrende "- ") ohne den angehaengten
# " (hash)" und - falls dann noch am Ende - ohne ein angehaengtes " (#NN)",
# in Kleinbuchstaben: der PR-Titel und der Commit-Betreff desselben Eintrags
# unterscheiden sich oft nur in der Gross-/Kleinschreibung des ersten
# Buchstabens. Nur ein Schluessel, nie die Ausgabe. Gemeinsamer Normalisierer
# fuer die beiden Dedup-Stufen in merge_section_blocks.
entry_norm_text() {
  sed -E 's/ \([0-9a-f]{7,40}\)$//; s/ \(#[0-9]+\)$//' <<< "$1" | tr '[:upper:]' '[:lower:]'
}

# Entfernt Duplikate INNERHALB eines einzelnen Abschnitts ("## ..."-Block).
# Der Schluessel eines Eintrags ist sein Text ohne den angehaengten " (hash)"
# UND ohne ein angehaengtes " (#NN)" (entry_norm_text). Regeln:
#   * gibt es zu diesem Schluessel im selben Abschnitt eine Zeile mit "(#NN)"
#     - die Squash-Merge-Referenz des PRs -, faellt jede gleichlautende Zeile
#     OHNE "(#NN)" weg (der In-PR-Commit, dessen Titel der Merge wiederholt);
#   * zwei Zeilen mit derselben "(#NN)" fallen auf eine zusammen;
#   * zwei Zeilen mit gleichem Text aber verschiedenen "(#NN)" bleiben beide
#     stehen - das sind zwei echte PRs mit demselben Titel;
#   * ohne "(#NN)" auf beiden Seiten bleibt die erste Zeile.
# Anders als merge_section_blocks arbeitet das rein entfernend: alle Zeilen,
# die keine Eintraege sind, bleiben unveraendert, nur eine "### "-Ueberschrift,
# die dadurch leer wird, faellt mit weg. Deshalb ist es auch auf eingefrorene
# und von Hand gepflegte Abschnitte anwendbar.
# Ergebnis in der globalen Variable DEDUPED_BLOCK (kein $(...) - erhaelt die
# Schluss-Newlines).
DEDUPED_BLOCK=""
dedup_block_entries() {
  local block="$1"
  local had_trailing_nl=false
  [[ "$block" == *$'\n' ]] && had_trailing_nl=true

  local -a lines=()
  mapfile -t lines < <(printf '%s' "$block")

  local -A has_pr=()
  local line body norm key
  for line in "${lines[@]}"; do
    [[ "$line" == "- "* ]] || continue
    body="${line#- }"
    [[ "$body" =~ \(#[0-9]+\) ]] || continue
    has_pr["$(entry_norm_text "$body")"]=1
  done

  # 1. Durchgang: doppelte Eintragszeilen weglassen, alles andere behalten.
  local -A seen=()
  local -a kept=()
  for line in "${lines[@]}"; do
    if [[ "$line" == "- "* ]]; then
      body="${line#- }"
      norm="$(entry_norm_text "$body")"
      if [[ "$body" =~ \(#([0-9]+)\) ]]; then
        key="pr:${BASH_REMATCH[1]}:${norm}"
      else
        [[ -n "${has_pr[$norm]:-}" ]] && continue
        key="txt:${norm}"
      fi
      [[ -n "${seen[$key]:-}" ]] && continue
      seen[$key]=1
    fi
    kept+=("$line")
  done

  # 2. Durchgang: eine "### "-Ueberschrift, unter der kein Eintrag mehr steht,
  # faellt samt der ihr folgenden Leerzeile weg.
  local -a out=()
  local i n=${#kept[@]} j
  for (( i = 0; i < n; i++ )); do
    if [[ "${kept[$i]}" == "### "* ]]; then
      local empty=true
      for (( j = i + 1; j < n; j++ )); do
        [[ "${kept[$j]}" == "### "* || "${kept[$j]}" == "## "* ]] && break
        if [[ "${kept[$j]}" == "- "* ]]; then empty=false; break; fi
      done
      if $empty; then
        if (( i + 1 < n )) && [[ -z "${kept[$((i+1))]}" ]]; then (( i++ )); fi
        continue
      fi
    fi
    out+=("${kept[$i]}")
  done

  # Kein $(...) - das wuerde die Leerzeile am Blockende schlucken, die den
  # Abschnitt von der naechsten "## "-Ueberschrift trennt.
  DEDUPED_BLOCK=""
  for line in "${out[@]}"; do DEDUPED_BLOCK+="${line}"$'\n'; done
  $had_trailing_nl || DEDUPED_BLOCK="${DEDUPED_BLOCK%$'\n'}"
}

# Entfernt aus einem Abschnitt ($1) jeden Eintrag, dessen Schluessel in der
# globalen Map XSEEN schon steht, und traegt die uebrigen Schluessel ein. Der
# Schluessel ist die PR-Nummer "(#NN)", sonst der Commit-Hash "(abc1234)";
# Eintraege ohne beides bleiben immer stehen. Aufrufer gehen die Abschnitte vom
# aeltesten zum neuesten durch: eine Aenderung erscheint nur im aeltesten
# Abschnitt, der sie nennt. Das faengt Eintraege, die ein aelterer, eingefrorener
# Abschnitt noch haelt, waehrend ein neu gebauter Abschnitt sie ebenfalls
# fuehrt (z.B. nachdem sich die Abschnittsgrenzen verschoben haben). Wie
# dedup_block_entries rein entfernend; eine leer gewordene "### "-Ueberschrift
# faellt mit weg. Ergebnis in XDEDUP_BLOCK.
declare -A XSEEN=()
XDEDUP_BLOCK=""
dedup_against_seen() {
  local block="$1"
  local had_trailing_nl=false
  [[ "$block" == *$'\n' ]] && had_trailing_nl=true

  local -a lines=() kept=() out=()
  mapfile -t lines < <(printf '%s' "$block")

  local line body key
  for line in "${lines[@]}"; do
    if [[ "$line" == "- "* ]]; then
      body="${line#- }"
      key=""
      if [[ "$body" =~ \(#([0-9]+)\) ]]; then
        key="pr:${BASH_REMATCH[1]}"
      elif [[ "$body" =~ \(([0-9a-f]{7,40})\)$ ]]; then
        key="h:${BASH_REMATCH[1]}"
      fi
      if [[ -n "$key" ]]; then
        [[ -n "${XSEEN[$key]:-}" ]] && continue
        XSEEN[$key]=1
      fi
    fi
    kept+=("$line")
  done

  local i n=${#kept[@]} j empty
  for (( i = 0; i < n; i++ )); do
    if [[ "${kept[$i]}" == "### "* ]]; then
      empty=true
      for (( j = i + 1; j < n; j++ )); do
        [[ "${kept[$j]}" == "### "* || "${kept[$j]}" == "## "* ]] && break
        if [[ "${kept[$j]}" == "- "* ]]; then empty=false; break; fi
      done
      if $empty; then
        if (( i + 1 < n )) && [[ -z "${kept[$((i+1))]}" ]]; then (( i++ )); fi
        continue
      fi
    fi
    out+=("${kept[$i]}")
  done

  XDEDUP_BLOCK=""
  for line in "${out[@]}"; do XDEDUP_BLOCK+="${line}"$'\n'; done
  $had_trailing_nl || XDEDUP_BLOCK="${XDEDUP_BLOCK%$'\n'}"
}

# Re-rendert den Primaerblock ($1, dessen "## ..."-Ueberschrift erhalten
# bleibt) mit der Vereinigung der "- "-Eintraege aller uebergebenen Bloecke,
# gruppiert nach "### Typ" (Reihenfolge: TYPE_ORDER). Zwei Dedup-Stufen:
#   1. exakt ueber die "(#NN)"-PR-Nummer, sonst ueber den Eintragstext ohne
#      den angehaengten " (hash)";
#   2. zusaetzlich ueber den Text ohne Hash UND ohne "(#NN)" (entry_norm_text):
#      hat eine Zeile dort ein Gegenstueck, dessen "(hash)" HIST_HASHES kennt
#      (von generate_one als 'local -A' bereitgestellt, siehe
#      block_reproducible), faellt jede gleichlautende Zeile mit einem Git
#      nicht mehr bekannten Hash weg - der In-Branch-Commit-Titel, den ein
#      Squash-Merge unter neuem Hash (und ggf. "(#NN)") wiederholt.
# Reihenfolge der Eintraege: erstes Auftreten. Ergebnis in der globalen
# Variable MERGED_BLOCK (kein $(...) - erhaelt die Schluss-Newlines).
MERGED_BLOCK=""
merge_section_blocks() {
  local primary="$1"; shift
  local heading="${primary%%$'\n'*}"
  local -A seen=() bucket=() norm_has_live=()
  local t
  for t in "${TYPE_ORDER[@]}"; do bucket[$t]=""; done
  local block line body h norm
  for block in "$primary" "$@"; do
    while IFS= read -r line; do
      [[ "$line" == "- "* ]] || continue
      body="${line#- }"
      [[ "$body" =~ \(([0-9a-f]{7,40})\)[[:space:]]*$ ]] || continue
      h="${BASH_REMATCH[1]}"
      [[ -n "${HIST_HASHES[$h]:-}" ]] || continue
      norm="$(entry_norm_text "$body")"
      norm_has_live["$norm"]=1
    done <<< "$block"
  done
  local cur_type key
  for block in "$primary" "$@"; do
    cur_type=""
    while IFS= read -r line; do
      if [[ "$line" =~ ^###[[:space:]]+(.+[^[:space:]])[[:space:]]*$ ]]; then
        cur_type="${LABEL_TO_TYPE[${BASH_REMATCH[1]}]:-other}"
      elif [[ "$line" == "- "* && -n "$cur_type" ]]; then
        body="${line#- }"
        norm="$(entry_norm_text "$body")"
        if [[ -n "${norm_has_live[$norm]:-}" ]] && [[ "$body" =~ \(([0-9a-f]{7,40})\)[[:space:]]*$ ]]; then
          h="${BASH_REMATCH[1]}"
          [[ -n "${HIST_HASHES[$h]:-}" ]] || continue
        fi
        if [[ "$body" =~ \(#([0-9]+)\) ]]; then
          key="pr:${BASH_REMATCH[1]}"
        else
          key="txt:$(sed -E 's/ \([0-9a-f]{7,40}\)$//' <<< "$body")"
        fi
        if [[ -z "${seen[$key]:-}" ]]; then
          seen[$key]=1
          bucket[$cur_type]+="${line}"$'\n'
        fi
      fi
    done <<< "$block"
  done
  MERGED_BLOCK="${heading}"$'\n\n'
  local any=false
  for t in "${TYPE_ORDER[@]}"; do
    if [[ -n "${bucket[$t]}" ]]; then
      any=true
      MERGED_BLOCK+="### ${LABELS[$t]}"$'\n\n'"${bucket[$t]}"$'\n'
    fi
  done
  [[ "$any" == true ]] || MERGED_BLOCK+="_No changes yet._"$'\n\n'
}

# Generiert die CHANGELOG.md einer einzelnen Komponente (dashboard|common).
generate_one() {
  local comp="$1"
  # out_dir_prefix: aktueller Pfad, in den die CHANGELOG.md geschrieben wird.
  # history_prefixes: alle Pfade (inkl. fruehere, durch Umbenennung
  # verlassene), ueber die die Commit-Historie der Komponente laeuft -
  # noetig, damit ein "git mv"/Package-Rename (z.B. werkstatt_iot_common ->
  # energy_node_common) die Historie nicht abschneidet.
  # version_file_candidates: VERSION-Datei an jedem dieser Pfade, in der
  # Reihenfolge geprueft, in der sie fuer einen Commit existieren kann.
  local out_dir_prefix
  # min_freeze: fest hinterlegte, permanente Freeze-Untergrenze fuer diese
  # Komponente (leer = keine). Schuetzt von Hand geschriebene Alt-Historie
  # dauerhaft davor, beim naechsten Lauf ohne --freeze-before (z.B. via
  # "all") platt zu einer Section verschmolzen zu werden - siehe
  # ha-integration unten: deren CHANGELOG.md enthielt vor der Umstellung auf
  # automatische Generierung mehrere von Hand geschriebene Abschnitte
  # innerhalb derselben Minor-Version (v0.1.0-v0.1.4).
  local -a history_prefixes=() version_file_candidates=() exclude_prefixes=() exclude_globs=()
  local min_freeze=""
  case "$comp" in
    dashboard)
      out_dir_prefix="dashboard/"
      history_prefixes=("dashboard/")
      version_file_candidates=("dashboard/VERSION")
      ;;
    common)
      out_dir_prefix="libs/energy_node_common/"
      history_prefixes=("libs/energy_node_common/" "src/werkstatt_iot_common/")
      version_file_candidates=(
        "libs/energy_node_common/VERSION"
        "src/energy_node_common/VERSION"
        "src/werkstatt_iot_common/VERSION"
      )
      ;;
    battery_soc_core)
      out_dir_prefix="libs/battery_soc_core/"
      history_prefixes=("libs/battery_soc_core/")
      version_file_candidates=("libs/battery_soc_core/VERSION" "src/battery_soc_core/VERSION")
      ;;
    service:*)
      # Ein einzelner Dienst unter services/. Seine Version steht im
      # "version"-Feld seiner manifest.json (nackte Semver); fuer Commits von
      # vor der Umstellung faellt die Suche auf die Dach-Version zurueck,
      # damit die alten Abschnitte ihre Ueberschriften behalten.
      local svc_dir="${comp#service:}"
      out_dir_prefix="services/${svc_dir}/"
      history_prefixes=("services/${svc_dir}/")
      # Die Geraeteliste (<name>_devices.json) ist Nutzerdaten des Nodes, kein
      # Code des Dienstes. Sie bekommt keinen Changelog-Eintrag (und bumpt die
      # Version nicht, siehe component_touched in scripts/version/components.sh).
      exclude_globs=("services/${svc_dir}/*_devices.json")
      version_file_candidates=(
        "services/${svc_dir}/manifest.json"
        "services/VERSION"
        "src/VERSION"
      )
      ;;
    installer)
      out_dir_prefix="installer/"
      history_prefixes=("installer/")
      version_file_candidates=("installer/VERSION")
      # Die Web-Oberflaeche ist ein eigenes Modul mit eigener Version und
      # eigenem Changelog (installer-webui).
      exclude_prefixes=("installer/webui/")
      ;;
    installer-webui)
      out_dir_prefix="installer/webui/"
      history_prefixes=("installer/webui/")
      version_file_candidates=("installer/webui/VERSION")
      ;;
    bootstrap)
      out_dir_prefix="scripts/bootstrap/"
      history_prefixes=("scripts/bootstrap/")
      version_file_candidates=("scripts/bootstrap/VERSION")
      ;;
    ha-integration)
      out_dir_prefix="integrations/homeassistant/"
      history_prefixes=("integrations/homeassistant/")
      version_file_candidates=("integrations/homeassistant/custom_components/battery_soc/manifest.json")
      # Das Icon-Set hat sein eigenes Target (ha-icons) und seinen eigenen
      # Changelog - hier nur die battery_soc-Integration, ohne die Dateien,
      # die allein dem Icon-Set gehoeren.
      exclude_prefixes=(
        "integrations/homeassistant/custom_components/energy_node_icons/"
        "integrations/homeassistant/mirror/energy_node_icons/"
        "integrations/homeassistant/icons.source.json"
        "integrations/homeassistant/tests/test_icon_set.py"
        "integrations/homeassistant/tests/test_icons_component.py"
        "integrations/homeassistant/custom_components/energy_node_companion/"
        "integrations/homeassistant/tests/test_history_"
        "integrations/homeassistant/tests/test_panel_"
      )
      # v0.1.0-v0.1.4 wurden von Hand als 5 getrennte Abschnitte geschrieben,
      # bevor diese Komponente ab v0.2.0 auf automatische Generierung
      # umgestellt wurde - dauerhaft eingefroren, siehe Kommentar oben.
      min_freeze="v0.2"
      ;;
    ha-icons)
      out_dir_prefix="integrations/homeassistant/custom_components/energy_node_icons/"
      history_prefixes=("integrations/homeassistant/custom_components/energy_node_icons/")
      version_file_candidates=("integrations/homeassistant/custom_components/energy_node_icons/manifest.json")
      ;;
    ha-energy-node-companion)
      out_dir_prefix="integrations/homeassistant/custom_components/energy_node_companion/"
      history_prefixes=("integrations/homeassistant/custom_components/energy_node_companion/")
      version_file_candidates=("integrations/homeassistant/custom_components/energy_node_companion/manifest.json")
      ;;
  esac

  # Effektive Freeze-Grenze: das groessere von --freeze-before (falls vom
  # Aufrufer gesetzt) und der Komponenten-Untergrenze min_freeze.
  local eff_major="" eff_minor=""
  if [[ -n "$min_freeze" ]]; then
    [[ "$min_freeze" =~ $FREEZE_VERSION_RE ]]
    eff_major="${BASH_REMATCH[1]}"
    eff_minor="${BASH_REMATCH[2]}"
  fi
  if [[ -n "$freeze_before" ]]; then
    if [[ -z "$eff_major" ]] || (( freeze_major > eff_major || (freeze_major == eff_major && freeze_minor > eff_minor) )); then
      eff_major="$freeze_major"
      eff_minor="$freeze_minor"
    fi
  fi
  local freeze_active=false
  [[ -n "$eff_major" ]] && freeze_active=true

  local changelog="${repo_root}/${out_dir_prefix}CHANGELOG.md"

  # auto_freeze (Standard, sofern nicht --rebuild): Abschnitte der bestehenden
  # CHANGELOG.md, deren Commit-Referenzen die aktuelle Commit-Historie nicht
  # mehr hergibt (von Hand gepflegte / aus dem Vorgaenger-Repo uebernommene
  # Alt-Historie - beim History-freien Fork faellt hier alles Vor-Fork-Wissen
  # rein), werden unveraendert eingefroren. Alles, was Git noch reproduzieren
  # kann, wird wie gehabt neu aus der Historie gebaut. So kann ein Lauf die
  # Alt-Historie nicht mehr plattmachen, bleibt aber idempotent.
  local auto_freeze=true
  $rebuild && auto_freeze=false

  local -A GBUCKET=()
  local -A HIST_HASHES=()   # alle %h dieser Komponente aus der Commit-Historie
  local group_unversioned="" group_major="" group_minor=""
  local group_version="" group_tag="" group_date=""
  local SECTIONS=() SECTION_MAJOR=() SECTION_MINOR=() SECTION_UNVER=() SECTION_VER=()

  reset_bucket

  local pathspec=("--" "${history_prefixes[@]}")
  local ex
  for ex in "${exclude_prefixes[@]}"; do
    pathspec+=(":(exclude)${ex}")
  done
  for ex in "${exclude_globs[@]}"; do
    pathspec+=(":(exclude,glob)${ex}")
  done
  # Die eigene CHANGELOG.md und die eigene Versionsdatei sind erzeugte bzw.
  # Buchhaltungs-Dateien, keine Arbeit an der Komponente. Sie muessen aus dem
  # Pathspec fallen, sonst zaehlt JEDER Squash-Merge als Aenderung an JEDER
  # Komponente: der Squash traegt die Bot-Commits des PR-Branches
  # ("docs(changelog): update changelogs", "chore(release): bump component
  # versions") mit sich und fasst dadurch alle <komponente>/CHANGELOG.md und
  # alle <komponente>/VERSION an. Genau so sind die Fremdeintraege entstanden
  # (Dashboard-PRs im battery_soc_core-Changelog usw.).
  # Folge: der reine Bump-Commit einer VERSION-Datei taucht im Walk nicht mehr
  # auf - die Ueberschrift des offenen Abschnitts kommt stattdessen aus der
  # aktuellen Versionsdatei, siehe version_in_worktree weiter unten.
  # Ausgenommen sind Versionsdateien, die nebenbei echte Konfiguration tragen:
  # eine manifest.json (Dienste unter services/, HA-Integration) haelt neben
  # "version" auch service_id, unit, bootstrap_step usw. Eine Aenderung daran
  # ist echte Arbeit an der Komponente und muss im Walk bleiben; der reine
  # Bump-Commit wird dort weiterhin ueber is_bump_commit herausgehalten.
  for ex in "${history_prefixes[@]}"; do
    pathspec+=(":(exclude)${ex}CHANGELOG.md")
  done
  for ex in "${version_file_candidates[@]}"; do
    [[ "$ex" == *.json ]] && continue
    pathspec+=(":(exclude)${ex}")
  done

  # The version-bump workflow's own changelog commits are skipped (see the
  # --invert-grep below) so a CHANGELOG.md never lists the commits that wrote
  # it. Its patch-bump commit ("chore(release): bump component versions") is
  # NOT skipped: the workflow now runs the bump before generate_changelog.sh
  # (see .github/workflows/version-bump.yml), and this walk needs to see it to
  # head the open section with the version it just produced. It still never
  # gets a changelog entry of its own - see the is_bump_commit check below.
  # Repo-Tags liegen oft auf einem Commit, der diese Komponente nicht anfasst
  # (z.B. v0.8.5 auf einem reinen HA-Commit). Der Walk unten sieht nur
  # Komponenten-Commits, "git tag --points-at" fand dort nie etwas, und die
  # Arbeit vor und nach dem Tag blieb eine Gruppe: schon veroeffentlichte
  # Eintraege standen wieder im offenen Abschnitt. Darum ordnet TAG_AT jedem
  # erreichbaren Tag den letzten Komponenten-Commit zu, der im Tag enthalten
  # ist (gleicher Pathspec und gleiche Filter wie der Walk).
  local -A TAG_AT=()
  local _vt _vh
  while IFS= read -r _vt; do
    # Pre-Tags (mit "-") trennen keine Abschnitte.
    [[ -z "$_vt" || "$_vt" == *-* ]] && continue
    _vh="$(git -C "$repo_root" log -1 --no-merges --format=%h \
      --invert-grep --grep='^docs(changelog): ' "$_vt" "${pathspec[@]}")"
    [[ -n "$_vh" && -z "${TAG_AT[$_vh]:-}" ]] && TAG_AT[$_vh]="$_vt"
  done < <(git -C "$repo_root" tag --merged HEAD 2>/dev/null)

  local prev_tagged=false
  local group_pre=false
  local first=true
  local hash subject
  while IFS=$'\t' read -r hash subject; do
    [[ -z "$hash" ]] && continue
    HIST_HASHES[$hash]=1

    local is_bump_commit=false
    [[ "$subject" == "chore(release): bump component versions" ]] && is_bump_commit=true

    local local_version=""
    local raw vf
    for vf in "${version_file_candidates[@]}"; do
      if raw="$(git -C "$repo_root" show "${hash}:${vf}" 2>/dev/null)"; then
        if [[ "$vf" == *.json ]]; then
          # manifest.json traegt eine nackte Semver (HACS/hassfest-Pflicht) -
          # fuer die einheitliche "vX.Y.Z"-Ueberschrift hier mit "v" versehen.
          local json_version
          json_version="$(python3 -c 'import json,sys
try:
    print(json.load(sys.stdin).get("version", ""))
except Exception:
    pass' <<< "$raw")"
          [[ -n "$json_version" ]] && local_version="v${json_version}"
        else
          local_version="$(tr -d '[:space:]' <<< "$raw")"
        fi
        # Nur abbrechen, wenn die Datei wirklich eine Version hergab. Eine
        # manifest.json ohne "version"-Feld (Commits von vor der Umstellung
        # auf Versionen pro Dienst) faellt sonst auf "Unversioniert" statt
        # auf den naechsten Kandidaten, die Dach-VERSION.
        [[ -n "$local_version" ]] && break
      fi
    done

    # Vorab-Commit (-pre.N in der Versionsdatei): Version am kleinsten finalen
    # Tag, der ihn enthaelt, sonst die aktuelle Arbeitsversion.
    local local_is_pre=false
    if [[ "$local_version" == *-pre.* ]]; then
      local_is_pre=true
      resolve_pre_version "$hash"
      local_version="$RESOLVED_PRE_VERSION"
    fi

    local local_unversioned=""
    local local_major="" local_minor=""
    if [[ "$local_version" =~ $VERSION_RE ]]; then
      local_major="${BASH_REMATCH[1]}"
      local_minor="${BASH_REMATCH[2]}"
    else
      local_unversioned=1
    fi

    local local_tag
    local_tag="${TAG_AT[$hash]:-}"

    local need_new_group=false
    if $first; then
      need_new_group=true
    elif $prev_tagged; then
      need_new_group=true
    elif $local_is_pre || $group_pre; then
      # Vorab-Commits: jede andere Version (exakt, nicht nur Major.Minor) ist ein
      # neuer Abschnitt. Die Branches laufen im Walk verschachtelt, sonst landet
      # ein Hauptlinien-Commit im Vorab-Abschnitt.
      [[ "$local_version" != "$group_version" ]] && need_new_group=true
    elif [[ -n "$local_unversioned" || -n "$group_unversioned" ]]; then
      [[ "$local_unversioned" != "$group_unversioned" ]] && need_new_group=true
    elif [[ "$local_major" != "$group_major" || "$local_minor" != "$group_minor" ]]; then
      need_new_group=true
    fi

    if $need_new_group; then
      flush_group
      reset_bucket
      group_unversioned="$local_unversioned"
      group_major="$local_major"
      group_minor="$local_minor"
      group_pre=$local_is_pre
    elif $local_is_pre; then
      group_pre=true
    fi

    # The bump commit only ever moves the open section's heading forward; it
    # never becomes an entry (nothing a reader could act on) and never counts
    # as a tag boundary.
    # Kommentar-Commits oeffnen und schliessen Abschnitte wie jeder andere,
    # bekommen aber keinen Eintrag (siehe comment_only_commit).
    local is_comment_commit=false
    $is_bump_commit || ! comment_only_commit "$hash" "${pathspec[@]}" || is_comment_commit=true
    $is_bump_commit || $is_comment_commit || classify_and_append "$hash" "$subject"
    group_version="$local_version"
    group_tag="$local_tag"
    group_date="$(git -C "$repo_root" log -1 --format=%ad --date=short "$hash")"

    if ! $is_bump_commit; then
      prev_tagged=false
      [[ -n "$local_tag" ]] && prev_tagged=true
    fi
    first=false
  done < <(git -C "$repo_root" log --no-merges --reverse --pretty=format:'%h%x09%s' \
    --invert-grep \
    --grep='^docs(changelog): ' \
    "${pathspec[@]}"; printf '\n')

  # Der Eintrag des offenen PRs (siehe PR_NUMBER oben), nur fuer Komponenten,
  # an denen der PR selbst etwas aendert - die Bot-Commits zaehlen nicht. Er
  # landet im offenen Abschnitt, dem der PR-Commits; ohne Tag auf dem letzten
  # Commit ist das die laufende Gruppe.
  # Ohne "grep -q": das bricht beim ersten Treffer ab, git log bekommt SIGPIPE,
  # und pipefail machte daraus "kein Treffer".
  local pr_own=""
  if [[ -n "$PR_NUMBER" && -n "$PR_TITLE" && -n "$PR_BASE" && -n "$group_date" && -z "$group_tag" ]]; then
    local _ph _ps
    while IFS=$'\t' read -r _ph _ps; do
      [[ -z "$_ph" ]] && continue
      [[ "$_ps" == "docs(changelog): "* || "$_ps" == "chore(release): bump component versions" ]] && continue
      comment_only_commit "$_ph" "${pathspec[@]}" && continue
      pr_own+="${_ps}"$'\n'
    done < <(git -C "$repo_root" log --format='%h%x09%s' "${PR_BASE}..HEAD" "${pathspec[@]}")
  fi
  if [[ -n "$pr_own" ]]; then
    local pr_body=""
    [[ -n "$PR_BODY_FILE" && -f "$PR_BODY_FILE" ]] && pr_body="$(cat "$PR_BODY_FILE")"
    classify_and_append "" "${PR_TITLE} (#${PR_NUMBER})" "$pr_body"
  fi

  # Ueberschrift des offenen Abschnitts: der reine Bump-Commit faellt aus dem
  # Pathspec (er fasst nur die Versionsdatei an), also kommt die Version des
  # offenen Abschnitts aus der Versionsdatei selbst. Nur wenn der Abschnitt
  # wirklich offen ist (kein Tag auf dem letzten Commit), ueberhaupt eine
  # Version hat und die Datei echt weiter ist als der Walk - ein getaggter
  # oder ein "Unversioniert"-Abschnitt bleibt, wie er ist.
  if [[ -n "$group_date" && -z "$group_tag" && -z "$group_unversioned" ]]; then
    local wt_version
    if wt_version="$(version_in_worktree "${version_file_candidates[@]}")" \
       && [[ "$wt_version" =~ $VERSION_RE ]]; then
      local wt_major="${BASH_REMATCH[1]}" wt_minor="${BASH_REMATCH[2]}" wt_patch="${BASH_REMATCH[3]}"
      local gv_major="" gv_minor="" gv_patch=""
      if [[ "$group_version" =~ $VERSION_RE ]]; then
        gv_major="${BASH_REMATCH[1]}"; gv_minor="${BASH_REMATCH[2]}"; gv_patch="${BASH_REMATCH[3]}"
      fi
      if [[ -z "$gv_major" ]] \
         || ver_gt "$wt_major" "$wt_minor" "$wt_patch" "$gv_major" "$gv_minor" "$gv_patch"; then
        group_version="$wt_version"
        group_major="$wt_major"
        group_minor="$wt_minor"
      fi
    fi
  fi

  flush_group

  # Vorab-Abschnitte mit gleicher Version zu einem zusammenfuehren: der Walk
  # kann einen Vorab-Abschnitt durch Hauptlinien-Commits zerreissen. Der
  # Abschnitt steht an der Position seines letzten Auftretens, also dort, wo
  # der neueste Stand des Vorab-Zweigs im Walk liegt.
  if (( ${#SECTIONS[@]} > 1 )); then
    local -A _pre_last=() _pre_block=()
    local -a _ns=() _nM=() _nm=() _nu=() _nv=()
    local _i _v _blk
    for (( _i = 0; _i < ${#SECTIONS[@]}; _i++ )); do
      _v="${SECTION_VER[$_i]}"
      [[ "$_v" == *-pre.* ]] && _pre_last[$_v]=$_i
    done
    for (( _i = 0; _i < ${#SECTIONS[@]}; _i++ )); do
      _v="${SECTION_VER[$_i]}"
      _blk="${SECTIONS[$_i]}"
      if [[ "$_v" == *-pre.* ]]; then
        if [[ -z "${_pre_block[$_v]:-}" ]]; then
          _pre_block[$_v]="$_blk"
        else
          merge_section_blocks "${_pre_block[$_v]}" "$_blk"
          _pre_block[$_v]="$MERGED_BLOCK"
        fi
        (( _pre_last[$_v] == _i )) || continue
        _blk="${_pre_block[$_v]}"
      fi
      _ns+=("$_blk")
      _nM+=("${SECTION_MAJOR[$_i]}")
      _nm+=("${SECTION_MINOR[$_i]}")
      _nu+=("${SECTION_UNVER[$_i]}")
      _nv+=("$_v")
    done
    SECTIONS=("${_ns[@]}")
    SECTION_MAJOR=("${_nM[@]}")
    SECTION_MINOR=("${_nm[@]}")
    SECTION_UNVER=("${_nu[@]}")
    SECTION_VER=("${_nv[@]}")
  fi

  # Release-Cap: die hoechste Version dieser Komponente, die zu einem von HEAD
  # erreichbaren Repo-Tag gehoerte - ihr letzter veroeffentlichter Stand. Alles
  # darueber ist unveroeffentlicht und gehoert in EINEN offenen Abschnitt, auch
  # ueber einen von Hand gesetzten Minor-/Major-Bump hinweg (siehe
  # Release-Cap-Zusammenfuehrung im Dateikopf). Leer, wenn es keinen
  # erreichbaren Tag gibt oder an keinem eine VERSION-Kandidatendatei existierte
  # (Komponente juenger als jeder Tag, oder ein tagloses Test-Repo) - dann
  # bleibt es beim Same-Minor-Fallback in in_open_span.
  local cap_major="" cap_minor="" cap_patch=""
  local _tag _tv
  # tagged_vers: jede Version dieser Komponente, die an einem erreichbaren Tag
  # stand ("vX.Y.Z"), fuer Fall 0b der Release-Cap-Zusammenfuehrung.
  local -a tagged_vers=()
  while IFS= read -r _tag; do
    # Pre-Tags (mit "-") zaehlen nicht als veroeffentlicht.
    [[ -z "$_tag" || "$_tag" == *-* ]] && continue
    _tv="$(version_at_ref "$_tag" "${version_file_candidates[@]}")" || continue
    [[ "$_tv" =~ $VERSION_RE ]] || continue
    tagged_vers+=("$_tv")
    if [[ -z "$cap_major" ]] || ver_gt "${BASH_REMATCH[1]}" "${BASH_REMATCH[2]}" "${BASH_REMATCH[3]}" \
                                        "$cap_major" "$cap_minor" "$cap_patch"; then
      cap_major="${BASH_REMATCH[1]}"
      cap_minor="${BASH_REMATCH[2]}"
      cap_patch="${BASH_REMATCH[3]}"
    fi
  done < <(git -C "$repo_root" tag --merged HEAD 2>/dev/null)

  # Bestehende CHANGELOG.md in Abschnitte ("## ...") zerlegen und - top-down -
  # den ersten Abschnitt suchen, ab dem eingefroren wird. Ausloeser:
  #   * auto_freeze: der Abschnitt ist aus der aktuellen Commit-Historie nicht
  #     reproduzierbar (mind. eine "(hash)"-Referenz fehlt in HIST_HASHES, oder
  #     der Abschnitt fuehrt gar keine Hashes) - typisch fuer von Hand
  #     gepflegte / vor dem History-freien Fork geschriebene Abschnitte.
  #   * --freeze-before / min_freeze: Abschnitt "## vX.Y." mit Major.Minor <
  #     eff_major.eff_minor, oder "## Unversioniert ...".
  # Ab dem Treffer wird der Rest der Datei unveraendert als frozen_tail
  # uebernommen; alles darueber baut sich neu aus der Commit-Historie auf.
  # Kein Treffer (frische Datei, oder Git kennt noch jeden Abschnitt) ->
  # frozen_tail bleibt leer, es wird komplett frisch generiert.
  local frozen_tail=""
  if { $auto_freeze || $freeze_active; } && [[ -f "$changelog" ]]; then
    local old_blocks_raw=()
    mapfile -d '' -t old_blocks_raw < <(awk 'BEGIN{RS="\n## "} NR>1{printf "## %s%c", $0, 0}' "$changelog")
    local n=${#old_blocks_raw[@]}
    local i old_block old_heading old_major old_minor
    local found=false
    for (( i = 0; i < n; i++ )); do
      old_block="${old_blocks_raw[$i]}"
      # awk's RS match verschluckt beim Splitten eine Newline an der
      # Abschnittsgrenze - hier zwischen Bloecken wieder ergaenzen, sonst
      # fehlt die Leerzeile vor der naechsten Ueberschrift. Der letzte Block
      # (laeuft bis EOF) hatte keine konsumierte Newline, also unveraendert.
      (( i < n - 1 )) && old_block+=$'\n'
      if ! $found; then
        old_heading="${old_block%%$'\n'*}"
        if $auto_freeze && ! block_reproducible "$old_block"; then
          found=true
        elif [[ -n "$eff_major" && "$old_heading" =~ ^\#\#\ v([0-9]+)\.([0-9]+)\. ]]; then
          old_major="${BASH_REMATCH[1]}"
          old_minor="${BASH_REMATCH[2]}"
          if (( old_major < eff_major || (old_major == eff_major && old_minor < eff_minor) )); then
            found=true
          fi
        elif [[ -n "$eff_major" && "$old_heading" == "## Unversioniert "* ]]; then
          found=true
        fi
      fi
      $found && frozen_tail+="$old_block"
    done
  fi

  # Release-Cap-Zusammenfuehrung: der offene (neueste) Abschnitt bekommt ALLES,
  # was oberhalb des letzten veroeffentlichten Stands liegt - egal ob es aus der
  # Commit-Historie neu gebaut oder als "## vX.Y.Z"-Block eingefroren wurde
  # (siehe Kommentar am Dateianfang). Drei Faelle:
  #   0. Ein neben dem offenen stehender gebauter Abschnitt liegt per
  #      in_open_span oberhalb des Caps -> in den offenen mergen. Faengt den von
  #      Hand gesetzten Minor-/Major-Bump ab, der sonst einen fast leeren
  #      Abschnitt ueber den legt, der die Eintraege haelt.
  #   1. Ein eingefrorener Block hat exakt die Version eines (nicht schon
  #      weggefalteten) gebauten Abschnitts -> in diesen mergen.
  #   2. Ein eingefrorener Block liegt per in_open_span im offenen Span -> in den
  #      offenen Abschnitt mergen. So wandern nach dem letzten Tag stehen
  #      gebliebene Pro-PR-Abschnitte hinein, waehrend vor dem Tag geschriebene
  #      Bloecke (<= Cap) an ihrem Platz bleiben.
  # Vereinigung der Eintraege, dedupliziert ueber "(#NN)" bzw. den Eintragstext
  # ohne Hash. "## Unversioniert" und Nicht-"vX.Y.Z"-Ueberschriften bleiben
  # unberuehrt.
  local nsec=${#SECTIONS[@]}
  local open_idx=$((nsec - 1))
  # The open section is the one with the highest version, not the last one the
  # walk produced. On the prerelease line the walk ends in main's commits of
  # a tagged release, which come after the prerelease commits in time but have
  # a lower version than the open -pre section.
  local _oi _ov
  for (( _oi = 0; _oi < nsec; _oi++ )); do
    [[ "${SECTION_UNVER[$_oi]}" == "1" ]] && continue
    [[ "${SECTION_VER[$_oi]}" =~ $VERSION_RE ]] || continue
    if [[ "${SECTION_UNVER[$open_idx]}" == "1" ]] || [[ ! "${SECTION_VER[$open_idx]}" =~ $VERSION_RE ]]; then
      open_idx=$_oi; continue
    fi
    _ov=("${BASH_REMATCH[@]:1:3}")
    [[ "${SECTION_VER[$_oi]}" =~ $VERSION_RE ]]
    # Equal versions keep the later section.
    ver_gt "${_ov[0]}" "${_ov[1]}" "${_ov[2]}" "${BASH_REMATCH[1]}" "${BASH_REMATCH[2]}" "${BASH_REMATCH[3]}" || open_idx=$_oi
  done
  local open_major="" open_minor="" open_patch="" open_ok=false
  if (( nsec > 0 )) && [[ "${SECTION_UNVER[$open_idx]}" != "1" && -n "${SECTION_MAJOR[$open_idx]}" ]]; then
    open_major="${SECTION_MAJOR[$open_idx]}"
    open_minor="${SECTION_MINOR[$open_idx]}"
    [[ "${SECTION_VER[$open_idx]}" =~ $VERSION_RE ]] && open_patch="${BASH_REMATCH[3]}"
    open_ok=true
  fi
  # lb_patch: Fallback-Untergrenze fuer in_open_span, wenn kein Cap gilt - Patch
  # des naechsttieferen gebauten Abschnitts mit gleichem Major.Minor wie der
  # offene (per Tag abgetrennt). Keiner -> -1.
  local lb_patch=-1 k
  if $open_ok; then
    for (( k = open_idx - 1; k >= 0; k-- )); do
      if [[ "${SECTION_MAJOR[$k]}" == "$open_major" && "${SECTION_MINOR[$k]}" == "$open_minor" ]]; then
        [[ "${SECTION_VER[$k]}" =~ $VERSION_RE ]] && lb_patch=$((10#${BASH_REMATCH[3]}))
        break
      fi
    done
    # A tagged section of the same minor may stand after the open one in the
    # walk (see open_idx above), it still is a lower bound.
    for (( k = open_idx + 1; k < nsec; k++ )); do
      if [[ "${SECTION_MAJOR[$k]}" == "$open_major" && "${SECTION_MINOR[$k]}" == "$open_minor" \
            && "${SECTION_VER[$k]}" =~ $VERSION_RE ]] && (( 10#${BASH_REMATCH[3]} > lb_patch )) \
            && (( 10#${BASH_REMATCH[3]} < 10#${open_patch:-0} )); then
        lb_patch=$((10#${BASH_REMATCH[3]}))
      fi
    done
  fi

  # Fall 0: gebaute Nachbarabschnitte oberhalb des Caps in den offenen ziehen.
  # SECTION_FOLDED markiert die weggefalteten Indizes fuer die Endausgabe.
  local -A SECTION_FOLDED=()
  if $open_ok && (( nsec > 1 )); then
    local -a _built_extra=()
    for (( k = nsec - 1; k >= 0; k-- )); do
      (( k == open_idx )) && continue
      [[ "${SECTION_UNVER[$k]}" == "1" ]] && continue
      [[ "${SECTION_VER[$k]}" =~ $VERSION_RE ]] || continue
      if in_open_span "${BASH_REMATCH[1]}" "${BASH_REMATCH[2]}" "${BASH_REMATCH[3]}"; then
        _built_extra+=("${SECTIONS[$k]}")
        SECTION_FOLDED[$k]=1
      fi
    done
    if (( ${#_built_extra[@]} > 0 )); then
      merge_section_blocks "${SECTIONS[$open_idx]}" "${_built_extra[@]}"
      SECTIONS[$open_idx]="$MERGED_BLOCK"
    fi
  fi

  if [[ -n "$frozen_tail" && $nsec -gt 0 ]]; then
    local -A ver_to_idx=()
    local s
    for (( s = 0; s < nsec; s++ )); do
      [[ -n "${SECTION_FOLDED[$s]:-}" ]] && continue
      [[ "${SECTION_UNVER[$s]}" != "1" && "${SECTION_VER[$s]}" =~ $VERSION_RE ]] \
        && ver_to_idx["${SECTION_VER[$s]}"]=$s
    done
    local ft_blocks=()
    mapfile -d '' -t ft_blocks < <(printf '%s' "$frozen_tail" | awk '
      BEGIN{RS="\n## "}
      { if (NR==1) printf "%s%c", $0, 0; else printf "## %s%c", $0, 0 }')
    local ft_n=${#ft_blocks[@]}
    # fold_into[idx] sammelt (NUL-getrennt) die in Abschnitt idx zu mergenden
    # eingefrorenen Bloecke; was nirgends hinpasst, bleibt in kept_tail.
    local -A fold_into=()
    local j ft_block ft_head ft_ver kept_tail="" target_idx
    for (( j = 0; j < ft_n; j++ )); do
      ft_block="${ft_blocks[$j]}"
      (( j < ft_n - 1 )) && ft_block+=$'\n'
      ft_head="${ft_block%%$'\n'*}"
      target_idx=""
      if [[ "$ft_head" =~ ^\#\#\ (v([0-9]+)\.([0-9]+)\.([0-9]+))\  ]]; then
        ft_ver="${BASH_REMATCH[1]}"
        if [[ -n "${ver_to_idx[$ft_ver]:-}" ]]; then
          target_idx="${ver_to_idx[$ft_ver]}"
        elif in_open_span "${BASH_REMATCH[2]}" "${BASH_REMATCH[3]}" "${BASH_REMATCH[4]}"; then
          target_idx=$open_idx
        fi
      fi
      # Vorab-Abschnitte (-pre.N) aus der Datei fallen in den offenen Abschnitt,
      # damit Umnummerierung und Strip keine Alt-Ueberschriften zuruecklassen.
      if [[ "$ft_head" =~ ^\#\#\ v[0-9]+\.[0-9]+\.[0-9]+-pre\.[0-9]+\  ]] && $open_ok; then
        target_idx=$open_idx
      fi
      if [[ -n "$target_idx" ]]; then
        fold_into[$target_idx]+="${ft_block}"$'\0'
      else
        kept_tail+="$ft_block"
      fi
    done
    if [[ ${#fold_into[@]} -gt 0 ]]; then
      for target_idx in "${!fold_into[@]}"; do
        local -a extra=()
        mapfile -d '' -t extra < <(printf '%s' "${fold_into[$target_idx]}")
        merge_section_blocks "${SECTIONS[$target_idx]}" "${extra[@]}"
        SECTIONS[$target_idx]="$MERGED_BLOCK"
      done
      frozen_tail="$kept_tail"
    fi
  fi

  # Fall 0b (nach Fall 1 und 2, damit frozen_tail nur noch die Bloecke haelt,
  # die wirklich eingefroren stehen bleiben): ein gebauter Abschnitt, dessen
  # Version an keinem Tag stand, ist
  # mit dem naechsthoeheren getaggten Release erschienen und wird in dessen
  # gebauten Abschnitt gezogen. Typisch: der Minor-/Major-Bump und der Tag
  # landen im selben Commit (v0.7.26 -> v0.8.0 getaggt). Vor dem Tag hat
  # Fall 0 die v0.7.x-Arbeit in den offenen v0.8.0 gezogen, danach liegt
  # v0.7.26 unter dem Cap und stuende sonst wieder als eigener Abschnitt da.
  if (( nsec > 1 && ${#tagged_vers[@]} > 0 )); then
    local -A _built_by_ver=() _fold_0b=()
    for (( k = 0; k < nsec; k++ )); do
      [[ -n "${SECTION_FOLDED[$k]:-}" || "${SECTION_UNVER[$k]}" == "1" ]] && continue
      [[ "${SECTION_VER[$k]}" =~ $VERSION_RE ]] && _built_by_ver["${SECTION_VER[$k]}"]=$k
    done
    local _sv _sM _sm _sp _t _next _nM _nm _np _is_tagged _to
    for (( k = 0; k < nsec; k++ )); do
      [[ -n "${SECTION_FOLDED[$k]:-}" || "${SECTION_UNVER[$k]}" == "1" ]] && continue
      [[ "${SECTION_VER[$k]}" =~ $VERSION_RE ]] || continue
      _sv="${SECTION_VER[$k]}"
      _sM="${BASH_REMATCH[1]}"; _sm="${BASH_REMATCH[2]}"; _sp="${BASH_REMATCH[3]}"
      _is_tagged=false _next=""
      for _t in "${tagged_vers[@]}"; do
        [[ "$_t" == "$_sv" ]] && { _is_tagged=true; break; }
        [[ "$_t" =~ $VERSION_RE ]] || continue
        ver_gt "${BASH_REMATCH[1]}" "${BASH_REMATCH[2]}" "${BASH_REMATCH[3]}" "$_sM" "$_sm" "$_sp" || continue
        if [[ -z "$_next" ]] || ver_gt "$_nM" "$_nm" "$_np" "${BASH_REMATCH[1]}" "${BASH_REMATCH[2]}" "${BASH_REMATCH[3]}"; then
          _next="$_t"; _nM="${BASH_REMATCH[1]}"; _nm="${BASH_REMATCH[2]}"; _np="${BASH_REMATCH[3]}"
        fi
      done
      $_is_tagged && continue
      [[ -n "$_next" ]] || continue
      # Alte Geschichte, die schon eingefroren in der Datei steht, bleibt wo
      # sie ist - die Endausgabe verwirft diesen Abschnitt ohnehin als Doppel.
      [[ -n "$frozen_tail" ]] && section_covered_by "${SECTIONS[$k]}" "$frozen_tail" && continue
      _to="${_built_by_ver[$_next]:-}"
      [[ -n "$_to" && "$_to" != "$k" ]] || continue
      _fold_0b[$_to]+="${SECTIONS[$k]}"$'\0'
      SECTION_FOLDED[$k]=1
    done
    for _to in "${!_fold_0b[@]}"; do
      local -a _extra_0b=()
      mapfile -d '' -t _extra_0b < <(printf '%s' "${_fold_0b[$_to]}")
      merge_section_blocks "${SECTIONS[$_to]}" "${_extra_0b[@]}"
      SECTIONS[_to]="$MERGED_BLOCK"
    done
  fi

  local final_blocks=()
  local idx=${#SECTIONS[@]}
  while (( idx > 0 )); do
    (( idx-- ))
    # In den offenen Abschnitt weggefaltete gebaute Abschnitte (Fall 0) nicht
    # noch einmal separat ausgeben.
    [[ -n "${SECTION_FOLDED[$idx]:-}" ]] && continue
    if [[ -n "$frozen_tail" ]]; then
      local is_new=true
      if [[ "${SECTION_UNVER[$idx]}" == "1" ]]; then
        is_new=false
      elif [[ -n "$eff_major" && -n "${SECTION_MAJOR[$idx]}" ]] \
        && (( SECTION_MAJOR[idx] < eff_major || (SECTION_MAJOR[idx] == eff_major && SECTION_MINOR[idx] < eff_minor) )); then
        is_new=false
      elif section_covered_by "${SECTIONS[$idx]}" "$frozen_tail"; then
        # jede "(hash)"-Referenz dieses neu gebauten Abschnitts steckt schon
        # im eingefrorenen Teil -> nicht doppelt voranstellen (Idempotenz).
        is_new=false
      fi
      $is_new || continue
    fi
    final_blocks+=("${SECTIONS[$idx]}")
  done

  # Letzte Schritte vor dem Schreiben: alle Abschnitte einsammeln, nach
  # Version sortieren, gleiche Versionen zusammenfuehren, Duplikate innerhalb
  # eines Abschnitts entfernen.
  local -a all_blocks=()
  local b
  for b in "${final_blocks[@]}"; do all_blocks+=("$b"); done
  if [[ -n "$frozen_tail" ]]; then
    local -a tail_blocks=()
    mapfile -d '' -t tail_blocks < <(printf '%s' "$frozen_tail" | awk '
      BEGIN{RS="\n## "}
      { if (NR==1) printf "%s%c", $0, 0; else printf "## %s%c", $0, 0 }')
    local tn=${#tail_blocks[@]} ti
    for (( ti = 0; ti < tn; ti++ )); do
      b="${tail_blocks[$ti]}"
      (( ti < tn - 1 )) && b+=$'\n'
      all_blocks+=("$b")
    done
  fi

  # Endsortierung. Die neu gebauten Abschnitte stehen bis hier oben und der
  # eingefrorene Rest darunter - das stimmt nur, solange beide Mengen sauber
  # getrennte Versionsbereiche abdecken. Sobald ein Abschnitt in der Mitte
  # einfriert (z.B. weil ein Commit nicht mehr zur Komponente zaehlt), steht
  # die Datei durcheinander. Deshalb hier einmal hart nach Version absteigend
  # sortieren; Abschnitte ohne "## vX.Y.Z"-Ueberschrift bleiben oben
  # ("## [Unreleased]") bzw. unten ("## Unversioniert ..."), je nachdem, wo
  # sie vorher standen. Anschliessend werden direkt benachbarte Abschnitte mit
  # derselben Version zu einem zusammengefuehrt.
  local -a head_blocks=() ver_rows=() foot_blocks=()
  local ai an=${#all_blocks[@]} seen_ver=false
  local bh bmaj bmin bpat bdate
  for (( ai = 0; ai < an; ai++ )); do
    bh="${all_blocks[$ai]%%$'\n'*}"
    if [[ "$bh" =~ ^\#\#\ v([0-9]+)\.([0-9]+)\.([0-9]+) ]]; then
      bmaj="${BASH_REMATCH[1]}"; bmin="${BASH_REMATCH[2]}"; bpat="${BASH_REMATCH[3]}"
      bdate="0000-00-00"
      [[ "$bh" =~ \(([0-9]{4}-[0-9]{2}-[0-9]{2})\) ]] && bdate="${BASH_REMATCH[1]}"
      ver_rows+=("$(printf '%06d.%06d.%06d\t%s\t%d' \
        "$((10#$bmaj))" "$((10#$bmin))" "$((10#$bpat))" "$bdate" "$ai")")
      seen_ver=true
    elif $seen_ver; then
      foot_blocks+=("${all_blocks[$ai]}")
    else
      head_blocks+=("${all_blocks[$ai]}")
    fi
  done

  local -a out_blocks=()
  for b in "${head_blocks[@]+"${head_blocks[@]}"}"; do out_blocks+=("$b"); done
  if (( ${#ver_rows[@]} > 0 )); then
    local -a sorted=()
    mapfile -t sorted < <(printf '%s\n' "${ver_rows[@]}" | LC_ALL=C sort -r -t$'\t' -k1,1 -k2,2)
    local row key prev_key="" idx
    local -a group=()
    for row in "${sorted[@]}" ""; do
      key=""; idx=""
      if [[ -n "$row" ]]; then
        key="${row%%$'\t'*}"
        idx="${row##*$'\t'}"
      fi
      if [[ "$key" != "$prev_key" && ${#group[@]} -gt 0 ]]; then
        if (( ${#group[@]} == 1 )); then
          out_blocks+=("${group[0]}")
        else
          merge_section_blocks "${group[@]}"
          out_blocks+=("$MERGED_BLOCK")
        fi
        group=()
      fi
      [[ -z "$row" ]] && break
      group+=("${all_blocks[$idx]}")
      prev_key="$key"
    done
  fi
  for b in "${foot_blocks[@]+"${foot_blocks[@]}"}"; do out_blocks+=("$b"); done

  # Duplikate innerhalb JEDES Abschnitts entfernen - auch in den eingefrorenen.
  # Das ist rein entfernend (siehe dedup_block_entries) und faengt den Fall,
  # den die Blockzusammenfuehrung nicht sieht: PR-Eintrag "(#NN)" und
  # gleichlautender In-PR-Eintrag stehen bereits im selben Abschnitt, beide mit
  # einem Hash, den Git noch kennt.
  local ob on=${#out_blocks[@]}
  for (( ob = 0; ob < on; ob++ )); do
    dedup_block_entries "${out_blocks[$ob]}"
    out_blocks[$ob]="$DEDUPED_BLOCK"
  done

  # Eine Aenderung gehoert in genau einen Abschnitt, den aeltesten, der sie
  # nennt (siehe dedup_against_seen). out_blocks steht absteigend, also von
  # hinten nach vorn.
  XSEEN=()
  for (( ob = on - 1; ob >= 0; ob-- )); do
    dedup_against_seen "${out_blocks[$ob]}"
    out_blocks[$ob]="$XDEDUP_BLOCK"
  done

  {
    echo "# Changelog"
    echo
    for b in "${out_blocks[@]}"; do
      printf '%s' "$b"
    done
  } > "$changelog"

  echo "$(basename "$0"): $changelog aktualisiert (${#final_blocks[@]} Abschnitte)" >&2
}

if [[ "$target" == "all" ]]; then
  for c in "${ALL_TARGETS[@]}"; do
    generate_one "$c"
  done
else
  generate_one "$target"
fi
