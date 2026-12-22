#!/bin/bash
# Prepare private release artifacts locally. Publishing is the caller's job.
set -euo pipefail

fail() { printf '%s\n' "$*" >&2; exit 1; }
usage() { fail 'Usage: homebrew-release.sh package vX.Y.Z Callosum.app OUTPUT_DIR
       homebrew-release.sh cask vX.Y.Z ASSET_ID Callosum-X.Y.Z-arm64.zip'; }

[[ $# == 4 ]] || usage
root=$(cd -P -- "$(dirname -- "$0")/.." && pwd -P)
[[ $2 =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]] || fail 'Expected a stable tag vX.Y.Z.'
version=${2#v}
asset="Callosum-$version-arm64.zip"

case $1 in
    package)
        [[ $(uname -s) == Darwin ]] || fail 'Packaging requires macOS.'
        bundle=${3%/}
        [[ ${bundle##*/} == Callosum.app && ! -L $bundle && -d $bundle ]] || fail 'Expected a built Callosum.app.'
        bundle=$(cd -P -- "$(dirname -- "$bundle")" && pwd -P)/Callosum.app
        output=$(cd -P -- "$4" && pwd -P) || fail 'Choose an existing output directory.'
        [[ ! -e "$output/$asset" && ! -L "$output/$asset" ]] || fail "Refusing to overwrite $output/$asset"
        source "$root/scripts/desktop-bundle.sh"
        verified_bundle "$bundle" "$marker_text" || fail 'The desktop bundle failed verification.'
        for path in "${executables[@]}"; do
            [[ $(/usr/bin/lipo -archs "$bundle/$path") == arm64 ]] || fail "Expected arm64 executable: $path"
        done
        stage=$(mktemp -d "$output/.homebrew-release.XXXXXXXX")
        trap 'rm -rf -- "$stage"' EXIT
        trap 'exit 1' HUP INT TERM
        /usr/bin/ditto -c -k --sequesterRsrc --keepParent "$bundle" "$stage/$asset"
        # Link into place without replacing an archive created by another process.
        /bin/ln -h -- "$stage/$asset" "$output" || fail "Cannot create $output/$asset"
        printf '%s\n' "$output/$asset"
        ;;
    cask)
        [[ $3 =~ ^[1-9][0-9]*$ ]] || fail 'Expected a numeric GitHub release asset ID.'
        [[ ${4##*/} == "$asset" && -f $4 && ! -L $4 && -s $4 ]] || fail "Expected the local asset $asset."
        digest=$(shasum -a 256 < "$4")
        sha=${digest%% *}
        [[ $sha =~ ^[a-f0-9]{64}$ ]] || fail 'Cannot checksum the release asset.'
        sed -e "s/@VERSION@/$version/g" -e "s/@SHA256@/$sha/g" -e "s/@ASSET_ID@/$3/g" \
            "$root/Casks/callosum.rb.in"
        ;;
    *) usage ;;
esac
