function Get-RbcdJoinPassword([byte[]] $Seed) {
    if ($Seed.Length -ne 64) { throw 'Invalid RBCD generation seed' }
    $derive = [Security.Cryptography.HMACSHA256]::new($Seed)
    try {
        $context = [Text.Encoding]::ASCII.GetBytes('cyberfield/rbcd/member-join/v1')
        return 'Aa1!' + [Convert]::ToBase64String($derive.ComputeHash($context))
    } finally {
        $derive.Dispose()
    }
}
