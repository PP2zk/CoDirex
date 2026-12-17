[CmdletBinding()]
param(
    [string]$Address,
    [ValidateRange(1,65535)][int]$Port = 8731,
    [switch]$ResetPairing,
    [switch]$Launch,
    [switch]$Check
)
$ErrorActionPreference = 'Stop'
$state = Get-CoDirexDataPath
$preference = Join-Path $state 'adapters.json'
$package = Get-AppxPackage -Name OpenAI.Codex | Sort-Object Version -Descending | Select-Object -First 1
if (!$package) { throw 'The Windows desktop package OpenAI.Codex was not found.' }
$app = Join-Path $package.InstallLocation 'app'
$desktop = Join-Path $app 'ChatGPT.exe'
if (!(Test-Path -LiteralPath $desktop)) { $desktop = Join-Path $app 'Codex.exe' }
$aliasPath = Join-Path $env:LOCALAPPDATA 'Microsoft\WindowsApps\chatgpt-desktop.exe'
function Get-DirectServer {
    Get-CimInstance Win32_Process -Filter "SessionId=$session AND (Name='Direct.exe' OR Name='Direct-0.1.1.exe' OR Name='CoDirex.exe' OR Name LIKE 'CoDirex-%.exe')" |
        Where-Object { $_.CommandLine -match '(^|\s)app-server(\s|$)' }
}
$session = [System.Diagnostics.Process]::GetCurrentProcess().SessionId
function Get-CoDirexDesktop {
    $candidates = Get-CimInstance Win32_Process -Filter "SessionId=$session AND (Name='ChatGPT.exe' OR Name='Codex.exe' OR Name='chatgpt-desktop.exe')"
    Select-CoDirexDesktop $candidates $desktop $aliasPath
}
function Get-ListenerStatus {
    $status = 'CoDirex is not listening. Your phone cannot connect.'
    try {
        $servers = @(Get-DirectServer)
        if ($servers.Count) {
            $listeners = @(Get-NetTCPConnection -State Listen | Where-Object { $_.OwningProcess -in $servers.ProcessId })
            if ($listeners.Count) {
                $ports = ($listeners.LocalPort | Sort-Object -Unique) -join ', '
                $status = "CoDirex is listening on port(s) $ports."
            }
        }
    } catch { $status = 'Could not check the CoDirex listener.' }
    return $status
}
function Assert-DesktopStopped($Instances) {
    if (!$Instances.Count) { return }
    $ids = ($Instances.ProcessId | Sort-Object) -join ', '
    throw "ChatGPT is already running (PID $ids). No new instance was started.`n`n$(Get-ListenerStatus)`n`nSave your work and quit ChatGPT completely before trying again."
}
$running = @(Get-CoDirexDesktop)
if (!$Check -and ($ResetPairing -or !$OfferRestart)) { Assert-DesktopStopped $running }
$preferences = Get-AdapterPreference $preference
$selection = $preferences.Default
$ips = @(Get-NetIPAddress -AddressFamily IPv4 -AddressState Preferred | Sort-Object InterfaceIndex)
$trusted = @(Get-TrustedIPv4 $ips (Get-NetAdapter -IncludeHidden))
$addresses = @(Get-LaunchAddresses $trusted $selection $preferences.Excluded)
if ($Address) {
    if ($Address -ne '127.0.0.1' -and $Address -notin @($trusted | Select-Object -ExpandProperty Address)) {
        throw 'Choose an active private or Tailscale IPv4 address.'
    }
    $addresses = @($Address)
}
$bundledHash = (Get-FileHash -LiteralPath (Join-Path $app 'resources\codex.exe') -Algorithm SHA256).Hash
$bin = Join-Path $env:LOCALAPPDATA 'OpenAI\Codex\bin'
$core = Get-ChildItem -LiteralPath $bin -Directory | Sort-Object LastWriteTime -Descending |
    ForEach-Object { Join-Path $_.FullName 'codex.exe' } |
    Where-Object { (Test-Path -LiteralPath $_ -PathType Leaf) -and (Get-FileHash -LiteralPath $_ -Algorithm SHA256).Hash -eq $bundledHash } |
    Select-Object -First 1
