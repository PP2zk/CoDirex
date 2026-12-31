param([Parameter(Mandatory)][string]$Launcher)
$ErrorActionPreference = 'Stop'
$type = [Reflection.Assembly]::LoadFile($Launcher).GetType('SkydiveRoute')
$flags = [Reflection.BindingFlags]'NonPublic,Static'
$relay = $type.GetProperty('Relay',$flags).GetValue($null,$null)
$check = $type.GetMethod('RelayBlock',$flags)

# These are detached COM objects. Never register the fixtures with Windows.
function New-RelayFixture {
    $rule = New-Object -ComObject HNetCfg.FWRule
    $rule.Name = $rule.Description = 'codirexskydive.exe'
    $rule.ApplicationName = $relay.ToLowerInvariant()
    $rule.Enabled = $true
    $rule.Direction = 1
    $rule.Action = 0
    $rule.Profiles = 4
    $rule.Protocol = 6
    $rule.LocalPorts = '*'
    return $rule
}

$rule = New-RelayFixture
if (!$check.Invoke($null,@($rule,$false)) -or $rule.LocalPorts -ne '*') { throw 'Preflight failed' }
if (!$check.Invoke($null,@($rule,$true)) -or $rule.LocalPorts -ne '1-34009,34011-65535') { throw 'Unexpected port change' }
if ($check.Invoke($null,@($rule,$true))) { throw 'Repeated repair' }
$cases = @{
    ApplicationName = (Join-Path $env:TEMP 'CoDirexSkydive.exe')
    Protocol = 17
    Profiles = 2
    Direction = 2
    Action = 1
    Enabled = $false
    Name = 'Manual restriction'
    LocalPorts = '34010'
    RemoteAddresses = '192.0.2.1'
}
foreach ($key in $cases.Keys) {
    $rule = New-RelayFixture
    $rule.$key = $cases[$key]
    $before = $rule.LocalPorts
    if ($check.Invoke($null,@($rule,$true)) -or $before -ne $rule.LocalPorts) { throw "Changed unrelated rule: $key" }
}
Write-Host 'Skydive firewall tests passed'

$phone = $type.GetField('Phone',$flags).GetValue($null)
$app = $type.GetMethod('AppBlock',$flags)
$rule = New-RelayFixture
$rule.Name = $rule.Description = 'codirex.exe'
$rule.ApplicationName = $phone
if ($check.Invoke($null,@($rule,$true))) { throw 'Relay changed phone rule' }
if (!$app.Invoke($null,@($rule,$phone,8731,$true)) -or $rule.LocalPorts -ne '1-8730,8732-65535') {
    throw 'Phone block scope'
}
$extend=$type.GetMethod('ExcludePort',$flags)
$prior=[System.Collections.Generic.List[int]]::new()
if ($extend.Invoke($null,@($rule,$phone,8732,$true,$prior))) { throw 'Unrecognized gap changed' }
$prior.Add(8731)
if (!$extend.Invoke($null,@($rule,$phone,8732,$true,$prior)) -or $rule.LocalPorts -ne '1-8730,8733-65535') { throw 'Second phone port' }
if ($extend.Invoke($null,@($rule,$phone,8731,$true,$prior))) { throw 'Repeated port repair' }
$allow = New-Object -ComObject HNetCfg.FWRule
$type.GetMethod('ConfigurePhoneRule',$flags).Invoke($null,@($allow,8731))
if ($allow.ApplicationName -ne $phone -or $allow.LocalPorts -ne '8731' -or
    $allow.Direction -ne 1 -or $allow.Protocol -ne 6 -or $allow.Action -ne 1 -or $allow.Profiles -ne 4 -or
    $allow.RemoteAddresses -eq '*' -or $allow.LocalAddresses -ne $allow.RemoteAddresses) { throw 'Phone allow scope' }
Write-Host 'Phone firewall tests passed'

# Replay a rebind without changing any real connection profile.
$profiles = [scriptblock]::Create((New-Object IO.StreamReader($type.Assembly.GetManifestResourceStream('NetworkProfiles'))).ReadToEnd())
$script:adapters = @(
    [pscustomobject]@{InterfaceAlias='ZeroTier One [0123456789abcdef]';DriverDescription='ZeroTier Virtual Port';InterfaceGuid='a'},
    [pscustomobject]@{InterfaceAlias='Ethernet';DriverDescription='Ethernet';InterfaceGuid='b'},
    [pscustomobject]@{InterfaceAlias='Wi-Fi';DriverDescription='Wi-Fi';InterfaceGuid='c'}
)
$script:nets = @(
    [pscustomobject]@{InstanceID='a';InterfaceAlias=$adapters[0].InterfaceAlias;NetworkCategory='Private';Name='Network 4'},
    [pscustomobject]@{InstanceID='b';InterfaceAlias='Ethernet';NetworkCategory='Public';Name='Network 31'},
    [pscustomobject]@{InstanceID='c';InterfaceAlias='Wi-Fi';NetworkCategory='DomainAuthenticated';Name='Office'}
)
function Get-NetAdapter { $script:adapters }
function Get-NetConnectionProfile { $script:nets }
function Start-Sleep { param($Seconds) $script:round++; if ($script:round -gt 8) { throw 'Recovery timed out' } }
function Set-NetConnectionProfile {
    param([Parameter(ValueFromPipeline)]$InputObject,$NetworkCategory)
    process { $script:changes += "$($InputObject.InstanceID)=$NetworkCategory"; $InputObject.NetworkCategory=$NetworkCategory }
}
$script:changes=@()
$script:round=0
$previous=@(& $profiles)
if ($previous.Count -ne 2) { throw 'Unexpected eligible profiles' }
$nets[0].Name='Unidentified network'
$nets[0].NetworkCategory='Public'
$nets[1].NetworkCategory='Private'
& $profiles -Previous $previous
if (($changes -join ',') -ne 'a=Private,b=Public') { throw 'Wrong network recovery' }
$script:round=0
$nets[1].Name='Different network'
$nets[1].NetworkCategory='Public'
$adapters[0].InterfaceAlias=$nets[0].InterfaceAlias='ZeroTier One [fedcba9876543210]'
$nets[0].NetworkCategory='Public'
try { & $profiles -Previous $previous } catch { if ($_.Exception.Message -ne 'Recovery timed out') { throw } }
if ($changes.Count -ne 2) { throw 'Changed an unrelated network' }
Write-Host 'Network profile tests passed'
