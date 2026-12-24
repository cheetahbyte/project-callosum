#!/bin/bash
# Builds the signed and notarized release of the MyGo desktop with its update
# files in apps/desktop/.build/darwin-arm64. With --publish it also uploads them
# to downloads.orbiq.one, which offers the update to every installed copy. There
# is no draft, so it asks first.
#
# Other arguments go to `mygo build`, such as -skip-notarize for a trial.
set -euo pipefail

fail() { printf '%s\n' "$*" >&2; exit 1; }
[[ $(uname -s) == Darwin ]] || fail 'The desktop release requires macOS.'
cd -P -- "$(dirname -- "$0")/.."
command -v cargo >/dev/null || fail 'Building the release needs Rust: install rustup, then run this again.'
version=$(/usr/bin/plutil -extract version raw apps/desktop/mygo.json)
feed=$(/usr/bin/plutil -extract updates.url raw apps/desktop/mygo.json)
keychain_item=callosum-release-r2
publish=
arguments=()
for argument in "$@"; do
    case $argument in
        --publish) publish=1 ;;
        -upload | --upload) fail 'Use --publish, which checks the release first.' ;;
        *) arguments+=("$argument") ;;
    esac
done

if [[ $publish ]]; then
    [[ ${#arguments[@]} == 0 ]] || fail '--publish takes no other arguments: a published release is complete and notarized.'
    [[ -z $(git status --porcelain --untracked-files=no) ]] || fail 'Commit your changes first: a release is built from a commit.'
    # An installed copy trusts what a version was, and caches keep its files.
    archive="$feed/callosum-$version-darwin-arm64.tar.gz"
    status=$(curl --silent --show-error --head --max-time 20 --output /dev/null --write-out '%{http_code}' "$archive") || fail "Cannot reach $feed."
    case $status in
        404) ;;
        200) fail "Version $version is already published. Raise it in apps/desktop/mygo.json." ;;
        *) fail "$feed answered $status. Is the domain connected to the bucket?" ;;
    esac
    AWS_ACCESS_KEY_ID=$(security find-generic-password -s "$keychain_item" 2>/dev/null | sed -n 's/^ *"acct"<blob>="\(.*\)"$/\1/p') || true
    [[ $AWS_ACCESS_KEY_ID ]] || fail "The upload key is missing. See Releases in apps/desktop/README.md."
    AWS_SECRET_ACCESS_KEY=$(security find-generic-password -s "$keychain_item" -w) || fail 'Cannot read the upload key from the Keychain.'
    printf 'This offers Callosum %s to every installed copy, right after the build.\nType the version to publish it: ' "$version"
    read -r answer || true
    [[ $answer == "$version" ]] || fail 'Nothing was built or published.'
fi

helpers="$PWD/apps/desktop/.build/helpers"
rm -rf -- "$helpers"
mkdir -p -- "$helpers"
scripts/build-bot-mascot.sh >&2
mascot="$PWD/apps/desktop-old/.vendor/bot-mascot"
cargo build --quiet --release --manifest-path "$mascot/Cargo.toml" -p bot-mascot-ffi
cp -- "$mascot/target/release/libbot_mascot_ffi.dylib" "$helpers/"
CGO_ENABLED=1 go build -trimpath -o "$helpers/callosum" ./cmd/callosum
go build -trimpath -o "$helpers/callosum-review" ./cmd/callosum-review

cd apps/desktop
if [[ $publish ]]; then
    export AWS_ACCESS_KEY_ID AWS_SECRET_ACCESS_KEY
    arguments=(-upload)
fi
CGO_ENABLED=0 go tool mygo build -platform darwin/arm64 ${arguments[@]+"${arguments[@]}"}
if [[ $publish ]]; then
    echo "Published. New users install $feed/callosum-$version-arm64.dmg"
fi
