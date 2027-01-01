#!/bin/sh
# Checks the budgets in docs/designs/axon.md and exits 1 when one is exceeded.
set -eu
cd "$(dirname "$0")/.."
repo=$(pwd)

MAX_SIZE_MB=15
MAX_START_MS=10
MAX_MEM_MB=30
MAX_IDLE_CPU_S=0.05
START_RUNS=50
SETTLE_S=5
AFTER_REPLY_S=30
REPLY_TOKEN=budget-reply-done
NOTIFIED_TOKEN=budget-notification-done
SCENARIO_RUNS=${SCENARIO_RUNS:-5}
SCRIPT_RUNS=${SCRIPT_RUNS:-3}
SCRIPT_TOKEN=budget-script-done
SCRIPT_READ_TOKEN=budget-script-read-payload
SCRIPT_LS_TOKEN=budget-script-listed-only.txt
IDLE_S=60

tmp=$(mktemp -d)
pids=
cleanup() {
	status=$?
	trap - EXIT INT TERM HUP
	exec 2>/dev/null
	for p in $pids; do
		kill "$p" 2>/dev/null || true
	done
	if [ -n "${sock:-}" ]; then
		tmux -S "$sock" kill-server 2>/dev/null || true
	fi
	{ wait; } 2>/dev/null || true
	rm -rf "$tmp"
	exit "$status"
}
trap cleanup EXIT INT TERM HUP

bin=$tmp/axon
root=$tmp/home
work=$tmp/work
mkdir -p "$root" "$work" "$tmp/userhome"
work=$(cd "$work" && pwd -P)

echo "Building..."
go build -ldflags="-s -w" -o "$bin" ./cmd/axon
go build -o "$tmp/fakemodel" ./scripts/fakemodel

command -v tmux >/dev/null 2>&1 || { echo "tmux is required to type into the session; install it and retry" >&2; exit 1; }
sock=$tmp/tmux.sock

# start_model OUT ARGS... starts the fake model server with ARGS, writing
# its output to OUT, and sets $model_url and $model_pid.
start_model() {
	model_out=$1
	shift
	"$tmp/fakemodel" "$@" >"$model_out" 2>&1 &
	model_pid=$!
	pids="$pids $model_pid"
	model_url=
	n=0
	while [ -z "$model_url" ] && [ "$n" -lt 100 ]; do
		model_url=$(head -1 "$model_out")
		n=$((n + 1))
		[ -n "$model_url" ] || sleep 0.1
	done
	case $model_url in
	http://127.0.0.1:*) ;;
	*) echo "the fake model server did not start" >&2; exit 1 ;;
	esac
}
start_model "$tmp/fakemodel.out" "$REPLY_TOKEN"

# The key is a literal placeholder and the address is the local fake model
# server, so nothing can reach a real API. HOME is redirected so that no real skills or
# instruction files are read.
printf '{"providers":{"test":{"api":"openai-responses","baseUrl":"%s/v1","apiKey":"placeholder-key","models":[{"id":"m"}]}}}\n' "$model_url" >"$root/models.json"
echo '{"defaultModel":"test/m"}' >"$root/settings.json"

