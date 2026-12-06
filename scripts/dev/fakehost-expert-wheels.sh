#!/usr/bin/env bash
# Builds the two wheels for the dev fakehost with the expert-mode builder
# (installer/cmd/fakehost-expert): the builder from the ports repo and the
# energy_node_common layer. The ports repo is only read: the builder is built
# from a copy, so its tree stays as it is.
#
# usage: scripts/dev/fakehost-expert-wheels.sh <ports-repo> <out-dir> [layer-repo]
#   ports-repo  checkout of the ports repo (ha.json, rules.json, layer.json, ports/)
#   out-dir     receives builder/ and layer/ with one wheel each
#   layer-repo  checkout with libs/energy_node_common, default: the checkout
#               this script lives in. Use it when this branch's layer is older
#               than the one the builder needs (ha.surface).
# PYTHON selects the interpreter, default .venv/bin/python of this repo or python3.
set -euo pipefail

if [ "$#" -lt 2 ] || [ "$#" -gt 3 ]; then
	echo "usage: $0 <ports-repo> <out-dir> [layer-repo]" >&2
	exit 2
fi
ports="$(cd "$1" && pwd)"
mkdir -p "$2"
out="$(cd "$2" && pwd)"
repo="$(cd "$(dirname "$0")/../.." && pwd)"
layer_repo="$repo"
if [ "$#" -eq 3 ]; then
	layer_repo="$(cd "$3" && pwd)"
fi
if [ ! -d "$layer_repo/libs/energy_node_common" ]; then
	echo "error: $layer_repo/libs/energy_node_common fehlt" >&2
	exit 1
fi

py="${PYTHON:-}"
if [ -z "$py" ]; then
	if [ -x "$repo/.venv/bin/python" ]; then
		py="$repo/.venv/bin/python"
	else
		py="python3"
	fi
fi

for f in ha.json rules.json layer.json; do
	if [ ! -f "$ports/$f" ]; then
		echo "error: $ports/$f fehlt, kein Builder-Wheel moeglich" >&2
		exit 1
	fi
done

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

# build_wheel <source dir> <out dir>: `python -m build` when available, else pip.
build_wheel() {
	mkdir -p "$2"
	if "$py" -c 'import build' 2>/dev/null; then
		"$py" -m build --wheel --outdir "$2" "$1"
	else
		"$py" -m pip wheel --no-deps -w "$2" "$1"
	fi
}

# Layer: energy_node_common from the layer checkout, copied so the build
# leaves no build/ or egg-info folder behind.
layer_src="$work/layer"
mkdir -p "$layer_src"
tar -C "$layer_repo/libs/energy_node_common" -cf - . | tar -C "$layer_src" -xf -
rm -rf "$out/layer"
build_wheel "$layer_src" "$out/layer"

# Builder: the ports repo as a copy, with the data files the release workflow
# writes (.github/workflows/release.yml): ha.json, rules.json, layer.json and
# curated.json, the list of the port folders.
builder_src="$work/ports"
mkdir -p "$builder_src"
tar -C "$ports" --exclude=./.git --exclude=./.cache -cf - . | tar -C "$builder_src" -xf -
data="$builder_src/ha_ports_builder/data"
mkdir -p "$data"
cp "$builder_src/ha.json" "$builder_src/rules.json" "$builder_src/layer.json" "$data/"
names="$(find "$builder_src/ports" -mindepth 1 -maxdepth 1 -printf '"%f",' | sed 's/,$//')"
printf '[%s]\n' "$names" > "$data/curated.json"
rm -rf "$out/builder"
build_wheel "$builder_src" "$out/builder"

builder_whl="$(ls "$out"/builder/*.whl)"
layer_whl="$(ls "$out"/layer/*.whl)"
echo "builder wheel: $builder_whl"
echo "layer wheel: $layer_whl"
echo "start: cd installer && GOTOOLCHAIN=auto go run ./cmd/fakehost-expert -expert-builder $builder_whl -expert-layer $layer_whl"
