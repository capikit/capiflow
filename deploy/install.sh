#!/bin/sh
# Installs the capiflow binary, and with --server sets it up as a system service.
# Safe to run again (it upgrades).
#
#   curl -fsSL https://raw.githubusercontent.com/capikit/capiflow/main/deploy/install.sh | sh
#   curl -fsSL .../install.sh | sudo sh                    # for every user of the machine
#   curl -fsSL .../install.sh | sudo sh -s -- --server     # a server: binary + systemd service
#   curl -fsSL .../install.sh | sudo sh -s -- --server --address 0.0.0.0 --port 8000
#   ./install.sh --binary dist/capiflow                     # a local build
#   curl -fsSL .../install.sh | sh -s -- --uninstall
#
# Where it goes, always in one folder:
#   as root:     /opt/capiflow/bin/capiflow, linked from /usr/local/bin/capiflow
#   as a user:   ~/.capiflow/bin/capiflow, linked from ~/.local/bin/capiflow
#
# Without --server only the binary is installed, which is all it takes to work
# with servers from another computer. --server then runs "capiflow local install",
# which keeps everything else in /opt/capiflow too (config, data, the service
# user's home) plus the systemd units and the master key; "capiflow local
# uninstall --purge" removes it all. A machine without systemd (a plain container
# image) gets the binary and a hint to run "capiflow local run" in the foreground.
#
# Everything runs from main, called on the last line, so a download cut short by
# "curl | sh" never runs half a script.
set -eu

REPO="${CAPIFLOW_REPO:-capikit/capiflow}"
# Releases come from GitHub; a mirror serving the same paths can stand in.
DOWNLOAD_URL="${CAPIFLOW_DOWNLOAD_URL:-https://github.com}"
# The minisign key the releases are signed with (internal/update/release.pub). A
# repository of your own signs with its own key.
PUBLIC_KEY="${CAPIFLOW_PUBLIC_KEY:-RWSIt110ce12c1NGi0aRN8wOQvxhLA3QQGhPuJSI3XqQjCkhngcUuDRe}"
UNIT=/etc/systemd/system/capiflow.service

BINARY="" VERSION=latest SERVER=0 UNINSTALL=0 SKIP_SIGNATURE=0 TMP="" PREFIX="" LINK=""
SERVICE_ARGS=""

say() { printf '\033[1m==>\033[0m %s\n' "$*"; }
warn() { printf '\033[33mwarning:\033[0m %s\n' "$*" >&2; }
die() { printf '\033[31merror:\033[0m %s\n' "$*" >&2; exit 1; }
cleanup() { if [ -n "$TMP" ]; then rm -rf "$TMP"; fi; }

usage() {
	cat <<'EOF'
Install or upgrade capiflow. Without options only the binary is installed, which
is all it takes to work with servers from another computer; --server also runs
capiflow here, as a systemd service.

  curl -fsSL https://raw.githubusercontent.com/capikit/capiflow/main/deploy/install.sh | sh
  curl -fsSL .../install.sh | sudo sh -s -- --server [service options]

  --version VERSION   release to install, such as v1.2.3 (default: the latest)
  --binary PATH       install this binary instead of downloading a release
  --skip-signature    do not check who signed the release; its checksum is still checked
  --server            also install the service (needs root and systemd); the same as
                      running "sudo capiflow local install" afterwards
  --uninstall         remove the binary; on a server, use "sudo capiflow local uninstall"

Service options, with --server (see "capiflow local install --help"):
  --address ADDR      listen address on first install (default 127.0.0.1)
  --port PORT         port on first install (default 7272)
  --docker            let the service use this machine's Docker, for code in other languages
  --public-ports      let the service listen on ports 80 and 443, for apps with an address of
                      their own
  --no-start          install without starting the service
EOF
	exit "${1:-0}"
}

fetch() { # fetch URL FILE
	if command -v curl >/dev/null; then
		curl -fsSL --retry 3 -o "$2" "$1"
	elif command -v wget >/dev/null; then
		wget -q -O "$2" "$1"
	else
		die "curl or wget is needed to download capiflow."
	fi
}

sha256() {
	if command -v sha256sum >/dev/null; then sha256sum "$1" | cut -d' ' -f1
	else shasum -a 256 "$1" | cut -d' ' -f1; fi
}

# signed FILE SIGNATURE: FILE carries this Ed25519 signature (64 bytes) of PUBLIC_KEY.
signed() {
	openssl pkeyutl -verify -pubin -keyform DER -inkey "$TMP/key.der" -rawin -in "$1" -sigfile "$2" >/dev/null 2>&1
}

