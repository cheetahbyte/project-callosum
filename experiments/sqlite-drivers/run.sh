#!/bin/sh
set -eu
cd "$(dirname "$0")"
base=$(pwd -P)
work="$base/.work"
export GOMODCACHE="$work/mod" GOCACHE="$work/build"
export TMPDIR="$work/tmp" GOTMPDIR="$work/tmp" XDG_CONFIG_HOME="$work/config"
export CLANG_MODULE_CACHE_PATH="$work/clang"
export GOTOOLCHAIN=local GOWORK=off GOENV=off GOFLAGS=
mkdir -p "$GOMODCACHE" "$GOCACHE" "$TMPDIR" "$XDG_CONFIG_HOME" "$CLANG_MODULE_CACHE_PATH"
CGO_ENABLED=0 go build -mod=readonly -buildvcs=false -o "$work/modernc" .
CGO_ENABLED=1 go build -mod=readonly -buildvcs=false -tags mattn,sqlite_fts5 -o "$work/mattn" .
python3 -B bench.py "$work"
