#!/bin/sh
# Build the yoro binary from the mounted source tree into the mounted output
# directory. Runs as the container ENTRYPOINT; SRC/OUT come from the image ENV
# and can be overridden with -e. VERSION/COMMIT/DATE override the defaults.
set -eu

SRC="${SRC:-/src}"
OUT="${OUT:-/out}"

if [ ! -f "$SRC/go.mod" ]; then
    echo "docker-build: no Go module at $SRC (mount the repo with -v ...:$SRC:ro)" >&2
    exit 1
fi
cd "$SRC"

VERSION="${VERSION:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}"
COMMIT="${COMMIT:-$(git rev-parse --short HEAD 2>/dev/null || echo none)}"
DATE="${DATE:-$(date -u +%Y-%m-%d)}"

mkdir -p "$OUT"

CGO_ENABLED=0 go build -trimpath \
    -ldflags "-s -w \
      -X github.com/zackb/yoro/internal/version.Version=${VERSION} \
      -X github.com/zackb/yoro/internal/version.Commit=${COMMIT} \
      -X github.com/zackb/yoro/internal/version.Date=${DATE}" \
    -o "$OUT/yoro" ./cmd/yoro
