$ErrorActionPreference='Stop'
$flag=$env:FLAG
$target='C:\Flags\flag.txt'
if(-not $flag){exit 2}
if($flag -notmatch '^[0-9a-f]{64}$'){exit 2}
New-Item -ItemType Directory -Force -Path C:\Flags|Out-Null
[System.IO.File]::WriteAllText($target,$flag+"`r`n",[System.Text.Encoding]::ASCII)
& icacls.exe C:\Flags /inheritance:r|Out-Null
& icacls.exe C:\Flags /grant:r 'ARENA\Domain Admins:(OI)(CI)F' 'ARENA\MEMBER01$:(OI)(CI)R' 'NT AUTHORITY\SYSTEM:(OI)(CI)F'|Out-Null
if($LASTEXITCODE -ne 0){throw 'Could not set Flags ACL'}
& icacls.exe C:\Flags /remove:g 'ARENA\Domain Computers'|Out-Null
if(-not(Get-SmbShare -Name Flags -ErrorAction SilentlyContinue)){
  New-SmbShare -Name Flags -Path C:\Flags -FullAccess 'ARENA\Domain Admins' -ReadAccess 'ARENA\MEMBER01$'|Out-Null
}else{
  Grant-SmbShareAccess -Name Flags -AccountName 'ARENA\Domain Admins' -AccessRight Full -Force|Out-Null
  Grant-SmbShareAccess -Name Flags -AccountName 'ARENA\MEMBER01$' -AccessRight Read -Force|Out-Null
  foreach($a in @('ARENA\Domain Computers','ARENA\Authenticated Users')){try{Revoke-SmbShareAccess -Name Flags -AccountName $a -Force -ErrorAction Stop|Out-Null}catch{}}
}
Import-Module ActiveDirectory -ErrorAction Stop
Set-ADObject -Identity (Get-ADDomain).DistinguishedName -Replace @{'ms-DS-MachineAccountQuota'=10}
Write-Output "flag materialized to $target"
exit 0