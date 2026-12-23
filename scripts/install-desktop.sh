#!/bin/bash
set -euo pipefail

fail() { echo "$*" >&2; exit 1; }
[[ $(uname -s) == Darwin ]] || fail 'The desktop app requires macOS.'
[[ $# -le 1 ]] || fail 'Usage: scripts/install-desktop.sh [APPLICATIONS_DIRECTORY]'
destination=$(cd -P -- "${1:-/Applications}" && pwd -P) || fail 'Choose an existing Applications directory.'
[[ -w $destination ]] || fail "Cannot write to $destination. Try an existing ~/Applications directory."
cd -P -- "$(dirname -- "$0")/.."
source scripts/desktop-bundle.sh
app="$destination/Callosum.app"

check_destination() {
    if [[ -e $app || -L $app ]]; then
        replaceable_bundle "$app" ||
            fail "Refusing to replace an unrecognized app at $app"
        mode=swap
    else
        mode=create
    fi
}

check_destination
scripts/build-desktop.sh
stage=$(mktemp -d "$destination/.callosum-install.XXXXXXXX")
trap 'rm -rf -- "$stage"' EXIT
new="$stage/Callosum.app"
/usr/bin/ditto apps/desktop-old/.build/Callosum.app "$new"
package_marker=$marker_text
if [[ -n ${CALLOSUM_SIGN_IDENTITY:-} ]]; then
    package_marker=$protected_marker_text
fi
verified_bundle "$new" "$package_marker" || fail 'Installed copy failed verification.'
check_destination
# Both entries are on the same volume. Never remove the installed app first.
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
