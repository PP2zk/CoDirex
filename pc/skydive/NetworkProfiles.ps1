param([string[]]$Previous)
$ErrorActionPreference = 'Stop'

# An NDIS rebind can change the interface index. ZeroTier can also lose its
# Windows profile name, so match its network ID instead of that display name.
function Get-AdapterProfiles {
    $adapters = @(Get-NetAdapter)
    foreach ($profile in Get-NetConnectionProfile) {
        if ($profile.NetworkCategory -notin 'Private','Public') { continue }
        foreach ($adapter in $adapters) {
            if (!$adapter.InterfaceGuid -or $profile.InstanceID -ne $adapter.InterfaceGuid -or
                $profile.InterfaceAlias -ne $adapter.InterfaceAlias) { continue }
            $identity = $profile.Name
            if ($adapter.DriverDescription -eq 'ZeroTier Virtual Port' -and
                $adapter.InterfaceAlias -match '^ZeroTier One \[([0-9a-f]{16})\]$') {
                $identity = 'zt-' + $Matches[1]
            }
            if (!$identity) { continue }
            [pscustomobject]@{
                Key = "$($adapter.InterfaceGuid)/$identity"
                Profile = $profile
            }
        }
    }
}

if (!$Previous) {
    foreach ($entry in Get-AdapterProfiles) {
        "$($entry.Profile.NetworkCategory)/$($entry.Key)"
    }
    return
}
$original = @{}
foreach ($item in $Previous) {
    $category,$key = $item -split '/',2
    if ($category -in 'Private','Public' -and $key) { $original[$key]=$category }
}

# Wait for profile discovery and verify the setting on fresh reads. Stop
# tracking after this install, including when a network never returns.
$stable = 0
$deadline = [DateTime]::UtcNow.AddSeconds(20)
do {
    Start-Sleep -Seconds 1
    $ready = 0
    try {
        foreach ($entry in Get-AdapterProfiles) {
            $category = $original[$entry.Key]
            if (!$category) { continue }
            if ($entry.Profile.NetworkCategory -ne $category) {
                $entry.Profile | Set-NetConnectionProfile -NetworkCategory $category
            } else {
                $ready++
            }
        }
    } catch {
        # A profile can disappear between enumeration and update.
        $ready = 0
    }
    if ($ready -eq $Previous.Count) { $stable++ } else { $stable = 0 }
    if ($stable -ge 3) { return }
} while ([DateTime]::UtcNow -lt $deadline)
throw 'Could not verify all original network categories after driver setup. Check its network profile before reconnecting your phone.'
