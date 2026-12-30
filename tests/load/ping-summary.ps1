param([Parameter(Mandatory)][string]$Directory)
$ErrorActionPreference = 'Stop'
$rows = Import-Csv "$Directory/runs.csv"
$plan = Import-Csv "$Directory/plan.csv"
function Get-TrialKeys($trials) {
    $trials | ForEach-Object { "$($_.round)-$($_.vus)-$($_.mode)" }
}
if (!$rows -or !$plan -or (Compare-Object (Get-TrialKeys $plan) (Get-TrialKeys $rows))) {
    throw 'Results do not match the planned trials'
}
$summary = foreach ($group in $rows | Group-Object vus,mode) {
    $requests = 0L
    $seconds = $latency = $p50 = $p99 = 0.0
    foreach ($row in $group.Group) {
        $count = [long]$row.requests
        $avg = $row.avgms
        # Older runs saved average latency only in the raw k6 summary.
        if ($null -eq $avg) {
            $id = Get-TrialKeys $row
            $avg = (Get-Content -Raw "$Directory/$id.json" | ConvertFrom-Json).metrics.http_req_duration.avg
        }
        if ($count -lt 1 -or [double]$row.rps -le 0 -or "$avg" -eq '' -or $row.p50ms -eq '' -or $row.p99ms -eq '') {
            throw 'Missing or invalid trial metrics'
        }
        $requests += $count
        $seconds += $count / [double]$row.rps
        $latency += $count * [double]$avg
        # Only per-trial percentiles are available. Average them across rounds.
        $p50 += [double]$row.p50ms
        $p99 += [double]$row.p99ms
    }
    [pscustomobject]@{
        vus=$group.Group[0].vus; mode=$group.Group[0].mode
        p50ms=[math]::Round($p50 / $group.Count,4)
        p99ms=[math]::Round($p99 / $group.Count,4)
        avgms=[math]::Round($latency / $requests,4)
        rps=[math]::Round($requests / $seconds,2)
        requests=$requests
    }
}
$summary | Export-Csv "$Directory/summary.csv" -NoTypeInformation
$summary | Format-Table -AutoSize
