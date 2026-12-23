#!/bin/bash
# Exercise the installers without writing to the user's home or invoking systemd.
set -euo pipefail
cd "$(dirname "$0")/.."
scratch=$(mktemp -d "$PWD/.install-test.XXXXXXXX")
trap 'rm -rf "$scratch"' EXIT
export HOME="$scratch/home directory" PATH="$scratch/bin:$PATH"
mkdir -p "$HOME" "$scratch/bin"
cat > "$scratch/bin/go" <<'BUILD'
#!/bin/bash
set -eu
[[ $1 == build && $2 == -o && $4 == "./cmd/${3##*/}" ]]
[[ ${FAIL_BUILD:-} != yes ]] || exit 1
printf '#!/bin/bash\necho %s\n' "${VERSION:-one}" > "$3"
chmod +x "$3"
BUILD
chmod +x "$scratch/bin/go"
cli="$HOME/.local/bin/callosum"
scripts/install-cli.sh
[[ $("$cli") == one ]]
VERSION=two scripts/install-cli.sh
if FAIL_BUILD=yes scripts/install-cli.sh; then exit 1; fi
[[ $("$cli") == two ]]
VERSION=computer scripts/install-cli.sh --computer
[[ $("$cli-computer") == computer && $("$cli") == two ]]
if FAIL_BUILD=yes scripts/install-cli.sh --computer; then exit 1; fi
[[ $("$cli-computer") == computer ]]

# Isolate absolute install paths and stand in for the Linux administrator.
mkdir "$scratch/scripts"
export TEST_ROOT="$scratch" TMPDIR="$scratch"
sed 's|^bin=/usr/local/bin$|bin="$TEST_ROOT/system"|' scripts/server.sh > "$scratch/scripts/server.sh"
grep -q '^bin="\$TEST_ROOT/system"$' "$scratch/scripts/server.sh"
printf '#!/bin/bash\necho Linux\n' > "$scratch/bin/uname"
cat > "$scratch/bin/sudo" <<'ADMIN'
#!/bin/bash
set -eu
case $1 in
    systemctl|journalctl) echo "$*" >> "$TEST_ROOT/actions" ;;
    install) install -m 755 "$8" "$9" ;;
    mkdir|mktemp|mv|rm|cp) "$@" ;;
    *) exit 2 ;;
esac
ADMIN
cat > "$scratch/bin/git" <<'GIT'
#!/bin/bash
case "$*" in
    'status --porcelain') echo "${DIRTY:-}" ;;
    'pull --ff-only') echo pull >> "$TEST_ROOT/actions" ;;
    *) exit 2 ;;
esac
GIT
cat > "$scratch/bin/go" <<'BUILD'
#!/bin/bash
set -eu
[[ ${FAIL_BUILD:-} != yes ]] || exit 1
cat > "$3" <<'HOST'
#!/bin/bash
case "$*" in
    'server status')
        if grep -q '^# broken$' "$0"; then
            echo 'user=ada state=ready service=callosum-ada.service endpoint=localhost:8443'
            echo 'user=cam state=starting service=callosum-cam.service endpoint=localhost:8445'
            exit 0
        fi
        echo 'user=ada state=ready service=callosum-ada.service endpoint=localhost:8443'
        echo 'user=ben state=stopped service=callosum-ben.service endpoint=localhost:8444'
        echo 'user=cam state=ready service=callosum-cam.service endpoint=localhost:8445'
        ;;
esac
HOST
echo "# ${VERSION:-one}" >> "$3"
chmod +x "$3"
BUILD
chmod +x "$scratch/bin/"*
server() { bash "$scratch/scripts/server.sh" "$@"; }
server install
status=$(server status)
[[ $status == *'user=ada state=ready '* ]]
server restart ada
server logs ben
if server restart unknown; then exit 1; fi
[[ $(cat "$scratch/actions") == $'systemctl restart callosum-ada.service\njournalctl -u callosum-ben.service -f' ]]

: > "$scratch/actions"
VERSION=two server update
binary="$scratch/system/callosum"
grep -q '^# two$' "$binary"
grep -q '^# one$' "$binary.previous"
[[ $(cat "$scratch/actions") == $'pull\nsystemctl restart callosum-ada.service callosum-cam.service' ]]
: > "$scratch/actions"
if FAIL_BUILD=yes server update; then exit 1; fi
[[ $(cat "$scratch/actions") == pull ]]
grep -q '^# two$' "$binary"
: > "$scratch/actions"
if DIRTY=modified server update; then exit 1; fi
# Use a single readiness check instead of waiting 30s for the unhealthy host.
sed 's/SECONDS+30/SECONDS+0/' "$scratch/scripts/server.sh" > "$scratch/scripts/quick.sh"
if VERSION=broken bash "$scratch/scripts/quick.sh" update; then exit 1; fi
grep -q '^# two$' "$binary"
[[ $(grep -c '^systemctl restart callosum-ada.service callosum-cam.service$' "$scratch/actions") == 2 ]]
echo 'Install and service checks passed.'
