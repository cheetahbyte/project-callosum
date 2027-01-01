#!/bin/sh
# Times "axon --resume <log>" from fork until the newest message is on the
# terminal, for a small and a large synthetic session, and exits 1 when the
# 90th percentile of either exceeds MAX_RESUME_MS (default 10). The spawn
# cost of the pty is not subtracted. The page cache is warm, and the number
# says when recent content is first written, not when the model is ready or
# the terminal has displayed it.
set -eu
cd "$(dirname "$0")/.."

RESUME_RUNS=${RESUME_RUNS:-20}
MAX_RESUME_MS=${MAX_RESUME_MS:-10}
WARMUP=3
SCALE=2
TOKEN=resume-tail-visible

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT INT TERM HUP

echo "Building..."
go build -ldflags="-s -w" -o "$tmp/axon" ./cmd/axon
go build -o "$tmp/gensession" ./scripts/gensession
go build -o "$tmp/ptytime" ./scripts/ptytime

# Nothing here can reach a real API or read a real credential: the key is a
# placeholder, the address is a closed local port, and HOME is redirected.
root=$tmp/home
mkdir -p "$root" "$tmp/userhome" "$tmp/work"
work=$(cd "$tmp/work" && pwd -P)
printf '{"providers":{"test":{"api":"openai-responses","baseUrl":"http://127.0.0.1:1/v1","apiKey":"placeholder-key","models":[{"id":"m"}]}}}\n' >"$root/models.json"
echo '{"defaultModel":"test/m","search":"builtin","codemode":false,"theme":"dark"}' >"$root/settings.json"
export AXON_HOME=$root HOME=$tmp/userhome AXON_EXIT_AT_PROMPT=1
cd "$work"

fail=0
for entries in 2000 20000; do
	rm -rf "$root/sessions"
	log=$("$tmp/gensession" -root "$root" -cwd "$work" -entries "$entries" -scale "$SCALE" -tail "$TOKEN")
	bytes=$(wc -c <"$log" | tr -d ' ')
	echo "== $entries entries, scale $SCALE: $bytes bytes ($(awk -v b="$bytes" 'BEGIN { printf "%.1f", b / 1048576 }') MiB)"
	echo "   fork to '$TOKEN' on the pty, $RESUME_RUNS runs after $WARMUP warmup runs, ms:"
	line=$("$tmp/ptytime" -runs "$RESUME_RUNS" -warmup "$WARMUP" -until "$TOKEN" -- "$tmp/axon" --resume "$log")
	echo "   $line"
	p90=$(printf '%s\n' "$line" | sed -n 's/.*p90=\([0-9.]*\).*/\1/p')
	[ -n "$p90" ] || { echo "no p90 in the ptytime output" >&2; exit 1; }
	if awk -v a="$p90" -v b="$MAX_RESUME_MS" 'BEGIN { exit !(a < b) }'; then verdict=ok; else verdict=EXCEEDED; fail=1; fi
	printf '%-34s %10s ms  (limit %s ms)  %s\n' "resume p90, $entries entries" "$p90" "$MAX_RESUME_MS" "$verdict"
done
echo "Warm page cache; first recent content written, not model-ready or displayed."
if [ "$fail" = 1 ]; then
	echo "The resume budget is exceeded." >&2
	exit 1
fi
echo "Resume budget met."
