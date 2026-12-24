#!/bin/bash
# Builds the Android APK and generates update.json (with SHA-256).
# With --publish, uploads both to downloads.orbiq.one/callosum/android/ using
# the same Cloudflare R2 Keychain credentials as scripts/release-mygo-desktop.sh.
set -euo pipefail

fail() { printf '%s\n' "$*" >&2; exit 1; }
cd -P -- "$(dirname -- "$0")/.."

publish=
abi=""
notes=""
while [[ $# -gt 0 ]]; do
    case "$1" in
        --publish) publish=1; shift ;;
        --notes) notes="${2:-}"; shift 2 ;;
        arm64|amd64|arm) abi="$1"; shift ;;
        *) fail "usage: $0 [arm64|amd64|arm] [--notes TEXT] [--publish]" ;;
    esac
done

version=$(/usr/bin/plutil -extract version raw apps/android/mygo.json)
feed_base="https://downloads.orbiq.one/callosum/android"
r2_endpoint="https://daf5bd7ddddd9cd09ac12cd170b2c0e2.r2.cloudflarestorage.com"
r2_bucket="downloads"
r2_prefix="callosum/android"
keychain_item="callosum-release-r2"

if [[ $publish ]]; then
    [[ -z $(git status --porcelain --untracked-files=no) ]] || fail 'Commit your changes first: a release is built from a commit.'
    command -v aws >/dev/null || fail 'Publishing requires aws CLI (brew install awscli).'
    AWS_ACCESS_KEY_ID=$(security find-generic-password -s "$keychain_item" 2>/dev/null | sed -n 's/^ *"acct"<blob>="\(.*\)"$/\1/p') || true
    [[ $AWS_ACCESS_KEY_ID ]] || fail "The upload key is missing in Keychain item $keychain_item."
    AWS_SECRET_ACCESS_KEY=$(security find-generic-password -s "$keychain_item" -w) || fail 'Cannot read the upload key from the Keychain.'
    printf 'This offers Callosum Android %s to every installed copy.\nType the version to publish it: ' "$version"
    read -r answer || true
    [[ $answer == "$version" ]] || fail 'Nothing was built or published.'
fi

if [[ -n $abi ]]; then
    apps/android/build.sh "$abi"
else
    apps/android/build.sh
fi

dist="apps/android/.build/dist/android"
apk="$dist/callosum-$version.apk"
[[ -f $apk ]] || fail "Expected APK at $apk"

sha256=$(shasum -a 256 "$apk" | awk '{print $1}')
manifest="$dist/update.json"
python3 - "$version" "$feed_base/callosum-$version.apk" "$sha256" "$notes" "$manifest" <<'PY'
import json, sys
version, url, sha256, notes, out = sys.argv[1:6]
data = {"version": version, "url": url, "sha256": sha256}
if notes:
    data["notes"] = notes
with open(out, "w") as f:
    json.dump(data, f, indent=2)
    f.write("\n")
PY

echo "Prepared $apk (sha256: $sha256)"
echo "Prepared $manifest"

if [[ $publish ]]; then
    export AWS_ACCESS_KEY_ID AWS_SECRET_ACCESS_KEY AWS_DEFAULT_REGION=auto
    aws --endpoint-url "$r2_endpoint" s3 cp "$apk" "s3://$r2_bucket/$r2_prefix/callosum-$version.apk" --content-type "application/vnd.android.package-archive"
    aws --endpoint-url "$r2_endpoint" s3 cp "$manifest" "s3://$r2_bucket/$r2_prefix/update.json" --content-type "application/json" --cache-control "no-cache"
    echo "Published $feed_base/callosum-$version.apk and $feed_base/update.json"
fi
