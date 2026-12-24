#!/bin/bash
# Builds the MyGo desktop and installs or updates it as Callosum.app.
set -euo pipefail

fail() { printf '%s\n' "$*" >&2; exit 1; }
[[ $(uname -s) == Darwin ]] || fail 'The desktop app requires macOS.'
[[ $# -le 1 ]] || fail 'Usage: scripts/install-mygo-desktop.sh [APPLICATIONS_DIRECTORY]'
destination=$(cd -P -- "${1:-/Applications}" && pwd -P) || fail 'Choose an existing Applications directory.'
[[ -w $destination ]] || fail "Cannot write to $destination. Try an existing ~/Applications directory."
cd -P -- "$(dirname -- "$0")/.."
app="$destination/Callosum.app"
identifier=com.cheetahbyte.callosum.desktop

check_destination() {
    mode=create
    [[ -e $app || -L $app ]] || return 0
    [[ ! -L $app && -d $app && $(/usr/bin/plutil -extract CFBundleIdentifier raw "$app/Contents/Info.plist" 2>/dev/null) == "$identifier" ]] ||
        fail "$app is not the MyGo desktop. Rename or remove it first; nothing was changed."
    mode=swap
}

check_destination
scripts/build-mygo-desktop.sh >/dev/null
stage=$(mktemp -d "$destination/.callosum-install.XXXXXXXX")
trap 'rm -rf -- "$stage"' EXIT
new="$stage/Callosum.app"
/usr/bin/ditto apps/desktop/.build/Callosum.app "$new"
/usr/bin/codesign --verify --deep --strict "$new" || fail 'The new copy failed verification; nothing was changed.'
check_destination
# Both are on the same volume. The swap leaves no moment without an app.
/usr/bin/xcrun swift - "$new" "$app" "$mode" <<'SWIFT'
import Darwin
let args = CommandLine.arguments
let flags = args[3] == "swap" ? RENAME_SWAP : RENAME_EXCL
if renamex_np(args[1], args[2], UInt32(flags)) != 0 {
    perror("Cannot install Callosum.app")
    exit(1)
}
SWIFT
echo "Installed $app"
if ps -axo command= | grep -Fx -- "$app/Contents/MacOS/callosum-desktop" >/dev/null; then
    echo 'Quit and reopen Callosum to use the new version. Work in progress continues.'
fi
