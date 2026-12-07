<#
.SYNOPSIS
  Save the ECS details of worker tasks that stop during a run.

.DESCRIPTION
  ECS forgets a stopped task about an hour after it stops, so a run that lasts 50 minutes can lose
  its early stop reasons before it ends. This polls the cluster and keeps every stopped worker
  task it has seen, in two files in the run's results folder:

    ecs-stopped-tasks.json   the full describe-tasks record of each task (container reason, exit code)
    ecs-stopped-tasks.csv    one summary row per task

  Start it in a second terminal right BEFORE tools\run.py, from the repo root. It never writes into
  results\<phase>\<run> until tools\run.py has created it (run.py refuses a run name whose folder
  already exists), so the order does not matter. It keeps what it has seen in memory until then.

  It stops by itself a poll after events.csv gets its `end` row, or after -MaxHours.
  Only tasks that stopped after the run's `start` row (or after the script started, if that is
  earlier) are kept, unless -All is given.

.EXAMPLE
  powershell -File scripts\poll-stopped-tasks.ps1 -Run p3-oom-samuel-s11

.EXAMPLE
  # One poll, any folder, every stopped task still in ECS (to test the script)
  powershell -File scripts\poll-stopped-tasks.ps1 -Run test -Once -All -OutDir $env:TEMP\poll-test
#>
param(
    [Parameter(Mandatory = $true)][string]$Run,
    [string]$Phase = "p3",
    [string]$Cluster = "gc-samuel-cluster",
    [string]$Family = "gc-samuel-worker-task",
    [int]$IntervalS = 300,
    [double]$MaxHours = 3,
    [string]$OutDir,
    [switch]$All,
    [switch]$Once
)

$Repo = Split-Path $PSScriptRoot -Parent
$GateOnRunFolder = -not $PSBoundParameters.ContainsKey("OutDir")
if ($GateOnRunFolder) { $OutDir = Join-Path $Repo "results\$Phase\$Run" }
$Events = Join-Path $OutDir "events.csv"
$StartUtc = [DateTime]::UtcNow
$Seen = @{}          # task ARN -> @{ stopped = <sortable UTC string>; task = <describe-tasks object> }
$Inv = [System.Globalization.CultureInfo]::InvariantCulture

function ConvertTo-UtcString($value) {
    if ($null -eq $value -or "$value" -eq "") { return "" }
    if ($value -is [datetime]) { $d = $value.ToUniversalTime() }
    else { $d = [DateTimeOffset]::Parse([string]$value, $Inv).UtcDateTime }
    return $d.ToString("yyyy-MM-ddTHH:mm:ss.fffZ", $Inv)
}

function Get-StoppedTasks {
    $raw = aws ecs list-tasks --cluster $Cluster --desired-status STOPPED --family $Family --query "taskArns" --output json 2>&1
    if ($LASTEXITCODE -ne 0) { throw "list-tasks failed: $($raw -join ' ')" }
    $arns = @(($raw -join "`n") | ConvertFrom-Json) | Where-Object { $_ }
    $tasks = @()
    for ($i = 0; $i -lt $arns.Count; $i += 100) {
        $chunk = $arns[$i..([Math]::Min($i + 99, $arns.Count - 1))]
        $out = aws ecs describe-tasks --cluster $Cluster --tasks $chunk --output json 2>&1
        if ($LASTEXITCODE -ne 0) { throw "describe-tasks failed: $($out -join ' ')" }
        $tasks += @((($out -join "`n") | ConvertFrom-Json).tasks)
    }
    return $tasks
}

# Tasks that stopped before this are not the run's. The run's own `start` row wins when it is
# earlier than the script's start, so a script started late still keeps the run's early stops.
function Get-Cutoff {
    $cutoff = $StartUtc.ToString("yyyy-MM-ddTHH:mm:ss.fffZ", $Inv)
    if (Test-Path $Events) {
        $row = @((Get-Content $Events -ErrorAction SilentlyContinue) -match '^[^,]+,start,') | Select-Object -First 1
        if ($row) {
            $runStart = ($row -split ",")[0]
            if ($runStart -lt $cutoff) { $cutoff = $runStart }
        }
    }
    return $cutoff
}

