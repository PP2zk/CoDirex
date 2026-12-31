[CmdletBinding()]
param([switch]$Stage, [switch]$TestRelay)
$ErrorActionPreference = 'Stop'
Push-Location $PSScriptRoot
try {
    $dist = Join-Path (Split-Path -Parent $PSScriptRoot) 'dist'
    $exe = Join-Path $dist 'CoDirex.exe'
    if ($Stage) {
        $pending = Join-Path $dist 'pending'
        New-Item -ItemType Directory -Force -Path $pending | Out-Null
        $exe = Join-Path $pending 'CoDirex.exe'
    } elseif (Get-Process -Name CoDirex -ErrorAction SilentlyContinue | Where-Object { $_.Path -eq $exe }) {
        throw 'Finish active work and quit Desktop before replacing the running companion.'
    }
    windres --target=pe-x86-64 -i version.rc -O coff -o version_windows_amd64.syso
    if ($LASTEXITCODE) { throw 'Could not compile the Windows version resource.' }
    & "$PSScriptRoot\history-cache\build.ps1"
    $flags = '-s -w'

    go build -tags historycache -trimpath -ldflags "$flags" -o $exe .
    if ($LASTEXITCODE) { throw 'Could not build the Windows companion.' }
    $version = (Get-Item -LiteralPath $exe).VersionInfo.ProductVersion
    if (!$version) { throw 'Missing Windows version metadata.' }
    if ($Stage) {
        (Get-FileHash -LiteralPath $exe).Hash | Set-Content -LiteralPath "$exe.sha256" -Encoding ASCII
    }
    & "$PSScriptRoot\skydive\Build.ps1" -Test:$TestRelay
    $payload = @("/resource:$dist\skydive\CoDirexSkydive.exe,CoDirexSkydive.exe", '/resource:skydive\NetworkProfiles.ps1,NetworkProfiles', '/resource:PhoneListener.ps1,PhoneListener')
    $compiler = Join-Path $env:WINDIR 'Microsoft.NET\Framework64\v4.0.30319\csc.exe'
    $automation = Join-Path $env:WINDIR 'Microsoft.NET\assembly\GAC_MSIL\System.Management.Automation\v4.0_3.0.0.0__31bf3856ad364e35\System.Management.Automation.dll'
    $wpf = Join-Path (Split-Path $compiler) 'WPF'
    $vs = & "${env:ProgramFiles(x86)}\Microsoft Visual Studio\Installer\vswhere.exe" -latest -products * -find 'MSBuild\Current\Bin\Roslyn\csc.exe' | Select-Object -First 1
    if (!$vs) { throw 'Install Visual Studio Roslyn C# tools.' }
    $submit = "$dist\skydive\CoDirexSubmit.exe"
    & $vs /nologo /deterministic /target:winexe /optimize+ /reference:System.Management.dll /reference:System.Windows.Forms.dll "/reference:$wpf\UIAutomationClient.dll" "/reference:$wpf\UIAutomationTypes.dll" "/reference:$wpf\WindowsBase.dll" "/out:$submit" Desktop.cs skydive\Submit.cs
    if ($LASTEXITCODE) { throw 'Could not compile Skydive submission helper.' }
    $payload += "/resource:$submit,CoDirexSubmit.exe"
    $common = @("/reference:$wpf\WindowsBase.dll", "/reference:$wpf\PresentationCore.dll",
        "/reference:$wpf\PresentationFramework.dll", '/reference:System.Xaml.dll', "/reference:$automation",
        '/resource:Network.ps1,Network', '/nologo', '/target:winexe', '/optimize+')
    & $compiler @common '/resource:Settings.xaml,Settings' /win32icon:CoDirex-Settings.ico "/out:$dist\CoDirexSettings.exe" Desktop.cs SettingsWindow.cs Home.cs HomeSettings.cs /reference:System.Web.Extensions.dll /reference:Microsoft.CSharp.dll
    if ($LASTEXITCODE) { throw 'Could not compile CoDirex Settings.' }
    $launcher = Join-Path $dist 'CoDirexLauncher.exe'
    $target = if ($Stage) { Join-Path $pending 'CoDirexLauncher.exe' } else { $launcher }
    & $compiler @common @payload /reference:Microsoft.CSharp.dll '/resource:Start-CoDirex.ps1,Startup' '/resource:Install-CoDirex.ps1,Install' /win32icon:CoDirex.ico "/out:$target" Desktop.cs Home.cs HomeTray.cs Launcher.cs PairWindow.cs EnhancementTray.cs SkydiveRoute.cs
    if ($LASTEXITCODE) { throw 'Could not compile the Start menu launcher.' }
    if ($TestRelay) {
        & "$env:SystemRoot\System32\WindowsPowerShell\v1.0\powershell.exe" -NoProfile -File "$PSScriptRoot\skydive\tests\firewall.ps1" -Launcher $target
        if ($LASTEXITCODE) { throw 'Skydive firewall tests failed.' }
    }
    if ($Stage) {
        # The tray can keep the previous image mapped until it exits.
        if (Test-Path -LiteralPath $launcher) {
            [IO.File]::Replace($target,$launcher,[System.Management.Automation.Language.NullString]::Value)
        } else { [IO.File]::Move($target,$launcher) }
    }
    Copy-Item -LiteralPath CoDirex.ico,CoDirex-Settings.ico -Destination $dist
    $scripts = @(Get-ChildItem -LiteralPath $dist -File -Recurse -Force | Where-Object Extension -in '.cmd','.ps1')
    if ($scripts.Count) { throw "Unexpected scripts in dist. Review and remove obsolete copies before packaging: $($scripts.Name -join ', ')" }
    Write-Host "Built CoDirex $version at $exe"
} finally {
    Pop-Location
}
