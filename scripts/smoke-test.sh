#!/usr/bin/env bash
set -euo pipefail
tmp=$(mktemp -d)
pid=""
stop_daemon() {
  kill -TERM "$pid"
  wait "$pid"
  pid=""
}
cleanup() {
  if [[ -n "$pid" ]]; then stop_daemon || true; fi
  rm -rf "$tmp"
}
trap cleanup EXIT
export XDG_CONFIG_HOME="$tmp/config"
export SAHRAN_FAKE_LID="$tmp/lid"
export SAHRAN_FAKE_TEMP="$tmp/temp"
mkdir -p "$XDG_CONFIG_HOME/sahran" "$tmp/bin" "$tmp/other/sahran"
printf 'open\n' > "$SAHRAN_FAKE_LID"
printf '50\n' > "$SAHRAN_FAKE_TEMP"
printf '{"mode":"off","check_addr":"127.0.0.1:9","port":17878,"notify":false}\n' > "$XDG_CONFIG_HOME/sahran/config.json"
printf '{"port":17879}\n' > "$tmp/other/sahran/config.json"
go build -o "$tmp/sahran" .

start_daemon() {
  "$tmp/sahran" daemon >> "$tmp/daemon.log" 2>&1 &
  pid=$!
  for _ in {1..30}; do
    if [[ -s "$XDG_CONFIG_HOME/sahran/api-token" ]] &&
      "$tmp/sahran" status -j > "$tmp/status.json" 2>/dev/null; then return; fi
    sleep 0.2
  done
  cat "$tmp/daemon.log" >&2
  return 1
}

status_code() {
  curl -fsS -o /dev/null -w '%{http_code}' "$@" http://127.0.0.1:17878/api/status 2>/dev/null || true
}

start_daemon
test "$(status_code)" = 401
"$tmp/sahran" off
"$tmp/sahran" status -j | python3 -c 'import json,sys; assert json.load(sys.stdin)["mode"] == "off"'
old_token=$("$tmp/sahran" token)
test "$(printf 'X-Sahran-Token: %s\n' "$old_token" | status_code -H @-)" = 200

cat > "$tmp/bin/systemctl" <<'SCRIPT'
#!/bin/sh
printf '%s\n' "$SAHRAN_SMOKE_PID"
SCRIPT
cat > "$tmp/bin/omarchy-launch-webapp" <<'SCRIPT'
#!/bin/sh
printf '%s\n' "$@" > "$SAHRAN_SMOKE_BROWSER_ARGS"
SCRIPT
chmod +x "$tmp/bin/systemctl" "$tmp/bin/omarchy-launch-webapp"
if XDG_CONFIG_HOME="$tmp/other" SAHRAN_SMOKE_PID="$pid" PATH="$tmp/bin:$PATH" \
  "$tmp/sahran" status > "$tmp/wrong-profile.log" 2>&1; then
  echo "unexpected success with the wrong profile" >&2
  exit 1
fi
rg_pattern='configured port 17879.*XDG_CONFIG_HOME'
grep -Eq "$rg_pattern" "$tmp/wrong-profile.log"

SAHRAN_SMOKE_BROWSER_ARGS="$tmp/browser-args" PATH="$tmp/bin:$PATH" "$tmp/sahran" ui
python3 - "$tmp/browser-args" <<'PY'
import pathlib
import sys
import urllib.parse
args = pathlib.Path(sys.argv[1]).read_text().splitlines()
assert len(args) == 1
url = urllib.parse.urlsplit(args[0])
assert url.scheme == "file" and not url.query and not url.fragment
launcher = pathlib.Path(urllib.parse.unquote(url.path))
assert launcher.stat().st_mode & 0o777 == 0o600
assert launcher.parent.stat().st_mode & 0o777 == 0o700
PY
stop_daemon
start_daemon
new_token=$("$tmp/sahran" token)
test "$new_token" != "$old_token"
test "$(printf 'X-Sahran-Token: %s\n' "$old_token" | status_code -H @-)" = 401
test "$(printf 'X-Sahran-Token: %s\n' "$new_token" | status_code -H @-)" = 200
unset old_token new_token
stop_daemon
"$tmp/sahran" resume
printf 'Daemon discovery, private launcher and restart rotation passed.\n'
