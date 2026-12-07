param(
    [switch]$ContinueAfterPromotion
)

$ErrorActionPreference = 'Stop'
$taskName = 'Sysbox-L4-Forest-Continue'
$rebootTaskName = 'Sysbox-L4-Forest-Reboot'
$stateDir = 'C:\ProgramData\Sysbox\L4\Promotion'
$configPath = Join-Path $stateDir 'config.json'
$secretPath = Join-Path $stateDir 'secrets.json'

function Protect-LocalFile([string]$Path) {
    & icacls.exe $Path /inheritance:r /grant:r 'NT AUTHORITY\SYSTEM:(F)' 'BUILTIN\Administrators:(F)' | Out-Null
    if ($LASTEXITCODE -ne 0) { throw "could not restrict access to $Path" }
}

function Invoke-PostPromotion([string]$Domain, [string]$ScriptPath, [string]$ReadyMarker, [hashtable]$Values) {
    $computer = Get-CimInstance Win32_ComputerSystem
    if ($computer.DomainRole -lt 4 -or $computer.Domain -ne $Domain) {
        throw "domain promotion is not ready: role=$($computer.DomainRole), domain=$($computer.Domain)"
    }
    foreach ($name in $Values.Keys) { [Environment]::SetEnvironmentVariable($name, [string]$Values[$name], 'Process') }
    try {
        & $ScriptPath
        if (-not (Test-Path -LiteralPath $ReadyMarker)) {
            throw "post-promotion script completed without writing $ReadyMarker"
        }
    } finally {
        foreach ($name in $Values.Keys) { [Environment]::SetEnvironmentVariable($name, $null, 'Process') }
    }
}

