#!/bin/bash
# Builds the iPhone app and uploads it to TestFlight. Double-click it, or run it
# with --check to do everything but the upload.
#
# Xcode signs with the account in its settings, and makes the App Store
# certificate and profile it needs. Testers get a build only once you give it to
# them in App Store Connect.
set -euo pipefail

cd -P -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
export PATH="$PATH:/opt/homebrew/bin:/opt/homebrew/opt/rustup/bin:/usr/local/bin:$HOME/.cargo/bin:$HOME/go/bin"
fail() { printf '%s\n' "$*" >&2; exit 1; }
case "${1-}" in
    '') destination=upload ;;
    --check) destination=export ;;
    *) fail 'Usage: scripts/release-ios.command [--check]' ;;
esac
team=ZMF32TXKBT
identifier=$(/usr/bin/plutil -extract identifier raw apps/ios/mygo.json)
version=$(/usr/bin/plutil -extract version raw apps/ios/mygo.json)
# App Store Connect takes each build number of a version once.
number=$(date -u +%Y%m%d%H%M)

# ask TEXT BUTTON shows a message; its other button stops.
ask() {
    /usr/bin/osascript - "$1" "$2" >/dev/null 2>&1 <<'A' || fail 'Stopped. Nothing was uploaded.'
on run {message, action}
    activate
    display dialog message with title "Callosum for iPhone" buttons {"Stop", action} default button action cancel button "Stop"
end run
A
}

if [[ $destination == upload ]]; then
    [[ -z $(git status --porcelain --untracked-files=no) ]] || fail 'Commit your changes first: a release is built from a commit.'
    ask "Build Callosum $version for iPhone and upload it to TestFlight?

Nobody gets it before you give it to testers in App Store Connect." "Build and Upload"
fi

apps/ios/build.sh device
stage="$PWD/apps/ios/.build/release"
rm -rf -- "$stage"
archive="$stage/Callosum.xcarchive"
mkdir -p -- "$archive/Products/Applications"
/usr/bin/ditto -x -k "apps/ios/.build/dist/ios-arm64/callosum-$version.ipa" "$stage/built"
mv -- "$stage/built/Payload/Callosum.app" "$archive/Products/Applications/"
# Xcode signs the app again, so its build number can still change.
/usr/bin/plutil -replace CFBundleVersion -string "$number" "$archive/Products/Applications/Callosum.app/Info.plist"
cat > "$archive/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>ApplicationProperties</key><dict>
<key>ApplicationPath</key><string>Applications/Callosum.app</string>
<key>Architectures</key><array><string>arm64</string></array>
<key>CFBundleIdentifier</key><string>$identifier</string>
<key>CFBundleShortVersionString</key><string>$version</string>
<key>CFBundleVersion</key><string>$number</string>
<key>SigningIdentity</key><string>Apple Development</string>
<key>Team</key><string>$team</string>
</dict>
<key>ArchiveVersion</key><integer>2</integer>
<key>CreationDate</key><date>$(date -u +%Y-%m-%dT%H:%M:%SZ)</date>
<key>Name</key><string>Callosum</string>
<key>SchemeName</key><string>Callosum</string>
</dict></plist>
PLIST
cat > "$stage/export.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>method</key><string>app-store-connect</string>
<key>destination</key><string>$destination</string>
<key>teamID</key><string>$team</string>
<key>signingStyle</key><string>automatic</string>
<key>manageAppVersionAndBuildNumber</key><false/>
<key>uploadSymbols</key><false/>
</dict></plist>
PLIST

log="$stage/xcodebuild.log"
deliver() {
    rm -rf -- "$stage/signed"
    xcodebuild -exportArchive -archivePath "$archive" -exportOptionsPlist "$stage/export.plist" \
        -exportPath "$stage/signed" -allowProvisioningUpdates 2>&1 | tee "$log" | progress
}
# progress shows each step of the upload once. Apple's check alone can take minutes.
progress() { awk 'match($0, /Progress [^%]*%: /) { step = substr($0, RSTART + RLENGTH); if (step != last) print "   " step; last = step; fflush() }'; }
printf '\nSigning Callosum %s (%s)%s\n' "$version" "$number" "$([[ $destination == upload ]] && echo ' and uploading it' || true)"
[[ $destination == export ]] || printf 'This can take several minutes. Keep this window open until it says Uploaded.\n'
until deliver; do
    tail -20 "$log" >&2
    [[ $destination == upload ]] && grep -qiE 'app(lication)? record|no suitable app' "$log" || fail "Xcode could not finish. The full log is $log"
    printf '%s' "$identifier" | pbcopy
    open 'https://appstoreconnect.apple.com/apps'
    ask "App Store Connect does not know the app yet.

On the page that opens, click + and New App:
• Platform: iOS
• Name: Callosum, or another one if it is taken
• Bundle ID: $identifier
• SKU: $identifier (already copied)

Then click Try Again." "Try Again"
done

if [[ $destination == export ]]; then
    printf 'Signed for the App Store, not uploaded: %s\n' "$stage/signed/Callosum.ipa"
    exit
fi
open 'https://appstoreconnect.apple.com/apps'
printf '\nUploaded. Apple takes a few minutes to process it. Then open Callosum > TestFlight in App Store Connect and add testers.\n'
