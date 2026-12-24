#!/bin/bash
# Builds the MyGo desktop as apps/desktop/.build/Callosum.app, signed ad hoc for
# this Mac. It contains the callosum command and the assistants' renderer.
set -euo pipefail

fail() { printf '%s\n' "$*" >&2; exit 1; }
[[ $(uname -s) == Darwin ]] || fail 'The desktop package requires macOS.'
cd -P -- "$(dirname -- "$0")/.."
command -v cargo >/dev/null || fail 'Building the package needs Rust: install rustup, then run this again.'

old="$PWD/apps/desktop-old"
build="$PWD/apps/desktop/.build"
icon=Cortex-Lagoon
mkdir -p -- "$build"
stage=$(mktemp -d "$build/package.XXXXXXXX")
trap 'rm -rf -- "$stage"' EXIT
app="$stage/Callosum.app"
macos="$app/Contents/MacOS"
mkdir -p -- "$macos" "$app/Contents/Resources" "$app/Contents/Frameworks"

scripts/build-bot-mascot.sh >&2
mascot="$old/.vendor/bot-mascot"
cargo build --quiet --release --manifest-path "$mascot/Cargo.toml" -p bot-mascot-ffi
cp -- "$mascot/target/release/libbot_mascot_ffi.dylib" "$app/Contents/Frameworks/"

CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o "$macos/callosum-desktop" ./apps/desktop
CGO_ENABLED=1 go build -trimpath -o "$macos/callosum" ./cmd/callosum
go build -trimpath -o "$macos/callosum-review" ./cmd/callosum-review
# Installed background services use this path and select legacy argv by basename.
ln -s callosum "$macos/callosum-computer"

cp -- apps/desktop/Info.plist "$app/Contents/"
/usr/bin/xcrun --sdk macosx actool "$old/Artwork/$icon.icon" --compile "$app/Contents/Resources" --platform macosx \
    --target-device mac --minimum-deployment-target 27.0 --app-icon "$icon" --output-partial-info-plist "$stage/IconInfo.plist" >&2
/usr/libexec/PlistBuddy -c "Merge '$stage/IconInfo.plist'" "$app/Contents/Info.plist"
/usr/bin/plutil -lint -s "$app/Contents/Info.plist"

/usr/bin/codesign --force --sign - --timestamp=none "$app/Contents/Frameworks/libbot_mascot_ffi.dylib" "$macos/callosum" "$macos/callosum-review"
/usr/bin/codesign --force --sign - --timestamp=none "$app"
/usr/bin/codesign --verify --deep --strict "$app"

rm -rf -- "$build/Callosum.app"
mv -- "$app" "$build/Callosum.app"
printf '%s\n' "$build/Callosum.app"
