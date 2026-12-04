#!/usr/bin/env bash
set -euo pipefail
tmp=$(mktemp -d)
pid=""
cleanup() {
  if [[ -n "$pid" ]]; then kill -TERM "$pid" 2>/dev/null || true; wait "$pid" || true; fi
  rm -rf "$tmp"
}
trap cleanup EXIT
export XDG_CONFIG_HOME="$tmp/config"
export SAHRAN_FAKE_LID="$tmp/lid"
export SAHRAN_FAKE_TEMP="$tmp/temp"
mkdir -p "$XDG_CONFIG_HOME/sahran"
printf 'open\n' > "$SAHRAN_FAKE_LID"
printf '50\n' > "$SAHRAN_FAKE_TEMP"
printf '{"mode":"off","check_addr":"127.0.0.1:9","port":17878,"notify":false}\n' > "$XDG_CONFIG_HOME/sahran/config.json"
go build -o "$tmp/sahran" .
"$tmp/sahran" daemon > "$tmp/daemon.log" 2>&1 &
pid=$!
for attempt in {1..30}; do
  if "$tmp/sahran" status -j > "$tmp/status.json" 2>/dev/null; then break; fi
  sleep 0.2
done
"$tmp/sahran" status -j
test "$(curl -sS -o /dev/null -w '%{http_code}' http://127.0.0.1:17878/api/status)" = 401
"$tmp/sahran" off
"$tmp/sahran" status -j | python3 -c 'import json,sys; assert json.load(sys.stdin)["mode"] == "off"'
kill -TERM "$pid"
wait "$pid"
pid=""
"$tmp/sahran" resume
