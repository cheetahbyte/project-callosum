#!/bin/bash
set -euo pipefail
cd -P -- "$(dirname -- "$0")/.."
release=scripts/homebrew-release.sh
stage=$(mktemp -d "$PWD/scripts/.homebrew-test.XXXXXXXX")
trap 'rm -rf -- "$stage"' EXIT

# A known checksum keeps the rendering test independent of the release script.
archive="$stage/Callosum-1.2.3-arm64.zip"
printf abc > "$archive"
cask="$stage/callosum.rb"
HOMEBREW_CALLOSUM_TOKEN=not-a-real-token "$release" cask v1.2.3 456 "$archive" > "$cask"
ruby -c "$cask"
grep -Fx '  version "1.2.3"' "$cask"
grep -Fx '  sha256 "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"' "$cask"
grep -F 'https://api.github.com/repos/cheetahbyte/project-callosum/releases/assets/456' "$cask"
grep -F 'Accept: application/octet-stream' "$cask"
grep -F 'binary "#{appdir}/Callosum.app/Contents/MacOS/callosum"' "$cask"
if grep -F 'not-a-real-token' "$cask"; then exit 1; fi

refuses() {
    if "$release" "$@" > "$stage/out" 2> "$stage/error" || [[ -s "$stage/out" ]]; then
        echo "Expected refusal without successful output: $*" >&2
        exit 1
    fi
    [[ -s "$stage/error" ]]
}
refuses cask v1.2.3/extra 456 "$archive"
refuses cask v1.2.3 '12"' "$archive"
refuses cask v1.2.4 456 "$archive"
refuses package v1.2.3 "$stage/missing.app" "$stage"
if [[ $(uname -s) == Darwin ]]; then
    mkdir "$stage/Callosum.app" "$stage/malformed-output"
    refuses package v1.2.3 "$stage/Callosum.app" "$stage/malformed-output"
    grep -Fx 'The desktop bundle failed verification.' "$stage/error"
fi

# Optional real archive round trip on the macOS release runner.
if [[ $# == 1 ]]; then
    mkdir "$stage/dist" "$stage/unpacked"
    zip=$("$release" package v1.2.3 "$1" "$stage/dist")
    [[ "$zip" == "$stage/dist/Callosum-1.2.3-arm64.zip" ]]
    /usr/bin/ditto -x -k "$zip" "$stage/unpacked"
    /usr/bin/codesign --verify --deep --strict "$stage/unpacked/Callosum.app"
    "$stage/unpacked/Callosum.app/Contents/MacOS/callosum" --help >/dev/null
    refuses package v1.2.3 "$1" "$stage/dist"
fi
printf 'PASS Homebrew release tooling\n'
