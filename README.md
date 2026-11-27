<div align="center">
  <img src="assets/banner.png" alt="ChaosLab — Resilience Studio" width="100%" />
  <br /><br />
  <strong>Break deliberately. Recover confidently.</strong>
  <p>A local-first HTTP and TCP fault-injection workbench for developers building resilient distributed systems.</p>
  <img src="https://img.shields.io/badge/version-1.0.0-f3ae55?style=flat-square" alt="Version 1.0.0" />
  <img src="https://img.shields.io/badge/Go-1.23%2B-00ADD8?style=flat-square&logo=go&logoColor=white" alt="Go 1.23+" />
  <img src="https://img.shields.io/badge/platform-macOS%20%7C%20Linux-334155?style=flat-square" alt="macOS and Linux" />
  <img src="https://img.shields.io/badge/mode-local--first-21876a?style=flat-square" alt="Local first" />
  <p><a href="#quick-start">Quick start</a> · <a href="#capabilities">Capabilities</a> · <a href="#architecture">Architecture</a> · <a href="docs/technical-guide.md">Technical guide</a> · <a href="VALIDATION.md">Validation</a></p>
</div>

---

## Why ChaosLab?

A healthy response is only half the story. What happens when a payment succeeds but its response disappears? When Redis becomes unreachable? When a dependency takes longer than the client's timeout?

ChaosLab lets you introduce controlled failures into local or explicitly authorized test environments, then inspect how the application recovers. It is designed for backend engineers, microservice developers and reliability testing. No system proxy changes or CA installation are required for the current HTTP reverse-proxy and TCP modes.

## Capabilities

| Area | What you can do |
| :--- | :--- |
| HTTP fault injection | Inject 429/500/503 or other error statuses, latency, jitter, malformed JSON, partial or dropped responses; filter by method and path prefix. |
| TCP fault injection | Simulate latency, bandwidth limits, temporary stalls, connection resets and outages for Redis, databases and message brokers. |
| Experiments | Save multi-phase scenarios with bounded durations and configurable failure probabilities. |
| Observability | Inspect request/connection counters, injected faults, activity logs and recovery results. |
| Assertions | Check HTTP status and metric deltas after recovery; business invariants require separate application checks. |
| Automation | Manage services and experiments through the CLI and authenticated local REST API. |
| Safety | Loopback listeners, explicit target allowlisting, bounded experiments and emergency stop. |

## Quick start

Requirements: **Go 1.23+**, macOS or Linux. Clone this repository and run from its root:

```bash
mkdir -p bin
go build -o bin/chaoslab ./cmd/chaoslab
./bin/chaoslab serve --data ./workspace
```

Open **http://127.0.0.1:18777** (or the address printed in Terminal). The dashboard is embedded in the Go executable. No Node.js or third-party Go dependencies are required to build it.

### Native macOS application

Install Go and Xcode Command Line Tools, then run:

```bash
bash scripts/build-macos.sh
```

The script builds `dist/ChaosLab.app`, includes the custom app icon, ad-hoc signs the bundle and opens it. The native wrapper and signing workflow still require verification on macOS; the app is not notarized.

## Your first experiment

Start the included sandbox payment service:

```bash
python3 examples/demo-server.py
```

In a separate terminal, with the engine running as above:

```bash
./bin/chaoslab --data ./workspace import examples/workspace.json
./bin/chaoslab --data ./workspace start payment
./bin/chaoslab --data ./workspace run payment-recovery
./bin/chaoslab --data ./workspace wait 90
```

While the experiment runs, send `GET http://127.0.0.1:19080/health` repeatedly. Compare the baseline, injected outage and recovery response. The recovery assertion does not establish application-level correctness.

For ambiguous payment outcomes, see the [lost-response and idempotency walkthrough](docs/technical-guide.md#sandbox-demo). The included example uses an in-memory sandbox, not a production wallet.

## Architecture

```mermaid
flowchart LR
    UI[Embedded dashboard / macOS shell] --> API[Local control API]
    CLI[CLI / CI] --> API
    API --> E[Experiment orchestrator]
    E --> H[HTTP reverse proxy]
    E --> T[TCP proxy]
    E --> S[JSON workspace]
    C[Application under test] --> H --> U[HTTP service]
    C --> T --> D[Redis / database / broker]
```

The engine is written in Go, with an embedded HTML/CSS/JavaScript UI and an optional SwiftUI/WKWebView shell. It uses a custom lightweight proxy engine, not bundled Toxiproxy or mitmproxy.

## Laravel integration

Create a TCP proxy for `127.0.0.1:6379` listening on port `16379`, then point the test application's Redis configuration at it:

```dotenv
REDIS_HOST=127.0.0.1
REDIS_PORT=16379
```

Clear Laravel's configuration cache and restart any affected long-running workers. Restore the original settings when the experiment is finished. TCP faults are selected when connections are established; reconnect pooled clients when changing phases.

## Project structure

```text
assets/             Brand artwork and macOS icon
cmd/chaoslab/       CLI, HTTP control server and embedded dashboard
internal/lab/       Fault engines, models, scenarios and tests
macos/              SwiftUI / WebKit desktop wrapper
examples/           Sandbox payment server and sample scenarios
scripts/            Build and smoke-test scripts
docs/               Technical documentation
```

## Validation and limitations

```bash
go test -race ./...
go vet ./...
bash scripts/smoke-test.sh
```

See [VALIDATION.md](VALIDATION.md) for actual verification scope. The Go engine has been tested on Linux; macOS binaries were cross-compiled. Native UI interaction, macOS signing and Docker packaging are not fully verified. There is no transparent HTTPS interception, WebSocket upgrade support, Kubernetes operator, application SDK or durable experiment history in this release. HTTP reverse proxies support verified HTTPS upstreams with a local HTTP frontend.

## Roadmap

- Native desktop end-to-end validation and signed distribution.
- Durable experiment history and richer workload assertions.
- Optional Laravel instrumentation and distributed tracing.
- Explicit opt-in HTTPS interception and external engine adapters.
- Container orchestration and Kubernetes integration.

## Safe operation

> Use ChaosLab only against local or explicitly authorized test systems. Never expose the control API to external networks. Emergency stop closes proxies and active connections; restore application endpoints or restart proxies before resuming normal operation.

For detailed fault semantics, configuration, CLI commands, recovery limitations and safety controls, see the [technical guide](docs/technical-guide.md).

---

<div align="center">
  <img src="assets/icon.png" width="64" alt="ChaosLab icon" />
  <p><strong>ChaosLab · Resilience Studio</strong><br />Designed for the failures you should discover before production.</p>
</div>
