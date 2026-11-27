# Validation

Performed on Linux x86_64:
- `go test -race ./...`: passed (HTTP baseline / injected status / dropped response after a write / latency / truncated response / recovery; TCP echo / downstream latency / emergency; scenario recovery probe / persistence; allowlist / loops / API authorization).
- `go vet ./...`: passed.
- `scripts/smoke-test.sh`: passed (real CLI, proxy, sandbox wallet, idempotency, emergency stop).
- Embedded HTML, CSS, JS served successfully by actual engine; authenticated state endpoint returned valid JSON.
- `node --check cmd/chaoslab/web/app.js`: passed.
- Cross compilation for macOS arm64, macOS amd64 and Linux amd64 succeeded; macOS binaries were not executed.
- Browser UI end-to-end test could not start because Chromium returned ERR_BLOCKED_BY_ADMINISTRATOR for the local HTTP address. Interactive UI and native wrapper are not end-to-end verified. No screenshots from the blocked run are included.
- Native SwiftUI wrapper, app signing, notarization, Docker build, and Kubernetes integration were not tested on this host. See README for known limits.

Branding update: `go test ./...`, `go vet ./...`, `node --check cmd/chaoslab/web/app.js`, and `bash -n scripts/build-macos.sh` passed on Linux. The app icon and banner were rendered locally; macOS bundle icon display remains unverified on macOS.