# check_signature: SHA256SUMS was signed with PUBLIC_KEY, for this version. A
# minisign signature is four lines: a comment, the signature in base64 (2 bytes
# saying how, 8 of key id, 64 of signature), a trusted comment, and the
# signature of those 64 bytes and that comment.
check_signature() {
	sums="$TMP/SHA256SUMS" sig="$TMP/SHA256SUMS.minisig"
	fetch "$1/SHA256SUMS.minisig" "$sig" ||
		die "this release is not signed (yet), so it was not installed. To install it anyway, add --skip-signature."
	bad="the release's signature is not from capiflow's key; nothing was changed."
	comment="$(sed -n '3s/^trusted comment: //p' "$sig")"
	if command -v minisign >/dev/null; then
		minisign -Vqm "$sums" -x "$sig" -P "$PUBLIC_KEY" >/dev/null 2>&1 || die "$bad"
	elif openssl pkeyutl -help 2>&1 | grep -q -e '-rawin'; then
		{
			printf '\060\052\060\005\006\003\053\145\160\003\041\000'
			echo "$PUBLIC_KEY" | openssl base64 -d -A | tail -c 32
		} >"$TMP/key.der"
		sed -n 2p "$sig" | openssl base64 -d -A >"$TMP/sig"
		sed -n 4p "$sig" | openssl base64 -d -A >"$TMP/sig.comment"
		tail -c 64 "$TMP/sig" >"$TMP/sig.sums"
		{ cat "$TMP/sig.sums"; printf '%s' "$comment"; } >"$TMP/commented"
		case "$(head -c 2 "$TMP/sig")" in
		ED) openssl dgst -blake2b512 -binary "$sums" >"$TMP/message" || die "$bad" ;;
		Ed) cp "$sums" "$TMP/message" ;;
		*) die "$bad" ;;
		esac
		signed "$TMP/message" "$TMP/sig.sums" && signed "$TMP/commented" "$TMP/sig.comment" || die "$bad"
	else
		die "this machine cannot check the release's signature. Install openssl 3 or minisign and run this again, or add --skip-signature to do without."
	fi
	# The comment ties the signature to one version of capiflow: the same key signs
	# the other versions, the list of modules and capiflow's sisters.
	other="the signature belongs to another release ($comment); nothing was changed."
	case "$comment" in
	"capiflow v"*) [ "$VERSION" = latest ] || [ "$comment" = "capiflow v${VERSION#v}" ] || die "$other" ;;
	*) die "$other" ;;
	esac
	say "Signature checked: $comment"
}

# none_yet: the page of the releases answers, and none of them is the latest. One
# that waits for its signature is not.
none_yet() {
	fetch "$DOWNLOAD_URL/$REPO/releases" "$TMP/page" 2>/dev/null && ! fetch "$base/SHA256SUMS" "$TMP/SHA256SUMS" 2>/dev/null
}

# download_release fetches the binary for this machine and checks its SHA-256
# against the release's SHA256SUMS, and who signed them. Sets BINARY.
download_release() {
	case "$(uname -m)" in
	x86_64 | amd64) arch=amd64 ;;
	aarch64 | arm64) arch=arm64 ;;
	*) die "there is no capiflow release for $(uname -m); build it from source and pass --binary." ;;
	esac
	asset="capiflow_linux_$arch"
	if [ "$VERSION" = latest ]; then
		base="$DOWNLOAD_URL/$REPO/releases/latest/download"
	else
		base="$DOWNLOAD_URL/$REPO/releases/download/$VERSION"
	fi
	TMP="$(mktemp -d)"
	say "Downloading $asset ($VERSION) from $DOWNLOAD_URL/$REPO"
	if ! fetch "$base/$asset" "$TMP/$asset" 2>"$TMP/problem"; then
		if [ "$VERSION" = latest ] && none_yet; then
			die "there is no signed release of capiflow yet, so nothing was installed; they will be at $DOWNLOAD_URL/$REPO/releases"
		fi
		cat "$TMP/problem" >&2
		die "could not download $base/$asset"
	fi
	fetch "$base/SHA256SUMS" "$TMP/SHA256SUMS" || die "could not download $base/SHA256SUMS"
	[ "$SKIP_SIGNATURE" -eq 1 ] || check_signature "$base"
	want="$(awk -v a="$asset" '{ f = $2; sub(/^\*/, "", f); if (f == a) print $1 }' "$TMP/SHA256SUMS")"
	[ -n "$want" ] && [ "$want" = "$(sha256 "$TMP/$asset")" ] ||
		die "the downloaded binary does not match the release checksum; nothing was changed."
	chmod 0755 "$TMP/$asset"
	BINARY="$TMP/$asset"
}

