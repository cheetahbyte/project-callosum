#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
root=$PWD
version=$(sed -n 's/^func Version() string { return "\(.*\)" }$/\1/p' version.go)
[[ -n $version ]]
mkdir -p "$1"
out=$(cd "$1" && pwd)
shift
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
(
    cd apps/web
    bun install --frozen-lockfile
    bun run check
    bunx --bun vite build --mode live --outDir "$stage/web" --emptyOutDir
)
for target in "$@"; do
    export GOOS=${target%-*} GOARCH=${target#*-}
    for name in callosum axon; do
        dir=$stage/$target/$name-$version
        mkdir -p "$dir"
        source=$root
        [[ $name == axon ]] && source=$root/apps/axon
        (cd "$source" && go build -trimpath -ldflags="-s -w" -o "$dir/$name" "./cmd/$name")
        [[ $name == callosum ]] && cp -R "$stage/web" "$dir/web"
        cp LICENSE* "$dir/"
        tar -czf "$out/$name-$version-$target.tar.gz" -C "$stage/$target" "$name-$version"
    done
done
