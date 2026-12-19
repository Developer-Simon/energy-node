#!/usr/bin/env bash
# Test for scripts/release/publish_addon_mirror.sh
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
script="$here/../release/publish_addon_mirror.sh"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

fail() { echo "FAIL: $1"; [ -n "${2:-}" ] && printf '%s\n' "$2"; exit 1; }

# Changelog fixture: the script takes the section of the requested version.
cl="$tmp/CHANGELOG.md"
cat > "$cl" <<'EOF'
# Changelog

## v2.0.0

- Dritte Version

## v1.2.4

- Zweite Version

## v1.2.3

- Erste Version

## v1.2.2

- Vorgaenger
EOF

# --- first run: the tree lands in the mirror ----------------------------------
mirror="$tmp/mirror"
"$script" --version 1.2.3 --mirror-path "$mirror" --changelog "$cl" >/dev/null \
  || fail "first run failed"

[ -f "$mirror/repository.yaml" ] || fail "repository.yaml is not at the mirror root"
[ ! -e "$mirror/energy_node/repository.yaml" ] || fail "repository.yaml was copied into energy_node/"
[ ! -e "$mirror/energy_node/release.env" ] || fail "release.env was copied into energy_node/"
[ -f "$mirror/README.md" ] || fail "README.md is not at the mirror root"
[ ! -e "$mirror/energy_node/repository-README.md" ] \
  || fail "repository-README.md was copied into energy_node/"
for f in config.yaml DOCS.md README.md icon.png logo.png translations/de.yaml translations/en.yaml; do
  [ -f "$mirror/energy_node/$f" ] || fail "missing energy_node/$f"
done

grep -qx 'version: "1.2.3"' "$mirror/energy_node/config.yaml" \
  || fail "config.yaml version was not set" "$(grep '^version' "$mirror/energy_node/config.yaml")"
grep -q '^## v1.2.3' "$mirror/energy_node/CHANGELOG.md" \
  || fail "changelog section for v1.2.3 is missing"
! grep -q '^## v1.2.2' "$mirror/energy_node/CHANGELOG.md" \
  || fail "changelog section of another version leaked into the mirror"

# --- a second version appends to the mirror changelog -------------------------
"$script" --version 1.2.4 --mirror-path "$mirror" --changelog "$cl" >/dev/null 2>&1 \
  || fail "run with a new version was refused"
grep -q '^## v1.2.3' "$mirror/energy_node/CHANGELOG.md" \
  || fail "earlier changelog section was dropped"

# --- the same version again is refused ----------------------------------------
if "$script" --version 1.2.3 --mirror-path "$mirror" --changelog "$cl" >/dev/null 2>&1; then
  fail "second run with the same version was accepted"
fi

# --- a version without changelog section is refused ---------------------------
if "$script" --version 9.9.9 --mirror-path "$tmp/nochangelog" --changelog "$cl" >/dev/null 2>&1; then
  fail "a version without changelog section was accepted"
fi

# --- dry run writes nothing ----------------------------------------------------
dry="$tmp/dry"
"$script" --version 2.0.0 --mirror-path "$dry" --changelog "$cl" --dry-run >/dev/null \
  || fail "dry run failed"
[ ! -e "$dry" ] || fail "dry run wrote into the mirror path"

# --- a pre-release needs no changelog section, it gets a test note -------------
pre="$tmp/pre"
"$script" --version 1.3.0-pre.4 --mirror-path "$pre" --changelog "$tmp/missing.md" >/dev/null 2>&1 \
  || fail "pre-release without changelog was refused"
[ ! -e "$pre/energy_node" ] || fail "a pre-release wrote the release folder"
grep -qx 'slug: energy_node_prerelease' "$pre/energy_node_prerelease/config.yaml" \
  || fail "pre-release folder has not its own slug"
grep -qx 'name: Energy Node (Pre-release)' "$pre/energy_node_prerelease/config.yaml" \
  || fail "pre-release folder has not its own name"
grep -qx 'version: "1.3.0-pre.4"' "$pre/energy_node_prerelease/config.yaml" \
  || fail "config.yaml does not carry the pre-release version"
grep -qx '## v1.3.0-pre.4' "$pre/energy_node_prerelease/CHANGELOG.md" \
  || fail "pre-release note is missing in the changelog"
