#!/bin/sh
# Measure spawn to the first rendered keystrokes, not session/model readiness.
# Usage: STARTUP_RUNS=50 STARTUP_WARMUP=5 ./scripts/startup-time.sh
set -eu
cd "$(dirname "$0")/.."

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT INT TERM HUP

echo "Building (excluded from timings)..."
go build -ldflags="-s -w" -o "$tmp/axon" ./cmd/axon
go build -o "$tmp/ptytime" ./scripts/ptytime

# Isolate credentials, skills, instructions, and project configuration. No
# prompt is submitted; even an accidental request can only reach localhost.
mkdir -p "$tmp/home" "$tmp/userhome" "$tmp/work"
printf '%s\n' '{"providers":{"test":{"api":"openai-responses","baseUrl":"http://127.0.0.1:1/v1","apiKey":"placeholder-key","models":[{"id":"m"}]}}}' >"$tmp/home/models.json"
printf '%s\n' '{"defaultModel":"test/m","search":"builtin","codemode":false,"theme":"dark"}' >"$tmp/home/settings.json"
export AXON_HOME=$tmp/home HOME=$tmp/userhome TERM=xterm-256color
unset AXON_EXIT_AT_PROMPT
cd "$tmp/work"

# Screen.Paint ends the first synchronized frame with this sequence. Raw
# mode is already enabled, so the typed marker cannot be kernel tty echo.
frame_end=$(printf '\033[?2026l')
echo "Spawn to typed text rendered on a 120x40 PTY (ms):"
"$tmp/ptytime" -runs "${STARTUP_RUNS:-50}" -warmup "${STARTUP_WARMUP:-5}" \
    -until "$frame_end" -input axonstartup -- "$tmp/axon"
echo "Warm page cache; includes process spawn and PTY delivery. No model request."
echo "Stops at application-rendered input, not terminal display or model readiness."
echo "exit_median includes probe cleanup; base_median is interleaved /usr/bin/true (not subtracted)."
