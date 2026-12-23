#!/bin/bash
# Builds the pinned bot-mascot Swift package that the desktop app depends on.
set -euo pipefail

repo=https://github.com/orbiq-one/bot-mascot.git
revision=bc5cbdd322e0d9ac3672330e5dfdc04ad0d84832fde1377393d4bfeb186bfbe5

cd -P -- "$(dirname -- "$0")/.."
vendor="$PWD/apps/desktop-old/.vendor/bot-mascot"
stamp="$vendor/.callosum-built-revision"

if [[ ! -d $vendor/.git ]]; then
    rm -rf -- "$vendor"
    mkdir -p -- "$vendor"
    git -C "$vendor" init --quiet --object-format=sha256
    git -C "$vendor" remote add origin "$repo"
fi
if [[ $(git -C "$vendor" rev-parse --verify --quiet HEAD || true) != "$revision" ]]; then
    git -C "$vendor" fetch --quiet --depth 1 origin "$revision"
    git -C "$vendor" checkout --quiet --force --detach FETCH_HEAD
fi
[[ $(git -C "$vendor" rev-parse HEAD) == "$revision" ]] || { echo "bot-mascot checkout is not at $revision" >&2; exit 1; }

if [[ -f $stamp && -d $vendor/swift/BotMascotNative.xcframework && $(<"$stamp") == "$revision" ]]; then
    exit 0
fi
command -v cargo >/dev/null || { echo "Building the desktop app needs Rust: install rustup, then run this again." >&2; exit 1; }

rustup target add aarch64-apple-darwin x86_64-apple-darwin >/dev/null
"$vendor/swift/scripts/build-xcframework.sh"
printf '%s' "$revision" > "$stamp"
