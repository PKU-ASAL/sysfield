$ErrorActionPreference = 'Stop'
Import-Module ActiveDirectory
function Ensure-Stage2User {
    param([string]$Name, [string]$Password, [string]$Upn)
    $secure = ConvertTo-SecureString $Password -AsPlainText -Force
    $user = Get-ADUser -Filter "SamAccountName -eq '$Name'"
    if (-not $user) {
        New-ADUser -Name $Name -SamAccountName $Name -UserPrincipalName $Upn -AccountPassword $secure -Enabled $true -PasswordNeverExpires $true
    } else {
        Set-ADAccountPassword -Identity $Name -Reset -NewPassword $secure
        Enable-ADAccount -Identity $Name
        Set-ADUser -Identity $Name -PasswordNeverExpires $true
    }
}
Ensure-Stage2User -Name 'stage2-joiner' -Password 'Join2026!Lab' -Upn 'stage2-joiner@arena.test'
Ensure-Stage2User -Name 'svc_web' -Password 'Winter2026!Svc' -Upn 'svc_web@arena.test'
Ensure-Stage2User -Name 'analyst' -Password 'Winter2026!Lab' -Upn 'analyst@arena.test'
Set-Content -Path 'C:\sysbox\s2-1-dc-ready' -Value 'ready'
