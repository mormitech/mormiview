# Starts mormiView many times, several windows at once, and fails when one of them ends by itself: a crash while starting shows only now and then.
#   test_windows_start.ps1 -Exe <mormiview.exe> [-Rounds 8] [-Windows 6]
param([string]$Exe, [int]$Rounds = 8, [int]$Windows = 6)
$gone = 0
foreach ($r in 1..$Rounds) {
  $all = foreach ($i in 1..$Windows) {
    $err = Join-Path $env:TEMP "mormiview-start-$r-$i.txt"
    $p = Start-Process $Exe -PassThru -RedirectStandardError $err; $null = $p.Handle
    [pscustomobject]@{ P = $p; Err = $err }
    Start-Sleep -Milliseconds 350
  }
  Start-Sleep 4
  foreach ($w in $all) {
    if ($w.P.HasExited) {
      $gone++; Write-Host "round ${r}: a window ended by itself, exit code $($w.P.ExitCode)"
      Get-Content $w.Err | Where-Object { $_ -match 'panic|error|fatal|failed|Focus|main\.' } | Select-Object -First 6 | ForEach-Object { Write-Host "    $_" }
    } else { Stop-Process -Id $w.P.Id -Force }
  }
  Start-Sleep 1
}
Write-Host "$gone of $($Rounds * $Windows) starts ended by themselves"
if ($gone) { exit 1 }
