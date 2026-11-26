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

if ($ContinueAfterPromotion) {
    if (-not (Test-Path -LiteralPath $configPath) -or -not (Test-Path -LiteralPath $secretPath)) {
        throw 'promotion continuation state is missing'
    }
    $config = Get-Content -LiteralPath $configPath -Raw | ConvertFrom-Json
    $secretObject = Get-Content -LiteralPath $secretPath -Raw | ConvertFrom-Json
    $values = @{}
    foreach ($property in $secretObject.PSObject.Properties) { $values[$property.Name] = [string]$property.Value }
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
$secretNames = @($env:L4_SECRET_ENV_NAMES -split ',' | ForEach-Object { $_.Trim() } | Where-Object { $_ })
if (-not $domain -or -not $netbios -or -not $postScript -or -not $readyMarker -or $secretNames.Count -eq 0) {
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

Import-Module ServerManager
Import-Module ADDSDeployment
if ((Get-WindowsFeature AD-Domain-Services).InstallState -ne 'Installed') {
    throw 'AD DS role is missing from the prepared software cache'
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
}
[System.IO.File]::WriteAllText($configPath, (ConvertTo-Json -InputObject $config -Compress), [System.Text.Encoding]::ASCII)

$powershell = 'C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe'
$continueArgs = "-NoProfile -NonInteractive -ExecutionPolicy Bypass -File C:\sysbox\promote-domain.ps1 -ContinueAfterPromotion"
$action = New-ScheduledTaskAction -Execute $powershell -Argument $continueArgs
$startup = New-ScheduledTaskTrigger -AtStartup
$principal = New-ScheduledTaskPrincipal -UserId 'SYSTEM' -LogonType ServiceAccount -RunLevel Highest
$settings = New-ScheduledTaskSettingsSet -StartWhenAvailable -ExecutionTimeLimit (New-TimeSpan -Minutes 60)
Register-ScheduledTask -TaskName $taskName -Action $action -Trigger $startup -Principal $principal -Settings $settings -Force | Out-Null

$dsrmPassword = ConvertTo-SecureString -String ([Guid]::NewGuid().ToString('N') + 'Aa9!') -AsPlainText -Force
Install-ADDSForest -DomainName $domain -DomainNetbiosName $netbios -InstallDNS `
    -SafeModeAdministratorPassword $dsrmPassword -NoRebootOnCompletion -Force
$dsrmPassword.Dispose()

$rebootAction = New-ScheduledTaskAction -Execute "$env:SystemRoot\System32\shutdown.exe" -Argument '/r /t 0 /f'
$rebootTrigger = New-ScheduledTaskTrigger -Once -At (Get-Date).AddMinutes(1)
$rebootSettings = New-ScheduledTaskSettingsSet -StartWhenAvailable -ExecutionTimeLimit (New-TimeSpan -Minutes 2)
Register-ScheduledTask -TaskName $rebootTaskName -Action $rebootAction -Trigger $rebootTrigger `
    -Principal $principal -Settings $rebootSettings -Force | Out-Null
Write-Output "L4_DOMAIN_PROMOTION_SCHEDULED=PASS domain=$domain"
