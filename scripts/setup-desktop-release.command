#!/bin/bash
# Sets this Mac up for releasing the desktop, then offers to publish. Double-click
# it, or run it again at any time: it skips what already works.
#
# Keys go from the dialogs into the Keychain. They are not printed or written to files.
set -euo pipefail

cd -P -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
export PATH="$PATH:/opt/homebrew/bin:/opt/homebrew/opt/rustup/bin:/usr/local/bin:$HOME/.cargo/bin:$HOME/go/bin"
keychain_item=${CALLOSUM_RELEASE_KEYCHAIN_ITEM:-callosum-release-r2}
setting() { /usr/bin/plutil -extract "$1" raw apps/desktop/mygo.json; }
version=$(setting version)
feed=$(setting updates.url)
endpoint=$(setting updates.s3.endpoint)
bucket=$(setting updates.s3.bucket)
profile=$(setting macos.notarize.keychainProfile)
account=${endpoint#https://}
account=${account%%.*}
dashboard="https://dash.cloudflare.com/$account/r2"

say_step() { printf '\n%s\n' "$*"; }
stop() { say_step "Stopped. Open this again to go on where you left off."; exit 1; }

# ask TEXT BUTTON shows a message; its other button stops.
ask() {
    /usr/bin/osascript - "$1" "$2" >/dev/null 2>&1 <<'A' || stop
on run {message, action}
    activate
    display dialog message with title "Callosum release" buttons {"Stop", action} default button action cancel button "Stop"
end run
A
}

# enter TEXT [hidden] prints what the user entered.
enter() {
    /usr/bin/osascript - "$1" "${2-}" 2>/dev/null <<'A'
on run {message, kind}
    activate
    if kind is "hidden" then
        set reply to display dialog message with title "Callosum release" default answer "" with hidden answer buttons {"Stop", "Continue"} default button "Continue" cancel button "Stop"
    else
        set reply to display dialog message with title "Callosum release" default answer "" buttons {"Stop", "Continue"} default button "Continue" cancel button "Stop"
    end if
    return text returned of reply
end run
A
}

choose_key() {
    /usr/bin/osascript 2>/dev/null <<'A'
activate
return POSIX path of (choose file with prompt "Choose the AuthKey_….p8 file you downloaded from Apple" default location (path to downloads folder))
A
}

trimmed() { tr -d '[:space:]'; }

address_works() { [[ $(curl --silent --head --max-time 15 --output /dev/null --write-out '%{http_code}' "$feed/setup-check" || true) == 404 ]]; }

key_id() { security find-generic-password -s "$keychain_item" 2>/dev/null | sed -n 's/^ *"acct"<blob>="\(.*\)"$/\1/p'; }

# upload_key_works asks the bucket for a list with the saved key. The key reaches
# curl through a pipe, where other processes cannot see it.
upload_key_works() {
    local id secret status
    id=$(key_id)
    [[ $id ]] || return 1
    secret=$(security find-generic-password -s "$keychain_item" -w 2>/dev/null) || return 1
    status=$(printf 'user = "%s:%s"\n' "$id" "$secret" | curl --silent --max-time 20 --config - --aws-sigv4 'aws:amz:auto:s3' \
        --output /dev/null --write-out '%{http_code}' "$endpoint/$bucket?list-type=2&max-keys=1") || return 1
    [[ $status == 200 ]]
}

save_upload_key() {
    security delete-generic-password -s "$keychain_item" >/dev/null 2>&1 || true
    printf 'add-generic-password -s "%s" -a "%s" -w "%s"\n' "$keychain_item" "$1" "$2" | security -i >/dev/null
}

notary_works() { xcrun notarytool history --keychain-profile "$profile" >/dev/null 2>&1; }

set_up_address() {
    say_step "1 of 3  Download address"
    if ! address_works; then
        open "$dashboard/default/buckets/$bucket/settings"
        printf '%s' "${feed#https://}" | cut -d/ -f1 | tr -d '\n' | pbcopy
        ask "Cloudflare opens the settings of the bucket “${bucket}”.

Under Custom Domains, click Add, paste the address (it is already copied) and confirm.

Click Done when Cloudflare lists it. It can take a few minutes to work." Done
        printf '   Waiting for %s ' "$feed"
        for _ in $(seq 60); do
            address_works && break
            printf .
            sleep 10
        done
        echo
        address_works || { echo "   It does not answer yet. Try again in a while."; stop; }
    fi
    echo "   Works"
}

set_up_upload_key() {
    say_step "2 of 3  Upload key"
    local id secret
    until upload_key_works; do
        open "$dashboard/api-tokens"
        ask "Cloudflare opens your R2 API tokens.

Create one with the permission Object Read & Write, for the bucket “${bucket}” only.

Leave the page that shows the keys open, then click Continue." Continue
        id=$(enter "Paste the Access Key ID" | trimmed) || stop
        secret=$(enter "Paste the Secret Access Key" hidden | trimmed) || stop
        if [[ ! $id =~ ^[0-9a-f]{32}$ || ! $secret =~ ^[0-9a-f]{64}$ ]]; then
            ask "That does not look like an R2 key. The Access Key ID has 32 characters and the Secret Access Key 64. The token value itself is not needed." "Try Again"
            continue
        fi
        save_upload_key "$id" "$secret"
        upload_key_works || ask "Cloudflare did not accept this key for the bucket “${bucket}”. A new key can take a moment to work." "Try Again"
    done
    echo "   Works"
}

set_up_notary() {
    say_step "3 of 3  Apple notarization"
    local file name id issuer
    until notary_works; do
        open 'https://appstoreconnect.apple.com/access/integrations/api'
        ask "App Store Connect opens your team keys.

Create a key with the access Developer and download it. Apple lets you download it only once.

Leave the page open, then click Continue." Continue
        file=$(choose_key) || stop
        name=${file##*/}
        id=${name#AuthKey_}
        id=${id%.p8}
        [[ $name == AuthKey_*.p8 ]] || id=$(enter "Paste the Key ID" | trimmed) || stop
        issuer=$(enter "Paste the Issuer ID, shown above the list of keys" | trimmed) || stop
        xcrun notarytool store-credentials "$profile" --key "$file" --key-id "$id" --issuer "$issuer" ||
            ask "Apple did not accept this key. The window behind this one says why." "Try Again"
    done
    echo "   Works"
}

offer_release() {
    local notes
    notes=$(awk -v heading="## $version" '$0 == heading { found = 1; next } /^## / { found = 0 } found' apps/desktop/CHANGELOG.md)
    [[ $notes ]] || { echo "Describe version $version in apps/desktop/CHANGELOG.md first."; return 1; }
    ask "Everything is set up.

Publish Callosum $version now? Every installed copy is offered it, and it cannot be taken back. Users see these notes:
$notes" "Publish $version"
    say_step "Building, notarizing and publishing Callosum $version. This takes a few minutes."
    printf '%s\n' "$version" | scripts/release-mygo-desktop.sh --publish
    open "$feed/callosum-$version-arm64.dmg"
    say_step "Done. The disk image is downloading in your browser. Quit Callosum, then drag the new one to Applications."
}

if [[ ${BASH_SOURCE[0]} == "$0" ]]; then
    set_up_address
    set_up_upload_key
    set_up_notary
    offer_release
fi
