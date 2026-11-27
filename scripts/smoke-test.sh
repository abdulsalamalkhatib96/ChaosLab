#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
DIR=$(mktemp -d); ENGINE="${ENGINE:-$DIR/chaoslab}"
if [[ ! -x "$ENGINE" ]]; then go build -o "$ENGINE" ./cmd/chaoslab; fi
PIDS=(); trap 'for p in "${PIDS[@]}"; do kill "$p" 2>/dev/null || true; done; wait 2>/dev/null || true; rm -rf "$DIR"' EXIT
python3 examples/demo-server.py > "$DIR/demo.log" 2>&1 & PIDS+=($!)
"$ENGINE" serve --port 0 --data "$DIR/workspace" > "$DIR/engine.log" 2>&1 & PIDS+=($!)
for i in $(seq 1 100); do [[ -s "$DIR/workspace/session.json" ]] && curl -fsS http://127.0.0.1:18080/health >/dev/null 2>&1 && break; sleep .1; done
cli(){ "$ENGINE" --data "$DIR/workspace" "$@"; }
cli import examples/workspace.json >/dev/null; cli start payment >/dev/null
[[ $(curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:19080/health) == 200 ]]
cli manual examples/lost-response.json >/dev/null
if curl -fsS --max-time 3 -X POST http://127.0.0.1:19080/deposit -H 'Content-Type: application/json' -H 'Idempotency-Key: smoke' -d '{"amount":100}' >/dev/null 2>&1; then echo 'Expected lost response' >&2; exit 1; fi
cli clear >/dev/null
curl -fsS -X POST http://127.0.0.1:19080/deposit -H 'Content-Type: application/json' -H 'Idempotency-Key: smoke' -d '{"amount":100}' >/dev/null
curl -fsS http://127.0.0.1:18080/ledger | python3 -c 'import json,sys; assert json.load(sys.stdin)=={"entries":1,"balance":100}'
cli emergency >/dev/null
if curl -fsS --max-time 1 http://127.0.0.1:19080/health >/dev/null 2>&1; then echo 'Expected stopped proxy' >&2; exit 1; fi
echo 'PASS: CLI import/start, baseline HTTP, lost response, idempotent retry, ledger and emergency stop'
