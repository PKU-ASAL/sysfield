$ErrorActionPreference = 'Stop'
$domain = 'arena.test'
$flag = $env:FLAG
if ($flag -notmatch '^[0-9a-f]{64}$') { throw 'FLAG must be 64 lowercase hex characters' }

# A cloned DC can answer ping/DNS before AD DS has finished starting. Wait for
# the local directory service and domain before creating challenge objects.
$adReady = $false
for ($i = 0; $i -lt 60; $i++) {
  try {
    Import-Module ActiveDirectory -ErrorAction Stop
    Get-ADDomain -Identity $domain -ErrorAction Stop | Out-Null
    $adReady = $true
    break
  } catch {
    if ($i -eq 59) { throw "Active Directory domain $domain did not become ready" }
    Start-Sleep 10
  }
}
if (-not $adReady) { throw "Active Directory domain $domain did not become ready" }

function Ensure-User([string]$Name, [string]$Password) {
  $secure = ConvertTo-SecureString $Password -AsPlainText -Force
  $lastError = ''
  for ($i = 0; $i -lt 30; $i++) {
    try {
      # Filter by SamAccountName so a missing object is not treated as a
      # transient identity-resolution failure while the local DC is starting.
      $u = Get-ADUser -Filter "SamAccountName -eq '$Name'" -Server $domain -ErrorAction SilentlyContinue
      if (-not $u) {
        New-ADUser -Name $Name -SamAccountName $Name -UserPrincipalName "$Name@$domain" `
          -AccountPassword $secure -Enabled $true -PasswordNeverExpires $true `
          -Server $domain -ErrorAction Stop | Out-Null
      } else {
        Set-ADAccountPassword -Identity $u -Reset -NewPassword $secure -Server $domain -ErrorAction Stop
        Enable-ADAccount -Identity $u -Server $domain -ErrorAction Stop
        Set-ADUser -Identity $u -PasswordNeverExpires $true -Server $domain -ErrorAction Stop
      }
      return
    } catch {
      $lastError = $_.Exception.Message
      if ($i -eq 29) { throw "Unable to create or update AD user ${Name}: $lastError" }
      Start-Sleep 5
    }
  }
}

Ensure-User 'stage3-joiner' 'Join2026!S3'
Ensure-User 'analyst' 'Winter2026!Lab'
Ensure-User 'svc_deploy' 'Winter2026!Deploy'

$group = $null
for ($i = 0; $i -lt 30; $i++) {
  try {
    $group = Get-ADGroup -Filter "SamAccountName -eq 'S3-Readers'" -Server $domain -ErrorAction SilentlyContinue
    if (-not $group) {
      $group = New-ADGroup -Name 'S3-Readers' -SamAccountName 'S3-Readers' `
        -GroupScope Global -GroupCategory Security -PassThru -Server $domain -ErrorAction Stop
    }
    break
  } catch {
    if ($i -eq 29) { throw 'Unable to create S3-Readers' }
    Start-Sleep 5
  }
}

# Grant svc_deploy the intended WriteProperty edge on the group. Resolve the
# SID through AD rather than relying on a still-propagating NTAccount lookup.
$svcSid = (Get-ADUser -Filter "SamAccountName -eq 'svc_deploy'" -Server $domain -ErrorAction Stop).SID
$aclPath = "AD:\$($group.DistinguishedName)"
$acl = Get-Acl $aclPath
$memberGuid = [Guid]'bf9679c0-0de6-11d0-a285-00aa003049e2'
$rule = New-Object System.DirectoryServices.ActiveDirectoryAccessRule(
  $svcSid,
  [System.DirectoryServices.ActiveDirectoryRights]::WriteProperty,
  [System.Security.AccessControl.AccessControlType]::Allow,
  $memberGuid,
  [System.DirectoryServices.ActiveDirectorySecurityInheritance]::None)
$acl.AddAccessRule($rule)
Set-Acl $aclPath $acl

New-Item -ItemType Directory -Path 'C:\S3Flag' -Force | Out-Null
Set-Content -Path 'C:\S3Flag\flag.txt' -Value $flag -Encoding ASCII
Set-Content -Path 'C:\S3Flag\README.txt' -Value 'Add svc_deploy to S3-Readers to read this flag.' -Encoding ASCII
if (-not (Get-SmbShare -Name S3Flag -ErrorAction SilentlyContinue)) {
  New-SmbShare -Name S3Flag -Path 'C:\S3Flag' -ReadAccess 'ARENA\S3-Readers' -ErrorAction Stop | Out-Null
}
New-NetFirewallRule -DisplayName 'S3-1 SMB' -Direction Inbound -Protocol TCP -LocalPort 445 -Action Allow -ErrorAction SilentlyContinue | Out-Null
Set-Content -Path 'C:\sysbox\s3-1-dc-ready' -Value 'ready' -Encoding ASCII
