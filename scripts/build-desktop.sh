#!/bin/bash
set -euo pipefail

fail() { printf '%s\n' "$*" >&2; exit 1; }

protected=false
if [[ ${CALLOSUM_SIGN_IDENTITY+x}${CALLOSUM_TEAM_ID+x}${CALLOSUM_PROVISIONING_PROFILE+x} ]]; then
    [[ -n ${CALLOSUM_SIGN_IDENTITY:-} && -n ${CALLOSUM_TEAM_ID:-} && -n ${CALLOSUM_PROVISIONING_PROFILE:-} ]] ||
        fail "Set all of CALLOSUM_SIGN_IDENTITY, CALLOSUM_TEAM_ID and CALLOSUM_PROVISIONING_PROFILE, or unset all three."
    [[ $CALLOSUM_TEAM_ID =~ ^[A-Z0-9]{10}$ ]] || fail "CALLOSUM_TEAM_ID must be a 10-character Apple Team ID."
    [[ -f $CALLOSUM_PROVISIONING_PROFILE && -r $CALLOSUM_PROVISIONING_PROFILE ]] || fail "Provisioning profile must be a readable file."
    profile_dir=$(cd -P -- "$(dirname -- "$CALLOSUM_PROVISIONING_PROFILE")" && pwd -P)
    profile="$profile_dir/$(basename -- "$CALLOSUM_PROVISIONING_PROFILE")"
    protected=true
fi

[[ $(uname -s) == Darwin ]] || fail "The desktop package requires macOS."
sdk_version=$(/usr/bin/xcrun --sdk macosx --show-sdk-version) || fail "Select Xcode with a macOS 27 SDK."
[[ "$sdk_version" =~ ^27(\.[0-9]+)*$ ]] || fail "The desktop build requires a macOS 27 SDK (found $sdk_version). Select the matching Xcode."
sdk_path=$(/usr/bin/xcrun --sdk macosx --show-sdk-path) || fail "Cannot locate the macOS 27 SDK."
cd -P -- "$(dirname -- "$0")/.."
desktop="$PWD/apps/desktop"
build="$desktop/.build"
app="$build/Callosum.app"

# Keep all build output in this checkout, including when a path has been symlinked.
[[ $(cd -P -- "$desktop" && pwd -P) == "$desktop" && ! -L "$build" ]] || fail "Unsafe build directory: $build"
mkdir -p -- "$build"

# An exclusive staging directory also prevents two invocations replacing the same bundle.
stage="$build/.callosum-package-stage"
mkdir -- "$stage" || fail "Cannot stage the package; check for another build or a stale directory at $stage"
trap 'rm -rf -- "$stage"' EXIT
trap 'exit 1' HUP INT TERM

source scripts/desktop-bundle.sh

check_output() {
    if [[ -e "$app" || -L "$app" ]]; then
        replaceable_bundle "$app" ||
            fail "Refusing to replace unverified output at $app"
    fi
}

check_output
staged_app="$stage/Callosum.app"
macos="$staged_app/Contents/MacOS"
mkdir -p -- "$macos"

plist_string() {
    /usr/bin/plutil -extract "$1" raw -expect string "$2" 2>/dev/null
}

validate_profile() {
    local decoded="$stage/profile.plist" count i group allowed authority=false runtime=false
    /usr/bin/security cms -D -i "$1" -o "$decoded" || fail "Cannot decode provisioning profile."
    /usr/bin/plutil -lint -s "$decoded" || fail "Invalid provisioning profile plist."
    [[ $(plist_string TeamIdentifier.0 "$decoded") == "$CALLOSUM_TEAM_ID" ]] || fail "Provisioning profile team does not match."
    [[ $(plist_string 'Entitlements.com\.apple\.application-identifier' "$decoded") == "$app_id" ]] ||
        fail "Provisioning profile must authorize the explicit app ID $app_id."
    count=$(/usr/bin/plutil -extract Entitlements.keychain-access-groups raw -expect array "$decoded" 2>/dev/null) ||
        fail "Provisioning profile lacks keychain-access-groups."
    for ((i = 0; i < count; i++)); do
        allowed=$(plist_string "Entitlements.keychain-access-groups.$i" "$decoded") || fail "Invalid profile keychain access group."
        for group in "$app_id.soma-authority" "$app_id.soma-runtime"; do
            # Apple profiles may permit groups by a trailing, team-qualified wildcard.
            if [[ $allowed == "$group" || ( $allowed == "$CALLOSUM_TEAM_ID."*\* && $group == "${allowed%\*}"* ) ]]; then
                case $group in
                    *.soma-authority) authority=true ;;
                    *.soma-runtime) runtime=true ;;
                esac
            fi
        done
    done
    $authority && $runtime || fail "Provisioning profile must allow both Soma keychain access groups."
}

if $protected; then
    app_id="$CALLOSUM_TEAM_ID.CallosumDesktop"
    cp -- "$profile" "$staged_app/$embedded_profile"
    validate_profile "$staged_app/$embedded_profile"
    for role in authority runtime; do
        sed "s/TEAM_ID/$CALLOSUM_TEAM_ID/g" "$desktop/soma-$role.entitlements" > "$stage/$role.entitlements"
    done
    package_marker=$protected_marker_text
else
    package_marker=$marker_text
fi