go run ./scripts/gensession -root "$root" -cwd "$work" >/dev/null
export AXON_HOME=$root HOME=$tmp/userhome
unset AXON_EXIT_AT_PROMPT
session_bytes=$(cat "$root"/sessions/*/*.jsonl | wc -c | tr -d ' ')
cd "$work"

os=$(uname -s)
# pty_cmd prints the command line that runs "$@" under a pseudo-terminal
# and records its output in the file $out.
pty_cmd() {
	if [ "$os" = Darwin ]; then
		printf 'script -q -t 0 %s' "$out"
		for a in "$@"; do printf ' %s' "$a"; done
	else
		printf 'script -q -f -c "%s" %s' "$*" "$out"
	fi
}

fail=0
report() { # name value limit unit ok
	if [ "$5" = 1 ]; then verdict=ok; else verdict=EXCEEDED; fail=1; fi
	printf '%-34s %10s %s  (limit %s %s)  %s\n' "$1" "$2" "$4" "$3" "$4" "$verdict"
}
lt() { awk -v a="$1" -v b="$2" 'BEGIN { exit !(a < b) }'; }

size=$(wc -c <"$bin" | tr -d ' ')
size_mb=$(awk -v s="$size" 'BEGIN { printf "%.2f", s / 1048576 }')
ok=0
lt "$size_mb" "$MAX_SIZE_MB" && ok=1
report "binary size" "$size_mb" "$MAX_SIZE_MB" MB $ok

mean_ms() { # command line; prints the mean wall time in ms
	if command -v hyperfine >/dev/null 2>&1; then
		hyperfine -N --warmup 5 --runs "$START_RUNS" --export-json "$tmp/hf.json" "$1" >/dev/null
		v=$(awk '
			/"summary"/ { exit }
			/"time_wall_clock"/ { w = 1; next }
			w && /"value"/ { gsub(/[^0-9.eE+-]/, "", $2); sum += $2; n++; w = 0 }
			END { if (n) printf "%.2f", sum / n * 1000 }' "$tmp/hf.json")
		if [ -z "$v" ]; then
			v=$(sed -n 's/^ *"mean": *\([0-9.eE+-]*\),.*/\1/p' "$tmp/hf.json" | head -1 | awk '{ printf "%.2f", $1 * 1000 }')
		fi
		printf '%s' "$v"
	else
		perl -MTime::HiRes=time -e '
			my ($cmd, $n) = @ARGV; my $t = 0;
			for (1 .. $n) { my $s = time; system("$cmd </dev/null >/dev/null 2>&1"); $t += time - $s }
			printf "%.2f", $t / $n * 1000' "$1" "$START_RUNS"
	fi
}

out=$tmp/start.out
base_ms=$(mean_ms "$(pty_cmd true)")
start_ms=$(export AXON_EXIT_AT_PROMPT=1; mean_ms "$(pty_cmd "$bin")")
ok=0
lt "$start_ms" "$MAX_START_MS" && ok=1
report "time to first prompt (mean of $START_RUNS)" "$start_ms" "$MAX_START_MS" ms $ok
net_ms=$(awk -v a="$start_ms" -v b="$base_ms" 'BEGIN { printf "%.2f", a - b }')
echo "  includes the pty wrapper: 'script true' alone takes $base_ms ms, so the program itself is about $net_ms ms"

ps_kb() { ps -o rss= -p "$1" | tr -d ' '; }
# footprint_kb prints the physical footprint of a pid in KB (macOS only).
footprint_kb() {
	footprint -p "$1" 2>/dev/null | awk '/Footprint:/ {
		for (i = 1; i < NF; i++) if ($i == "Footprint:") break
		v = $(i + 1); u = $(i + 2)
		if (u == "MB") v *= 1024; else if (u == "GB") v *= 1048576; else if (u == "B") v /= 1024
		printf "%d", v; exit }'
}
cpu_s() { # CPU time of a pid in seconds
	ps -o cputime= -p "$1" | tr -d ' ' | awk -F: '{
		t = 0
		for (i = 1; i <= NF; i++) t = t * 60 + $i
		printf "%.2f", t }'
}
memline() { printf '%-40s %s\n' "$1" "$2"; }
mb() { awk -v k="$1" 'BEGIN { printf "%.1f", k / 1024 }'; }

# read_mem sets gate_kb (the budgeted metric) and mem_line (both metrics).
read_mem() {
	kill -0 "$held_pid" 2>/dev/null || { echo "axon exited early" >&2; exit 1; }
	r_kb=$(ps_kb "$held_pid")
	if [ "$os" = Darwin ]; then
		f_kb=$(footprint_kb "$held_pid")
		[ -n "$f_kb" ] || { echo "could not read the footprint of pid $held_pid" >&2; exit 1; }
		gate_kb=$f_kb
		mem_line="footprint $(mb "$f_kb") MB, ps resident $(mb "$r_kb") MB"
	else
		gate_kb=$r_kb
		mem_line="ps resident $(mb "$r_kb") MB"
	fi
}

