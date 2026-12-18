#!/bin/sh
# Run a local PBX and VVM lab without any external telephony or port binding.
set -eu
here=$(CDPATH='' cd "$(dirname "$0")" && pwd)
demo="$here/../../demo"
mode=${1:-noanswer}
case "$mode" in
    noanswer|direct) ;;
    *) echo "usage: sh run.sh [noanswer|direct]" >&2; exit 2 ;;
esac
case "$(docker info --format '{{.OSType}}/{{.Architecture}}')" in
    linux/aarch64|linux/arm64) arch=arm64 ;;
    linux/x86_64|linux/amd64) arch=amd64 ;;
    *) echo "Use a local Linux Docker engine on arm64 or amd64" >&2; exit 2 ;;
esac
tmp=$(mktemp -d "${TMPDIR:-/tmp}/vvm-ast.XXXXXXXX")
cleanup() {
    if [ -s "$tmp/image" ]; then
        docker image rm "$(cat "$tmp/image")" >/dev/null 2>&1 || true
    fi
    rm -rf "$tmp"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
mkdir -p "$tmp/lab/sipdemo"
cp "$here"/pjsip.conf "$here"/extensions.conf "$here"/inside.sh "$here"/test.py "$tmp/lab/"
cp "$demo"/verify.py "$tmp/lab/"
cp "$demo"/sipdemo/probe.py "$tmp/lab/sipdemo/"
(
    cd "$demo"
    env GOTOOLCHAIN=local GOPROXY=off GOWORK=off GOOS=linux GOARCH="$arch" CGO_ENABLED=0 \
        go build -buildvcs=false -o "$tmp/lab/vvm" .
)
# Unique image configuration for safe cleanup. No host files enter the build.
docker build -q --label "vvm.asterisk.test=$(basename "$tmp")" --iidfile "$tmp/image" - < "$here/Dockerfile"
docker run --rm --network none -v "$tmp/lab:/lab:ro" "$(cat "$tmp/image")" sh /lab/inside.sh "$mode"
