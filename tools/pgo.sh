#!/bin/sh
# Renew the profile that gnui package compiles apps with (cmd/gnui/frames.pgo).
#
#	tools/pgo.sh
#
# The profile is of whole frames: the benchmarks below lay out and draw lists,
# text, menus and a full Rex window without a screen. Run it on a quiet Mac
# after a change that renames or replaces the functions a frame spends its time
# in; a profile that no longer names them does no harm, it only stops helping.
# It takes less than a minute once the tests are built.
#
# On arm64 a function the compiler now inlines may have its multiplications and
# additions fused, which rounds differently. Run the suites with golden images
# as releases are compiled, before committing a new profile:
#
#	go test -pgo=$PWD/cmd/gnui/frames.pgo ./rexui/... ./widget/widgettest ./cmd/gallery/...
set -eu
cd "$(dirname "$0")/.."
d=$(mktemp -d)
trap 'rm -rf "$d"' EXIT
export CGO_ENABLED=0

frames() { # name, package, benchmarks
	go test -trimpath -run '^$' -bench "$3" -cpuprofile "$d/$1.prof" -o "$d/$1.test" "./$2" || echo "$2" >>"$d/failed"
}
# side by side: only the shares of the time matter, not the time
frames ui ui 'ListScroll1MRealText$|SelectionFrame$|CutRows500$' &
frames rexui rexui 'MenuAndPopoverOpenFrame$' &
frames base widget/base 'VListFrame1M$' &
frames rex cmd/rexlook/rex 'FrameIdle$|FramePointerScript$|FrameLayoutScript$|FrameLiveResize$' &
wait
[ ! -e "$d/failed" ] || { echo "pgo: no profile from:" $(cat "$d/failed") >&2; exit 1; }
go tool pprof -proto "$d"/*.prof >"$d/frames.pgo"
cp "$d/frames.pgo" cmd/gnui/frames.pgo
ls -l cmd/gnui/frames.pgo