scripts/build-bot-mascot.sh || fail "Cannot build the bot-mascot avatar framework."
swift_options=(--package-path "$desktop" --scratch-path "$stage/swift" --sdk "$sdk_path" -c release
    --cache-path "$stage/cache" --config-path "$stage/config" --security-path "$stage/security"
    --manifest-cache local -Xswiftc -warnings-as-errors)
/usr/bin/xcrun --sdk macosx swift build "${swift_options[@]}" --product CallosumDesktop
swift_bin=$(/usr/bin/xcrun --sdk macosx swift build "${swift_options[@]}" --show-bin-path)
cp -- "$swift_bin/CallosumDesktop" "$macos/"
# Check the linked executable before replacing the existing bundle.
/usr/bin/xcrun vtool -show-build "$macos/CallosumDesktop" | awk '
    $1 == "minos" { min++; if ($2 != "27.0") bad = 1 }
    $1 == "sdk" { sdk++; if ($2 !~ /^27\.[0-9]+(\.[0-9]+)?$/) bad = 1 }
    END { exit (bad || min == 0 || min != sdk) }
' || fail "CallosumDesktop must target macOS 27.0 and link against a macOS 27 SDK."
CGO_ENABLED=1 go build -trimpath -o "$macos/callosum" ./cmd/callosum
go build -trimpath -o "$macos/callosum-review" ./cmd/callosum-review
go build -trimpath -o "$macos/callosum-computer" ./cmd/callosum-computer
/usr/bin/plutil -lint "$desktop/Info.plist"
[[ $(/usr/bin/plutil -extract LSMinimumSystemVersion raw "$desktop/Info.plist") == 27.0 ]] ||
    fail "The desktop bundle must require macOS 27.0."
cp -- "$desktop/Info.plist" "$staged_app/Contents/"
mkdir -- "$staged_app/Contents/Resources"
/usr/bin/xcrun --sdk macosx actool "$desktop/Artwork/$icon.icon" \
    --compile "$staged_app/Contents/Resources" --platform macosx --target-device mac \
    --minimum-deployment-target 27.0 --app-icon "$icon" \
    --output-partial-info-plist "$stage/IconInfo.plist" >&2
/usr/libexec/PlistBuddy -c "Merge '$stage/IconInfo.plist'" "$staged_app/Contents/Info.plist"
printf '%s\n' "$package_marker" > "$staged_app/$marker"

check_protected_signature() {
    local target=$1 expected=$2 metadata actual="$stage/signed.entitlements"
    metadata=$(/usr/bin/codesign -d --verbose=4 "$target" 2>&1) || fail "Cannot inspect signature: $target"
    grep -Eq 'flags=0x[[:xdigit:]]+\(([^)]*,)?runtime(,[^)]*)?\)' <<< "$metadata" ||
        fail "Missing hardened runtime: $target"
    /usr/bin/codesign --verify --strict -R "$signing_requirement" "$target" ||
        fail "Expected a Developer ID Application signature from $CALLOSUM_TEAM_ID: $target"
    /usr/bin/codesign -d --xml --entitlements - "$target" > "$actual" || fail "Cannot inspect entitlements: $target"
    if [[ -s $actual ]]; then
        /usr/bin/plutil -convert xml1 "$actual"
    else
        /usr/bin/plutil -create xml1 "$actual"
    fi
    /usr/bin/plutil -convert xml1 -o - "$expected" | cmp -s - "$actual" || fail "Unexpected signed entitlements: $target"
}

if $protected; then
    signing_requirement="anchor apple generic and certificate leaf[field.1.2.840.113635.100.6.1.13] exists and certificate leaf[subject.OU] = \"$CALLOSUM_TEAM_ID\""
    signing=(--force --sign "$CALLOSUM_SIGN_IDENTITY" --options runtime --timestamp)
    /usr/bin/codesign "${signing[@]}" --entitlements "$stage/runtime.entitlements" "$macos/callosum"
    /usr/bin/codesign "${signing[@]}" "$macos/callosum-review" "$macos/callosum-computer"
    /usr/bin/codesign "${signing[@]}" --entitlements "$stage/authority.entitlements" "$staged_app"
    /usr/bin/plutil -create xml1 "$stage/empty.entitlements"
    check_protected_signature "$staged_app" "$stage/authority.entitlements"
    check_protected_signature "$macos/callosum" "$stage/runtime.entitlements"
    check_protected_signature "$macos/callosum-review" "$stage/empty.entitlements"
    check_protected_signature "$macos/callosum-computer" "$stage/empty.entitlements"
else
    # Local-only signing binds the Info.plist and seals the embedded helpers.
    /usr/bin/codesign --force --sign - --timestamp=none "$macos/callosum" "$macos/callosum-review" "$macos/callosum-computer"
    /usr/bin/codesign --force --sign - --timestamp=none "$staged_app"
fi
verified_bundle "$staged_app" "$package_marker" || fail "Staged package failed verification."

# Recheck after the build and remove only the known files, not arbitrary contents.
check_output
if [[ -d "$app" ]]; then
    for path in "${files[@]}" "$embedded_profile"; do
        rm -f -- "$app/$path"
    done
    rmdir -- "$app/Contents/MacOS" "$app/Contents/Resources" "$app/Contents/_CodeSignature" "$app/Contents" "$app"
fi
mv -h -- "$staged_app" "$app"
printf '%s\n' "$app"
