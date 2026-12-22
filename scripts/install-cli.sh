#!/bin/bash
# Install only the invoking user's command, never the systemd executable.
set -euo pipefail
cd "$(dirname "$0")/.."
if (( $# )); then echo 'Usage: scripts/install-cli.sh' >&2; exit 2; fi
bin="$HOME/.local/bin"
mkdir -p "$bin"
stage=$(mktemp -d "$bin/.callosum.XXXXXXXX")
trap 'rm -rf "$stage"' EXIT
go build -o "$stage/callosum" ./cmd/callosum
if [[ -d $bin/callosum ]]; then echo "$bin/callosum is a directory" >&2; exit 1; fi
mv -f "$stage/callosum" "$bin/callosum"
echo "Installed $bin/callosum"
if [[ $(command -v callosum || :) != "$bin/callosum" ]]; then
    echo "Put $bin first on PATH (fish: fish_add_path --prepend ~/.local/bin)."
fi
