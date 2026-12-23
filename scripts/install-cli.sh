#!/bin/bash
# Install only the invoking user's command, never the systemd executable.
set -euo pipefail
cd "$(dirname "$0")/.."
legacy=no
if [[ $# == 1 && $1 == --computer ]]; then
    legacy=yes
elif (( $# )); then
    echo 'Usage: scripts/install-cli.sh [--computer]' >&2
    exit 2
fi
bin="$HOME/.local/bin"
cli=$bin/callosum
alias=$bin/callosum-computer
mkdir -p "$bin"
if [[ -d $cli || -d $alias ]]; then
    echo 'Expected executable files, not directories, in your local bin.' >&2
    exit 1
fi
stage=$(mktemp -d "$bin/.callosum.XXXXXXXX")
trap 'rm -rf "$stage"' EXIT
go build -o "$stage/callosum" ./cmd/callosum
if [[ $legacy == yes || -e $alias || -L $alias ]]; then
    ln "$stage/callosum" "$stage/callosum-computer"
fi
mv -f "$stage/callosum" "$cli"
if [[ -f $stage/callosum-computer ]]; then
    mv -f "$stage/callosum-computer" "$alias"
fi
echo "Installed $cli"
if [[ $(command -v callosum || :) != "$cli" ]]; then
    echo "Put $bin first on PATH (fish: fish_add_path --prepend ~/.local/bin)."
fi
