# Go HTTP Gateway

## Overview

A Go reverse proxy that routes HTTP requests to backend services and limits concurrent requests per gateway process. The example services demonstrate how isolating slow reports can keep capacity available for fast account requests.

## Technical details

At startup, the gateway validates the configuration and registers one `httputil.ReverseProxy` per route with Go's `http.ServeMux`. The longest matching path segment prefix wins. For example, `/reports` matches `/reports/42` but excludes `/reports-old`.

| Policy | Concurrency limit |
| --- | --- |
| `isolated` | Each route has its own `limit`. |
| `shared` | All routes compete for one `shared_limit`. |
| `unlimited` | The gateway forwards requests without a concurrency cap. |

**Admission.** Shared and isolated policies use buffered channels. When capacity runs out, the gateway immediately returns HTTP 503 with `X-Rejected-By: gateway`. The forwarding timeout starts after admission. The gateway holds the permit through response copying and releases it on success, failure or cancellation.

**Resizing.** The same `Limiter` interface supports a mutex-based implementation tested independently of the YAML policies. Lowering its limit lets active requests finish and blocks new admissions until the active count falls below the new limit.

**Forwarding.** The gateway preserves the full path and query, sets `Host` to the upstream host and strips incoming `Forwarded`, `X-Forwarded-For`, `X-Forwarded-Host` and `X-Forwarded-Proto` headers. Client cancellation propagates upstream. A backend that ignores cancellation can continue working.

## Repository structure

| Path | Purpose |
| --- | --- |
| `cmd/gateway/` | Configuration, routing, admission, forwarding and tests |
| [limiter.go](cmd/gateway/limiter.go) | Channel-based and resizable limiters |
| `cmd/accounts/` | Fast example backend on port 8081 |
| `cmd/reports/` | Slow example backend with bounded workers on port 8082 |
| [gateway.example.yaml](gateway.example.yaml) | Two routes with isolated limits |
| [tests/load/mixed.js](tests/load/mixed.js) | k6 workload for both routes |

## Setup

Install Go 1.27.5 or later. From the repository root, run each command in a separate PowerShell terminal.

```powershell
go run ./cmd/accounts
go run ./cmd/reports
go run ./cmd/gateway -config gateway.example.yaml
```

In a fourth terminal, check both routes.

```powershell
curl.exe -i http://127.0.0.1:8080/accounts
curl.exe -i http://127.0.0.1:8080/reports
```

Expect HTTP 200 from both. Accounts returns `Account retrieved` quickly. Reports returns `Report created` after about five seconds.

**Try graceful shutdown.** Start another report and press Ctrl+C in the gateway terminal while it runs. The gateway stops accepting connections and lets active requests finish. After the longest configured route timeout plus one second (11 seconds in the example), it closes any remaining connections.

**Add a backend.** Copy a route in the YAML file, give it a unique name and path, set its upstream origin, and restart the gateway. Only `-listen` can override the file.

**Run the tests.** The gateway tests start their own local servers. The second command also enables Go's race detector.

```powershell
go test ./cmd/gateway -count=1 -timeout=60s
go test -race ./cmd/gateway -count=1 -timeout=60s
```

On Windows, if GCC cannot find `ld` but `ld.bfd.exe` is installed, add `-ldflags="-extldflags=-fuse-ld=bfd"` after `-race`.
