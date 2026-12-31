# Verify the actual listener again inside the elevated process. The caller
# cannot supply a program path, port or subnet to the firewall operation.
$ErrorActionPreference = 'Stop'
$exe = Join-Path $AppFolder 'CoDirex.exe'
$session = [Diagnostics.Process]::GetCurrentProcess().SessionId
$servers = @(Get-CimInstance Win32_Process -Filter "Name='CoDirex.exe' AND SessionId=$session" |
    Where-Object {
        if ($_.ExecutablePath -ne $exe) { return $false }
        if ($HomeProcess) { return $_.ProcessId -eq $HomeProcess -and $_.CommandLine -match '\s--codirex-home$' }
        return $_.CommandLine -match '(^|\s)app-server(\s|$)'
    })
if (!$servers.Count) { return }
$public = @(Get-NetConnectionProfile | Where-Object NetworkCategory -eq Public)
$trusted = @(Get-SettingsAdapters | Where-Object { ('{' + $_.Id + '}') -in $public.InstanceID })
if (!$trusted.Count) { return }
$addresses = @($trusted | Select-Object -ExpandProperty Address)
$ports = @(Get-NetTCPConnection -State Listen | Where-Object {
    $_.OwningProcess -in $servers.ProcessId -and $_.LocalAddress -in $addresses
} | Select-Object -ExpandProperty LocalPort -Unique)
if ($ports.Count -eq 1) { [string]$ports[0] }
