#!/bin/bash
# Builds the pinned bot-mascot Swift package that the desktop app depends on.
set -euo pipefail

repo=https://github.com/orbiq-one/bot-mascot.git
revision=c5fc53d0a34799e6c056c62f77e502b9886f55ef1a1280e9871f832a171d975d

cd -P -- "$(dirname -- "$0")/.."
vendor="$PWD/apps/desktop/.vendor/bot-mascot"
stamp="$vendor/.callosum-built-revision"
patch="$PWD/scripts/bot-mascot-custom-definitions.patch"
build_id="$revision:$(git hash-object "$patch")"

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

# The vendor checkout is generated, but don't overwrite conflicting local edits.
if ! git -C "$vendor" apply --reverse --check "$patch" 2>/dev/null; then
    git -C "$vendor" apply "$patch"
    rm -f -- "$stamp"
fi
if [[ -f $stamp && -d $vendor/swift/BotMascotNative.xcframework && $(<"$stamp") == "$build_id" ]]; then
    exit 0
fi
command -v cargo >/dev/null || { echo "Building the desktop app needs Rust: install rustup, then run this again." >&2; exit 1; }

rustup target add aarch64-apple-darwin x86_64-apple-darwin >/dev/null
"$vendor/swift/scripts/build-xcframework.sh"
printf '%s' "$build_id" > "$stamp"
