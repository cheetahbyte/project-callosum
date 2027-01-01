#!/bin/sh
# macOS only. Runs the explicit Soma RPC test (open, refresh, model and
# thinking changes, prompts, close, resume) inside a sandbox that kills the
# process on any access to the global Axon root. A pass means no global access.
set -eu
cd "$(dirname "$0")/.."
dir=$(mktemp -d)
dir=$(cd "$dir" && pwd -P)
trap 'rm -rf "$dir"' EXIT
mkdir "$dir/global"
printf '{' >"$dir/global/settings.json"
go test -c -o "$dir/rpc.test" ./internal/rpc
AXON_TRAP_HOME="$dir/global" sandbox-exec -p "(version 1)(allow default)(deny file-read* file-write* (subpath \"$dir/global\") (with send-signal SIGKILL))" \
	"$dir/rpc.test" -test.run '^TestExplicitSomaRPC$' -test.count=1 -test.v
