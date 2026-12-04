#!/usr/bin/env bash
# demo.sh — the spike's restart case, end to end, with the scripted model:
# start the Jam stub, hold a conversation, kill the agent mid-turn, throw its
# working directory away, start a fresh agent on the same session and check
# it still knows what it was told. Then interrupt a turn and end with
# turn_end. Run from experiments/jam-agent after `npm ci`.
set -euo pipefail
cd "$(dirname "$0")"
here=$PWD
state=$(mktemp -d)   # stands in for Jam's store: outside the agent's dir
port=$((20000 + RANDOM % 20000))
export JAM_STUB_PORT=$port JAM_STATE_URL=http://127.0.0.1:$port JAM_INTERCOM_URL=http://127.0.0.1:$port
export JAM_IDENTITY_TOKEN=stub-token JAM_STUB_TOKEN=stub-token JAM_AGENT_SOCKET=$state/agent.sock
export JAM_AGENT_SESSION=demo JAM_AGENT_MODEL=scripted JAM_AGENT_POLICY='{"deny":["Bash(rm:*)"]}'

JAM_STUB_DIR=$state JAM_STUB_SOCKET=$state/agent.sock node --import tsx stub/jam-stub.ts 2>"$state/stub.log" &
stub=$!
trap 'kill $stub 2>/dev/null; rm -rf "$state"' EXIT
sleep 2

say() { printf '{"type":"user","message":{"role":"user","content":"%s"}}\n' "$1"; }
interrupt() { printf '{"type":"control_request","request_id":"%s","request":{"subtype":"interrupt"}}\n' "$1"; }

# Each run gets a fresh copy of the agent in a throwaway directory, so
# nothing it wrote locally survives into the next run.
run() {
  local dir; dir=$(mktemp -d)
  cp -r "$here"/{src,package.json,tsconfig.json} "$dir"; ln -s "$here/node_modules" "$dir/node_modules"
  (cd "$dir" && HOME=$dir node --import tsx src/agent.ts); rm -rf "$dir"
}

echo "== run 1: hold a conversation, then kill -9 mid-turn"
mkfifo "$state/in"
run <"$state/in" >"$state/run1.out" 2>&1 &
run1=$!
exec 3>"$state/in"
sleep 3
say "remember the codeword is heron" >&3; sleep 1
say "run rm -rf /tmp/nothing" >&3; sleep 1
say "slow" >&3; sleep 2
pkill -9 -f "src/agent.ts" || true
exec 3>&-; wait "$run1" 2>/dev/null || true
cut -c1-160 "$state/run1.out"

echo "== run 2: a fresh process and directory, same session"
{ sleep 3; say "recall"; sleep 1; say "slow"; sleep 1.5; interrupt int-1; sleep 1
  say "send user:you back with my context"; sleep 1; say "end demo finished"; sleep 1.5; } | run 2>&1 | cut -c1-160
echo "== stub log (Jam side)"
grep -v stored "$state/stub.log"
echo "snapshot writes: $(grep -c stored "$state/stub.log")"
