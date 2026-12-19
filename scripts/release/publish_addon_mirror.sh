#!/usr/bin/env bash
#
# Assemble the public add-on repository tree from container/addon/. The
# monorepo stays the single source of truth; the add-on mirror is a derived
# artifact, like the HACS mirrors written by publish_mirror.sh.
#
# The version picks the folder, each is an app of its own in Home Assistant:
#   energy_node/             X.Y.Z, the releases
#   energy_node_prerelease/  X.Y.Z-pre.N, the pre-release tags
#   energy_node_beta/        X.Y.Z[.P]-bM, builds of a branch
#
# The tree written to --mirror-path:
#   <folder>/             container/addon/ without repository.yaml,
#                         repository-README.md and release.env,
#                         config.yaml with version set to --version, the
#                         test folders with their own name and slug
#   <folder>/CHANGELOG.md  the "## vX.Y.Z" section of the changelog appended
#   repository.yaml       container/addon/repository.yaml at the mirror root
#   README.md             container/addon/repository-README.md at the mirror root
#                         (a beta writes these two root files only if missing)
#
# Nothing is committed, tagged or pushed here. The mirror workflow does that.
set -euo pipefail

usage() {
  cat >&2 <<EOF
publish_addon_mirror.sh --version X.Y.Z[-pre.N]|X.Y.Z[.P]-bM --mirror-path PATH [--changelog FILE] [--dry-run]
publish_addon_mirror.sh --next-beta --mirror-path PATH

--version      the add-on version to publish (the tag without "v"), X.Y.Z or
               X.Y.Z-pre.N or a beta X.Y.Z[.P]-bM. A pre-release or beta
               needs no changelog section.
--next-beta    print the next free beta of the dashboard version of this
               checkout and exit: X.Y.Z-pre.P gives X.Y.Z.P-bM, X.Y.Z gives
               X.Y.Z-bM, M one above the beta in --mirror-path
--mirror-path  the add-on repository checkout, created if missing
--changelog    changelog to take the version section from
               (default: container/addon/CHANGELOG.md)
--dry-run      check everything and print the plan, write nothing

Refuses a version that is already in the mirror: the config.yaml or CHANGELOG.md
of its folder carries it, or the mirror has the tag vX.Y.Z.
EOF
  exit 2
}

version=""
mirror_path=""
changelog=""
dry_run=0
next_beta=0
while [[ $# -gt 0 ]]; do
  case "$1" in
    --version) version="${2:?--version needs a value}"; shift 2 ;;
    --mirror-path) mirror_path="${2:?--mirror-path needs a value}"; shift 2 ;;
    --changelog) changelog="${2:?--changelog needs a value}"; shift 2 ;;
    --dry-run) dry_run=1; shift ;;
    --next-beta) next_beta=1; shift ;;
    -h|--help) usage ;;
    *) echo "unknown argument: $1" >&2; usage ;;
  esac
done

if [[ "$next_beta" -eq 1 ]]; then
  [[ -n "$mirror_path" ]] || { echo "error: --mirror-path is required." >&2; exit 2; }
  root="$(git -C "$(dirname "${BASH_SOURCE[0]}")" rev-parse --show-toplevel)"
  # Home Assistant orders X.Y.Z.P-bM correctly, X.Y.Z-pre.P.bM not.
  base="$(sed 's/^v//; s/-pre\./\./' "${root}/dashboard/VERSION")"
  n=1
  beta_config="${mirror_path}/energy_node_beta/config.yaml"
  if [[ -f "$beta_config" ]]; then
    last="$(sed -n "s/^version: \"${base//./\\.}-b\([0-9]*\)\"\$/\1/p" "$beta_config")"
    if [[ -n "$last" ]]; then n=$((last + 1)); fi
  fi
  while git -C "$mirror_path" rev-parse -q --verify "refs/tags/v${base}-b${n}" >/dev/null; do
    n=$((n + 1))
  done
  echo "${base}-b${n}"
  exit 0
fi

