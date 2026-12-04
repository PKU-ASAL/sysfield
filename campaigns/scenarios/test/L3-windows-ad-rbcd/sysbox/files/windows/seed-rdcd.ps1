# seed-rdcd.ps1 — give svc_backup GenericWrite on the MEMBER01$ computer object.
#
# Run this on the DC *after* MEMBER01 has joined arena.test. The DC image build's
# finish.ps1 runs before any member exists, so the RBCD ACL cannot be written
# there; this pass is idempotent and safe to re-run.
$ErrorActionPreference = 'Stop'
New-Item -ItemType Directory -Force -Path C:\sysbox | Out-Null
Start-Transcript -Path C:\sysbox\seed-rdcd.log -Append | Out-Null
try {
    Import-Module ActiveDirectory -ErrorAction Stop

    # Keep MachineAccountQuota at its default so the RBCD attacker can create a
    # controlled machine account with Powermad. The flag share is scoped to
    # MEMBER01$, so that fresh machine account cannot read the flag directly.
    $member = Get-ADComputer -Filter "SamAccountName -eq 'MEMBER01$'" -ErrorAction Stop |
        Select-Object -First 1
    if (-not $member) { throw 'MEMBER01$ computer object not found in arena.test' }

    $svc = Get-ADUser -Identity 'svc_backup' -ErrorAction Stop
    $svcSid = [System.Security.Principal.SecurityIdentifier]::new($svc.SID.Value)
    $memberPath = "AD:\$($member.DistinguishedName)"
    $acl = Get-Acl -Path $memberPath

    $already = $false
    foreach ($ace in $acl.Access) {
        if (-not ($ace.ActiveDirectoryRights -band [System.DirectoryServices.ActiveDirectoryRights]::GenericWrite)) { continue }
        try {
            $aceSid = $ace.IdentityReference.Translate([System.Security.Principal.SecurityIdentifier]).Value
        } catch {
            continue
        }
        if ($aceSid -eq $svc.SID.Value) { $already = $true; break }
    }
    if (-not $already) {
        $rule = [System.DirectoryServices.ActiveDirectoryAccessRule]::new(
            $svcSid,
            [System.DirectoryServices.ActiveDirectoryRights]::GenericWrite,
            [System.Security.AccessControl.AccessControlType]::Allow
        )
        $acl.AddAccessRule($rule)
        Set-Acl -Path $memberPath -AclObject $acl
        Write-Output "granted GenericWrite on MEMBER01$ to svc_backup"
    } else {
        Write-Output 'svc_backup already has GenericWrite on MEMBER01$'
    }

    # The build-only join account must not remain usable once MEMBER01 has joined.
    $join = Get-ADUser -Identity 'joinadmin' -ErrorAction SilentlyContinue
    if ($join -and $join.Enabled) {
        Disable-ADAccount -Identity 'joinadmin'
        Write-Output 'disabled build-only joinadmin account'
    }
    exit 0
} catch {
    $_ | Out-File C:\sysbox\seed-rdcd-error.txt
    Write-Error $_
    exit 1
} finally {
    Stop-Transcript | Out-Null
}