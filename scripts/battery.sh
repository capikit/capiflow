#!/bin/sh
# Runs on this computer what CI runs, side by side where it can, and says in
# the end what failed.
#
#   scripts/battery.sh OUT             # OUT: a folder for what each part prints
#   scripts/battery.sh OUT go cover    # only these parts
#
# Each part writes OUT/NAME.txt and OUT/NAME.exit (0: it passed). They run in
# four rounds, the parts of a round side by side:
#   1  panel      builds the panel, which goes inside the program
#   2  vet        go vet, gofmt, the shell scripts
#      go         Go's tests, with their coverage
#      web        the panel's types and unit tests
#      e2e        the panel in a browser, on a server made for it
#   3  cover      the coverage rule, for what this branch adds to origin/main
#      leaks      secrets and personal data in what this branch adds
#   4  race       Go's race detector
#      databases  the stored data on Postgres, MySQL and MariaDB
#      release    the files of a release
# A part whose program is not on this computer is skipped, and named in the
# end.
#
# It uses every processor and a few GB of memory: put "nice" before it to go on
# working meanwhile. The browser of e2e is installed once, with
# cd internal/ui/web && bun run playwright install chromium
set -u
cd "$(dirname "$0")/.." || exit 1
[ $# -gt 0 ] || { sed -n '2,/^set -u/s/^# \{0,1\}//p' scripts/battery.sh; exit 2; }
mkdir -p "$1" || exit 1
OUT=$(cd "$1" && pwd)
shift
only=" $* "
export OUT
trap 'trap - INT TERM; echo "stopped"; kill 0' INT TERM

ran=""
skipped=""
# part NAME COMMAND [PROGRAM…]: runs it beside the others, if the PROGRAMs that
# it needs are here.
part() {
	name=$1
	command=$2
	shift 2
	case "$only" in "  " | *" $name "*) ;; *) return ;; esac
	for program; do
		command -v "$program" >/dev/null || {
			skipped="$skipped $name($program)"
			return
		}
	done
	ran="$ran $name"
	echo 1 >"$OUT/$name.exit"
	(
		began=$(date +%s)
		sh -c "$command" >"$OUT/$name.txt" 2>&1
		code=$?
		echo "$code" >"$OUT/$name.exit"
		result=passed
		[ "$code" = 0 ] || result=FAILED
		echo "$name: $result in $(($(date +%s) - began)) s"
	) &
}
failed() { [ "$(cat "$OUT/$1.exit" 2>/dev/null)" != 0 ]; }
end() {
	bad=""
	for name in $ran; do
		if failed "$name"; then
			bad="$bad $name"
			echo
			echo "== $name ($OUT/$name.txt)"
			if [ "$(wc -l <"$OUT/$name.txt")" -gt 40 ]; then
				grep -E '^ *--- FAIL|^FAIL|^panic:|^WARNING: DATA RACE|[Ee]rror' "$OUT/$name.txt" | head -30
				echo "…"
				tail -5 "$OUT/$name.txt"
			else
				cat "$OUT/$name.txt"
			fi
		fi
	done
	echo
	[ -z "$skipped" ] || echo "Skipped, for want of a program:$skipped"
	if [ -n "$bad" ]; then
		echo "Failed:$bad"
		exit 1
	fi
	echo "All passed:$ran"
	exit 0
}

# What the change is compared with; the first push of a repository has nothing.
base=origin/main
git rev-parse --verify --quiet "$base^{commit}" >/dev/null || base=
export base

part panel "make web" bun
wait
case "$ran" in *panel*) if failed panel; then end; fi ;; esac

part vet 'go vet ./... && test -z "$(gofmt -l . | tee /dev/stderr)" &&
	for f in scripts/*.sh deploy/*.sh; do sh -n "$f" || exit 1; done &&
	if command -v shellcheck >/dev/null; then shellcheck -S warning deploy/install.sh; else echo "shellcheck is not here: CI runs it"; fi'
part go 'go test -coverpkg=./... -coverprofile="$OUT/cover.out" ./...'
part web 'cd internal/ui/web && bun install --frozen-lockfile && bun run check && bun test src' bun
part e2e 'CGO_ENABLED=0 go build -o "$OUT/capiflow" . && cd internal/ui/web && CAPIFLOW_BIN="$OUT/capiflow" bun run e2e' bun
wait
part cover 'go run github.com/capikit/checks/cmd/covercheck -profile "$OUT/cover.out" ${base:+-base $base}'
part leaks 'go run github.com/capikit/checks/cmd/check-private "${base:-all}" HEAD &&
	if command -v gitleaks >/dev/null; then gitleaks git --no-banner --redact --log-opts="${base:+$base..}HEAD" .; else echo "gitleaks is not here: CI runs it"; fi'
wait
part race 'make race' gcc
part databases 'sh scripts/test-databases.sh' docker
part release 'make release VERSION=battery'
wait
end
