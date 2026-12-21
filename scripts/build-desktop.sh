#!/bin/bash
set -euo pipefail

fail() { printf '%s\n' "$*" >&2; exit 1; }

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

shopt -s dotglob nullglob
marker=Contents/Resources/callosum-local-package
marker_text="project-callosum local desktop package v2"
legacy_marker_text="project-callosum local desktop package v1"
icon=Cortex-Lagoon
executables=(Contents/MacOS/CallosumDesktop Contents/MacOS/callosum Contents/MacOS/callosum-review)
legacy_files=(Contents/Info.plist "$marker" Contents/_CodeSignature/CodeResources "${executables[@]}")
files=("${legacy_files[@]}" Contents/Resources/Assets.car "Contents/Resources/$icon.icns")
dirs=(Contents Contents/MacOS Contents/Resources Contents/_CodeSignature)

child_count_is() {
    local entries=("$1"/*)
    [[ ${#entries[@]} -eq $2 ]]
}

verified_bundle() {
    local bundle=$1 expected_marker=$2 path resource_count=3
    local expected_files=("${files[@]}")
    if [[ "$expected_marker" == "$legacy_marker_text" ]]; then
        expected_files=("${legacy_files[@]}")
        resource_count=1
    fi
    [[ ! -L "$bundle" && -d "$bundle" ]] || return 1
    for path in "${dirs[@]}"; do
        [[ ! -L "$bundle/$path" && -d "$bundle/$path" ]] || return 1
    done
    child_count_is "$bundle" 1 && child_count_is "$bundle/Contents" 4 &&
        child_count_is "$bundle/Contents/MacOS" 3 && child_count_is "$bundle/Contents/Resources" "$resource_count" &&
        child_count_is "$bundle/Contents/_CodeSignature" 1 || return 1
    for path in "${expected_files[@]}"; do
        [[ ! -L "$bundle/$path" && -f "$bundle/$path" ]] || return 1
    done
    for path in "${executables[@]}"; do
        [[ -x "$bundle/$path" ]] || return 1
    done
    printf '%s\n' "$expected_marker" | cmp -s - "$bundle/$marker" || return 1
    /usr/bin/codesign --verify --deep --strict "$bundle"
}

check_output() {
    if [[ -e "$app" || -L "$app" ]]; then
        verified_bundle "$app" "$marker_text" || verified_bundle "$app" "$legacy_marker_text" ||
            fail "Refusing to replace unverified output at $app"
    fi
}

check_output
staged_app="$stage/Callosum.app"
macos="$staged_app/Contents/MacOS"
mkdir -p -- "$macos"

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
go build -trimpath -o "$macos/callosum" ./cmd/callosum
go build -trimpath -o "$macos/callosum-review" ./cmd/callosum-review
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
printf '%s\n' "$marker_text" > "$staged_app/$marker"
# Local-only signing binds the Info.plist and seals the embedded helpers.
/usr/bin/codesign --force --sign - --timestamp=none "$macos/callosum" "$macos/callosum-review"
/usr/bin/codesign --force --sign - --timestamp=none "$staged_app"
verified_bundle "$staged_app" "$marker_text" || fail "Staged package failed verification."

# Recheck after the build and remove only the known files, not arbitrary contents.
check_output
if [[ -d "$app" ]]; then
    for path in "${files[@]}"; do
        rm -f -- "$app/$path"
    done
    rmdir -- "$app/Contents/MacOS" "$app/Contents/Resources" "$app/Contents/_CodeSignature" "$app/Contents" "$app"
fi
mv -h -- "$staged_app" "$app"
printf '%s\n' "$app"
