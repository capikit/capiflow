#!/bin/sh
# Publishes the official modules of main: asks for the key's password, packs
# them here (scripts/modules-check.sh), signs their list and uploads everything
# to the release "modules". Servers take a new version of a module only after
# this. Usage: scripts/sign-modules.sh
#
# That release is marked as a pre-release and never as the latest one, so that
# nobody takes it for a version of capiflow. A package published once is never
# replaced: its version is in lists already signed, and servers may go back to it.
set -eu
tag=modules
cd "$(git rev-parse --show-toplevel)"
root="$PWD"
work="$(mktemp -d)"
trap 'cd "$root"; git worktree remove --force "$work/src" 2>/dev/null || true; rm -rf "$work"' EXIT
trap 'exit 130' INT TERM # so that Ctrl+C cleans up too
go run ./scripts/release-sign modules "$work/out/catalog.json" -- scripts/modules-check.sh "$work"
[ -f "$work/out/catalog.signed" ] || exit 0 # the check said why
if ! gh release view "$tag" --json assets --jq '.assets[].name' >"$work/published" 2>"$work/log"; then
	gh release create "$tag" --prerelease --latest=false \
		--target "$(git -C "$work/src" rev-parse HEAD)" --title "Official modules" \
		--notes "The official modules and their signed list. Servers download them from here; this is not a version of capiflow."
fi
# The packages first: the list must never name one that is not there.
set --
for f in "$work/out"/*.zip; do
	grep -qxF "$(basename "$f")" "$work/published" || set -- "$@" "$f"
done
[ $# -eq 0 ] || gh release upload "$tag" "$@"
gh release upload "$tag" "$work/out/catalog.signed" --clobber
echo "The list is published: servers see it within 12 hours, or now with \"Reload modules\"."
