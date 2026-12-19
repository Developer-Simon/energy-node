#!/usr/bin/env bash
#
# Assemble, commit and push one version to the add-on mirror checkout.
#
# Releases and pre-releases are a commit and a tag each. A beta needs no
# history: the mirror keeps at most one "beta X" commit, at the tip, and the
# next beta amends it. It has no tag, a tag would keep the old commit alive. A
# release goes underneath that commit, which is then put back on top.
#
#   commit_addon_mirror.sh --version X --mirror-path PATH [--changelog FILE]
set -euo pipefail

version=""
mirror=""
extra=()
while [[ $# -gt 0 ]]; do
  case "$1" in
    --version) version="${2:?--version needs a value}"; shift 2 ;;
    --mirror-path) mirror="${2:?--mirror-path needs a value}"; shift 2 ;;
    --changelog) extra=(--changelog "${2:?--changelog needs a value}"); shift 2 ;;
    *) echo "unknown argument: $1" >&2; exit 2 ;;
  esac
done
[[ -n "$version" && -n "$mirror" ]] || { echo "error: --version and --mirror-path are required." >&2; exit 2; }

publish="$(dirname "${BASH_SOURCE[0]}")/publish_addon_mirror.sh"
branch="$(git -C "$mirror" symbolic-ref --short HEAD)"
top_is_beta=0
if [[ "$(git -C "$mirror" log -1 --format=%s 2>/dev/null)" == "beta "* ]]; then top_is_beta=1; fi

beta_commit=""
if [[ "$version" != *-b* && "$top_is_beta" -eq 1 ]]; then
  beta_commit="$(git -C "$mirror" rev-parse HEAD)"
  git -C "$mirror" reset -q --hard HEAD~1
fi

"$publish" --version "$version" --mirror-path "$mirror" "${extra[@]}"
git -C "$mirror" add -A

if [[ "$version" == *-b* ]]; then
  amend=()
  if [[ "$top_is_beta" -eq 1 ]]; then amend=(--amend); fi
  git -C "$mirror" commit -q "${amend[@]}" -m "beta ${version}"
  git -C "$mirror" push -q --force-with-lease origin "$branch"
else
  git -C "$mirror" commit -q -m "release v${version}"
  git -C "$mirror" tag "v${version}"
  if [[ -n "$beta_commit" ]]; then git -C "$mirror" cherry-pick "$beta_commit" >/dev/null; fi
  git -C "$mirror" push -q --force-with-lease origin "$branch"
  git -C "$mirror" push -q origin "v${version}"
fi
echo "pushed ${version} to ${branch}"
