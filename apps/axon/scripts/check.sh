#!/bin/sh
set -eu
cd "$(dirname "$0")/.."

if [ "$#" -gt 1 ]; then
	echo "usage: $0 [--affected | --full]" >&2
	exit 2
fi
case "${1:-}" in
	--affected) exec go run ./scripts/check ;;
	"" | --full) ;;
	-h | --help)
		echo "usage: $0 [--affected | --full]"
		exit 0
		;;
	*)
		echo "usage: $0 [--affected | --full]" >&2
		exit 2
		;;
esac

files=$(git ls-files --cached --others --exclude-standard -- '*.go' | while IFS= read -r f; do
	if [ -f "$f" ]; then
		printf '%s\n' "$f"
	fi
done)
unformatted=
if [ -n "$files" ]; then
	set -f
	IFS='
'
	# shellcheck disable=SC2086
	unformatted=$(gofmt -l $files)
	unset IFS
	set +f
fi
if [ -n "$unformatted" ]; then
	echo "gofmt: these files need formatting:" >&2
	echo "$unformatted" >&2
	exit 1
fi

go vet ./...
go build ./...
go test ./...
