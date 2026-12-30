# Native gateway overhead

Use Windows PowerShell in the repository root with Go and k6 on PATH. Leave loopback ports 18780 and 18781 free. No Docker or manually started servers are required. Run one command at a time.

```powershell
.\tests\load\ping.ps1 -Preview
.\tests\load\ping.ps1 -Smoke
.\tests\load\ping.ps1 -WithoutPool
.\tests\load\ping.ps1
```

Preview prints the plan without sending requests. Smoke checks each path with one virtual user for three seconds after a one-second warm-up. The last two commands measure the baseline and pooled builds respectively. Keep the machine otherwise idle. For each full run allow 14 minutes plus build and startup time.

Each trial starts fresh binaries. The backend responds to GET /ping with HTTP 200 and an empty body. Direct uses port 18781. Both gateway modes use port 18780 and disable request logs. Unlimited bypasses admission. Isolated uses 500 permits. Every k6 virtual user waits for its response before sending the next request. A non-200 response or client timeout invalidates the trial.

The full run covers 1, 10, 50 and 100 virtual users across three paths and two rounds (24 trials). Each round rotates path order. Each trial uses a separate five-second warm-up process and a 30-second measurement process. The second process starts fresh connections. Its client timeout is two seconds.

Look under `bench-results/ping-<timestamp>/`. Each run saves its plan, YAML files, environment, raw k6 JSON, diagnostics and CSVs.

- `runs.csv` records each trial. P50 is median latency. HTTP duration excludes connection setup.
- `summary.csv` sums requests, divides by total measured seconds for throughput and weights average latency by request count. P50 and p99 are means of trial percentiles. Raw k6 summaries cannot reconstruct pooled percentiles.

To recalculate a completed run, use `.\tests\load\ping-summary.ps1 -Directory <result-directory>`. The older `bench.ps1` runs a separate workload that includes mixed traffic.

See the [README](../../README.md#reproduce-the-benchmarks) for the matched comparison and [results](results/) for the three reference summaries.
