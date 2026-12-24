#!/usr/bin/env -S fish --no-config

set -l debug 0
if test "$argv[1]" = --debug
    set debug 1
    set -e argv[1]
end

if set -q argv[1]; and begin
        test "$argv[1]" != --axon; or set -q argv[2]
    end
    printf '%s\n' 'Usage: fish --no-config scripts/desktop.fish [--debug] [--axon]' >&2
    exit 2
end

set -l scripts_dir (status dirname)
set -l app
if test $debug = 1
    set app "$scripts_dir/../apps/desktop-old/.build/debug/CallosumDesktop"
else
    "$scripts_dir/build-desktop.sh"; or exit $status
    set app "$scripts_dir/../apps/desktop-old/.build/Callosum.app/Contents/MacOS/CallosumDesktop"
end
if not test -f "$app"; or not test -x "$app"
    printf '%s\n' 'desktop.fish: missing desktop executable; use mise run dev:old for debug or scripts/build-desktop.sh for release.' >&2
    exit 1
end

if set -q argv[1]
    if not command -q jq
        printf '%s\n' 'desktop.fish: --axon requires jq.' >&2
        exit 1
    end
    if not test -n "$HOME"
        printf '%s\n' 'desktop.fish: HOME is required to locate ~/.axon/connection.json.' >&2
        exit 1
    end
    set -l connection "$HOME/.axon/connection.json"
    # Read directly into exported variables so the values never appear in
    # command arguments, including Fish's execution trace.
    command jq -ers '
        # Match Soma endpoints: HTTPS, or HTTP to loopback, without embedded credentials.
        def loopback:
            . == "localhost" or . == "[::1]" or
            (test("^127([.](0|[1-9][0-9]{0,2})){3}$") and (split(".") | all(tonumber <= 255)));
        def endpoint:
            select(type == "string") |
            select(test("[[:space:][:cntrl:]?#]|%(?![[:xdigit:]]{2})") | not) |
            select(explode | index(92) == null) |
            capture("^(?<scheme>https?)://(?<host>[a-z0-9-]+([.][a-z0-9-]+)*[.]?|\\\\[[a-f0-9:.]*:[a-f0-9:.]*\\\\])(?::(?<port>[0-9]+))?(/|$)"; "i") |
            ((.port == null or (.port | tonumber <= 65535)) and
             ((.scheme | ascii_downcase) == "https" or (.host | ascii_downcase | loopback)));
        select(length == 1) | .[0] | select(type == "object") |
        select(.url | endpoint) |
        select(.token | type == "string" and length > 0 and (test("[[:space:][:cntrl:]]") | not)) |
        "\(.url) \(.token)"
    ' "$connection" 2>/dev/null | read -lxd ' ' SOMA_URL SOMA_TOKEN
    if not test "$pipestatus" = '0 0'
        printf '%s\n' 'desktop.fish: expected a valid Soma URL and token in ~/.axon/connection.json.' >&2
        exit 1
    end
    exec "$app"
end

exec "$app"
