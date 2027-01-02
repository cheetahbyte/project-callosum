#!/bin/bash
set -euo pipefail
version=$1 dist=$2 base=$3 out=$4
templates=$(cd "$(dirname "$0")/../packaging/homebrew" && pwd)
for name in callosum axon; do
    edits=(-e "s|@VERSION@|$version|g" -e "s|@BASE@|$base|g")
    for target in darwin-arm64 linux-arm64 linux-amd64; do
        sum=$(shasum -a 256 "$dist/$name-$version-$target.tar.gz" | cut -d' ' -f1)
        edits+=(-e "s|@SHA256:$name-$target@|$sum|")
    done
    sed "${edits[@]}" "$templates/$name.rb" > "$out/$name.rb"
done
