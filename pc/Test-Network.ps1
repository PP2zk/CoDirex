$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'Network.ps1')
$lan = [guid]::NewGuid().ToString()
$vpn = [guid]::NewGuid().ToString()
$adapters = @(
    [pscustomobject]@{ifIndex=1; Status='Up'; InterfaceGuid=$lan}
    [pscustomobject]@{ifIndex=2; Status='Up'; InterfaceGuid=$vpn}
    [pscustomobject]@{ifIndex=3; Status='Disconnected'; InterfaceGuid=[guid]::NewGuid()}
)
function New-TestAddress($ip,$index=1) {
    [pscustomobject]@{IPAddress=$ip; InterfaceAlias="Test $index"; InterfaceIndex=$index; AddressState='Preferred'; NetworkCategory='Public'; IPv4Connectivity='Internet'}
}
$addresses = @(
    New-TestAddress '192.168.1.3'
    New-TestAddress '192.168.1.3'
    New-TestAddress '10.1.2.3' 2
    New-TestAddress '172.31.255.2' 2
    New-TestAddress '192.168.1.10' 3
    New-TestAddress '172.32.1.2'
    New-TestAddress '172.15.1.2'
    New-TestAddress '127.0.0.1'
    New-TestAddress '169.254.0.1'
    New-TestAddress '10.0.0.302'
    New-TestAddress '0.0.0.0'
    New-TestAddress '8.8.8.8'
)
$trusted = @(Get-TrustedIPv4 $addresses $adapters)
$tail = [guid]::NewGuid().ToString()
$tunnel = [pscustomobject]@{ifIndex=4; Status='Up'; InterfaceGuid=$tail; InterfaceDescription='Tailscale Tunnel'}
$carrier = New-TestAddress '100.80.1.2'
$carrier.InterfaceAlias = 'Tailscale'
$shared = @(
    $carrier
    New-TestAddress '100.63.255.255' 4
    New-TestAddress '100.64.0.1' 4
    New-TestAddress '100.127.255.254' 4
    New-TestAddress '100.128.0.0' 4
    New-TestAddress '8.8.8.8' 4
)
$both = @(Get-TrustedIPv4 ($addresses + $shared) ($adapters + $tunnel))
if ((Get-LaunchAddresses $both $tail @()) -join ',' -ne '100.64.0.1,100.127.255.254') { throw 'Tailscale selection' }
if ((Get-LaunchAddresses $both 'all' @($tail)) -join ',' -ne '192.168.1.3,10.1.2.3,172.31.255.2') { throw 'CGNAT or exclusion' }
$tunnel.InterfaceDescription = 'Tailscale Tunnel #2'
if (@(Get-TrustedIPv4 $shared ($adapters + $tunnel)).Count -ne 2) { throw 'Numbered tunnel' }
$tunnel.Status = 'Disconnected'
if (@(Get-TrustedIPv4 $shared ($adapters + $tunnel)).Count) { throw 'Inactive tunnel' }
$path = Join-Path ([IO.Path]::GetTempPath()) ("codirex-test-" + [guid]::NewGuid() + '.json')
if ((Get-AdapterPreference $path).Default -ne 'all') { throw 'Unexpected default' }
if ((Get-LaunchAddresses $trusted 'all' @()) -join ',' -ne '192.168.1.3,10.1.2.3,172.31.255.2') { throw 'Scope mismatch' }
try {
    Save-AdapterPreference $path 'all' @($vpn)
    $saved = Get-AdapterPreference $path
    if ((Get-LaunchAddresses $trusted $saved.Default $saved.Excluded) -join ',' -ne '192.168.1.3') { throw 'Exclusion' }
    Save-AdapterPreference $path $lan @()
    $saved = Get-AdapterPreference $path
    $changed = @(Get-TrustedIPv4 @(New-TestAddress '192.168.1.9') $adapters)
    if ((Get-LaunchAddresses $changed $saved.Default @()) -ne '192.168.1.9') { throw 'DHCP change' }
    if (@(Get-LaunchAddresses $changed $vpn @()).Count) { throw 'Unexpected fallback' }
} finally {
    if (Test-Path -LiteralPath $path) { Remove-Item -LiteralPath $path }
}
Write-Host 'Adapter tests passed.'

$desktop = 'C:\Program Files\WindowsApps\OpenAI.Codex_current\app\ChatGPT.exe'
$aliasPath = 'C:\Users\Test\AppData\Local\Microsoft\WindowsApps\chatgpt-desktop.exe'
$helpers = @(
    [pscustomobject]@{ExecutablePath=$desktop;CommandLine='"ChatGPT.exe" --type=renderer'}
    [pscustomobject]@{ExecutablePath='C:\cli\codex.exe';CommandLine='codex app-server'}
)
if (@(Select-CoDirexDesktop $helpers $desktop $aliasPath).Count) { throw 'Helper blocked launch' }
$hosts = $helpers + @(
    [pscustomobject]@{ProcessId=1;ExecutablePath=$desktop;CommandLine='"ChatGPT.exe"';MainWindowHandle=0}
    [pscustomobject]@{ProcessId=2;ExecutablePath=$desktop.Replace('_current','_old');CommandLine='"ChatGPT.exe"'}
    [pscustomobject]@{ProcessId=3;ExecutablePath=$aliasPath;CommandLine=$aliasPath}
)
$selected = @(Select-CoDirexDesktop $hosts $desktop $aliasPath)
if (($selected.ProcessId -join ',') -ne '1,2,3') { throw 'Missing desktop instance' }
Write-Host 'Desktop instance checks passed.'

# Only exercise exit on a windowless child created by this test.
function Confirm-CoDirexExit($Message) {
    if (!$answers.Count) { throw "Unexpected prompt: $Message" }
    if ($Message -notmatch 'force quit' -or $Message -notmatch 'unsaved work' -or !$Message.Contains([string]$child.Id)) {
        throw 'Restart prompt must identify the target and warn about forced exit and data loss'
    }
    return $answers.Dequeue()
}
$child = Start-Process -FilePath powershell.exe -ArgumentList '-NoProfile -Command "Start-Sleep -Seconds 30"' -WindowStyle Hidden -PassThru
try {
    $row = Get-CimInstance Win32_Process -Filter "ProcessId=$($child.Id)"
    if (!$row -or $row.ParentProcessId -ne $PID -or $row.CommandLine -notmatch 'Start-Sleep -Seconds 30') { throw 'Wrong fixture' }
    $answers = New-Object System.Collections.Queue
    $answers.Enqueue($false)
    if ((Request-CoDirexExit @($row) 'Test') -or $child.HasExited) { throw 'Cancel failed' }
    $answers.Enqueue($true)
    $row | Add-Member -Force -NotePropertyName CreationDate -NotePropertyValue ($row.CreationDate.AddSeconds(-1))
    try { Request-CoDirexExit @($row) 'Test'; throw 'Accepted stale PID' }
    catch { if ($_.Exception.Message -notmatch 'could not be verified') { throw } }
    $row = Get-CimInstance Win32_Process -Filter "ProcessId=$($child.Id)"
    $answers.Enqueue($true)
    if (!(Request-CoDirexExit @($row) 'Test') -or !$child.HasExited -or $answers.Count) { throw 'Restart failed' }
} finally {
    if (!$child.HasExited) { $child.Kill() }
    $child.Dispose()
}
Write-Host 'Restart confirmation checks passed.'
