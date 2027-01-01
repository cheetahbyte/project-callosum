#!/bin/sh
# macOS only. Runs the host-session RPC test (startup, two runs with a section
# update, shutdown, resume, shutdown) inside a sandbox that kills the process
# on any read of the developer files it seeds: home, parent and working
# directory instructions, skills, plans, the recording PATH, and the
# developer files in the storage root. A pass means none of them was read.
set -eu
cd "$(dirname "$0")/.."
dir=$(mktemp -d)
dir=$(cd "$dir" && pwd -P)
trap 'rm -rf "$dir"' EXIT
mkdir "$dir/seed" "$dir/store"
go test -c -o "$dir/rpc.test" ./internal/rpc
s="$dir/store"
deny="(subpath \"$dir/seed\")"
for f in AGENTS.md APPEND_SYSTEM.md hooks.json mcp.json settings.json; do
	deny="$deny (literal \"$s/$f\")"
done
for d in skills prompts agents; do
	deny="$deny (subpath \"$s/$d\")"
done
AXON_TRAP_SEED="$dir/seed" AXON_TRAP_STORE="$s" sandbox-exec -p "(version 1)(allow default)(deny file-read-data $deny (with send-signal SIGKILL))" \
	"$dir/rpc.test" -test.run '^TestHostSession$' -test.count=1 -test.v
