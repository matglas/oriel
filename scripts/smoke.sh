#!/usr/bin/env bash
# Smoke test for oriel: start a throwaway server on a high loopback port with
# a temporary state dir, register one Beads project, and check the main pages
# return HTTP 200.
#
# Usage: scripts/smoke.sh [project-path]
# Default project: ~/Projects/example
set -euo pipefail

cd "$(dirname "$0")/.."

PROJECT="${1:-$HOME/Projects/example}"
BIN="./bin/oriel"

if [ ! -x "$BIN" ]; then
  echo "smoke: building $BIN"
  mkdir -p bin
  CGO_ENABLED=0 go build -trimpath -o "$BIN" ./cmd/oriel
fi

if [ ! -d "$PROJECT/.beads" ] && [ ! -f "$PROJECT/.beads" ]; then
  echo "smoke: warning: $PROJECT does not look like a Beads project (no .beads)" >&2
fi

TMP="$(mktemp -d "${TMPDIR:-/tmp}/oriel-smoke.XXXXXX")"
PORT="$(python3 - <<'EOF' 2>/dev/null || echo 44139
import socket
s = socket.socket()
s.bind(("127.0.0.1", 0))
print(s.getsockname()[1])
s.close()
EOF
)"
STATE_DIR="$TMP/state"
mkdir -p "$STATE_DIR"
LOG="$TMP/oriel.log"
PID=""

cleanup() {
  if [ -n "$PID" ] && kill -0 "$PID" 2>/dev/null; then
    kill "$PID" 2>/dev/null || true
    wait "$PID" 2>/dev/null || true
  fi
  rm -rf "$TMP"
}
trap cleanup EXIT INT TERM

export ORIEL_STATE_DIR="$STATE_DIR"
export ORIEL_HOST=127.0.0.1
export PORT="$PORT"
BASE="http://127.0.0.1:$PORT"

echo "smoke: state dir $STATE_DIR, port $PORT"
"$BIN" add "$PROJECT" >"$TMP/add.log" 2>&1 || {
  echo "smoke: oriel add failed" >&2
  cat "$TMP/add.log" >&2
  exit 1
}

REG="$STATE_DIR/registry.json"
ID="$(python3 - "$REG" <<'EOF' 2>/dev/null || true
import json, sys
with open(sys.argv[1]) as f:
    data = json.load(f)
projects = data.get("projects", data if isinstance(data, list) else [])
print(projects[0]["id"] if projects else "")
EOF
)"
if [ -z "$ID" ]; then
  ID="$(grep -o '"id"[[:space:]]*:[[:space:]]*"[^"]*"' "$REG" | head -n 1 | sed 's/.*"\([^"]*\)"$/\1/')"
fi
if [ -z "$ID" ]; then
  echo "smoke: could not determine project id from $REG" >&2
  cat "$REG" >&2
  exit 1
fi
echo "smoke: project id $ID"

"$BIN" serve --host 127.0.0.1 --port "$PORT" >"$LOG" 2>&1 &
PID=$!

ready=0
for _ in $(seq 1 100); do
  if ! kill -0 "$PID" 2>/dev/null; then
    echo "smoke: server exited early" >&2
    cat "$LOG" >&2
    exit 1
  fi
  if curl -fsS -o /dev/null "$BASE/healthz" 2>/dev/null; then
    ready=1
    break
  fi
  sleep 0.1
done
if [ "$ready" -ne 1 ]; then
  echo "smoke: server did not become ready on $BASE" >&2
  cat "$LOG" >&2
  exit 1
fi
echo "smoke: GET /healthz -> $(curl -fsS "$BASE/healthz")"

fail=0
check() {
  local path="$1"
  local code
  code="$(curl -sS -o "$TMP/body" -w '%{http_code}' "$BASE$path" || echo 000)"
  if [ "$code" = "200" ]; then
    echo "smoke: GET $path -> 200"
  else
    echo "smoke: GET $path -> $code (expected 200)" >&2
    head -c 300 "$TMP/body" >&2 || true
    echo >&2
    fail=1
  fi
}

check "/"
check "/p/$ID"
check "/p/$ID/issues"
check "/p/$ID/graph"
check "/p/$ID/board"

if [ "$fail" -ne 0 ]; then
  echo "smoke: FAILED; server log:" >&2
  cat "$LOG" >&2
  exit 1
fi
echo "smoke: ok"