function Test-PendingRestart {
    # A freshly deployed image can finish its first boot with a role change or a
    # pending file rename still outstanding. Install-ADDSForest refuses to run
    # then ("Role change is in progress or this computer needs to be restarted"),
    # so the first pass has to reboot before it can build the forest.
    if ((Test-Path 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Component Based Servicing\RebootPending') -or
        (Test-Path 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Component Based Servicing\PackagesPending') -or
        (Test-Path 'HKLM:\SOFTWARE\Microsoft\Windows\WindowsUpdate\Auto Update\RebootRequired')) {
        return $true
    }
    $sm = Get-ItemProperty 'HKLM:\SYSTEM\CurrentControlSet\Control\Session Manager' -ErrorAction SilentlyContinue
    if ($sm -and $sm.PendingFileRenameOperations) { return $true }
    $feature = Get-WindowsFeature AD-Domain-Services -ErrorAction SilentlyContinue
    return ($feature -and $feature.RestartNeeded)
}

function Register-Continuation {
    $powershell = 'C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe'
    $continueArgs = "-NoProfile -NonInteractive -ExecutionPolicy Bypass -File C:\sysbox\promote-domain.ps1 -ContinueAfterPromotion"
    $action = New-ScheduledTaskAction -Execute $powershell -Argument $continueArgs
    $startup = New-ScheduledTaskTrigger -AtStartup
    $principal = New-ScheduledTaskPrincipal -UserId 'SYSTEM' -LogonType ServiceAccount -RunLevel Highest
    $settings = New-ScheduledTaskSettingsSet -StartWhenAvailable -ExecutionTimeLimit (New-TimeSpan -Minutes 60)
    Register-ScheduledTask -TaskName $taskName -Action $action -Trigger $startup -Principal $principal -Settings $settings -Force | Out-Null
}

function Start-DelayedReboot {
    $principal = New-ScheduledTaskPrincipal -UserId 'SYSTEM' -LogonType ServiceAccount -RunLevel Highest
    $rebootAction = New-ScheduledTaskAction -Execute "$env:SystemRoot\System32\shutdown.exe" -Argument '/r /t 0 /f'
    $rebootTrigger = New-ScheduledTaskTrigger -Once -At (Get-Date).AddMinutes(1)
    $rebootSettings = New-ScheduledTaskSettingsSet -StartWhenAvailable -ExecutionTimeLimit (New-TimeSpan -Minutes 2)
    Register-ScheduledTask -TaskName $rebootTaskName -Action $rebootAction -Trigger $rebootTrigger `
        -Principal $principal -Settings $rebootSettings -Force | Out-Null
}

function Invoke-ForestPromotion([string]$Domain, [string]$Netbios) {
    Import-Module ServerManager
    Import-Module ADDSDeployment
    if ((Get-WindowsFeature AD-Domain-Services).InstallState -ne 'Installed') {
        throw 'AD DS role is missing from the prepared software cache'
    }
    $dsrmPassword = ConvertTo-SecureString -String ([Guid]::NewGuid().ToString('N') + 'Aa9!') -AsPlainText -Force
    try {
        Install-ADDSForest -DomainName $Domain -DomainNetbiosName $Netbios -InstallDNS `
            -SafeModeAdministratorPassword $dsrmPassword -NoRebootOnCompletion -Force
    } finally {
        $dsrmPassword.Dispose()
    }
}

# Every environment clones the same image, so the baked computer name is shared by
# every DC of every team. Two forests then publish the same HOST/<name> SPN and
# Kerberos can no longer tell them apart: cross-forest binding fails with "the user
# name or password is incorrect" even though the password is right. Give each DC a
# name that is unique per environment before promotion.
function Get-UniqueComputerName([string]$Base, [string]$Suffix) {
    # NetBIOS caps at 15 characters; the suffix is fixed by the first run so a
    # reboot lands on the same name.
    if (-not $Suffix) {
        $Suffix = -join ((48..57) + (97..122) | Get-Random -Count 4 | ForEach-Object { [char]$_ })
    }
    $room = 15 - $Suffix.Length - 1
    if ($Base.Length -gt $room) { $Base = $Base.Substring(0, $room) }
    return "$Base-$Suffix"
}

function Rename-ForPromotion([string]$Base, [string]$Suffix) {
    $target = Get-UniqueComputerName -Base $Base -Suffix $Suffix
    if ((Get-CimInstance Win32_ComputerSystem).Name -ne $target) {
        # Rename-Computer only stages the change; it lands on the reboot below and
        # the continuation then promotes under the new name.
        Rename-Computer -NewName $target -Force
    }
    return $target
}

if ($ContinueAfterPromotion) {
    if (-not (Test-Path -LiteralPath $configPath) -or -not (Test-Path -LiteralPath $secretPath)) {
        throw 'promotion continuation state is missing'
    }
    $config = Get-Content -LiteralPath $configPath -Raw | ConvertFrom-Json
    $secretObject = Get-Content -LiteralPath $secretPath -Raw | ConvertFrom-Json
    $values = @{}
    foreach ($property in $secretObject.PSObject.Properties) { $values[$property.Name] = [string]$property.Value }

    $computer = Get-CimInstance Win32_ComputerSystem
    if ($computer.DomainRole -lt 4 -or $computer.Domain -ne $config.domain) {
        # The previous boot never built the forest (a pending restart blocked
        # it). This boot is clean, so promote now and let the reboot that
        # promotion needs land us back here a third time.
        Register-Continuation
        Write-Output 'L4_DOMAIN_PROMOTION_RETRY=PASS'
        try {
            Invoke-ForestPromotion -Domain $config.domain -Netbios $config.netbios
        } catch {
            if ($_.Exception.Message -notmatch 'needs to be restarted|Role change is in progress') { throw }
            Write-Output "L4_DOMAIN_PROMOTION_DEFERRED=$($_.Exception.Message)"
            Start-DelayedReboot
            exit 0
        }
        Start-DelayedReboot
        exit 0
    }

    Invoke-PostPromotion -Domain $config.domain -ScriptPath $config.post_script `
        -ReadyMarker $config.ready_marker -Values $values
    Unregister-ScheduledTask -TaskName $taskName -Confirm:$false -ErrorAction SilentlyContinue
    Unregister-ScheduledTask -TaskName $rebootTaskName -Confirm:$false -ErrorAction SilentlyContinue
    Remove-Item -LiteralPath $secretPath,$configPath -Force
    Write-Output 'L4_DOMAIN_POST_PROMOTION=PASS'
    exit 0
}

$domain = $env:L4_DOMAIN
$netbios = $env:L4_NETBIOS
$postScript = $env:L4_POST_SCRIPT
$readyMarker = $env:L4_READY_MARKER
$dcName = $env:L4_DC_NAME
$secretNames = @($env:L4_SECRET_ENV_NAMES -split ',' | ForEach-Object { $_.Trim() } | Where-Object { $_ })
if (-not $domain -or -not $netbios -or -not $postScript -or -not $readyMarker -or -not $dcName -or $secretNames.Count -eq 0) {
    throw 'L4 forest promotion configuration is incomplete'
}
if (-not (Test-Path -LiteralPath $postScript)) { throw "post-promotion script not found: $postScript" }
$values = @{}
foreach ($name in $secretNames) {
    $value = [Environment]::GetEnvironmentVariable($name, 'Process')
    if (-not $value) { throw "required provisioner environment value is missing: $name" }
    $values[$name] = $value
}

$computer = Get-CimInstance Win32_ComputerSystem
if ($computer.DomainRole -ge 4 -and $computer.Domain -eq $domain) {
    Invoke-PostPromotion -Domain $domain -ScriptPath $postScript -ReadyMarker $readyMarker -Values $values
    Write-Output 'L4_DOMAIN_POST_PROMOTION=PASS'
    exit 0
}

# Reuse the suffix from an earlier run so the reboot cycle converges on one name.
$nameSuffix = $env:L4_DC_NAME_SUFFIX
if (-not $nameSuffix -and (Test-Path -LiteralPath $configPath)) {
    $previous = Get-Content -LiteralPath $configPath -Raw | ConvertFrom-Json
    if ($previous.PSObject.Properties.Name -contains 'name_suffix') { $nameSuffix = $previous.name_suffix }
}
if (-not $nameSuffix) {
    $nameSuffix = -join ((48..57) + (97..122) | Get-Random -Count 4 | ForEach-Object { [char]$_ })
}

New-Item -ItemType Directory -Path $stateDir -Force | Out-Null
$secretJson = ConvertTo-Json -InputObject $values -Compress
[System.IO.File]::WriteAllText($secretPath, $secretJson, [System.Text.Encoding]::ASCII)
Protect-LocalFile $secretPath
$config = [ordered]@{
    domain = $domain
    netbios = $netbios
    post_script = $postScript
    ready_marker = $readyMarker
    dc_name = $dcName
    name_suffix = $nameSuffix
}
[System.IO.File]::WriteAllText($configPath, (ConvertTo-Json -InputObject $config -Compress), [System.Text.Encoding]::ASCII)

# Persist the continuation first: every path below may reboot, and the reboot
# is what runs this script again with -ContinueAfterPromotion.
Register-Continuation

# Rename before the forest exists: promotion publishes HOST/<name> as the DC SPN,
# so the unique name has to be in force by then.
$targetName = Rename-ForPromotion -Base $dcName -Suffix $nameSuffix
if ($computer.Name -ne $targetName) {
    Write-Output "L4_DOMAIN_RENAME_PENDING=$targetName"
    Start-DelayedReboot
    exit 0
}

if (Test-PendingRestart) {
    # First boot of a staged image can leave a pending restart. Promotion now
    # would fail with "Role change is in progress or this computer needs to be
    # restarted"; the continuation decides after this reboot whether to promote
    # or to run the post-promotion script.
    Write-Output 'L4_DOMAIN_PROMOTION_DEFERRED=pending_restart'
    Start-DelayedReboot
    exit 0
}

try {
    Invoke-ForestPromotion -Domain $domain -Netbios $netbios
} catch {
    if ($_.Exception.Message -notmatch 'needs to be restarted|Role change is in progress') { throw }
    Write-Output "L4_DOMAIN_PROMOTION_DEFERRED=$($_.Exception.Message)"
    Start-DelayedReboot
    exit 0
}
Start-DelayedReboot
Write-Output "L4_DOMAIN_PROMOTION_SCHEDULED=PASS domain=$domain"