# start_tmux runs "$@" in a detached 120x40 tmux session and sets
# $held_pid to the pid of the program, which is the pane's only process.
start_tmux() {
	tmux -S "$sock" kill-server 2>/dev/null || true
	tmux -S "$sock" new-session -d -x 120 -y 40 "$@"
	held_pid=$(tmux -S "$sock" list-panes -F '#{pane_pid}' | head -1)
	[ -n "$held_pid" ] || { echo "could not start axon in tmux" >&2; exit 1; }
	pids="$pids $held_pid"
}

start_tmux "$bin"
sleep "$SETTLE_S"
read_mem
memline "memory, fresh start, no session" "$mem_line"
kill "$held_pid" 2>/dev/null || true
sleep 1

start_tmux "$bin" -c
sleep "$SETTLE_S"
read_mem
tmux -S "$sock" capture-pane -p | grep -q "Resumed session" || { echo "axon did not resume the synthetic session" >&2; exit 1; }
memline "memory, ${SETTLE_S}s after resume" "$mem_line"
echo "  session file: $session_bytes bytes, 2,000 entries"

tmux -S "$sock" send-keys -l "reply with one word"
tmux -S "$sock" send-keys Enter
n=0
until cat "$root"/sessions/*/*.jsonl | grep -q "$REPLY_TOKEN"; do
	n=$((n + 1))
	[ "$n" -lt 300 ] || { echo "the reply did not reach the session file within 60 s" >&2; exit 1; }
	kill -0 "$held_pid" 2>/dev/null || { echo "axon exited while waiting for the reply" >&2; exit 1; }
	sleep 0.2
done
read_mem
memline "memory, right after the reply" "$mem_line"

sleep "$AFTER_REPLY_S"
read_mem
memline "memory, ${AFTER_REPLY_S}s after the reply" "$mem_line"
if [ "$os" = Darwin ]; then metric="physical footprint"; else metric="resident size"; fi
mem_mb=$(mb "$gate_kb")
ok=0
lt "$mem_mb" "$MAX_MEM_MB" && ok=1
report "memory (${metric}), ${AFTER_REPLY_S}s after reply" "$mem_mb" "$MAX_MEM_MB" MB $ok

cpu_before=$(cpu_s "$held_pid")
sleep "$IDLE_S"
kill -0 "$held_pid" 2>/dev/null || { echo "axon exited while idle" >&2; exit 1; }
cpu_after=$(cpu_s "$held_pid")
cpu_delta=$(awk -v a="$cpu_after" -v b="$cpu_before" 'BEGIN { printf "%.2f", a - b }')
ok=0
lt "$cpu_delta" "$MAX_IDLE_CPU_S" && ok=1
report "idle CPU time over ${IDLE_S}s" "$cpu_delta" "$MAX_IDLE_CPU_S" s $ok
echo "  cputime before $cpu_before s, after $cpu_after s (ps resolution 0.01 s on macOS, 1 s on Linux)"
kill "$held_pid" 2>/dev/null || true

# Idle memory after a session that ran a foreground and a background
# subagent and compacted once. Each run is a fresh process, so the spread
# between identical runs shows; the largest reading is the one gated.
scenario=$tmp/scenario.json
cat >"$scenario" <<EOF
{"main": [
  {"ToolCalls": [
    {"Name": "Agent", "Args": "{\"subagent_type\": \"worker\", \"prompt\": \"TASK-FG\", \"description\": \"foreground\", \"run_in_background\": false}"},
    {"Name": "Agent", "Args": "{\"subagent_type\": \"worker\", \"prompt\": \"TASK-BG\", \"description\": \"background\"}"}]},
  {"InputTokens": 3000, "ToolCalls": [{"Name": "bash", "Args": "{\"command\": \"printf %8000s x\"}"}]},
  {"InputTokens": 6500, "ToolCalls": [{"Name": "bash", "Args": "{\"command\": \"printf %8000s y\"}"}]},
  {"Text": "$REPLY_TOKEN"},
  {"Text": "$NOTIFIED_TOKEN"}],
 "lanes": [
  {"instructions": "context summarization assistant", "steps": [{"Text": "Summary of the budget scenario."}]},
  {"firstUser": "TASK-FG", "steps": [{"ToolCalls": [{"Name": "read", "Args": "{\"path\": \"notes.txt\"}"}]}, {"Text": "foreground child done"}]},
  {"firstUser": "TASK-BG", "steps": [{"ToolCalls": [{"Name": "bash", "Args": "{\"command\": \"sleep 3\"}"}]}, {"Text": "background child done"}]}]}
EOF
# parent_log prints the session file of root $1 whose header names no parent.
parent_log() {
	for f in "$1"/sessions/*/*.jsonl; do
		[ -f "$f" ] && ! head -1 "$f" | grep -q '"parent"' && echo "$f"
	done
	return 0
}
scenario_kb=0
readings=
i=1
while [ "$i" -le "$SCENARIO_RUNS" ]; do
	sroot=$tmp/scenario$i/home
	swork=$tmp/scenario$i/work
	mkdir -p "$sroot/agents" "$swork"
	printf 'one\ntwo\n' >"$swork/notes.txt"
	printf -- '---\ndescription: Does work\ntools: read, bash, edit\n---\nYou are the worker agent.\n' >"$sroot/agents/worker.md"
	start_model "$tmp/scenario$i.out" -steps "$scenario"
	printf '{"providers":{"test":{"api":"openai-responses","baseUrl":"%s/v1","apiKey":"placeholder-key","models":[{"id":"m","contextWindow":8000}]}}}\n' "$model_url" >"$sroot/models.json"
	echo '{"defaultModel":"test/m","context":{"reserveTokens":2000,"keepRecentTokens":2000}}' >"$sroot/settings.json"
	cd "$swork"
	start_tmux env AXON_HOME="$sroot" "$bin"
	cd "$work"
	sleep 1
	tmux -S "$sock" send-keys -l "run the subagent scenario"
	tmux -S "$sock" send-keys Enter
	n=0
	until plog=$(parent_log "$sroot") && [ -n "$plog" ] && grep -q "$NOTIFIED_TOKEN" "$plog"; do
		n=$((n + 1))
		[ "$n" -lt 300 ] || { echo "the subagent scenario did not finish within 60 s" >&2; exit 1; }
		kill -0 "$held_pid" 2>/dev/null || { echo "axon exited during the subagent scenario" >&2; exit 1; }
		sleep 0.2
	done
	grep -q '"kind":"compaction"' "$plog" || { echo "the subagent scenario did not compact" >&2; exit 1; }
	grep -q 'background child done' "$plog" || { echo "the background child's notification is missing" >&2; exit 1; }
	[ "$(ls "$sroot"/sessions/*/*.jsonl | wc -l | tr -d ' ')" = 3 ] || { echo "the subagent scenario did not run two children" >&2; exit 1; }
	sleep "$AFTER_REPLY_S"
	read_mem
	memline "memory after subagents and compaction, run $i" "$mem_line"
	readings="$readings $(mb "$gate_kb")"
	[ "$gate_kb" -gt "$scenario_kb" ] && scenario_kb=$gate_kb
	kill "$held_pid" "$model_pid" 2>/dev/null || true
	sleep 1
	i=$((i + 1))
