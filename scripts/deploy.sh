#!/bin/bash
# deploy.sh [TARGET] - build the working tree and put teams-scan on the
# targets named in deploy.conf: all of them in file order, or only TARGET.
# deploy.conf is local and not in git; deploy.conf.example shows the format.
#
# A dev deployment, not a release: the binary carries Go's own version
# stamp from git (a pseudo-version, +dirty for uncommitted changes), so
# `teams-scan --version` on a target shows which state runs there.
# Modelled on scripts/deploy.sh in the en repo.
set -euo pipefail
set -f   # target names and keys stay as written
cd "$(dirname "$0")/.."
. scripts/lib.sh
load_env release.env   # BINARY, MAIN

CONF=${DEPLOY_CONF:-deploy.conf}   # DEPLOY_CONF: another file, for tests
BUILD=bin/deploy

die() { echo "deploy: $*" >&2; exit 1; }

[ -f "$CONF" ] || die "no $CONF - copy deploy.conf.example to $CONF and name your targets"

# parse: the config as lines TARGET<tab>KEY<tab>VALUE. A [section] line
# gives TARGET<tab><tab>. Stops at the first line it cannot read.
parse() {
	LC_ALL=C awk '
		function trim(x) { sub(/^[ \t]+/, "", x); sub(/[ \t]+$/, "", x); return x }
		function bad(why) { printf "deploy: %s line %d: %s\n", FILENAME, FNR, why > "/dev/stderr"; failed = 1; exit 1 }
		/^[ \t]*(#.*)?$/ { next }
		/^[ \t]*\[.*\][ \t]*$/ {
			t = trim($0); t = substr(t, 2, length(t) - 2)
			if (t !~ /^[A-Za-z0-9._-]+$/) bad("bad target name [" t "]")
			print t "\t\t"; next }
		index($0, "=") == 0 { bad("not KEY = VALUE") }
		t == "" { bad("a key before the first [target]") }
		{ i = index($0, "="); print t "\t" trim(substr($0, 1, i - 1)) "\t" trim(substr($0, i + 1)) }
		END { exit failed }' "$CONF"
}

dump=$(parse) || exit 1
targets=$(printf '%s\n' "$dump" | awk -F'\t' '$2 == "" { print $1 }')
[ -n "$targets" ] || die "$CONF names no [target]"
twice=$(printf '%s\n' "$targets" | sort | uniq -d | head -n 1)
[ -z "$twice" ] || die "$CONF has [$twice] twice"

# value TARGET KEY: the value of KEY in TARGET, empty if it has none
value() { printf '%s\n' "$dump" | awk -F'\t' -v t="$1" -v k="$2" '$1 == t && $2 == k { print $3; exit }'; }

# keys_only TARGET KEY...: TARGET may have these keys and no others
keys_only() {
	local t=$1 k
	shift
	for k in $(printf '%s\n' "$dump" | awk -F'\t' -v t="$t" '$1 == t && $2 != "" { print $2 }'); do
		case " $* " in
			*" $k "*) ;;
			*) echo "deploy: $t: unknown key '$k' (method $(value "$t" method) knows: $*)" >&2; return 1 ;;
		esac
	done
}

q() { printf %q "$1"; }

# remote_state DIR: a shell command for the target that prints two lines,
# hash=<SHA-256 of DIR/BINARY, empty if missing> and
# version=<its --version, or none>. Runs on Linux and on macOS.
remote_state() {
	local f
	f=$(q "$1/$BINARY")
	printf '%s' "printf 'hash=%s\\n' \"\$({ sha256sum $f || shasum -a 256 $f; } 2>/dev/null | cut -c1-64)\"; printf 'version=%s\\n' \"\$($f --version 2>/dev/null || echo none)\""
}

# field NAME STATE: the value of NAME=... in a remote_state answer
field() { printf '%s\n' "$2" | sed -n "s/^$1=//p"; }

# build_for OS/ARCH: build the working tree for that platform into
# BUILD/<os>-<arch>/BINARY with the release flags, but without a set
# version, so Go stamps its own from git. Prints the path.
build_for() {
	local os=${1%/*} arch=${1#*/} out
	out="$BUILD/$os-$arch/$BINARY"
	CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags "-s -w" -o "$out" "$MAIN" >&2 || return 1
	echo "$out"
}

# version_of FILE: the version Go stamped into FILE, without the leading v.
# Works for a binary of any platform.
version_of() { go version -m "$1" | awk '$1 == "mod" { v = $3; sub(/^v/, "", v); print v; exit }'; }

report() { printf '%-10s %-26s %-11s %s\n' "$1" "$2" "$3" "$4"; }

# scp: build for PLATFORM, copy to DIR/BINARY.new on HOST, chmod 755, then
# rename it to DIR/BINARY there. The rename is atomic, so a job that starts
# during the deploy runs the old or the new file, never a half-copied one.
deploy_scp() {
	local t=$1 host dir platform bin here now state old
	keys_only "$t" method host dir platform || return 1
	host=$(value "$t" host); dir=$(value "$t" dir); platform=$(value "$t" platform)
	if [ -z "$host" ] || [ -z "$dir" ] || [ -z "$platform" ]; then
		echo "deploy: $t: method scp needs host, dir and platform" >&2; return 1
	fi
	if ! [[ "$platform" =~ ^[a-z0-9]+/[a-z0-9]+$ ]]; then
		echo "deploy: $t: platform '$platform' is not os/arch, e.g. linux/amd64" >&2; return 1
	fi
	case "$platform" in
		windows/*) echo "deploy: $t: windows targets are not supported" >&2; return 1 ;;
	esac

	bin=$(build_for "$platform") || { echo "deploy: $t: build for $platform failed" >&2; return 1; }
	here=$(sha256_of "$bin")
	now=$(version_of "$bin")

	state=$(ssh "$host" "$(remote_state "$dir")") \
		|| { echo "deploy: $t: ssh $host failed" >&2; return 1; }
	old=$(field version "$state")
	if [ "$(field hash "$state")" = "$here" ]; then
		report "$t" "$host:$dir" "up to date" "$now"; return 0
	fi

	scp -q "$bin" "$host:$dir/$BINARY.new" \
		|| { echo "deploy: $t: scp to $host:$dir failed" >&2; return 1; }
	state=$(ssh "$host" "chmod 755 $(q "$dir/$BINARY.new") && mv $(q "$dir/$BINARY.new") $(q "$dir/$BINARY") && $(remote_state "$dir")") \
		|| { echo "deploy: $t: swapping $BINARY.new on $host failed" >&2; return 1; }
	[ "$(field hash "$state")" = "$here" ] \
		|| { echo "deploy: $t: $BINARY on $host does not match after the copy" >&2; return 1; }
	report "$t" "$host:$dir" deployed "$old -> $(field version "$state")"
}

if [ $# -gt 0 ] && [ -n "$1" ]; then
	printf '%s\n' "$targets" | grep -qxF -- "$1" \
		|| die "no target '$1' in $CONF (there: $(printf '%s\n' "$targets" | paste -sd' ' -))"
	set -- "$1"
else
	# shellcheck disable=SC2086  # one word per target; names have no spaces
	set -- $targets
fi

rm -rf "$BUILD"
status=0
for t in "$@"; do
	method=$(value "$t" method)
	case "$method" in
		scp) deploy_scp "$t" || status=1 ;;
		'')  echo "deploy: $t: no method (supported: scp)" >&2; status=1 ;;
		*)   echo "deploy: $t: unknown method '$method' (supported: scp)" >&2; status=1 ;;
	esac
done
exit $status
