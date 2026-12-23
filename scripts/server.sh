#!/bin/bash
# The service executable is independent of the operator's PATH and local CLI.
set -euo pipefail
cd "$(dirname "$0")/.."
bin=/usr/local/bin
cli=$bin/callosum
helper=$bin/callosum-computer
units=()
hubs=()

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

# Read inventory with the new CLI as the invoking user: the previous one
# may predate hub management. Never pass an arbitrary unit name to sudo.
select_hubs() {
    local snapshot user state unit rest
    snapshot=$("$work/callosum" server hub list)
    while read -r user state unit rest; do
        [[ -n $user ]] || continue
        case $state in state=ready|state=starting|state=retrying) ;; *) continue ;; esac
        user=${user#user=}
        if [[ ! $user =~ ^[a-z][a-z0-9-]{0,22}$ ||
            ( $unit != "service=callosum-computer@$user.service" && $unit != "service=callosum-hub-$user.service" ) ]]; then
            echo 'Unrecognized hub status; refusing to restart.' >&2
            exit 1
        fi
        hubs+=("${unit#service=}")
    done <<< "$snapshot"
}

restart_hubs() {
    if (( ${#hubs[@]} )); then sudo systemctl try-restart "${hubs[@]}"; fi
}

# Stage both executables before touching either live path. The helper is
# published first so the new CLI can always find its sibling.
install_binaries() {
    local name file
    work=$(mktemp -d)
    trap 'rm -rf "$work"' EXIT
    for name in callosum callosum-computer; do
        go build -o "$work/$name" "./cmd/$name"
        file=$bin/$name
        if [[ -L $file || ( -e $file && ! -f $file ) || -d $file.previous ]]; then
            echo "Expected a regular executable at $file" >&2
            exit 1
        fi
    done
    if [[ $1 == update ]]; then
        select_units ''
        select_hubs
    fi
    sudo mkdir -p "$bin"
    stage=$(sudo mktemp -d "$bin/.callosum.XXXXXXXX")
    trap 'rm -rf "$work"; sudo rm -rf "$stage"' EXIT
    for name in callosum callosum-computer; do
        sudo install -o root -g root -m 0755 "$work/$name" "$stage/$name"
        file=$bin/$name
        if [[ -f $file ]]; then
            sudo cp -p "$file" "$stage/previous"
            sudo mv -f "$stage/previous" "$file.previous"
        fi
    done
    had_helper=no
    if [[ -f $helper ]]; then had_helper=yes; fi
    sudo mv -f "$stage/callosum-computer" "$helper"
    if ! sudo mv -f "$stage/callosum" "$cli"; then
        restore_helper
        exit 1
    fi
    echo "Installed $cli and $helper"
}

restore_helper() {
    if [[ $had_helper == yes ]]; then
        sudo cp -p "$helper.previous" "$stage/restore"
        sudo mv -f "$stage/restore" "$helper"
    else
        sudo rm -f "$helper"
    fi
}

if [[ $(uname -s) != Linux ]]; then
    echo 'Run server commands on the Linux host. For a local CLI use scripts/install-cli.sh.' >&2
    exit 1
fi

case ${1:-} in
    install) [[ $# == 1 ]] || usage; install_binaries install ;;
    update)
        [[ $# == 1 ]] || usage
        if [[ ! -x $cli ]]; then echo 'Run scripts/server.sh install first.' >&2; exit 1; fi
        changes=$(git status --porcelain)
        if [[ -n $changes ]]; then echo 'Update needs a clean checkout.' >&2; exit 1; fi
        git pull --ff-only
        install_binaries update
        if ! restart || ! restart_hubs; then
            echo 'Update failed. Restoring the previous executables.' >&2
            sudo cp -p "$cli.previous" "$stage/restore"
            sudo mv -f "$stage/restore" "$cli"
            restore_helper
            restart || echo 'Recovery failed. Check server status and logs.' >&2
            restart_hubs || echo 'Check Computer hub status and logs.' >&2
            exit 1
        fi
        ;;
    status) [[ $# == 1 ]] || usage; exec "$cli" server status ;;
    logs) [[ $# == 2 && -n $2 ]] || usage; select_units "$2"; exec sudo journalctl -u "${units[0]}" -f ;;
    restart) [[ $# == 1 || ( $# == 2 && -n $2 ) ]] || usage; select_units "${2:-}"; restart ;;
    *) usage ;;
esac