if (!$core) { throw 'Open the desktop app normally once to prepare the matching Codex CLI, then quit and retry.' }
$bridge = Join-Path $AppFolder 'CoDirex.exe'
foreach ($path in @($desktop, $core, $bridge, $aliasPath)) {
    if (!(Test-Path -LiteralPath $path -PathType Leaf)) { throw "Missing executable $path" }
}
$bridge = (Resolve-Path -LiteralPath $bridge).Path
$pending = Join-Path (Split-Path -Parent $bridge) 'pending\CoDirex.exe'
$applyPending = $false
if (Test-Path -LiteralPath $pending -PathType Leaf) {
    $nextVersion = (Get-Item -LiteralPath $pending).VersionInfo.ProductVersion
    $installed = (Get-Item -LiteralPath $bridge).VersionInfo.ProductVersion
    if ([version]$nextVersion -gt [version]$installed -or
        ([version]$nextVersion -eq [version]$installed -and (Get-FileHash -LiteralPath $pending).Hash -ne (Get-FileHash -LiteralPath $bridge).Hash)) {
        $applyPending = $true
        if ((Get-FileHash -LiteralPath $pending).Hash -ne (Get-Content -LiteralPath "$pending.sha256" -Raw).Trim()) {
            throw 'Pending companion checksum mismatch. Rebuild the update before launching.'
        }
        if ($Check) { Write-Output "Pending update: $installed -> $nextVersion" }
    }
}
if (!$Check -and !$ResetPairing) {
    if ($env:CODEX_APP_SERVER_WS_URL) { throw 'A custom desktop WebSocket server is configured. CoDirex needs the local desktop CLI.' }
    if ($running.Count) {
        if (!$addresses.Count) { throw 'ChatGPT is already running. Select a trusted network in CoDirex settings before restarting.' }
        if (!(Request-CoDirexExit $running (Get-ListenerStatus))) { return }
        $running = @(Get-CoDirexDesktop)
        Assert-DesktopStopped $running
        for ($i = 0; $i -lt 40; $i++) {
            if (!@(Get-DirectServer).Count -and !(Get-Process -Name CoDirex -ErrorAction SilentlyContinue |
                Where-Object { $_.Path -eq $bridge -and $_.SessionId -eq $session })) { break }
            Start-Sleep -Milliseconds 250
        }
        if ($i -eq 40) { throw 'The previous CoDirex service is still exiting. Wait and retry.' }
    }
    if ($applyPending) {
        if (Get-Process -Name CoDirex -ErrorAction SilentlyContinue | Where-Object { $_.Path -eq $bridge }) {
            throw 'The previous companion is still running. Wait for Desktop to quit and retry.'
        }
        if ((Get-FileHash -LiteralPath $pending).Hash -ne (Get-Content -LiteralPath "$pending.sha256" -Raw).Trim()) {
            throw 'Pending companion checksum mismatch. Rebuild the update before launching.'
        }
        [IO.File]::Replace($pending, $bridge, [System.Management.Automation.Language.NullString]::Value)
    }
}
$version = (Get-Item -LiteralPath $bridge).VersionInfo.ProductVersion
$launcherVersion = (Get-Item -LiteralPath (Join-Path $AppFolder 'CoDirexLauncher.exe')).VersionInfo.ProductVersion
Write-Output "Launcher $launcherVersion  /  CoDirex $version  /  Desktop $($package.Version)"
if ($Check) {
    Write-Output "Next launch: $bridge"
    Write-Output "Desktop instances: $($running.Count)"
    foreach ($instance in $running) { Write-Output "ChatGPT PID $($instance.ProcessId)" }
    Write-Output "CLI: $(& $core --version)"
    $servers = @(Get-DirectServer)
    if (!$servers.Count) { Write-Output 'No CoDirex app-server process.' }
    foreach ($server in $servers) {
        $listeners = @(Get-NetTCPConnection -State Listen -OwningProcess $server.ProcessId -ErrorAction SilentlyContinue)
        Write-Output "Adapter: $($server.ExecutablePath)   PID $($server.ProcessId)"
        if (!$listeners.Count) { Write-Output 'No listening port. Finish your work, quit Desktop and launch CoDirex again.' }
        foreach ($listener in $listeners) { Write-Output "Listening on $($listener.LocalAddress):$($listener.LocalPort)" }
    }
    Write-Output "Default adapter: $selection"
    Write-Output "Selected addresses: $($addresses -join ', ')"
    $trusted | Format-Table Adapter,Address
    return
}
Assert-DesktopStopped @(Get-CoDirexDesktop)
if (!$ResetPairing) {
    if ([version]$version -lt [version]'0.1.46') { throw 'Update CoDirex.exe before upgrading the data folder.' }
    if ((Split-Path -Leaf $state) -eq 'DirectCodex' -or (Test-Path -LiteralPath (Join-Path $state 'attachments\v2'))) {
        if (@(Get-DirectServer).Count) { throw 'Wait for the previous CoDirex service to exit before upgrading.' }
    }
    $state = Get-CoDirexDataPath -Upgrade
}
$pair = Join-Path $state 'pair.bin'
if ($ResetPairing) {
    if (Test-Path -LiteralPath $pair -PathType Leaf) {
        Add-Type -AssemblyName Microsoft.VisualBasic
        $answer = [Microsoft.VisualBasic.Interaction]::InputBox('Revoke ALL paired devices and replace the PC certificate? Type RESET', 'CoDirex', '', -1, -1)
        if ($answer -cne 'RESET') { Write-Output 'Pairing kept.'; return }
        Remove-Item -LiteralPath $pair
        Write-Output 'All pairings removed. Forget this computer on each phone before pairing again.'
    } else { Write-Output 'No paired devices.' }
    return
}
if (!$addresses.Count) {
    if ($Launch) {
        $env:PSModulePath = $OriginalModules
        Start-Process -FilePath $aliasPath
        Add-Type -AssemblyName PresentationFramework
        [void][Windows.MessageBox]::Show('ChatGPT opened without phone access. No selected trusted network is available. Check CoDirex settings.', 'CoDirex')
        return
    }
    throw 'No selected trusted adapter is available. Run CoDirexLauncher.exe -Settings.'
}
$endpoint = ($addresses | ForEach-Object { "$($_):$Port" }) -join ','
New-Item -ItemType Directory -Force -Path $state | Out-Null
$status = Join-Path $state ("startup-" + [guid]::NewGuid().ToString('N') + ".txt")
$start = New-Object System.Diagnostics.ProcessStartInfo
$start.FileName = $bridge
$start.Arguments = '--codirex-desktop'
$start.CreateNoWindow = $true
$start.WorkingDirectory = $env:USERPROFILE
$start.UseShellExecute = $false
$env:PSModulePath = $OriginalModules
$start.EnvironmentVariables['CODEX_CLI_PATH'] = $bridge
$start.EnvironmentVariables['DIRECT_REAL_CLI'] = $core
$start.EnvironmentVariables['DIRECT_BIND'] = $endpoint
$start.EnvironmentVariables['DIRECT_STATUS'] = $status
Assert-DesktopStopped @(Get-CoDirexDesktop)
Write-Output "Starting the desktop app ..."
$process = [System.Diagnostics.Process]::Start($start)
for ($n=0; $n -lt 180; $n++) {
    Start-Sleep -Milliseconds 250
    if (Test-Path -LiteralPath $status -PathType Leaf) {
        $message = (Get-Content -LiteralPath $status -Raw -Encoding UTF8)
        if (!$message) { continue }
        Remove-Item -LiteralPath $status
        if ($message.Trim() -ne "Ready at $endpoint") { throw $message }
        Write-Output "Ready. Listening on port $Port. Run CoDirexLauncher.exe -Check for details."
        return
    }
}
$server = Get-DirectServer | Where-Object { $_.ExecutablePath -eq $bridge } | Select-Object -First 1
if (!$server) { throw 'Desktop did not start the CoDirex app-server adapter or it exited. Check Desktop for errors and run CoDirexLauncher.exe -Check.' }
throw "CoDirex is running (PID $($server.ProcessId)) but did not report readiness at $endpoint within 45 seconds. Run CoDirexLauncher.exe -Check to inspect the listener."
