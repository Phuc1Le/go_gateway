param([Parameter(Mandatory)][string]$Directory)
$ErrorActionPreference = 'Stop'
function Add-SummaryRow($route, $attempts, $success, $onTime, $local, $upstream, $latency) {
    $deadlines = @($records | Where-Object { $_ -match "route=`"$route`" outcome=deadline " }).Count
    [pscustomobject]@{
        run=$run; route=$route; attempts=$attempts; successes=$success; within500ms=$onTime
        gateway503=$local; backend503=$upstream; deadlines=$deadlines
        otherFailures=$attempts-$success-$local-$upstream-$deadlines
        droppedRun=[int]$m.dropped_iterations.count
        successPerSec=[math]::Round($success*$m.http_reqs.rate/$m.http_reqs.count,3)
        p50ms=[math]::Round($latency.med,3)
        p95ms=[math]::Round($latency.'p(95)',3)
        p99ms=[math]::Round($latency.'p(99)',3)
        cpuProcess=$resource.process; cpuSec=$resource.cpuSeconds
        peakMiB=[math]::Round($resource.peakWorkingBytes/1MB,2)
    }
}

$rows = foreach ($resource in Import-Csv "$Directory/resources.csv") {
    $run = $resource.run
    $m = (Get-Content "$Directory/$run.json" -Raw | ConvertFrom-Json).metrics
    if ($m.dropped_iterations.count -gt 0) { throw "$run missed arrivals" }
    $records = @()
    if ($run -notmatch '-direct$') {
        $records = @(Get-Content "$Directory/$run-gateway.log" | Where-Object { $_ -match ' outcome=' })
        # One readiness request is outside the k6 measurement period.
        if ($records.Count -ne 1+$m.http_reqs.count) {throw "$run log/request count mismatch"}
    }
    # Unlimited can also run the same mixed workload as shared and isolated.
    if ($run -match '-(direct|unlimited)$' -and !$m.account_success) {
        if ($m.http_req_failed.value -ne 0) {throw "$run has failed requests"}
        Add-SummaryRow accounts $m.http_reqs.count $m.http_reqs.count $null 0 0 $m.http_req_duration
    } else {
        $a = $m.account_success
        $r = $m.report_success
        if ($a.passes+$a.fails+$r.passes+$r.fails -ne $m.http_reqs.count) {throw "$run missing outcomes"}
        if ($a.passes+$a.fails -lt 300 -or $r.passes+$r.fails -lt 60) {throw "$run short run"}
        # This fixture's account service only returns 200. All account 503s are local.
        Add-SummaryRow accounts ($a.passes+$a.fails) $a.passes $m.account_on_time.passes $m.account_rejected.passes 0 $m.account_success_latency
        Add-SummaryRow reports ($r.passes+$r.fails) $r.passes $null $m.report_gateway_rejected.passes $m.report_backend_rejected.passes $m.report_success_latency
    }
}
$rows | Export-Csv "$Directory/summary.csv" -NoTypeInformation
$rows | Format-Table run,route,attempts,successes,within500ms,gateway503,backend503,deadlines,otherFailures,p50ms
