#!/usr/bin/env bash
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
repo="$(git -C "$here" rev-parse --show-toplevel)"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

git -C "$tmp" init -q
git -C "$tmp" config user.email t@t
git -C "$tmp" config user.name t

# generate_changelog.sh resolves the repo root from its own location, so run a
# copy that lives inside the throwaway repo.
mkdir -p "$tmp/scripts/release"
cp "$repo/scripts/release/generate_changelog.sh" "$tmp/scripts/release/generate_changelog.sh"
script="$tmp/scripts/release/generate_changelog.sh"
cl="$tmp/dashboard/CHANGELOG.md"

commit() { git -C "$tmp" add -A && git -C "$tmp" commit -qm "$1"; }
gen() { ( cd "$tmp" && bash "$script" "$@" ); }
fail() { echo "FAIL: $1"; exit 1; }

# Root commit: dashboard component at v0.5.13, with a hand-written CHANGELOG.md
# carrying pre-fork history that git log can no longer see.
mkdir -p "$tmp/dashboard"
echo v0.5.13 > "$tmp/dashboard/VERSION"
cat > "$cl" <<'EOF'
# Changelog

## v0.5.12 (2026-09-05)

### Features

- hand-written entry that only exists in this file (deadbee1)

## v0.1.42 (2026-08-26)

### Fixes

- ancient hand-written fix (deadbee2)

## Unversioniert (bis 2026-08-20)

### Other

- prehistoric note (deadbee3)
EOF
commit "chore: initial public release"

echo hello > "$tmp/dashboard/app.js"
commit "feat(dashboard): shiny new thing"

