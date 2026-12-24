#!/bin/bash
# Completes and signs the bundle that `mygo build` made: the signCommand of
# apps/desktop/mygo.json, run by scripts/release-mygo-desktop.sh.
#
# The commands stay in Contents/MacOS, where installed background services and
# running hosts expect them. MyGo would put them in Contents/Resources.
set -euo pipefail

fail() { printf '%s\n' "$*" >&2; exit 1; }
[[ $# == 1 && -d $1/Contents/MacOS ]] || fail 'Usage: scripts/sign-mygo-desktop.sh APP'
app=$(cd -P -- "$1" && pwd -P)
cd -P -- "$(dirname -- "$0")/.."
helpers="$PWD/apps/desktop/.build/helpers"
entitlements="$PWD/apps/desktop/release.entitlements"
macos="$app/Contents/MacOS"
identity=${CALLOSUM_DESKTOP_SIGN_IDENTITY:-$(/usr/bin/plutil -extract macos.signingIdentity raw apps/desktop/mygo.json)}
for file in callosum callosum-review libbot_mascot_ffi.dylib; do
    [[ -f $helpers/$file ]] || fail "$helpers/$file is missing. Run scripts/release-mygo-desktop.sh."
done

terminal="$app/Contents/Resources/libghostty-vt.dylib"
[[ -f $terminal ]] || fail 'The bundle lacks the library of the terminals.'

# MyGo names the executable after the app, which is the command's name on a
# file system that ignores case.
mv -- "$macos/Callosum" "$macos/callosum-desktop"
cp -- "$helpers/callosum" "$helpers/callosum-review" "$macos/"
ln -s callosum "$macos/callosum-computer"
mkdir -p -- "$app/Contents/Frameworks"
cp -- "$helpers/libbot_mascot_ffi.dylib" "$app/Contents/Frameworks/"

options=(--force --sign "$identity" --options runtime)
[[ $identity == - ]] || options+=(--timestamp)
/usr/bin/codesign "${options[@]}" "$app/Contents/Frameworks/libbot_mascot_ffi.dylib" "$terminal"
/usr/bin/codesign "${options[@]}" --entitlements "$entitlements" "$macos/callosum" "$macos/callosum-review"
/usr/bin/codesign "${options[@]}" --entitlements "$entitlements" "$app"
/usr/bin/codesign --verify --deep --strict "$app"
