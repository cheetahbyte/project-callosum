#!/bin/bash
# Install only the invoking user's command, never the systemd executable.
set -euo pipefail
cd "$(dirname "$0")/.."
name=callosum
if [[ $# == 1 && $1 == --computer ]]; then
    name=callosum-computer
elif (( $# )); then
    echo 'Usage: scripts/install-cli.sh [--computer]' >&2
    exit 2
fi
bin="$HOME/.local/bin"
mkdir -p "$bin"
stage=$(mktemp -d "$bin/.callosum.XXXXXXXX")
trap 'rm -rf "$stage"' EXIT
go build -o "$stage/$name" "./cmd/$name"
if [[ -d $bin/$name ]]; then echo "$bin/$name is a directory" >&2; exit 1; fi
mv -f "$stage/$name" "$bin/$name"
echo "Installed $bin/$name"
if [[ $(command -v "$name" || :) != "$bin/$name" ]]; then
    echo "Put $bin first on PATH (fish: fish_add_path --prepend ~/.local/bin)."
fi