done
mem_mb=$(mb "$scenario_kb")
spread=$(echo "$readings" | awk '{ lo = $1; hi = $1; for (i = 2; i <= NF; i++) { if ($i < lo) lo = $i; if ($i > hi) hi = $i } printf "%.1f", hi - lo }')
ok=0
lt "$mem_mb" "$MAX_MEM_MB" && ok=1
report "memory (${metric}), after subagents and compaction" "$mem_mb" "$MAX_MEM_MB" MB $ok
echo "  largest of $SCENARIO_RUNS runs, each ${AFTER_REPLY_S}s after the notification turn (MB:$readings; spread $spread MB)"

# Idle memory after one codemode script with two nested calls: what a
# session keeps afterwards.
script_steps=$tmp/script-steps.json
cat >"$script_steps" <<EOF
[{"ToolCalls": [{"Name": "codemode", "Args": "{\"code\": \"a = tools.read({'path': 'notes.txt'}); b = tools.ls({'path': '.'}); text(a); text(b)\"}"}]},
 {"Text": "$SCRIPT_TOKEN"}]
EOF
script_kb=0
readings=
i=1
while [ "$i" -le "$SCRIPT_RUNS" ]; do
	sroot=$tmp/script$i/home
	swork=$tmp/script$i/work
	mkdir -p "$sroot" "$swork"
	printf '%s\n' "$SCRIPT_READ_TOKEN" >"$swork/notes.txt"
	: >"$swork/$SCRIPT_LS_TOKEN"
	start_model "$tmp/script$i.out" -steps "$script_steps"
	printf '{"providers":{"test":{"api":"openai-responses","baseUrl":"%s/v1","apiKey":"placeholder-key","models":[{"id":"m"}]}}}\n' "$model_url" >"$sroot/models.json"
	# Without an MCP server that exposes tools to scripts, only this setting offers codemode.
	echo '{"defaultModel":"test/m","codemode":true}' >"$sroot/settings.json"
	cd "$swork"
	start_tmux env AXON_HOME="$sroot" "$bin"
	cd "$work"
	sleep 1
	tmux -S "$sock" send-keys -l "run the script scenario"
	tmux -S "$sock" send-keys Enter
	n=0
	until cat "$sroot"/sessions/*/*.jsonl 2>/dev/null | grep -q "$SCRIPT_TOKEN"; do
		n=$((n + 1))
		[ "$n" -lt 300 ] || { echo "the script scenario did not finish within 60 s" >&2; exit 1; }
		kill -0 "$held_pid" 2>/dev/null || { echo "axon exited during the script scenario" >&2; exit 1; }
		sleep 0.2
	done
	# The tokens are absent from the script source, so only the nested read and ls
	# results can put them into the script output.
	result=$(grep -h '"toolName":"codemode"' "$sroot"/sessions/*/*.jsonl || true)
	[ "$(printf '%s\n' "$result" | grep -c .)" = 1 ] || { echo "the script scenario did not record one codemode result: $result" >&2; exit 1; }
	case $result in
	*'"isError":true'*) echo "the budget script did not run: $result" >&2; exit 1 ;;
	*'"text":"Script completed\n'*"$SCRIPT_READ_TOKEN"*"$SCRIPT_LS_TOKEN"*) ;;
	*) echo "the budget script did not output the data of its read and ls calls: $result" >&2; exit 1 ;;
	esac
	sleep "$AFTER_REPLY_S"
	read_mem
	memline "memory after a script, run $i" "$mem_line"
	readings="$readings $(mb "$gate_kb")"
	[ "$gate_kb" -gt "$script_kb" ] && script_kb=$gate_kb
	kill "$held_pid" "$model_pid" 2>/dev/null || true
	sleep 1
	i=$((i + 1))
done
mem_mb=$(mb "$script_kb")
spread=$(echo "$readings" | awk '{ lo = $1; hi = $1; for (i = 2; i <= NF; i++) { if ($i < lo) lo = $i; if ($i > hi) hi = $i } printf "%.1f", hi - lo }')
ok=0
lt "$mem_mb" "$MAX_MEM_MB" && ok=1
report "memory (${metric}), after a script" "$mem_mb" "$MAX_MEM_MB" MB $ok
echo "  largest of $SCRIPT_RUNS runs, each ${AFTER_REPLY_S}s after the reply (MB:$readings; spread $spread MB)"

if [ "$fail" = 1 ]; then
	echo "A budget is exceeded." >&2
	exit 1
fi
echo "All budgets met."
