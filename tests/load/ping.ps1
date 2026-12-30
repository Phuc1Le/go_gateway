# Run from Windows PowerShell. -Preview prints the matrix without starting services.
param([switch]$Preview, [switch]$Smoke, [switch]$WithoutPool)
$ErrorActionPreference = 'Stop'
$modes = 'direct','unlimited','isolated'
$levels = 1,10,50,100
$rounds = 2
$duration = 30
$warmup = 5
if ($Smoke) { $levels = @(1); $rounds = 1; $duration = 3; $warmup = 1 }
$plan = foreach ($round in 1..$rounds) {
    foreach ($vus in $levels) {
        # Rotate path order between rounds.
        foreach ($offset in 0..2) {
            $mode = $modes[($round-1+$offset)%3]
            [pscustomobject]@{round=$round; vus=$vus; mode=$mode; warmup=$warmup; seconds=$duration}
        }
    }
}
if ($Preview) { $plan; return }

function Stop-OwnedProcess($process) {
    if ($process -and !$process.HasExited) { $process.Kill(); $process.WaitForExit() }
}

function Start-ServiceProcess($file, $options, $port) {
    $p = Start-Process "$out/$file.exe" -WindowStyle Hidden -PassThru -ArgumentList $options -RedirectStandardError "$out/$id-$file.log"
    try {
        for ($i=0; $i -lt 40; $i++) {
            Start-Sleep -Milliseconds 150
            if ($p.HasExited) { throw "Startup failed. Check $id-$file.log and port $port" }
            try { $response = Invoke-WebRequest "http://127.0.0.1:$port/ping" -UseBasicParsing -TimeoutSec 2 }
            catch { continue }
            if ($response.StatusCode -eq 200 -and !$p.HasExited) { return $p }
        }
        throw "$file did not become ready"
    } catch { Stop-OwnedProcess $p; throw }
}

function Invoke-PingRun($case) {
    $mode = $case.mode
    $id = "$($case.round)-$($case.vus)-$mode"
    $backend = $gateway = $client = $null
    try {
        $backend = Start-ServiceProcess 'benchmark-backend' '-listen 127.0.0.1:18781' 18781
        $port = 18781
        if ($mode -ne 'direct') {
            $port = 18780
            $gateway = Start-ServiceProcess 'gateway' "-config `"$out/$mode.yaml`"" $port
        }
        $common = "run --quiet --no-usage-report -e BASE_URL=http://127.0.0.1:$port -e PING_VUS=$($case.vus)"
        # Warm the servers in a separate process so warm-up samples never enter the JSON.
        $client = Start-Process k6 -ArgumentList "$common -e PING_DURATION=${warmup}s tests/load/overhead.js" -WindowStyle Hidden -PassThru -RedirectStandardError "$out/$id-warmup.log"
        $null = $client.Handle; $client.WaitForExit()
        if ($client.ExitCode -ne 0) {throw "Warm-up failed: $id"}
        $json = "$out/$id.json"
        $client = Start-Process k6 -ArgumentList "$common -e PING_DURATION=${duration}s --summary-export `"$json`" tests/load/overhead.js" -WindowStyle Hidden -PassThru -RedirectStandardError "$out/$id-k6.log"
        $null = $client.Handle; $client.WaitForExit()
        if ($client.ExitCode -ne 0) {throw "k6 failed: $id. See $id-k6.log"}
        $backend.Refresh()
        if ($backend.HasExited) {throw 'Backend exited early'}
        if ($gateway) {
            $gateway.Refresh()
            if ($gateway.HasExited) {throw 'Gateway exited early'}
            if (Select-String -Quiet -Path "$out/$id-gateway.log" -Pattern 'outcome=|event=admitted') {throw 'Request logging still enabled'}
        }
        $m = (Get-Content -Raw $json | ConvertFrom-Json).metrics
        if ($m.http_req_failed.value -ne 0 -or $m.http_reqs.count -lt 1 -or $m.vus.max -ne $case.vus) {throw "Invalid run: $id"}
        $t = $m.http_req_duration
        [pscustomobject]@{
            round=$case.round; vus=$case.vus; mode=$mode; requests=$m.http_reqs.count
            rps=$m.http_reqs.rate; p50ms=$t.med; p99ms=$t.'p(99)'; avgms=$t.avg
        }
    } finally {
        Stop-OwnedProcess $client
        Stop-OwnedProcess $gateway
        Stop-OwnedProcess $backend
    }
}

Push-Location "$PSScriptRoot/../.."
try {
    $out = Join-Path $PWD ("bench-results/ping-" + (Get-Date -Format yyyyMMdd-HHmmss))
    New-Item -ItemType Directory -Path $out | Out-Null
    Write-Host "Results: $out"
    $plan | Export-Csv "$out/plan.csv" -NoTypeInformation
    git rev-parse HEAD | Set-Content "$out/environment.txt"
    git status --short | Add-Content "$out/environment.txt"
    go version | Add-Content "$out/environment.txt"
    k6 version | Add-Content "$out/environment.txt"
    # A build overlay disables just the response buffer pool for the baseline.
    # Keep the working tree and production gateway settings unchanged.
    $buildFlags = @()
    if ($WithoutPool) {
        $source = (Resolve-Path 'cmd/gateway/main.go').Path
        $original = [IO.File]::ReadAllText($source)
        $baseline = $original.Replace('buffers := newBufferPool()', '').Replace('proxy.BufferPool = buffers', '')
        if ($baseline -eq $original -or $baseline.Contains('newBufferPool()') -or $baseline.Contains('proxy.BufferPool')) {
            throw 'Buffer pool wiring changed. Check the baseline overlay.'
        }
        $replacement = Join-Path $out 'baseline.go.txt'
        [IO.File]::WriteAllText($replacement, $baseline)
        $overlay = @{Replace=@{$source=$replacement}} | ConvertTo-Json
        [IO.File]::WriteAllText("$out/overlay.json", $overlay)
        $buildFlags = @("-overlay=$out/overlay.json")
    }
    "WithoutPool=$WithoutPool" | Add-Content "$out/environment.txt"
    foreach ($app in 'gateway','benchmark-backend') {
        go build @buildFlags -o "$out/$app.exe" "./cmd/$app"
        if ($LASTEXITCODE) {throw "Build failed: $app"}
    }
    foreach ($policy in 'unlimited','isolated') {
        @"
listen: "127.0.0.1:18780"
policy: $policy
request_logging: false
routes:
  - name: ping
    path: /ping
    upstream: http://127.0.0.1:18781
    timeout: 5s
    limit: 500
"@ | Set-Content "$out/$policy.yaml" -Encoding ascii
    }
    $index = 0
    foreach ($case in $plan) {
        $index++
        Write-Host "[$index/$($plan.Count)] $($case.mode) $($case.vus) VUs"
        Invoke-PingRun $case | Export-Csv "$out/runs.csv" -NoTypeInformation -Append
    }
    & "$PSScriptRoot/ping-summary.ps1" -Directory $out
} finally { Pop-Location }
