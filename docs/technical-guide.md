# ChaosLab — Technical Guide

[Back to the project overview](../README.md)

Local-first HTTP/TCP fault-injection workbench. A self-contained Go engine, embedded responsive dashboard, and optional SwiftUI/WKWebView shell for macOS. No administrator rights, system proxy changes, or CA installation required. No third-party Go packages.

## Quick start (macOS)

Build from the source checkout using Go 1.23+:

```sh
mkdir -p bin
go build -o bin/chaoslab ./cmd/chaoslab
./bin/chaoslab serve
```

Open the URL printed in Terminal (default http://127.0.0.1:18777). Ctrl+C stops proxies. For a native window, install Go 1.23+ and Xcode Command Line Tools, then run `bash scripts/build-macos.sh`. This builds and ad-hoc signs `dist/ChaosLab.app` locally; the native wrapper still needs verification on a Mac. No developer certificate or notarization is included. The native wrapper supports local-only targets; for explicitly approved staging hosts, use the CLI/browser engine with `--allow-target staging.example.com`.

## Build and test from source

```sh
go test -race ./...
go vet ./...
go build -o chaoslab ./cmd/chaoslab
./chaoslab serve --data ./workspace
```

## Sandbox demo

1. Run `python3 examples/demo-server.py` in another terminal.
2. In Workspace, load starter configuration; start Payment API under Services. Alternatively `chaoslab import examples/workspace.json` then `chaoslab start payment` (use same `--data` option as engine).
3. Client endpoint: `http://127.0.0.1:19080`. Upstream: `http://127.0.0.1:18080`.
4. Run scenario Payment recovery and continuously send GET `/health` to proxy while it runs; baseline 200, outage 503, recovery 200. The assertion probes recovery only.
5. Test ambiguous write results in sandbox:

```sh
chaoslab manual examples/lost-response.json
curl --max-time 3 -X POST http://127.0.0.1:19080/deposit \
  -H 'Content-Type: application/json' -H 'Idempotency-Key: demo-1' \
  -d '{"amount":100}'
chaoslab clear
curl -X POST http://127.0.0.1:19080/deposit \
  -H 'Content-Type: application/json' -H 'Idempotency-Key: demo-1' \
  -d '{"amount":100}'
curl http://127.0.0.1:18080/ledger
```

Expected ledger for a fresh demo server: one entry, balance 100. The demo is deliberately in-memory, not a production wallet.

## Fault semantics

- HTTP: request/response phase matching by method and path prefix, independent probability per rule and phase. Reverse proxy supports verified HTTPS upstream; local endpoint is HTTP. No transparent HTTPS MITM, CONNECT tunneling, WebSocket upgrades, HTTP/3 or HTTP/2 frontend. Upstream requests use normal Go HTTP transport behavior.
- HTTP latency, jitter, injected status (400–599), offline (503), timeout (hold up to 60s), reset, invalid JSON (200 malformed body), dropped response, truncation and downstream bandwidth. Drop-after waits for upstream response headers and drains up to 8 MiB; it does not independently prove transaction commit.
- TCP: local listener to a TCP target, opaque bytes, upstream/downstream/both direction, latency per read chunk, bandwidth pacing, reset, offline, temporary stall. Probability sampled at connection establishment; new phases affect **new connections**. Existing connections stop nonterminal delays/stalls when the phase changes but do not gain new faults. Reconnect pooled clients between phases. TCP sessions have a 15-minute hard deadline and a 256-connection limit per proxy. `faults` counts applications (both directions can count twice); HTTP metrics count requests, TCP metrics count connections. This is application-proxy fault injection, not packet-level network emulation.
- Manual rules and scenarios are mutually exclusive; starting manual rules replaces an active experiment. Rules expire after at most one hour. Clearing rules doesn't cancel in-flight HTTP injections; Emergency stop closes all proxies, including active connections. A client pointed at a stopped proxy cannot reach its upstream until proxy restart or client reconfiguration.
- Scenario phases replace all active rules. Assertions run after recovery: minimum fault applications, maximum upstream errors, minimum completions, HTTP GET status. Metrics are deltas during run, not business invariants. Send workload separately. Run results and logs are in memory (last run / 500 events); export before shutdown. Configuration persists atomically in JSON, not SQLite. No capture of request payloads or authentication headers.
- Workspace edits require all proxies stopped; no auto-start or automatic system network reconfiguration. Localhost targets only by default. Explicitly approved upstream hostnames/IPs via `--allow-target` can include staging; operator is responsible for authorization. Listeners and control API are loopback-only; control uses bearer token, Host/Origin checks, restrictive CSP and private session file. Single engine per workspace. Only use sandbox/test systems; never run against production without separate operational controls.

## CLI / CI

```sh
chaoslab --help
chaoslab --data ./workspace import examples/workspace.json
chaoslab --data ./workspace start payment
chaoslab --data ./workspace run payment-recovery
chaoslab --data ./workspace wait 90  # nonzero if assertions fail or wait times out
chaoslab --data ./workspace emergency
```

Control REST API: GET `/api/state`, GET/PUT `/api/config`, POST `/api/start`, `/api/stop`, `/api/manual`, `/api/run`, `/api/clear`, `/api/emergency`. JSON bearer token and URL in `session.json` within workspace. Never expose control port externally. `Dockerfile` provided as a packaging example: engine binds inside container loopback, so use it with an explicitly shared network namespace or run clients inside that namespace. Container build and Kubernetes integrations are not verified; no Kubernetes operator is provided.

## Laravel examples

For TCP Redis, add target `127.0.0.1:6379`, listen `16379`, then configure `REDIS_HOST=127.0.0.1`, `REDIS_PORT=16379`. For an HTTP service, configure its base URL to `http://127.0.0.1:19080`. Run `php artisan config:clear`, restart affected queue workers/Octane processes, and reconnect pooled clients when required. Revert the settings when finished. No Laravel SDK required for network simulation; application-specific assertions and distributed tracing are future integrations.

## Implementation tradeoffs

The first implementation uses a custom small Go HTTP/TCP reverse proxy rather than bundling Toxiproxy and mitmproxy: portable, no privileged helper, reproducible local build, and a unified rule model. It is not feature-equivalent to either project. A production-grade future edition should add native TLS interception (with explicit opt-in), Toxiproxy/mitmproxy adapters, durable run history, app-specific SDKs, distributed tracing and orchestration, stronger workload/assertion support, and Kubernetes integration. No production-readiness claim.