# place: root installs for everyone in /opt/capiflow, a user in ~/.capiflow.
place() {
	if [ "$(id -u)" -eq 0 ]; then
		PREFIX=/opt/capiflow LINK=/usr/local/bin/capiflow
	else
		PREFIX="$HOME/.capiflow" LINK="$HOME/.local/bin/capiflow"
	fi
}

install_binary() {
	"$BINARY" version >/dev/null 2>&1 || die "$BINARY does not run on this machine (wrong architecture?)."
	new="$("$BINARY" version 2>/dev/null | head -n1)"
	dst="$PREFIX/bin/capiflow"
	mkdir -p "$PREFIX/bin"
	if [ -f "$dst" ] && cmp -s "$BINARY" "$dst"; then
		say "capiflow $new is already installed at $dst"
	else
		old="$("$dst" version 2>/dev/null | head -n1 || true)"
		if [ -n "$old" ]; then say "Installing capiflow $new at $dst (replacing $old)"; else say "Installing capiflow $new at $dst"; fi
		# Atomic replace, so an upgrade never leaves half a file.
		cp "$BINARY" "$dst.new"
		chmod 0755 "$dst.new"
		mv -f "$dst.new" "$dst"
	fi
	mkdir -p "$(dirname "$LINK")"
	if [ -L "$LINK" ] || [ ! -e "$LINK" ]; then
		ln -sfn "$dst" "$LINK"
	else
		warn "$LINK is another file; left it alone (capiflow is at $dst)"
	fi
	case ":$PATH:" in
	*":$(dirname "$LINK"):"*) ;;
	*) warn "$(dirname "$LINK") is not on your PATH; add it, or run $dst" ;;
	esac
}

uninstall() {
	place
	if [ "$(id -u)" -eq 0 ] && [ -f "$UNIT" ]; then
		die "capiflow runs as a service here: sudo capiflow local uninstall [--purge]"
	fi
	if [ -L "$LINK" ]; then rm -f "$LINK"; fi
	rm -rf "${PREFIX:?}/bin"
	rmdir "$PREFIX" 2>/dev/null || true
	say "Removed capiflow from $PREFIX"
}

main() {
	while [ $# -gt 0 ]; do
		case "$1" in
		--version) VERSION="${2:?}"; shift ;;
		--binary) BINARY="${2:?}"; shift ;;
		--skip-signature) SKIP_SIGNATURE=1 ;;
		--server) SERVER=1 ;;
		--uninstall) UNINSTALL=1 ;;
		--address | --port) SERVICE_ARGS="$SERVICE_ARGS $1 ${2:?}"; SERVER=1; shift ;;
		--docker | --public-ports | --no-start) SERVICE_ARGS="$SERVICE_ARGS $1"; SERVER=1 ;;
		-h | --help) usage ;;
		*) warn "unknown option $1"; usage 1 ;;
		esac
		shift
	done

	[ "$(uname -s)" = Linux ] || die "capiflow releases are for Linux; elsewhere build it from source."
	trap cleanup EXIT

	if [ "$UNINSTALL" -eq 1 ]; then
		uninstall
		return
	fi
	# A server installed earlier keeps being upgraded as one.
	if [ "$(id -u)" -eq 0 ] && [ -f "$UNIT" ]; then SERVER=1; fi
	if [ "$SERVER" -eq 1 ] && [ "$(id -u)" -ne 0 ]; then
		die "--server needs root: curl ... | sudo sh -s -- --server"
	fi

	# From a checkout or an unpacked release, a build next to the script wins
	# unless a version is asked for. Under "curl | sh" there is no script file.
	if [ -z "$BINARY" ] && [ "$VERSION" = latest ] && [ -f "$0" ]; then
		here="$(cd "$(dirname "$0")" && pwd)"
		for c in "$here/capiflow" "$here/../dist/capiflow"; do
			if [ -f "$c" ]; then BINARY="$c"; break; fi
		done
	fi
	[ -n "$BINARY" ] || download_release
	[ -f "$BINARY" ] || die "binary not found: $BINARY"

	place
	install_binary

	if [ "$SERVER" -eq 0 ]; then
		say "Done. To work with a server: capiflow login https://capiflow.example.com"
		if [ "$(id -u)" -eq 0 ]; then echo "    To run a server here: sudo capiflow local install"; fi
		return
	fi
	if [ ! -d /run/systemd/system ]; then
		warn "this machine is not running systemd (a container?), so no service was installed."
		echo "    Run capiflow in the foreground and let the container runtime restart it:"
		echo "    CAPIFLOW_MASTER_KEY_FILE=/path/to/key capiflow local run --address 0.0.0.0"
		return
	fi
	# shellcheck disable=SC2086 # the options are words on purpose
	"$PREFIX/bin/capiflow" local install $SERVICE_ARGS
}

main "$@"
