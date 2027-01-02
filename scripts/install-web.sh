#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/../apps/web"
home=${CALLOSUM_HOME:-$HOME/.callosum}
mkdir -p "$home"
stage=$(mktemp -d "$home/.web.XXXXXXXX")
trap 'rm -rf "$stage"' EXIT
bun install --frozen-lockfile
bun run check
bunx vite build --mode live --outDir "$stage/new" --emptyOutDir
if [[ -e $home/web ]]; then
    mv "$home/web" "$stage/old"
fi
mv "$stage/new" "$home/web"
echo "Installed the web page in $home/web. Open it with: callosum web open"
