param([string]$Cache = "$env:LOCALAPPDATA\CoDirex-build", [switch]$Test)
$ErrorActionPreference = 'Stop'
$root = Split-Path (Split-Path $PSScriptRoot)
$out = Join-Path $root 'dist\skydive'
$work = Join-Path $root '.inspect\skydive-build'
$vs = & "${env:ProgramFiles(x86)}\Microsoft Visual Studio\Installer\vswhere.exe" -latest -products * -requires Microsoft.VisualStudio.Component.VC.Tools.x86.x64 -property installationPath
if (!$vs) { throw 'Install MSVC x64 tools, ATL and Windows SDK.' }
New-Item -ItemType Directory -Force $out,$work | Out-Null
function Expand-Verified($name,$hash,$member) {
    $file=Join-Path $Cache $name
    if ((Get-FileHash -LiteralPath $file).Hash -ne $hash) { throw "Unexpected $name checksum" }
    tar.exe -xf $file -C $work @member
    if ($LASTEXITCODE) { throw "Cannot extract $name" }
}
Expand-Verified sdk.zip 3B87260255885FDB39FEC0CC7AA46D907B26F9A642869FBDEDA320B2449CBCC0 @()
Expand-Verified gsl.zip F694E7B0F3DEBC0C55FE138EFB5DD9F5C402989C0DC04E8A74AFC9C155CB66B9 @()
$src=$work
Push-Location $src
try {
    (Get-Content "$PSScriptRoot\..\version.rc" -Raw).Replace('CoDirex desktop companion','CoDirex Skydive relay').Replace('CoDirex.exe','CoDirexSkydive.exe') | Set-Content relay.rc -Encoding ASCII
    $commands = @(
        '@echo off'
        'chcp 65001 >nul'
        "@call ""$vs\VC\Auxiliary\Build\vcvars64.bat"" >nul || exit /b 1"
        "rc /nologo /fo relay.res relay.rc || exit /b 1"
        "cl /utf-8 /nologo /O2 /MT /EHsc /std:c++17 /Brepro /D_LIB /D_ENABLE_EXTENDED_ALIGNED_STORAGE /DUNICODE /D_UNICODE /DNOMINMAX /I GSL-4.2.0/include /I ndisapi-3.6.2/examples/cpp/socksify ""$PSScriptRoot\relay.cpp"" ndisapi-3.6.2/ndisapi/ndisapi.cpp relay.res /Fe:CoDirexSkydive.exe /link /Brepro ws2_32.lib winhttp.lib iphlpapi.lib advapi32.lib ntdll.lib version.lib ole32.lib oleaut32.lib shlwapi.lib /SUBSYSTEM:WINDOWS /ENTRY:wmainCRTStartup || exit /b 1"
    )
    $commands += "cl /utf-8 /nologo /O2 /MT /EHsc /std:c++17 /LD ""$PSScriptRoot\gate.cpp"" winhttp.lib ws2_32.lib iphlpapi.lib advapi32.lib /Fe:CoDirexRoute.dll || exit /b 1"
    if ($Test) {
        $commands += "cl /utf-8 /nologo /O2 /MT /EHsc /std:c++17 /Brepro /D_LIB /D_ENABLE_EXTENDED_ALIGNED_STORAGE /DUNICODE /D_UNICODE /DNOMINMAX /I GSL-4.2.0/include /I ndisapi-3.6.2/examples/cpp/socksify ""$PSScriptRoot\tests\flows.cpp"" ndisapi.obj /Fe:flows.exe /link /Brepro ws2_32.lib winhttp.lib iphlpapi.lib advapi32.lib ntdll.lib version.lib ole32.lib oleaut32.lib shlwapi.lib /ENTRY:mainCRTStartup && flows.exe || exit /b 1"
        $commands += "cl /utf-8 /nologo /O2 /MT /LD ""$PSScriptRoot\tests\check.c"" ws2_32.lib || exit /b 1"
        $commands += "python ""$PSScriptRoot\tests\check.py"" || exit /b 1"
        $commands += "cl /utf-8 /nologo /O2 /MT /EHsc /std:c++17 ""$PSScriptRoot\tests\route.cpp"" winhttp.lib ws2_32.lib iphlpapi.lib && route.exe || exit /b 1"
    }
    [IO.File]::WriteAllLines((Join-Path $src compile.cmd), [string[]]$commands, (New-Object Text.UTF8Encoding($false)))
    & .\compile.cmd
    if ($LASTEXITCODE) { throw 'Skydive build or tests failed' }
    Copy-Item CoDirexRoute.dll "$root\dist\CoDirexRoute.dll"
    Copy-Item CoDirexSkydive.exe $out
    Copy-Item ndisapi-3.6.2\LICENSE "$out\NDISAPI-LICENSE.txt"
    Copy-Item GSL-4.2.0\LICENSE "$out\GSL-LICENSE.txt"
} finally { Pop-Location }
