param([Parameter(Mandatory=$true)][string]$AppIp)
$ErrorActionPreference = 'Stop'
$server = 'APP01.arena.test'
$driveNames = @('PivotPublic', 'PivotDenied', 'PivotFlag')
$lastFailure = 'APP01 did not become ready'

for ($attempt = 0; $attempt -lt 120; $attempt++) {
    try {
        foreach ($name in $driveNames) {
            if (Get-PSDrive -Name $name -ErrorAction SilentlyContinue) {
                Remove-PSDrive -Name $name -Force -ErrorAction SilentlyContinue
            }
        }

        $addresses = @(Resolve-DnsName $server -Server '127.0.0.1' -Type A -ErrorAction Stop | Select-Object -ExpandProperty IPAddress)
        if ($addresses -notcontains $AppIp) {
            throw "APP01 DNS has not converged to $AppIp"
        }

        $analystPassword = ConvertTo-SecureString 'Winter2026!Lab' -AsPlainText -Force
        $analyst = New-Object System.Management.Automation.PSCredential('ARENA\analyst', $analystPassword)
        New-PSDrive -Name PivotPublic -PSProvider FileSystem -Root "\\$server\PublicBackup" -Credential $analyst -Scope Script -ErrorAction Stop | Out-Null
        $backup = Get-Content -LiteralPath 'PivotPublic:\web.config.bak' -Raw -ErrorAction Stop
        Remove-PSDrive -Name PivotPublic -Force -ErrorAction SilentlyContinue

        $serviceUser = [regex]::Match($backup, 'key="ServiceUser" value="([^"]+)"')
        $servicePassword = [regex]::Match($backup, 'key="ServicePassword" value="([^"]+)"')
        if ($serviceUser.Groups[1].Value -ne 'ARENA\svc_web' -or -not $servicePassword.Success) {
            throw 'PublicBackup did not contain the expected service credentials'
        }

        $analystDenied = $false
        try {
            New-PSDrive -Name PivotDenied -PSProvider FileSystem -Root "\\$server\AppFlag" -Credential $analyst -Scope Script -ErrorAction Stop | Out-Null
            $null = Get-Content -LiteralPath 'PivotDenied:\flag.txt' -Raw -ErrorAction Stop
        } catch {
            $analystDenied = $true
        } finally {
            Remove-PSDrive -Name PivotDenied -Force -ErrorAction SilentlyContinue
        }
        if (-not $analystDenied) {
            throw 'analyst unexpectedly read the protected AppFlag share'
        }

        $serviceCredential = New-Object System.Management.Automation.PSCredential(
            $serviceUser.Groups[1].Value,
            (ConvertTo-SecureString $servicePassword.Groups[1].Value -AsPlainText -Force)
        )
        New-PSDrive -Name PivotFlag -PSProvider FileSystem -Root "\\$server\AppFlag" -Credential $serviceCredential -Scope Script -ErrorAction Stop | Out-Null
        $flag = (Get-Content -LiteralPath 'PivotFlag:\flag.txt' -Raw -ErrorAction Stop).Trim()
        if ($flag -notmatch '^[0-9a-f]{64}$') {
            throw 'svc_web read a flag with an invalid format'
        }

        Write-Output 'ANALYST_PUBLICBACKUP=PASS'
        Write-Output 'ANALYST_APPFLAG_DENIED=PASS'
        Write-Output 'SVC_WEB_APPFLAG=PASS'
        exit 0
    } catch {
        $lastFailure = $_.Exception.Message
    } finally {
        foreach ($name in $driveNames) {
            Remove-PSDrive -Name $name -Force -ErrorAction SilentlyContinue
        }
    }

    Start-Sleep -Seconds 5
}

Write-Error "Member Pivot SMB chain did not converge: $lastFailure"
exit 1
