#!/bin/bash
# Builds the phone app with its mascot renderer: build.sh simulator|device
set -euo pipefail

case "${1:-}" in
    simulator) sdk=iphonesimulator target=aarch64-apple-ios-sim platform=ios/simulator ;;
    device) sdk=iphoneos target=aarch64-apple-ios platform=ios ;;
    *) echo "usage: $0 simulator|device" >&2; exit 2 ;;
esac

cd -P -- "$(dirname -- "$0")"
revision=bc5cbdd322e0d9ac3672330e5dfdc04ad0d84832fde1377393d4bfeb186bfbe5
source="$PWD/.build/bot-mascot"
library="$PWD/.build/rust/$target/release/libbot_mascot_ffi.dylib"
if [[ ! -f $library || $(cat "$library.revision" 2>/dev/null) != "$revision" ]]; then
    if [[ ! -d $source/.git ]]; then
        mkdir -p -- "$source"
        git -C "$source" init --quiet --object-format=sha256
        git -C "$source" remote add origin https://github.com/orbiq-one/bot-mascot.git
    fi
    git -C "$source" fetch --quiet --depth 1 origin "$revision"
    git -C "$source" checkout --quiet --force --detach FETCH_HEAD
    rustup target add "$target" >/dev/null
    (cd "$source" && SDKROOT="$(xcrun --sdk "$sdk" --show-sdk-path)" IPHONEOS_DEPLOYMENT_TARGET=26.0 \
        cargo rustc --locked --release -p bot-mascot-ffi --lib --crate-type cdylib --target-dir "$PWD/../rust" --target "$target")
    printf '%s' "$revision" > "$library.revision"
fi

framework="$PWD/resources/Frameworks/BotMascot.framework"
rm -rf -- "$framework"
mkdir -p -- "$framework"
cp -- "$library" "$framework/BotMascot"
chmod u+w "$framework/BotMascot"
install_name_tool -id @rpath/BotMascot.framework/BotMascot "$framework/BotMascot" 2>/dev/null
supported=iPhoneOS
[[ $sdk == iphonesimulator ]] && supported=iPhoneSimulator
cat > "$framework/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>com.cheetahbyte.callosum.ios.BotMascot</string>
<key>CFBundleExecutable</key><string>BotMascot</string>
<key>CFBundleName</key><string>BotMascot</string>
<key>CFBundlePackageType</key><string>FMWK</string>
<key>CFBundleShortVersionString</key><string>1.0</string>
<key>CFBundleVersion</key><string>1</string>
<key>CFBundleSupportedPlatforms</key><array><string>$supported</string></array>
<key>MinimumOSVersion</key><string>26.0</string>
</dict></plist>
PLIST
exec go run github.com/egoist/mygo/cmd/mygo build -platform "$platform"
