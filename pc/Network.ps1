# Upgrade in place on a cold launch only. Directory moves preserve timestamps,
# DPAPI bytes and any unregistered files. Never merge conflicting trees.
function Get-CoDirexDataPath([switch]$Upgrade) {
    $old = Join-Path $env:LOCALAPPDATA 'DirectCodex'
    $current = Join-Path $env:LOCALAPPDATA 'CoDirex'
    $source = $current
    if (Test-Path -LiteralPath $old) {
        if (Test-Path -LiteralPath $current) {
            throw 'Both DirectCodex and CoDirex data folders exist. No files were merged.'
        }
        $source = $old
    }
    if (!$Upgrade) { return $source }

    $files = Join-Path $source 'attachments'
    $nested = Join-Path $files 'v2'
    foreach ($dir in @($source, $files, $nested)) {
        if (!(Test-Path -LiteralPath $dir)) { break }
        $item = Get-Item -Force -LiteralPath $dir
        if (!$item.PSIsContainer -or ($item.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
            throw "Expected an ordinary CoDirex directory: $dir"
        }
    }
    if (Test-Path -LiteralPath $nested) {
        $sessions = @(Get-ChildItem -LiteralPath $nested -Force)
        foreach ($session in $sessions) {
            if (!$session.PSIsContainer -or ($session.Attributes -band [IO.FileAttributes]::ReparsePoint) -or
                $session.Name -notmatch '^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$' -or
                (Test-Path -LiteralPath (Join-Path $files $session.Name))) {
                throw "Cannot safely upgrade attachment folder: $($session.FullName)"
            }
        }
        foreach ($session in $sessions) {
            [IO.Directory]::Move($session.FullName, (Join-Path $files $session.Name))
        }
        [IO.Directory]::Delete($nested, $false)
    }
    if ($source -eq $old) { [IO.Directory]::Move($old, $current) }
    return $current
}

# No settings file means all currently trusted adapters.
function Get-TrustedIPv4 {
    param($Addresses, $Adapters)
    foreach ($ip in $Addresses) {
        if ($ip.AddressState -ne 'Preferred') { continue }
        $parsed = $null
        if (![ipaddress]::TryParse($ip.IPAddress, [ref]$parsed) -or $parsed.AddressFamily -ne 'InterNetwork') { continue }
        if ($parsed.ToString() -ne $ip.IPAddress) { continue }
        $nic = @($Adapters | Where-Object { $_.ifIndex -eq $ip.InterfaceIndex -and $_.Status -eq 'Up' })
        if ($nic.Count -ne 1 -or !$nic[0].InterfaceGuid) { continue }
        # Shared CGNAT space can also belong to an ISP. Ignore user-editable aliases.
        if ($ip.IPAddress -notmatch '^(10\.|172\.(1[6-9]|2[0-9]|3[01])\.|192\.168\.)') {
            $octets = $parsed.GetAddressBytes()
            if ($octets[0] -ne 100 -or $octets[1] -lt 64 -or $octets[1] -gt 127 -or
                $nic[0].InterfaceDescription -notmatch '^Tailscale Tunnel( #\d+)?$') { continue }
        }
        [pscustomobject]@{
            Id = ([guid]$nic[0].InterfaceGuid).ToString()
            Adapter = $ip.InterfaceAlias
            Address = $ip.IPAddress
        }
    }
}

# Settings only needs a snapshot, without loading the NetTCPIP and NetAdapter modules.
function Get-SettingsAdapters {
    $adapters = @()
    $addresses = foreach ($nic in [Net.NetworkInformation.NetworkInterface]::GetAllNetworkInterfaces()) {
        if ($nic.OperationalStatus -ne 'Up') { continue }
        $adapters += [pscustomobject]@{ifIndex=$nic.Id; InterfaceGuid=$nic.Id; InterfaceDescription=$nic.Description; Status='Up'}
        foreach ($ip in $nic.GetIPProperties().UnicastAddresses) {
            if ($ip.Address.AddressFamily -ne 'InterNetwork') { continue }
            [pscustomobject]@{
                InterfaceIndex=$nic.Id
                InterfaceAlias=$nic.Name
                IPAddress=$ip.Address.ToString()
                AddressState=$ip.DuplicateAddressDetectionState.ToString()
            }
        }
    }
    Get-TrustedIPv4 $addresses $adapters
}

function Get-LaunchAddresses($Trusted, $Selection, $Excluded) {
    $Trusted | Where-Object {
        if ($Selection -eq 'all') { $_.Id -notin $Excluded } else { $_.Id -eq $Selection }
    } | Select-Object -ExpandProperty Address -Unique
}

function Get-AdapterPreference($Path) {
    if (!(Test-Path -LiteralPath $Path)) { return [pscustomobject]@{ Default='all'; Excluded=@() } }
    $saved = Get-Content -LiteralPath $Path -Raw | ConvertFrom-Json
    if ($saved.Default -ne 'all') { $saved.Default = ([guid]$saved.Default).ToString() }
    return $saved
}

function Save-AdapterPreference($Path, $Selection, $Excluded) {
    New-Item -ItemType Directory -Force -Path (Split-Path -Parent $Path) | Out-Null
    @{Default=$Selection; Excluded=@($Excluded)} | ConvertTo-Json | Set-Content -LiteralPath $Path -Encoding ASCII
}

function Get-CoDirexDevices([string]$RemoveId) {
    $exe = Join-Path $AppFolder 'CoDirex.exe'
    if ([version](Get-Item -LiteralPath $exe).VersionInfo.ProductVersion -lt [version]'0.1.23') {
        throw 'Restart ChatGPT through CoDirex to finish updating.'
    }
    $command = '--codirex-devices'
    if ($RemoveId) {
        if ($RemoveId -cnotmatch '^[0-9a-f]{32}$') { throw 'Invalid device.' }
        $command = "--codirex-unpair $RemoveId"
    }
    $info = New-Object Diagnostics.ProcessStartInfo
    $info.FileName = $exe
    $info.Arguments = $command
    $info.CreateNoWindow = $true
    $info.UseShellExecute = $false
    $info.RedirectStandardOutput = $true
    $info.StandardOutputEncoding = [Text.Encoding]::UTF8
    $process = [Diagnostics.Process]::Start($info)
    try {
        $output = $process.StandardOutput.ReadToEndAsync()
        if (!$process.WaitForExit(5000) -or $process.ExitCode -ne 0) { throw 'Could not update the device list. Refresh and try again.' }
        $output.Result | ConvertFrom-Json | ForEach-Object { $_ }
    } finally { $process.Dispose() }
}

# Desktop may live in the tray or have no visible window. Count Electron hosts,
# excluding renderers, crash handlers and the standalone Codex CLI.
function Select-CoDirexDesktop($Processes, $Desktop, $AliasPath) {
    foreach ($process in $Processes) {
        if ($process.CommandLine -match '(?:^|\s)"?--type(?:=|\s)') { continue }
        $path = $process.ExecutablePath
        if ($path -eq $Desktop -or $path -eq $AliasPath -or
            $path -match '\\WindowsApps\\OpenAI\.Codex_[^\\]+\\app\\(?:ChatGPT|Codex)\.exe$') {
            $process
        }
    }
}

function Confirm-CoDirexExit($Message) {
    return [System.Windows.Forms.MessageBox]::Show($Message, 'ChatGPT with CoDirex',
        'YesNo', 'Warning', 'Button2') -eq 'Yes'
}

function Assert-CoDirexProcess($process, $instance) {
    $null = $process.Handle
    $owner = (Invoke-CimMethod -InputObject $instance -MethodName GetOwnerSid).Sid
    if (!$owner -or $owner -ne [Security.Principal.WindowsIdentity]::GetCurrent().User.Value -or
        $process.SessionId -ne [Diagnostics.Process]::GetCurrentProcess().SessionId -or
        $process.Path -ne $instance.ExecutablePath -or
        [Math]::Abs(($process.StartTime - $instance.CreationDate).Ticks) -ge 10) {
        throw 'The desktop process changed or could not be verified. Please retry.'
    }
}

function Get-CoDirexSkydive($Instances, [bool]$AllowForce) {
    $sessionId = [Diagnostics.Process]::GetCurrentProcess().SessionId
    $sid = [Security.Principal.WindowsIdentity]::GetCurrent().User.Value
    foreach ($instance in $Instances) {
        if ($instance.Name -notin 'ChatGPT.exe','Codex.exe') { continue }
        $expected = Join-Path (Split-Path -Parent $instance.ExecutablePath) 'resources\skydive\Skydive.exe'
        $filter = "Name='Skydive.exe' AND ParentProcessId=$($instance.ProcessId) AND SessionId=$sessionId"
        foreach ($row in (CimCmdlets\Get-CimInstance Win32_Process -Filter $filter)) {
            if (!$row.CreationDate -or $row.CreationDate -lt $instance.CreationDate) { continue }
            $owner = (Invoke-CimMethod -InputObject $row -MethodName GetOwnerSid -ErrorAction SilentlyContinue).Sid
            if ($owner -ne $sid) { continue }
            $match = [CoDirexSkydive]::Match($row.ProcessId, $row.CreationDate, $expected, $AllowForce)
            if ($match) { $match }
        }
    }
}

function Request-CoDirexExit($Instances, $Status) {
    $ids = ($Instances.ProcessId | Sort-Object) -join ', '
    if (!(Confirm-CoDirexExit "ChatGPT is already running (PID $ids).`n`n$Status`n`nRestart ChatGPT with CoDirex?`n`nCoDirex will close the listed instances and their Skydive companions and force quit any that stay open. Active tasks may stop and unsaved work may be lost.")) { return $false }

    $targets = @()
    $companions = @()
    try {
        foreach ($instance in $Instances) {
            $process = [Diagnostics.Process]::GetProcessById($instance.ProcessId)
            $targets += $process
            # Keep the verified handle through both exit attempts to guard against PID reuse.
            Assert-CoDirexProcess $process $instance
        }
        $companions = @(Get-CoDirexSkydive $Instances $true)
        foreach ($companion in $companions) {
            if (!$companion.CloseCompanion()) { throw 'Skydive did not exit. Restart cancelled.' }
        }
        foreach ($process in $targets) {
            if (!$process.HasExited) { [void]$process.CloseMainWindow() }
        }
        foreach ($process in $targets) {
            if ($process.WaitForExit(4000)) { continue }
            if (!$process.HasExited) { $process.Kill() }
            if (!$process.WaitForExit(5000)) { throw 'ChatGPT did not exit. Restart cancelled.' }
        }
        return $true
    } finally {
        foreach ($companion in $companions) { $companion.Dispose() }
        foreach ($process in $targets) { $process.Dispose() }
    }
}

# Only the package relaunch carrying this launch's exact update token is eligible.
function Test-CoDirexUpdateHost($Hosts, $Path, $Attempt, $Since) {
    if ($Hosts.Count -ne 1 -or $Attempt -notmatch '^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$') { return $false }
    $item = $Hosts[0]
    $token = [regex]::Escape("--codex-update-attempt=$Attempt")
    return $item.ExecutablePath -eq $Path -and $item.CreationDate -ge $Since -and
        $item.CommandLine -match "(?:^|\s)""?$token""?(?:\s|$)"
}

function Get-CoDirexMatchingCore($Bin, $Hash) {
    if (!(Test-Path -LiteralPath $Bin -PathType Container)) { return }
    foreach ($dir in (Get-ChildItem -LiteralPath $Bin -Directory | Sort-Object LastWriteTime -Descending)) {
        $path = Join-Path $dir.FullName 'codex.exe'
        # Desktop may still be writing or replacing its cache during first launch.
        try {
            if ((Get-FileHash -LiteralPath $path -Algorithm SHA256 -ErrorAction Stop).Hash -eq $Hash) { return $path }
        } catch [IO.IOException] { continue }
        catch [System.Management.Automation.ItemNotFoundException] { continue }
        catch {
            if ($_.FullyQualifiedErrorId -notlike 'FileReadError,*') { throw }
        }
    }
}

function Exit-CoDirexUpdateHost($Instance, $State, $Attempt) {
    $process = [Diagnostics.Process]::GetProcessById($Instance.ProcessId)
    try {
        Assert-CoDirexProcess $process $Instance
        # The launcher mutex serializes recovery. Persist the claim before signalling.
        $claim = Join-Path $State 'last-update-attempt.txt'
        if ((Test-Path -LiteralPath $claim) -and (Get-Content -LiteralPath $claim -Raw).Trim() -eq $Attempt) { return $false }
        Set-Content -LiteralPath $claim -Value $Attempt -Encoding ASCII
        $companions = @(Get-CoDirexSkydive @($Instance) $false)
        try {
            if (![CoDirexUpdate]::RequestExit($process)) { return $false }
            foreach ($companion in $companions) {
                if (!$companion.CloseCompanion()) { return $false }
            }
            return $true
        } finally {
            foreach ($companion in $companions) { $companion.Dispose() }
        }
    } finally { $process.Dispose() }
}
