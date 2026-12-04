$ErrorActionPreference = 'Continue'
$deadline = (Get-Date).AddMinutes(55)
while ((Get-Date) -lt $deadline) {
  if (Test-Path 'C:\sysbox\join-error.txt') { throw 'Member join task reported failure' }
  if (Test-Path 'C:\sysbox\finish-member-error.txt') { throw 'Member finalization task reported failure' }
  try {
    if (Test-Path 'C:\sysbox-image-build.complete') {
      $computer = Get-CimInstance Win32_ComputerSystem -ErrorAction Stop
      if ($computer.PartOfDomain -and $computer.Domain -eq 'arena.test' -and $computer.Name -eq 'MEMBER01') { Write-Output 'ORIGINAL_MEMBER_READY'; exit 0 }
    }
  } catch {}
  Start-Sleep -Seconds 5
}
$joinInfo = Get-ScheduledTaskInfo -TaskName SysboxMemberJoin -ErrorAction SilentlyContinue
if ($joinInfo -and $joinInfo.LastTaskResult -eq 267014) { throw 'Member join task hit the execution-time limit (0x41306)' }
throw 'Timed out waiting for the source-defined member join and finish pass'
