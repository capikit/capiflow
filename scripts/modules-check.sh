#!/bin/sh
# Packs the official modules of main and their list, to be signed, unless they
# are published already. scripts/sign-modules.sh runs it, after the key is open,
# so nobody waits to type the password.
# Usage: scripts/modules-check.sh FOLDER (the folder out is left in it)
set -eu
work="$1"
git fetch -q origin main
git worktree add -q --detach "$work/src" origin/main
(cd "$work/src" && go run ./scripts/modules pack "$work/packed") # refuses one that changed and has no new version
serial() { grep -a -o '"serial": *[0-9]*' "$1" | head -n 1 | grep -o '[0-9]*$'; }
new="$(serial "$work/packed/catalog.json")"
old=0
# What gh prints goes to a file: on a terminal it first asks for its colours.
if gh release download modules --pattern catalog.signed --dir "$work/now" >"$work/log" 2>&1; then
	old="$(serial "$work/now/catalog.signed")"
fi
if [ "$new" -le "$old" ]; then
	echo "List $old is published already: there is nothing to sign."
	exit 0
fi
mv "$work/packed" "$work/out"