if "$script" --version 1.3.0-pre.4 --mirror-path "$pre" --changelog "$tmp/missing.md" >/dev/null 2>&1; then
  fail "second run with the same pre-release was accepted"
fi

# --- betas of a branch: numbered from the mirror tags ------------------------
beta="$tmp/beta"
git init -q "$beta"
git -C "$beta" -c user.name=t -c user.email=t@t commit -q --allow-empty -m init
# X.Y.Z-pre.P becomes X.Y.Z.P: Home Assistant does not order pre.9 and pre.10
# betas correctly, a fourth number it does.
base="$(sed 's/^v//; s/-pre\./\./' "$here/../../dashboard/VERSION")"
next="$("$script" --next-beta --mirror-path "$beta")" || fail "--next-beta failed"
[ "$next" = "${base}-b1" ] || fail "first beta is not b1" "$next"
git -C "$beta" tag "v${base}-b1"
next="$("$script" --next-beta --mirror-path "$beta")" || fail "--next-beta failed"
[ "$next" = "${base}-b2" ] || fail "second beta is not b2" "$next"
"$script" --version "$next" --mirror-path "$beta" --changelog "$tmp/missing.md" >/dev/null 2>&1 \
  || fail "a beta without changelog was refused"
grep -qx 'slug: energy_node_beta' "$beta/energy_node_beta/config.yaml" \
  || fail "beta folder has not its own slug"
grep -qx "version: \"${next}\"" "$beta/energy_node_beta/config.yaml" \
  || fail "config.yaml does not carry the beta version"

# --- a beta leaves the other folders and the root files alone ----------------
echo "from the release" > "$mirror/README.md"
"$script" --version 1.3.0.5-b1 --mirror-path "$mirror" --changelog "$cl" >/dev/null 2>&1 \
  || fail "a beta into a released mirror was refused"
grep -qx 'version: "1.2.4"' "$mirror/energy_node/config.yaml" || fail "a beta changed the release folder"
grep -qx "from the release" "$mirror/README.md" || fail "a beta overwrote the mirror README"

# --- other suffixes get no images, so they are refused ------------------------
if "$script" --version 1.3.0-rc1 --mirror-path "$tmp/rc" --changelog "$cl" >/dev/null 2>&1; then
  fail "an rc version was accepted"
fi

# --- betas are amended, releases slide in underneath --------------------------
commit="$here/../release/commit_addon_mirror.sh"
export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@t GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@t
git init -q --bare -b main "$tmp/remote.git"
git clone -q "$tmp/remote.git" "$tmp/co" 2>/dev/null
git -C "$tmp/co" symbolic-ref HEAD refs/heads/main
log() { git -C "$tmp/remote.git" log --format=%s main | tr '\n' ',' ; }
run() { "$commit" --version "$1" --mirror-path "$tmp/co" --changelog "$cl" >/dev/null || fail "publishing $1 failed"; }

run 1.2.3
run 1.3.0.1-b1
run 1.3.0.1-b2
[ "$(log)" = "beta 1.3.0.1-b2,release v1.2.3," ] || fail "a second beta did not amend the first" "$(log)"
[ -z "$(git -C "$tmp/remote.git" tag -l '*-b*')" ] || fail "a beta was tagged"
[ "$(grep -c '^## ' "$tmp/co/energy_node_beta/CHANGELOG.md")" = 1 ] || fail "beta changelog grows"

run 1.2.4
[ "$(log)" = "beta 1.3.0.1-b2,release v1.2.4,release v1.2.3," ] || fail "release did not go under the beta" "$(log)"
grep -qx 'version: "1.3.0.1-b2"' "$tmp/co/energy_node_beta/config.yaml" || fail "the beta got lost"
git -C "$tmp/remote.git" show v1.2.4 --stat --format= | grep -q energy_node_beta && fail "release tag holds the beta"

git -C "$tmp/co" tag -d v1.2.3 v1.2.4 >/dev/null
sed -i "s/^version: .*/version: \"${base}-b7\"/" "$tmp/co/energy_node_beta/config.yaml"
next="$("$script" --next-beta --mirror-path "$tmp/co")"
[ "$next" = "${base}-b8" ] || fail "next beta does not follow the folder version" "$next"

echo "ok: publish_addon_mirror.sh"
