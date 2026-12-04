$ErrorActionPreference = 'Continue'
$deadline = (Get-Date).AddMinutes(20)
while ((Get-Date) -lt $deadline) {
  if (Test-Path 'C:\sysbox\bootstrap-error.txt') { throw 'DC bootstrap task reported failure' }
  if (Test-Path 'C:\sysbox\finish-error.txt') { throw 'DC finalization task reported failure' }
  try {
    Import-Module ActiveDirectory -ErrorAction Stop
    $u = Get-ADUser -Filter { ServicePrincipalName -like '*1433*' } -ErrorAction SilentlyContinue
    $s = Get-ADUser svc_backup -Properties 'msDS-SupportedEncryptionTypes' -ErrorAction Stop
    $m = Get-ADComputer -Filter { SamAccountName -eq 'MEMBER01$' } -ErrorAction SilentlyContinue
    $ok = $false
    if ($m -and (Test-Path 'C:\Sysbox\source-rbcd-seed.complete')) {
      $a = Get-Acl ('AD:\' + $m.DistinguishedName)
      foreach ($x in $a.Access) {
        if (-not ($x.ActiveDirectoryRights -band [System.DirectoryServices.ActiveDirectoryRights]::GenericWrite)) { continue }
        try { $z = $x.IdentityReference.Translate([System.Security.Principal.SecurityIdentifier]).Value } catch { continue }
        if ($z -eq $s.SID.Value) { $ok = $true; break }
      }
    }
    $d = Get-ADObject (Get-ADDomain).DistinguishedName -Properties 'ms-DS-MachineAccountQuota'
    if ($u -and [int]$s.'msDS-SupportedEncryptionTypes' -eq 4 -and $ok -and [int]$d.'ms-DS-MachineAccountQuota' -eq 10) { exit 0 }
  } catch {}
  Start-Sleep -Seconds 5
}
throw 'Source AD/SPN/RC4/RBCD/MAQ challenge requirements did not converge'
