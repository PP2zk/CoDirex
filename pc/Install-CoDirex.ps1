[CmdletBinding()]
param()
$ErrorActionPreference = 'Stop'
$folder = $AppFolder
$launcher = Join-Path $folder 'CoDirexLauncher.exe'
$settings = Join-Path $folder 'CoDirexSettings.exe'
foreach ($file in 'CoDirexLauncher.exe','CoDirexSettings.exe','CoDirex.exe','CoDirex.ico','CoDirex-Settings.ico') {
    if (!(Test-Path -LiteralPath (Join-Path $folder $file) -PathType Leaf)) { throw "Missing $file" }
}
$programs = [Environment]::GetFolderPath('Programs')
$shell = New-Object -ComObject WScript.Shell
foreach ($name in 'ChatGPT with CoDirex','CoDirex Settings') {
    $link = Join-Path $programs "$name.lnk"
    $shortcut = $shell.CreateShortcut($link)
    $isSettings = $name -eq 'CoDirex Settings'
    $target = if ($isSettings) { $settings } else { $launcher }
    $legacy = $isSettings -and $shortcut.TargetPath -eq $launcher -and $shortcut.Arguments -eq '-Settings'
    if ((Test-Path -LiteralPath $link) -and $shortcut.TargetPath -ne $target -and !$legacy) {
        throw "Another shortcut exists at $link"
    }
    $shortcut.TargetPath = $target
    $shortcut.WorkingDirectory = $folder
    $shortcut.Description = $name
    $shortcut.Arguments = ''
    $icon = if ($isSettings) { 'CoDirex-Settings.ico' } else { 'CoDirex.ico' }
    $shortcut.IconLocation = "$(Join-Path $folder $icon),0"
    $shortcut.Save()
    $saved = $shell.CreateShortcut($link)
    if ($saved.TargetPath -ne $target -or $saved.Arguments -ne $shortcut.Arguments -or
        $saved.IconLocation -ne $shortcut.IconLocation) { throw "Shortcut verification failed: $link" }
    Write-Output "Installed $link"
}
