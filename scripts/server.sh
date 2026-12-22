#!/bin/bash
# The service executable is independent of the operator's PATH and local CLI.
set -euo pipefail
cd "$(dirname "$0")/.."
bin=/usr/local/bin
cli=$bin/callosum
units=()

usage() {
    echo 'Usage: scripts/server.sh install | update | restart [NAME] | status | logs NAME' >&2
    exit 2
}

# Only use service names returned by this installation. A named restart may
# start a stopped service; a batch restart must leave stopped users alone.
select_units() {
    local snapshot user state unit rest
    snapshot=$("$cli" server status)
    while read -r user state unit rest; do
        [[ -n $user ]] || continue
        user=${user#user=}
        if [[ ! $user =~ ^[a-z][a-z0-9-]{0,22}$ || $unit != "service=callosum-$user.service" ]]; then
            echo 'Unrecognized server status; refusing to restart.' >&2
            exit 1
        fi
        if [[ -n $1 ]]; then
            [[ $1 == "$user" ]] || continue
        else
            case $state in state=ready|state=starting|state=retrying) ;; *) continue ;; esac
        fi
        units+=("${unit#service=}")
    done <<< "$snapshot"
    if [[ -n $1 && ${#units[@]} == 0 ]]; then echo "Unknown runtime: $1" >&2; exit 1; fi
}

restart() {
    if (( ! ${#units[@]} )); then echo 'No running runtimes.'; return 0; fi
    sudo systemctl restart "${units[@]}" || return 1
    local deadline=$((SECONDS+30)) snapshot unit healthy
    while :; do
        snapshot=$("$cli" server status) || return 1
        healthy=yes
        for unit in "${units[@]}"; do
            [[ $snapshot == *" state=ready service=$unit "* ]] || healthy=no
        done
        if [[ $healthy == yes ]]; then echo "$snapshot"; return 0; fi
        if (( SECONDS >= deadline )); then echo "$snapshot" >&2; return 1; fi
        sleep 1
    done
}

install_binary() {
    work=$(mktemp -d)
    trap 'rm -rf "$work"' EXIT
    go build -o "$work/callosum" ./cmd/callosum
    if [[ $1 == update ]]; then select_units ''; fi
    sudo mkdir -p "$bin"
    stage=$(sudo mktemp -d "$bin/.callosum.XXXXXXXX")
    trap 'rm -rf "$work"; sudo rm -rf "$stage"' EXIT
    sudo install -o root -g root -m 0755 "$work/callosum" "$stage/new"
    if [[ -d $cli || -L $cli || -d $cli.previous ]]; then
        echo "Expected a regular executable at $cli" >&2
        exit 1
    fi
    if [[ -f $cli ]]; then
        sudo cp -p "$cli" "$stage/previous"
        sudo mv -f "$stage/previous" "$cli.previous"
    fi
    sudo mv -f "$stage/new" "$cli"
    echo "Installed $cli"
}

if [[ $(uname -s) != Linux ]]; then
    echo 'Run server commands on the Linux host. For a local CLI use scripts/install-cli.sh.' >&2
    exit 1
fi

case ${1:-} in
    install) [[ $# == 1 ]] || usage; install_binary install ;;
    update)
        [[ $# == 1 ]] || usage
        if [[ ! -x $cli ]]; then echo 'Run scripts/server.sh install first.' >&2; exit 1; fi
        changes=$(git status --porcelain)
        if [[ -n $changes ]]; then echo 'Update needs a clean checkout.' >&2; exit 1; fi
        git pull --ff-only
        install_binary update
        if ! restart; then
            echo 'Update failed. Restoring the previous binary.' >&2
            sudo cp -p "$cli.previous" "$stage/restore"
            sudo mv -f "$stage/restore" "$cli"
            restart || echo 'Recovery failed. Check server status and logs.' >&2
            exit 1
        fi
        ;;
    status) [[ $# == 1 ]] || usage; exec "$cli" server status ;;
    logs) [[ $# == 2 && -n $2 ]] || usage; select_units "$2"; exec sudo journalctl -u "${units[0]}" -f ;;
    restart) [[ $# == 1 || ( $# == 2 && -n $2 ) ]] || usage; select_units "${2:-}"; restart ;;
    *) usage ;;
esac