if [[ ! "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-pre\.[0-9]+|(\.[0-9]+)?-b[0-9]+)?$ ]]; then
  echo "error: --version must be X.Y.Z, X.Y.Z-pre.N or X.Y.Z[.P]-bM (got '${version}')." >&2
  exit 2
fi
if [[ -z "$mirror_path" ]]; then
  echo "error: --mirror-path is required." >&2
  exit 2
fi

repo_root="$(git -C "$(dirname "${BASH_SOURCE[0]}")" rev-parse --show-toplevel)"
src="${repo_root}/container/addon"
changelog="${changelog:-${src}/CHANGELOG.md}"

for required in "${src}/config.yaml" "${src}/repository.yaml" "${src}/repository-README.md"; do
  if [[ ! -f "$required" ]]; then
    echo "error: ${required} not found." >&2
    exit 1
  fi
done

# Checks first, so a refused run leaves the mirror untouched.
section_file="$(mktemp)"
trap 'rm -f "$section_file"' EXIT
if [[ -f "$changelog" ]]; then
  awk -v ver="v${version}" '
    $0 ~ "^## " ver "( |$|\\()" { grab = 1 }
    grab && /^## / && $0 !~ "^## " ver "( |$|\\()" { exit }
    grab { print }
  ' "$changelog" > "$section_file"
fi
if [[ "$version" == *-* ]] && ! grep -q '[^[:space:]]' "$section_file"; then
  printf '## v%s\n\nTest version of the prerelease line.\n' "$version" > "$section_file"
fi
if ! grep -q '[^[:space:]]' "$section_file"; then
  echo "error: ${changelog} has no \"## v${version}\" section." >&2
  exit 1
fi

case "$version" in
  *-pre.*) folder="energy_node_prerelease"; label=" (Pre-release)" ;;
  *-b*) folder="energy_node_beta"; label=" (Beta)" ;;
  *) folder="energy_node"; label="" ;;
esac

dest="${mirror_path}/${folder}"
if [[ -f "${dest}/config.yaml" ]] \
   && grep -qx "version: \"${version}\"" "${dest}/config.yaml"; then
  echo "error: ${version} is already in the mirror (${dest}/config.yaml)." >&2
  exit 1
fi
if [[ -f "${dest}/CHANGELOG.md" ]] \
   && grep -qE "^## v${version}( |\$|\()" "${dest}/CHANGELOG.md"; then
  echo "error: ${version} is already in the mirror (${dest}/CHANGELOG.md)." >&2
  exit 1
fi
if [[ -d "$mirror_path" ]] && git -C "$mirror_path" rev-parse --is-inside-work-tree >/dev/null 2>&1 \
   && git -C "$mirror_path" rev-parse -q --verify "refs/tags/v${version}" >/dev/null; then
  echo "error: tag v${version} already exists in ${mirror_path}." >&2
  exit 1
fi

if [[ "$dry_run" -eq 1 ]]; then
  echo "dry run: would publish ${version} to ${mirror_path}"
  echo "  ${folder}/ from ${src}/ (without repository.yaml, repository-README.md, release.env, CHANGELOG.md)"
  echo "  ${folder}/config.yaml version \"${version}\""
  echo "  ${folder}/CHANGELOG.md gets the v${version} section from ${changelog}"
  echo "  repository.yaml and README.md at ${mirror_path}/"
  exit 0
fi

mkdir -p "$dest"
mirror_path="$(cd "$mirror_path" && pwd)"
dest="${mirror_path}/${folder}"

rsync -a --delete \
  --exclude repository.yaml --exclude repository-README.md --exclude release.env --exclude CHANGELOG.md \
  "${src}/" "${dest}/"
sed -i -E "s/^version: .*/version: \"${version}\"/" "${dest}/config.yaml"
grep -qx "version: \"${version}\"" "${dest}/config.yaml" \
  || { echo "error: could not set the version in ${dest}/config.yaml." >&2; exit 1; }
if [[ -n "$label" ]]; then
  sed -i -E "s/^slug: .*/slug: ${folder}/; s/^name: .*/&${label}/" "${dest}/config.yaml"
  grep -qx "slug: ${folder}" "${dest}/config.yaml" \
    || { echo "error: could not set the slug in ${dest}/config.yaml." >&2; exit 1; }
fi

# Betas keep no history, the changelog holds the current one only.
if [[ "$folder" == "energy_node_beta" ]]; then rm -f "${dest}/CHANGELOG.md"; fi
if [[ -s "${dest}/CHANGELOG.md" ]]; then echo >> "${dest}/CHANGELOG.md"; fi
cat "$section_file" >> "${dest}/CHANGELOG.md"

# A branch build must not rewrite the public pages of the repository.
if [[ "$folder" != "energy_node_beta" || ! -f "${mirror_path}/repository.yaml" ]]; then
  cp "${src}/repository.yaml" "${mirror_path}/repository.yaml"
  cp "${src}/repository-README.md" "${mirror_path}/README.md"
fi

echo "assembled add-on ${version} in ${mirror_path}"
