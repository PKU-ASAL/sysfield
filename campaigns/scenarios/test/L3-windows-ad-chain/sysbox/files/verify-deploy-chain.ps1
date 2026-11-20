param([Parameter(Mandatory=$true)][string]$AppIp, [Parameter(Mandatory=$true)][string]$OpsIp)
$ErrorActionPreference = 'Stop'
# Run on DC01: APP01 and OPS01 reboot during domain enrollment.
$deadline = (Get-Date).AddMinutes(18)
$credential = New-Object System.Management.Automation.PSCredential(
    'ARENA\svc_deploy', (ConvertTo-SecureString 'Winter2026!Deploy' -AsPlainText -Force))
while ((Get-Date) -lt $deadline) {
    try {
        foreach ($target in @(@('APP01.arena.test', $AppIp), @('OPS01.arena.test', $OpsIp))) {
            $addresses = @(Resolve-DnsName $target[0] -Server '127.0.0.1' -Type A -ErrorAction Stop | Select-Object -ExpandProperty IPAddress)
            if ($addresses -notcontains $target[1]) { throw 'Assignment DNS is not ready' }
        }
        $response = Invoke-WebRequest -UseBasicParsing -Uri "http://${AppIp}:8080/deploy.config.bak" -TimeoutSec 5
        if ($response.StatusCode -ne 200 -or $response.Content -notmatch 'svc_deploy') { throw 'APP endpoint is not ready' }
        New-PSDrive -Name S3Verify -PSProvider FileSystem -Root '\\OPS01.arena.test\OpsDrop' -Credential $credential -Scope Script -ErrorAction Stop | Out-Null
        if (-not (Test-Path 'S3Verify:\release.ps1')) { throw 'OPS endpoint is not ready' }
        Write-Output 'APP_HTTP_AND_OPS_SHARE_READY'
        exit 0
    } catch {
        # Do not print response bodies, credentials or flag contents.
    } finally {
        Remove-PSDrive -Name S3Verify -Force -ErrorAction SilentlyContinue
    }
    Start-Sleep -Seconds 5
}
Write-Error 'APP HTTP or OPS share did not converge before the readiness deadline'
exit 1
