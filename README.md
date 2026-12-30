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

**Measurements.** Logs show active proxy calls per route at admission and completion. Each outcome includes the HTTP status and elapsed microseconds from handler entry. A relayed error has outcome `backend`. Local rejections, deadlines, client cancellations, transport errors and interrupted copies are recorded separately.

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

The optional top-level YAML setting `request_logging: false` suppresses per-request event logs while retaining occupancy tracking and startup/shutdown messages. Logging defaults to enabled.

**Docker Compose.** From the repository root run `docker compose up --build -d`. Only the gateway publishes a port, bound to loopback. Check both routes below, then run `docker compose down`.

**Native Go.** Alternatively, install Go 1.27.5 or later and run each command in a separate PowerShell terminal.

```powershell
go run ./cmd/accounts
go run ./cmd/reports
go run ./cmd/gateway -config gateway.example.yaml
```

Check both routes once the services are listening.

```powershell
curl.exe -i http://127.0.0.1:8080/accounts
curl.exe -i http://127.0.0.1:8080/reports
```

Expect HTTP 200 from both. Accounts returns `Account retrieved` quickly. Reports returns `Report created` after about five seconds.

**Try graceful shutdown.** Start another report and press Ctrl+C in the gateway terminal while it runs. The gateway stops accepting connections and lets active requests finish. After the longest configured route timeout plus one second (11 seconds in the example), it closes any remaining connections.

**Docker shutdown.** Docker's timer and the gateway's timer run concurrently when Docker sends SIGTERM. Keep the gateway's `stop_grace_period` in `compose.yaml` longer than the longest route timeout in `gateway.compose.yaml` plus one second. The example allows 15 seconds for an 11-second drain. If you increase a route timeout to 30 seconds, use 35 seconds to keep the same four-second margin. Docker can force the process to exit when its timer expires.

**Add a backend.** For a separate app serving `/users` on port 9000, copy this entry under `routes` in the native example and restart the gateway. The app receives the full path. Only `-listen` can override the file. In Compose, edit `gateway.compose.yaml` and use an origin reachable from the gateway container.

```yaml
  - name: users
    path: /users
    upstream: http://127.0.0.1:9000
    timeout: 5s
    limit: 2
```

**Run the tests.** The gateway tests start their own local servers. The second command also enables Go's race detector.

```powershell
go test ./cmd/gateway -count=1 -timeout=60s
go test -race ./cmd/gateway -count=1 -timeout=60s
```

On Windows, if GCC cannot find `ld` but `ld.bfd.exe` is installed, add `-ldflags="-extldflags=-fuse-ld=bfd"` after `-race`.

## Reproduce the benchmarks

Use Windows PowerShell from the repository root with Go and Grafana k6 on PATH. Reference runs used Go 1.27.5 and k6 2.4.0 on Windows amd64. Leave loopback ports 18780–18782 free. The scripts build and start their own services, stop them on exit and print the output directory under `bench-results/`. Run one command at a time on an otherwise idle machine.

### Gateway overhead

```powershell
.\tests\load\ping.ps1 -Smoke
.\tests\load\ping.ps1 -WithoutPool
.\tests\load\ping.ps1
```

The smoke test checks all three paths. Each full run takes about 15 minutes. Compare `summary.csv` at matching VU counts and modes. Both builds reuse TCP connections. The first full run disables response buffer reuse through a temporary Go build overlay. The second uses the shared 32 KiB buffer pool.

Each build tests an empty HTTP 200 response directly and through unlimited and isolated gateways at 1, 10, 50 and 100 virtual users. Each user waits for a response before sending again. Each trial has a 5 s warm-up and 30 s of measurements. Any failed request stops the run. See [measurement details](tests/load/PING.md).

At 100 virtual users with isolated admission, mean latency fell from 6.47 to 4.98 ms and throughput rose from 15,162 to 19,392 requests/s. The [baseline](tests/load/results/unpooled.csv) uses the first two of three rounds to match the [pooled run](tests/load/results/pooled.csv). Direct throughput also varied by 13%, so the measured difference cannot be attributed entirely to pooling.

### Admission under overload

```powershell
.\tests\load\bench.ps1 -MixedOnly -Rounds 1
```

Each policy receives 10 account requests/s and 2 report requests/s for 30 s. Accounts take 20 ms. Reports take 5 s with two workers and two waiting slots. Shared allows three requests across routes. Isolated reserves one slot for accounts and two for reports.

| Policy | Accounts successful within 500 ms | Reports successful | Report 503s (gateway / backend) | Report deadlines |
| --- | ---: | ---: | ---: | ---: |
| Unlimited | 300/300 (100%) | 9/60 | 0 / 46 | 5 |
| Shared | 225/301 (74.8%) | 12/61 | 49 / 0 | 0 |
| Isolated | 294/301 (97.7%) | 12/60 | 48 / 0 | 0 |

In `summary.csv`, divide `within500ms` by all account `attempts`, including rejections. The [reference run](tests/load/results/mixed.csv) had no dropped arrivals. These are single-machine observations from one trial per policy. Expect variation between runs.