# --- default (auto-freeze) --------------------------------------------------
gen dashboard
grep -q "shiny new thing"                    "$cl" || fail "new commit missing"
# v0.5.12 shares the open minor (0.5) with the regenerated section, so its
# entries are folded in rather than kept as a separate frozen block.
grep -q "hand-written entry that only exists" "$cl" || fail "v0.5.12 entry lost in same-minor merge"
[ "$(grep -c "^## v0.5.12 " "$cl")" -eq 0 ]         || fail "v0.5.12 not merged into the open-minor section"
grep -q "ancient hand-written fix"            "$cl" || fail "v0.1.42 section wiped"
grep -q "prehistoric note"                    "$cl" || fail "Unversioniert section wiped"

new_ln="$(grep -n "^## v0.5.13 " "$cl" | head -n1 | cut -d: -f1 || true)"
old_ln="$(grep -n "^## v0.1.42 " "$cl" | head -n1 | cut -d: -f1 || true)"
[ -n "$new_ln" ] && [ -n "$old_ln" ] && [ "$new_ln" -lt "$old_ln" ] \
  || fail "regenerated section not prepended above frozen history"

# frozen history (older minors) byte-identical from its first heading onward
git -C "$tmp" show HEAD:dashboard/CHANGELOG.md | awk 'f||/^## v0.1.42 /{f=1;print}' > "$tmp/want_tail"
awk 'f||/^## v0.1.42 /{f=1;print}' "$cl" > "$tmp/got_tail"
diff -u "$tmp/want_tail" "$tmp/got_tail" || fail "frozen tail was modified"

# --- idempotent -----------------------------------------------------------
cp "$cl" "$tmp/after_first"
gen dashboard
diff -u "$tmp/after_first" "$cl" || fail "second run changed the output"
[ "$(grep -c "^## v0.5.13 " "$cl")" -eq 1 ] || fail "duplicate v0.5.13 section after re-run"

# --- picks up a later commit, still one section, history intact -----------
echo more > "$tmp/dashboard/app2.js"
echo v0.5.14 > "$tmp/dashboard/VERSION"
commit "fix(dashboard): another change"
gen dashboard
grep -q "another change"                      "$cl" || fail "later commit missing"
grep -q "shiny new thing"                     "$cl" || fail "earlier post-fork commit lost"
grep -q "hand-written entry that only exists"  "$cl" || fail "hand-written history lost on 3rd run"
[ "$(grep -c "^## v0.5.1[0-9] " "$cl")" -eq 1 ] \
  || fail "open minor must stay a single section (regenerated, v0.5.12 folded in)"
[ "$(grep -c "shiny new thing" "$cl")" -eq 1 ] || fail "post-fork commit duplicated across sections"

# --- stale same-minor section (post-squash) is absorbed, not stacked --------
# After a PR squash-merges, the section the previous run wrote for this minor
# cites branch-commit hashes git can no longer see. The next run must fold that
# block into the freshly built open-minor section (union of entries, deduped by
# "(#NN)" or by text without the hash), not stack a new "## vX.Y.(Z+1)" on top.
echo seven > "$tmp/dashboard/app4.js"
echo v0.5.15 > "$tmp/dashboard/VERSION"
commit "feat(dashboard): shared feature (#7)"
sf_hash="$(git -C "$tmp" rev-parse --short HEAD)"
cat > "$cl" <<'EOF'
# Changelog

## v0.5.15 (2026-09-08)

### Features

- **dashboard:** shared feature, stale wording (#7) (deadaaa1)
- ghost entry from a squashed pr (deadaaa2)

### Fixes

- **dashboard:** Another change (deadaaa3)

## v0.3.0 (2026-07-01)

### Features

- older-minor feature that stays frozen (deadaaa4)

## v0.1.42 (2026-08-26)

### Fixes

- ancient hand-written fix (deadbee2)

## Unversioniert (bis 2026-08-20)

### Other

- prehistoric note (deadbee3)
EOF
commit "docs(changelog): simulate post-squash state"
gen dashboard
[ "$(grep -c "^## v0.5.15 " "$cl")" -eq 1 ] || fail "stale same-minor section stacked instead of merging"
grep -q "ghost entry from a squashed pr" "$cl" || fail "dangling-hash entry dropped in merge"
grep -qi "another change"                "$cl" || fail "reachable entry lost in merge"
# The stale line differs from the commit subject only in the case of the first letter.
[ "$(grep -ci "another change" "$cl")" -eq 1 ] || fail "entry duplicated across merged section (case)"
grep -q "stale wording"                  "$cl" && fail "PR-number dup not deduplicated (#7)"
[ "$(grep -c "^## v0.3.0 " "$cl")" -eq 1 ] || fail "older minor wrongly folded into open minor"
grep -q "older-minor feature that stays frozen" "$cl" || fail "frozen older-minor entry lost"
git -C "$tmp" show HEAD:dashboard/CHANGELOG.md | awk 'f||/^## v0.3.0 /{f=1;print}' > "$tmp/want_tail2"
awk 'f||/^## v0.3.0 /{f=1;print}' "$cl" > "$tmp/got_tail2"
diff -u "$tmp/want_tail2" "$tmp/got_tail2" || fail "frozen tail below the open minor was modified"

# --- a tagged release caps the merge: only post-tag stale blocks fold --------
# v0.5.15 becomes a real release tag. A later run leaves a stale "## v0.5.16"
# (post-tag, same minor as the open work) AND a stale "## v0.5.12" (written
# before the tag). Only the post-tag block folds into the open section; the
# pre-tag block stays where it is, below the tagged section.
git -C "$tmp" tag v0.5.15 "$sf_hash"
echo eight > "$tmp/dashboard/app5.js"
echo v0.5.16 > "$tmp/dashboard/VERSION"
commit "feat(dashboard): post-tag work"
cat > "$cl" <<EOF
# Changelog

## v0.5.16 (2026-09-10)

### Fixes

- stale open-section entry, dangling hash (deadbbb1)

## v0.5.15 (2026-09-08)

### Features

- **dashboard:** shared feature (#7) (${sf_hash})

## v0.5.12 (2026-09-06)

### Features

- pre-tag stale entry that must NOT fold into the open section (deadbbb3)

## v0.3.0 (2026-07-01)

### Features

- older-minor feature that stays frozen (deadaaa4)
EOF
commit "docs(changelog): pre-tag vs post-tag stale blocks"
gen dashboard
grep -q "stale open-section entry"   "$cl" || fail "post-tag stale block not folded into open section"
grep -q "post-tag work"              "$cl" || fail "open-section commit missing"
[ "$(grep -c "^## v0.5.16 " "$cl")" -eq 1 ] || fail "open section duplicated"
[ "$(grep -c "^## v0.5.15 " "$cl")" -eq 1 ] || fail "tagged release section lost or duplicated"
[ "$(grep -c "^## v0.5.12 " "$cl")" -eq 1 ] || fail "pre-tag same-minor block wrongly folded away"
grep -q "pre-tag stale entry that must NOT fold" "$cl" || fail "pre-tag stale entry lost"
o_ln="$(grep -n "^## v0.5.16 " "$cl" | cut -d: -f1)"
t_ln="$(grep -n "^## v0.5.15 " "$cl" | cut -d: -f1)"
p_ln="$(grep -n "^## v0.5.12 " "$cl" | cut -d: -f1)"
[ "$o_ln" -lt "$t_ln" ] && [ "$t_ln" -lt "$p_ln" ] || fail "section order wrong after tag-capped merge"

# --- --rebuild opts out --------------------------------------------------------
gen --rebuild dashboard
grep -q "another change"           "$cl" || fail "--rebuild dropped git history"
grep -q "ancient hand-written fix" "$cl" && fail "--rebuild kept frozen history"

# --- the version-bump workflow's housekeeping commits are not listed ---------
echo z > "$tmp/dashboard/app3.js"
commit "feat(dashboard): real change to list"
echo z2 >> "$tmp/dashboard/app3.js"
commit "chore(release): bump component versions"
printf '# Changelog\n\n' > "$tmp/dashboard/CHANGELOG.md"
commit "docs(changelog): regenerate component changelogs"
printf '# Changelog\n' > "$tmp/dashboard/CHANGELOG.md"
commit "docs(changelog): update changelogs"
gen --rebuild dashboard
grep -q "real change to list"      "$cl" || fail "real commit missing after housekeeping filter"
grep -q "bump component versions"  "$cl" && fail "chore(release) housekeeping commit was listed"
grep -q "changelogs"              "$cl" && fail "a docs(changelog) housekeeping commit was listed"

# --- the bump commit still heads the open section with its own version ------
# generate_changelog.sh runs after bump-patch.sh on the PR branch (see
# .github/workflows/version-bump.yml), so it walks the "chore(release): bump
# component versions" commit too -- it must move the open section's heading to
# the version that commit produced, without becoming an entry itself.
echo v0.5.18 > "$tmp/dashboard/VERSION"
commit "chore(release): bump component versions"
gen --rebuild dashboard
grep -q "^## v0.5.18 " "$cl"      || fail "bump commit's version did not become the open section heading"
grep -q "bump component versions" "$cl" && fail "bump commit itself got listed as an entry"

# --- semver breaking-change marker: `type!:` and `type(scope)!:` --------------
# The "!" must not defeat type detection (commit still lands in its normal
# bucket), and the entry gets a "⚠ Breaking" prefix rather than the raw
# subject leaking into "### Other".
echo b1 > "$tmp/dashboard/breaking1.js"
commit "feat!: drop the legacy node block"
echo b2 > "$tmp/dashboard/breaking2.js"
commit "fix(dashboard)!: reject configs without an explicit unit"
gen --rebuild dashboard
grep -qF '**⚠ Breaking:** drop the legacy node block' "$cl" \
  || fail "plain feat! entry missing its breaking marker / wrong bucket"
grep -qF '**⚠ Breaking — dashboard:** reject configs without an explicit unit' "$cl" \
  || fail "scoped fix! entry missing its breaking marker / wrong bucket"
grep -q "feat!: drop the legacy node block" "$cl" \
  && fail "raw feat! subject leaked (commit fell through to Other)"
awk '/^### /{sec=$0} /drop the legacy node block/{print sec}' "$cl" | grep -qx "### Features" \
  || fail "feat! not filed under Features"
awk '/^### /{sec=$0} /reject configs without an explicit unit/{print sec}' "$cl" | grep -qx "### Fixes" \
  || fail "fix(dashboard)! not filed under Fixes"

# --- cross-"(#NN)" duplicate removed by hash existence -----------------------
# A squash-merged PR's "(#NN)" entry can repeat an in-branch commit's exact
# title under a new hash. The pre-squash entry the previous run already froze
# (no "(#NN)", a hash git no longer knows) must not survive next to it: same
# text once the hash and any "(#NN)" are stripped, but only one hash is still
# reachable.
echo dup > "$tmp/dashboard/dup.js"
echo v0.5.19 > "$tmp/dashboard/VERSION"
commit "fix(dashboard): rename the frobnicator (#31)"
cat > "$cl" <<'EOF'
# Changelog

## v0.5.19 (2026-09-11)

### Fixes

- **dashboard:** rename the frobnicator (deadccc1)
EOF
commit "docs(changelog): simulate the pre-squash frobnicator entry"
gen dashboard
[ "$(grep -c "rename the frobnicator" "$cl")" -eq 1 ] \
  || fail "stale pre-squash duplicate not removed by the hash-existence dedup"
grep -q "rename the frobnicator (#31)" "$cl" \
  || fail "live (#NN) entry lost while deduplicating"

# --- a foreign commit (only CHANGELOG.md / VERSION) is not this component's --
# A squash-merge carries the PR branch's bot commits with it, so it touches
# every component's CHANGELOG.md and VERSION even when it changed nothing in
# that component. Those two files must not put a commit into the walk --
# otherwise every PR lands in every component's changelog.
echo v0.6.0 > "$tmp/dashboard/VERSION"
printf '# Changelog\n' > "$cl"
commit "feat(installer): something that never touched the dashboard"
mkdir -p "$tmp/installer"
echo real > "$tmp/installer/main.go"
commit "feat(installer): real installer work"
echo local > "$tmp/dashboard/local.js"
commit "feat(dashboard): real dashboard work"
gen --rebuild dashboard
grep -q "real dashboard work" "$cl" \
  || fail "the component's own commit is missing"
grep -q "something that never touched the dashboard" "$cl" \
  && fail "a CHANGELOG.md/VERSION-only commit was listed as dashboard work"
grep -q "real installer work" "$cl" \
  && fail "a commit outside the component was listed"

# --- the open section is headed by the current VERSION file ------------------
# The bump commit only touches VERSION, so it is no longer in the walk. The
# heading has to come from the version file itself.
echo v0.6.1 > "$tmp/dashboard/VERSION"
commit "chore(release): bump component versions"
gen --rebuild dashboard
grep -q "^## v0.6.1 " "$cl" \
  || fail "open section not headed by the current VERSION file"

# --- duplicate inside ONE section: "(#NN)" wins over the in-PR entry ---------
# Both hashes are alive here, so the hash-existence rule cannot decide; the
# entry carrying the PR reference is the one to keep.
echo dd > "$tmp/dashboard/dd.js"
commit "fix(dashboard): stop the springs from fighting"
echo dd2 >> "$tmp/dashboard/dd.js"
commit "fix(dashboard): stop the springs from fighting (#41)"
gen --rebuild dashboard
[ "$(grep -c "stop the springs from fighting" "$cl")" -eq 1 ] \
  || fail "in-PR duplicate not removed inside the section"
grep -q "stop the springs from fighting (#41)" "$cl" \
  || fail "the (#NN) entry is the one that must survive"

# --- two different PRs with the same title both stay -------------------------
echo t1 > "$tmp/dashboard/t1.js"
commit "fix(dashboard): tidy up (#50)"
echo t2 > "$tmp/dashboard/t2.js"
commit "fix(dashboard): tidy up (#51)"
gen --rebuild dashboard
[ "$(grep -c "tidy up (#5" "$cl")" -eq 2 ] \
  || fail "two distinct PRs with the same title must both be listed"

# --- an emptied "### " heading disappears with its entries -------------------
cat > "$cl" <<'EOF'
# Changelog

## v0.6.1 (2026-09-12)

### Features

- **dashboard:** only here once (#60)
- **dashboard:** only here once

### Fixes

- **dashboard:** a real fix (#61)
EOF
commit "docs(changelog): hand-written section with an in-PR duplicate"
gen dashboard
[ "$(grep -c "only here once" "$cl")" -eq 1 ] \
  || fail "duplicate inside a frozen section not removed"
grep -q "a real fix (#61)" "$cl" || fail "frozen section lost an entry"
grep -q "^### Features" "$cl"    || fail "a still-populated heading was dropped"

# --- commit trailers do not leak into an entry -------------------------------
echo tr > "$tmp/dashboard/tr.js"
commit "feat(dashboard): add the orchestrator script Co-Authored-By: Claude Haiku 4.5 <noreply@anthropic.com>"
gen --rebuild dashboard
grep -q "Co-Authored-By" "$cl" && fail "a commit trailer leaked into the changelog"
grep -qF "**dashboard:** add the orchestrator script (" "$cl" \
  || fail "entry text lost while stripping the trailer"

# --- service:<dir>: own changelog, own version out of manifest.json ---------
# A service's version lives in its manifest.json, which also carries real
# configuration -- so, unlike a plain VERSION file, it must stay in the walk.
# For commits from before the split there is no "version" field yet; the
# lookup then falls back to the services umbrella VERSION so the older
# sections keep meaningful headings.
mkdir -p "$tmp/services/shelly"
echo v0.3.0 > "$tmp/services/VERSION"
printf '{\n  "service_id": "shelly",\n  "kind": "device"\n}\n' \
  > "$tmp/services/shelly/manifest.json"
echo rpc > "$tmp/services/shelly/shelly_rpc.py"
commit "feat(shelly): talk to the RPC endpoint"
printf '{\n  "service_id": "shelly",\n  "version": "0.4.0",\n  "kind": "device"\n}\n' \
  > "$tmp/services/shelly/manifest.json"
commit "feat(shelly): give the service its own version"
scl="$tmp/services/shelly/CHANGELOG.md"
gen --rebuild service:shelly
[ -f "$scl" ] || fail "service:shelly wrote no changelog"
grep -q "talk to the RPC endpoint" "$scl" || fail "service commit missing"
grep -q "give the service its own version" "$scl" || fail "manifest.json change missing from the walk"
grep -q "^## v0.4.0 " "$scl" || fail "open section not headed by the manifest version"
awk '/^## /{sec=$0} /talk to the RPC endpoint/{print sec}' "$scl" | grep -q "v0.3.0\|v0.4.0" \
  || fail "pre-split commit did not fall back to the umbrella version"

# A device list (<name>_devices.json) is node data: a commit that only changes
# it gets no entry in the service changelog.
echo '{"devices": []}' > "$tmp/services/shelly/shelly_devices.json"
commit "chore(onboarding): ship an empty device list"
gen --rebuild service:shelly
grep -q "ship an empty device list" "$scl" \
  && fail "a device-list-only commit got a service changelog entry"

# --- installer, installer-webui and bootstrap are separate components --------
# installer/ contains installer/webui/, which has its own version and changelog;
# the installer target must not list the web UI's commits, and neither may list
# bootstrap's.
mkdir -p "$tmp/installer/webui" "$tmp/scripts/bootstrap"
echo v0.1.0 > "$tmp/installer/VERSION"
echo v0.1.0 > "$tmp/installer/webui/VERSION"
echo v0.1.0 > "$tmp/scripts/bootstrap/VERSION"
echo a > "$tmp/installer/main.go"
commit "feat(installer): dial the node"
echo b > "$tmp/installer/webui/app.js"
commit "feat(webui): add a screen"
echo c > "$tmp/scripts/bootstrap/10-apt.sh"
commit "fix(bootstrap): retry apt"
gen --rebuild installer
gen --rebuild installer-webui
gen --rebuild bootstrap
icl="$tmp/installer/CHANGELOG.md"
wcl="$tmp/installer/webui/CHANGELOG.md"
bcl="$tmp/scripts/bootstrap/CHANGELOG.md"
grep -q "dial the node"    "$icl" || fail "installer lost its own commit"
grep -q "add a screen"     "$icl" && fail "installer listed a web UI commit"
grep -q "retry apt"        "$icl" && fail "installer listed a bootstrap commit"
grep -q "add a screen"     "$wcl" || fail "installer-webui lost its own commit"
grep -q "dial the node"    "$wcl" && fail "installer-webui listed an installer commit"
grep -q "retry apt"        "$bcl" || fail "bootstrap lost its own commit"
grep -q "^## v0.1.0 "      "$icl" || fail "installer section not headed by installer/VERSION"

# --- minor bump and tag in one commit: the untagged patch run joins it -----
# v0.7.x work is never tagged itself; the release is the commit that bumps to
# v0.8.0 and carries the tag. Before the fix the v0.7.x commits came back as
# their own "## v0.7.2" section under the tagged v0.8.0, although they already
# stood in it - and they must not return once v0.8.1 is open either.
rel="$(mktemp -d)"
git -C "$rel" init -q
git -C "$rel" config user.email t@t
git -C "$rel" config user.name t
mkdir -p "$rel/scripts/release" "$rel/dashboard"
cp "$repo/scripts/release/generate_changelog.sh" "$rel/scripts/release/generate_changelog.sh"
rgen() { ( cd "$rel" && bash scripts/release/generate_changelog.sh "$@" ) >/dev/null; }
rcommit() { git -C "$rel" add -A && git -C "$rel" commit -qm "$1"; }
rcl="$rel/dashboard/CHANGELOG.md"
echo v0.7.0 > "$rel/dashboard/VERSION"; echo a > "$rel/dashboard/a.js"
rcommit "feat(dashboard): first release"
git -C "$rel" tag v0.7.0
echo v0.7.1 > "$rel/dashboard/VERSION"; echo b > "$rel/dashboard/b.js"
rcommit "feat(dashboard): untagged patch work (#1)"
echo v0.7.2 > "$rel/dashboard/VERSION"; echo c > "$rel/dashboard/c.js"
rcommit "fix(dashboard): more untagged patch work (#2)"
rgen dashboard
echo v0.8.0 > "$rel/dashboard/VERSION"; echo d > "$rel/dashboard/d.js"
rcommit "docs(dashboard): release review (#3)"
git -C "$rel" tag v0.8.0
rgen dashboard
[ "$(grep -c "^## v0.7.2 " "$rcl")" -eq 0 ] || { rm -rf "$rel"; fail "untagged v0.7.2 stands next to the tagged v0.8.0"; }
[ "$(grep -c "untagged patch work (#1)" "$rcl")" -eq 1 ] || { rm -rf "$rel"; fail "patch work lost or duplicated at the tagged release"; }
v8="$(awk '/^## v0.8.0 /{on=1;next} /^## /{on=0} on' "$rcl")"
grep -q "more untagged patch work (#2)" <<<"$v8" || { rm -rf "$rel"; fail "patch work not in the release that shipped it"; }
grep -q "^## v0.7.0 " "$rcl" || { rm -rf "$rel"; fail "the tagged v0.7.0 section went missing"; }
echo v0.8.1 > "$rel/dashboard/VERSION"; echo e > "$rel/dashboard/e.js"
rcommit "feat(dashboard): after the release (#4)"
rgen dashboard
[ "$(grep -c "^## v0.7.2 " "$rcl")" -eq 0 ] || { rm -rf "$rel"; fail "v0.7.2 came back once v0.8.1 was open"; }
[ "$(grep -c "untagged patch work (#1)" "$rcl")" -eq 1 ] || { rm -rf "$rel"; fail "patch work duplicated once v0.8.1 was open"; }
grep -q "^## v0.8.1 " "$rcl" || { rm -rf "$rel"; fail "open v0.8.1 section missing"; }
cp "$rcl" "$rel/before.md"; rgen dashboard
cmp -s "$rcl" "$rel/before.md" || { rm -rf "$rel"; fail "second run after the release is not idempotent"; }
rm -rf "$rel"

# --- highlights: a custom line from the squash message replaces the title ----
# A squash commit ("(#NN)" in the subject) may carry a "Highlights:" block in
# its body: "- <target>: text" for one component, "- text" for every other one.
# The changelog entry then reads like that line instead of the PR title.
hl="$(mktemp -d)"
git -C "$hl" init -q
git -C "$hl" config user.email t@t
git -C "$hl" config user.name t
mkdir -p "$hl/scripts/release" "$hl/dashboard" "$hl/installer"
cp "$repo/scripts/release/generate_changelog.sh" "$hl/scripts/release/generate_changelog.sh"
hgen() { ( cd "$hl" && bash scripts/release/generate_changelog.sh "$@" ) >/dev/null; }
hcommit() { git -C "$hl" add -A && git -C "$hl" commit -qm "$@"; }
hfail() { rm -rf "$hl"; fail "$1"; }
hcl="$hl/dashboard/CHANGELOG.md"
icl="$hl/installer/CHANGELOG.md"
echo v0.1.0 > "$hl/dashboard/VERSION"
echo v0.1.0 > "$hl/installer/VERSION"
hcommit "chore: initial"
echo a > "$hl/dashboard/a.js"
echo a > "$hl/installer/a.go"
hcommit "feat(dashboard): wire the screen into the shell (#5)" \
  -m $'Highlights:\n- dashboard: The update page lists what is new since your version.\n- Every other component gets this line.\n\nMore body text that is not a highlight.'
echo b > "$hl/dashboard/b.js"
hcommit "fix(dashboard): plain squash without a highlights block (#6)" -m "Only a body."
hgen dashboard
hgen installer
grep -qF "**dashboard:** The update page lists what is new since your version. (#5) (" "$hcl" \
  || hfail "custom highlight for the component did not replace the squash title"
grep -q "wire the screen into the shell" "$hcl" && hfail "the replaced squash title is still listed"
grep -qF "Every other component gets this line. (#5) (" "$icl" \
  || hfail "the unprefixed highlight line did not reach another component"
grep -q "More body text" "$hcl" "$icl" && hfail "body text after the highlights block leaked"
grep -qF "plain squash without a highlights block (#6) (" "$hcl" \
  || hfail "a squash without a highlights block must keep its title"

# --- the open PR's own entry comes from the PR context ------------------------
# On the PR branch the squash commit does not exist yet. The version-bump
# workflow passes number, title, body and base; the open section then carries
# the entry the squash will have, so a release cut right after the merge lists it.
pr_base="$(git -C "$hl" rev-parse HEAD)"
echo c > "$hl/dashboard/c.js"
hcommit "feat(dashboard): split the changelog into highlights and details"
echo d > "$hl/dashboard/d.js"
hcommit "fix(dashboard): style the switch on the new screen"
printf 'Highlights:\n- dashboard: Choose highlights or everything at the top of the page.\n' > "$hl/pr-body.txt"
prgen() {
  ( cd "$hl" && CHANGELOG_PR_NUMBER=9 \
      CHANGELOG_PR_TITLE="feat(dashboard): split the changelog into highlights and details" \
      CHANGELOG_PR_BODY_FILE="$hl/pr-body.txt" CHANGELOG_PR_BASE="$pr_base" \
      bash scripts/release/generate_changelog.sh "$@" ) >/dev/null
}
prgen dashboard
prgen installer
grep -qxF -- "- **dashboard:** Choose highlights or everything at the top of the page. (#9)" "$hcl" \
  || hfail "the open PR's entry is missing or carries a hash"
grep -qF "style the switch on the new screen (" "$hcl" || hfail "branch commits must stay listed"
grep -q "(#9)" "$icl" && hfail "a component the PR does not touch got the PR entry"
cp "$hcl" "$hl/before.md"
prgen dashboard
cmp -s "$hcl" "$hl/before.md" || hfail "a second run with the PR context is not idempotent"
printf 'No highlights here.\n' > "$hl/pr-body.txt"
prgen dashboard
[ "$(grep -c "split the changelog into highlights and details" "$hcl")" -eq 1 ] \
  || hfail "without a custom line the PR title must replace the same-titled branch commit"
grep -qxF -- "- **dashboard:** split the changelog into highlights and details (#9)" "$hcl" \
  || hfail "without a custom line the PR entry must read like the title"

# --- after the squash merge the PR entry is not listed twice -----------------
printf 'Highlights:\n- dashboard: Choose highlights or everything at the top of the page.\n' > "$hl/pr-body.txt"
prgen dashboard
cp "$hcl" "$hl/branch-changelog.md"
git -C "$hl" reset -q --hard "$pr_base"
echo c > "$hl/dashboard/c.js"
echo d > "$hl/dashboard/d.js"
cp "$hl/branch-changelog.md" "$hcl"
hcommit "feat(dashboard): split the changelog into highlights and details (#9)" \
  -m $'Highlights:\n- dashboard: Choose highlights or everything at the top of the page.'
hgen dashboard
[ "$(grep -c "(#9)" "$hcl")" -eq 1 ] || hfail "the PR entry is listed twice after the squash merge"
grep -qF "Choose highlights or everything at the top of the page. (#9)" "$hcl" \
  || hfail "the custom highlight was lost after the squash merge"

# --- edge cases of the PR context ---------------------------------------------
# GitHub sends the PR description with CRLF line ends; a "Word:" prefix that is
# no target name is plain text; the block ends at the first line without "- ";
# a title with shell syntax lands in the changelog literally.
pr_base="$(git -C "$hl" rev-parse HEAD)"
echo e > "$hl/dashboard/e.js"
hcommit "feat(dashboard): edge cases"
printf 'Highlights:\r\n- Note: the colon is part of the text.\r\nThis line ends the block.\r\n- dashboard: never read\r\n' > "$hl/pr-body.txt"
( cd "$hl" && CHANGELOG_PR_NUMBER=10 CHANGELOG_PR_TITLE='feat(dashboard): edge cases' \
    CHANGELOG_PR_BODY_FILE="$hl/pr-body.txt" CHANGELOG_PR_BASE="$pr_base" \
    bash scripts/release/generate_changelog.sh dashboard ) >/dev/null
grep -qxF -- "- **dashboard:** Note: the colon is part of the text. (#10)" "$hcl" \
  || hfail "a CRLF body or an unknown prefix broke the custom highlight"
grep -q "never read" "$hcl" && hfail "a line after the end of the block was read"
( cd "$hl" && CHANGELOG_PR_NUMBER=10 CHANGELOG_PR_TITLE='feat(dashboard): keep `$(touch pwned)` and "quotes"' \
    CHANGELOG_PR_BODY_FILE="$hl/missing.txt" CHANGELOG_PR_BASE="$pr_base" \
    bash scripts/release/generate_changelog.sh dashboard ) >/dev/null
[ -e "$hl/pwned" ] && hfail "the PR title was executed"
grep -qxF -- '- **dashboard:** keep `$(touch pwned)` and "quotes" (#10)' "$hcl" \
  || hfail "a title with shell syntax did not land literally"
rm -rf "$hl"

# --- short hashes are always 7 characters -------------------------------------
# Git sizes %h by the object count, so a large local clone gets 8 characters and
# would rewrite every entry CI wrote. The generator pins the length.
git -C "$tmp" config core.abbrev 12
gen dashboard >/dev/null
grep -qE '\([0-9a-f]{12}\)' "$cl" && fail "core.abbrev leaked into the changelog hashes"
grep -qE '\([0-9a-f]{7}\)' "$cl" || fail "no 7 character hash in the changelog"
git -C "$tmp" config --unset core.abbrev

echo "OK"