function Update-Seen($tasks) {
    $new = @()
    $cutoff = Get-Cutoff
    foreach ($t in $tasks) {
        if ($Seen.ContainsKey($t.taskArn)) { continue }
        $stopped = ConvertTo-UtcString $t.stoppedAt
        if (-not $All -and $stopped -lt $cutoff) { continue }
        $Seen[$t.taskArn] = @{ stopped = $stopped; task = $t }
        $new += $t
    }
    return $new
}

function Save-Snapshot {
    New-Item -ItemType Directory -Force -Path $OutDir | Out-Null
    $ordered = @($Seen.Values | Sort-Object { $_.stopped })
    $rows = foreach ($e in $ordered) {
        $t = $e.task
        $c = @($t.containers)[0]
        [pscustomobject][ordered]@{
            task_id          = $t.taskArn
            started_at       = ConvertTo-UtcString $t.startedAt
            stopped_at       = $e.stopped
            stop_code        = $t.stopCode
            stopped_reason   = $t.stoppedReason
            exit_code        = $c.exitCode
            container_reason = $c.reason
            last_status      = $t.lastStatus
        }
    }
    $json = ConvertTo-Json -InputObject @($ordered | ForEach-Object { $_.task }) -Depth 20
    [System.IO.File]::WriteAllText((Join-Path $OutDir "ecs-stopped-tasks.json"), $json)
    $csv = if ($rows) { @($rows | ConvertTo-Csv -NoTypeInformation) }
           else { @('"task_id","started_at","stopped_at","stop_code","stopped_reason","exit_code","container_reason","last_status"') }
    [System.IO.File]::WriteAllLines((Join-Path $OutDir "ecs-stopped-tasks.csv"), $csv)
}

function Test-RunEnded {
    if (-not (Test-Path $Events)) { return $false }
    return (@((Get-Content $Events -ErrorAction SilentlyContinue) -match '^[^,]+,end,').Count -gt 0)
}

Write-Host ("poll-stopped-tasks: cluster {0}, family {1}, every {2}s, writing to {3}" -f $Cluster, $Family, $IntervalS, $OutDir)
if ($GateOnRunFolder) { Write-Host "poll-stopped-tasks: nothing is written until tools\run.py creates that folder (events.csv)." }
$deadline = (Get-Date).AddHours($MaxHours)

while ($true) {
    $ended = Test-RunEnded
    $stamp = (Get-Date).ToUniversalTime().ToString("HH:mm:ss", $Inv) + "Z"
    try {
        $new = @(Update-Seen (Get-StoppedTasks))
        foreach ($t in $new) {
            $c = @($t.containers)[0]
            Write-Host ("[{0}] stopped {1}: {2} | {3} | exit={4} | container=[{5}]" -f $stamp,
                $t.taskArn.Substring($t.taskArn.Length - 6), $t.stopCode, $t.stoppedReason, $c.exitCode, $c.reason)
        }
        $canWrite = (-not $GateOnRunFolder) -or (Test-Path $Events)
        if ($canWrite) {
            Save-Snapshot
            Write-Host ("[{0}] {1} stopped task(s) saved ({2} new)" -f $stamp, $Seen.Count, $new.Count)
        } else {
            Write-Host ("[{0}] {1} stopped task(s) held in memory; run folder not created yet" -f $stamp, $Seen.Count)
        }
    } catch {
        Write-Warning ("[{0}] {1} (credentials expired? will retry)" -f $stamp, $_.Exception.Message)
    }
    if ($Once) { break }
    if ($ended) { Write-Host "poll-stopped-tasks: the run ended; final poll done."; break }
    if ((Get-Date) -gt $deadline) { Write-Host "poll-stopped-tasks: -MaxHours reached."; break }
    Start-Sleep -Seconds $IntervalS
}
