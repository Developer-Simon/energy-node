#!/usr/bin/env bash
#
# A commit that only changes comments in a component's files gets no changelog
# entry. Real changes (code, a comment next to code, a rename, a file type
# without a known comment sign) still do.
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
repo="$(git -C "$here" rev-parse --show-toplevel)"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

git -C "$tmp" init -q
git -C "$tmp" config user.email t@t
git -C "$tmp" config user.name t

mkdir -p "$tmp/scripts/release"
cp "$repo/scripts/release/generate_changelog.sh" "$tmp/scripts/release/generate_changelog.sh"
script="$tmp/scripts/release/generate_changelog.sh"

commit() { git -C "$tmp" add -A && git -C "$tmp" commit -qm "$1"; }
gen() { ( cd "$tmp" && bash "$script" "$@" ); }
fail() { echo "FAIL: $1"; exit 1; }

dcl="$tmp/dashboard/CHANGELOG.md"
mkdir -p "$tmp/dashboard"
echo v0.8.4 > "$tmp/dashboard/VERSION"
printf 'package a\n\n// old note\nfunc A() {}\n' > "$tmp/dashboard/a.go"
printf '#!/bin/sh\n# old\necho hi\n' > "$tmp/dashboard/run.sh"
printf 'plain text\n' > "$tmp/dashboard/notes.md"
commit "feat(dashboard): base feature (#1)"

# Comment-only edits in Go and shell, a new comment block, a blank line.
printf 'package a\n\n// new note\n// second line\n\nfunc A() {}\n' > "$tmp/dashboard/a.go"
printf '#!/bin/sh\n# new\necho hi\n' > "$tmp/dashboard/run.sh"
commit "docs(dashboard): reword comments (#2)"

# A comment next to code is code.
printf 'package a\n\n// new note\n// second line\n\nfunc A() { _ = 1 } // changed\n' > "$tmp/dashboard/a.go"
commit "fix(dashboard): real code change (#3)"

# Markdown has no comment sign: always a real change.
printf 'other text\n' > "$tmp/dashboard/notes.md"
commit "docs(dashboard): markdown change (#4)"

# A shebang is not a comment.
printf '#!/bin/bash\n# new\necho hi\n' > "$tmp/dashboard/run.sh"
commit "fix(dashboard): shebang change (#5)"

# A pure rename is a real change.
git -C "$tmp" mv dashboard/a.go dashboard/b.go
commit "refactor(dashboard): rename a file (#6)"

gen dashboard
grep -q "reword comments"    "$dcl" && fail "comment-only commit got an entry"
grep -q "real code change"   "$dcl" || fail "code change lost its entry"
grep -q "markdown change"    "$dcl" || fail "markdown change lost its entry"
grep -q "shebang change"     "$dcl" || fail "shebang change lost its entry"
grep -q "rename a file"      "$dcl" || fail "rename lost its entry"
grep -q "base feature"       "$dcl" || fail "base feature lost its entry"

cp "$dcl" "$tmp/after"
gen dashboard
diff -u "$tmp/after" "$dcl" || fail "second run changed the output (not idempotent)"
echo "OK"
