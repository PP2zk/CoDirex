$ErrorActionPreference='Stop'
$work=Join-Path $PSScriptRoot '..\..\.inspect'
$zip=Join-Path $work 'detours401.zip'
if ((Get-FileHash -LiteralPath $zip).Hash -ne '5AB84EB08FB9BEFEB16FFD04CA283731B1E0E1E53B1947CE7868D4B9654E43FC') { throw 'Check the Detours 4.0.1 source archive.' }
$vs=& "${env:ProgramFiles(x86)}\Microsoft Visual Studio\Installer\vswhere.exe" -latest -products * -requires Microsoft.VisualStudio.Component.VC.Tools.x86.x64 -property installationPath
if (!$vs) {throw 'Install MSVC x64 and the Windows SDK.'}
Push-Location $work
try {
    tar.exe -xf detours401.zip
    if ($LASTEXITCODE) {throw 'Detours extraction failed'}
    @"
@echo off
call "$vs\VC\Auxiliary\Build\vcvars64.bat" || exit /b 1
set DETOURS_TARGET_PROCESSOR=X64
cd Detours-4.0.1\src
nmake || exit /b 1
cd ..
cl /nologo /std:c++17 /MT /O2 /EHsc /Iinclude "$PSScriptRoot\launch.cpp" lib.X64\detours.lib /link /out:"$PSScriptRoot\launch.bin" || exit /b 1
cl /nologo /std:c++17 /MT /O2 /EHsc /LD /Iinclude "$PSScriptRoot\cache.cpp" lib.X64\detours.lib /link /implib:cache.lib /out:"$PSScriptRoot\cache.bin"
"@ | Set-Content history-build.cmd -Encoding ascii
    .\history-build.cmd
    if ($LASTEXITCODE) {throw 'History helper build failed'}
} finally { Pop-Location }
