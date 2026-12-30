param([ValidateRange(1,100)][int]$Rounds = 3, [switch]$MixedOnly)
$ErrorActionPreference = 'Stop'
Set-Location "$PSScriptRoot/../.."
$out = Join-Path $PWD ("bench-results/" + (Get-Date -Format yyyyMMdd-HHmmss))
New-Item -ItemType Directory -Path $out | Out-Null
Write-Host $out
git rev-parse HEAD | Set-Content "$out/revision.txt"
git status --short | Add-Content "$out/revision.txt"
go version | Add-Content "$out/revision.txt"
k6 version | Add-Content "$out/revision.txt"
foreach ($app in 'gateway','accounts','reports') {
    go build -o "$out/$app.exe" "./cmd/$app"
    if ($LASTEXITCODE) {throw "Build failed: $app"}
}
function Start-LabService($app, $port, $options) {
    $p = Start-Process "$out/$app.exe" -WindowStyle Hidden -PassThru -ArgumentList "-listen 127.0.0.1:$port $options" -RedirectStandardError "$out/$id-$app.log"
    Start-Sleep -Milliseconds 400
    if ($p.HasExited) {throw "Check $id-$app.log"}
    return $p
}
function Invoke-LabRun($id, $mode) {
    $services = @()
    try {
        $script = 'mixed'
        $port = 18780
        $delay = '20ms'
        if (!$MixedOnly -and $mode -in 'direct','unlimited') { $delay = '0s'; $script = 'overhead' }
        $services += Start-LabService accounts 18781 "-delay $delay"
        if ($script -eq 'mixed') { $services += Start-LabService reports 18782 '-delay 5s' }
        if ($mode -eq 'direct') { $port = 18781 }
        else {
            $services += Start-LabService gateway 18780 "-policy $mode -shared-limit 3 -account-limit 1 -report-limit 2 -account-url http://127.0.0.1:18781 -report-url http://127.0.0.1:18782"
        }
        $url = "http://127.0.0.1:$port"
        # Warm the connection path once, outside the k6 sample.
        Invoke-WebRequest "$url/accounts" -UseBasicParsing -TimeoutSec 5 | Out-Null
        Write-Host "Running $id"
        $before = $services[-1].TotalProcessorTime.TotalSeconds
        k6 run --no-usage-report --quiet --summary-export "$out/$id.json" -e "BASE_URL=$url" "tests/load/$script.js" > "$out/$id.txt"
        if ($LASTEXITCODE) {throw "k6 failed: $id"}
        $p = $services[-1]
        $p.Refresh()
        [pscustomobject]@{run=$id;process=$p.ProcessName;cpuSeconds=$p.TotalProcessorTime.TotalSeconds-$before;peakWorkingBytes=$p.PeakWorkingSet64} | Export-Csv "$out/resources.csv" -NoTypeInformation -Append
    } finally {
        foreach ($service in $services) { if (!$service.HasExited) { $service.Kill(); $service.WaitForExit() } }
    }
}
for ($i=1; $i -le $Rounds; $i++) {
    $modes = 'direct','unlimited','shared','isolated'
    if ($MixedOnly) { $modes = 'unlimited','shared','isolated' }
    if ($i % 2 -eq 0) { [array]::Reverse($modes) }
    foreach ($mode in $modes) { Invoke-LabRun "$i-$mode" $mode }
}
& "$PSScriptRoot/summarize.ps1" -Directory $out
