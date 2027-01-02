# Run after building the launcher, in a separate Windows PowerShell process.
$ErrorActionPreference='Stop'
$launcher=(Resolve-Path "$PSScriptRoot\..\dist\CoDirexLauncher.exe").Path
[void][Reflection.Assembly]::LoadFrom($launcher)
. "$PSScriptRoot\Network.ps1"
$root=Join-Path $env:TEMP ("codirex-update-"+[guid]::NewGuid().ToString('N'))
$env:LOCALAPPDATA=$root
$AppFolder=$root
$OriginalModules=$env:PSModulePath
$attempt=[guid]::NewGuid().ToString()
$env:CODIREX_RESUME='1'
$env:CODIREX_SOURCE_VERSION='26.1218.14179.0'
$env:CODIREX_UPDATE_ATTEMPT=$attempt
$fixture=Join-Path $root 'app\ChatGPT.exe'
foreach($folder in 'app\resources\skydive','OpenAI\Codex\bin\test','Microsoft\WindowsApps','CoDirex') {
    [void](New-Item -ItemType Directory -Path (Join-Path $root $folder))
}
$child=$null
try {
    @'
using System;
using System.IO;
using System.Net;
using System.Net.Sockets;
using System.Runtime.InteropServices;
using System.Windows.Forms;
[assembly: System.Reflection.AssemblyFileVersion("0.3.2.0")]
[assembly: System.Reflection.AssemblyInformationalVersion("0.3.2")]
class Fixture {
    [DllImport("kernel32.dll", CharSet=CharSet.Unicode, ExactSpelling=true)]
    static extern int RegisterApplicationRestart(string args, int flags);
    static void Main(string[] args) {
        string root=Environment.GetEnvironmentVariable("LOCALAPPDATA");
        if(args[0]=="--codirex-desktop") {
            string events=Environment.GetEnvironmentVariable("CODEX_DESKTOP_RELAUNCH_OPEN_EVENTS");
            if(events!=null) {
                File.WriteAllText(Path.Combine(root,"events"),events);
                Environment.Exit(41);
            }
            var listener=new TcpListener(IPAddress.Loopback,int.Parse(Environment.GetEnvironmentVariable("CODIREX_PORT")));
            listener.Start();
            File.WriteAllText(Path.Combine(root,"pid"),System.Diagnostics.Process.GetCurrentProcess().Id.ToString());
            File.WriteAllText(Environment.GetEnvironmentVariable("DIRECT_STATUS"),"Ready at "+Environment.GetEnvironmentVariable("DIRECT_BIND"));
            for(int i=0;i<200 && !File.Exists(Path.Combine(root,"done"));i++) System.Threading.Thread.Sleep(100);
            return;
        }
        if(args[0]=="--companion") {
            var window=new Form { Opacity=0 };
            var timer=new Timer {Interval=60000};
            timer.Tick+=(s,e)=>Application.Exit();
            timer.Start();
            window.Shown+=(s,e)=>File.WriteAllText(Path.Combine(root,"sky"),System.Diagnostics.Process.GetCurrentProcess().Id.ToString());
            Application.Run(window);
            File.WriteAllText(Path.Combine(root,"skyClosed"),"returned");
            return;
        }
        System.Diagnostics.Process.Start(Path.Combine(root,@"app\resources\skydive\Skydive.exe"),"--companion");
        if(RegisterApplicationRestart("",11)!=0) return;
        var f=new Form { ShowInTaskbar=false, Opacity=0 };
        var timeout=new Timer {Interval=60000};
        timeout.Tick+=(s,e)=>Application.Exit();
        timeout.Start();
        Application.Run(f);
        File.WriteAllText(Path.Combine(root,"closed"),"returned");
    }
}
'@ | Set-Content "$root\Fixture.cs"
    & "$env:WINDIR\Microsoft.NET\Framework64\v4.0.30319\csc.exe" /nologo /target:winexe "/out:$fixture" "$root\Fixture.cs"
    if ($LASTEXITCODE) { throw 'Fixture compilation failed.' }
    foreach($file in 'app\resources\skydive\Skydive.exe','app\resources\codex.exe','OpenAI\Codex\bin\test\codex.exe','Microsoft\WindowsApps\chatgpt-desktop.exe','CoDirexLauncher.exe','CoDirex.exe') {
        Copy-Item -LiteralPath $fixture -Destination (Join-Path $root $file)
    }
    $bin=Join-Path $root 'OpenAI\Codex\bin'
    $locked=[IO.File]::Open("$bin\test\codex.exe",'Open','ReadWrite','None')
    try {
        if (Get-CoDirexMatchingCore $bin (Get-FileHash $fixture).Hash) {throw 'Locked CLI returned'}
    } finally { $locked.Dispose() }
    $probe=[Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback,0)
    $probe.Start()
    $testPort=$probe.LocalEndpoint.Port
    $probe.Stop()
    function Get-AppxPackage { [pscustomobject]@{Version='26.1218.20922.0';InstallLocation=$root;Status='Ok';PackageFamilyName='OpenAI.Codex_2p2nqsd0c76g0'} }
    function Get-CimInstance($Filter) {
        if ($Filter -like "*Name='ChatGPT.exe'*") {
            if (!$child.HasExited) { CimCmdlets\Get-CimInstance Win32_Process -Filter "ProcessId=$($child.Id)" }
        } elseif (Test-Path "$root\pid") {
            [pscustomobject]@{ProcessId=[int](Get-Content "$root\pid");ExecutablePath="$root\CoDirex.exe";CommandLine='CoDirex.exe app-server'}
        }
    }
    $child=Start-Process -FilePath $fixture -ArgumentList "--codex-update-attempt=$attempt" -PassThru -WindowStyle Hidden
    $row=Get-CimInstance "Name='ChatGPT.exe'"
    if ($row.ExecutablePath -ne $fixture -or $row.ParentProcessId -ne $PID) {throw 'Invalid test process'}
    function Wait-Companion {
        for($i=0; $i -lt 80 -and !(Test-Path "$root\sky"); $i++){ Start-Sleep -Milliseconds 100 }
        $skyId=[int](Get-Content "$root\sky")
        $sky=CimCmdlets\Get-CimInstance Win32_Process -Filter "ProcessId=$skyId"
        if ($sky.ParentProcessId -ne $child.Id -or $sky.ExecutablePath -ne "$root\app\resources\skydive\Skydive.exe") {throw 'Invalid companion'}
        if ([CoDirexSkydive]::Match($skyId,$sky.CreationDate.AddSeconds(-1),$sky.ExecutablePath,$true) -or
            [CoDirexSkydive]::Match($skyId,$sky.CreationDate,$fixture,$true)) {throw 'Accepted changed companion'}
        Get-Process -Id $skyId
    }
    $companion=Wait-Companion
    function Confirm-CoDirexExit($Message) { return $Message.Contains('Skydive') -and $approved }
    $approved=$false
    if ((Request-CoDirexExit @($row) 'Test') -or $companion.HasExited -or $child.HasExited) {throw 'Cancelled restart'}
    $approved=$true
    if (!(Request-CoDirexExit @($row) 'Test') -or !$companion.HasExited -or !(Test-Path "$root\skyClosed")) {throw 'Manual companion exit failed'}
    Remove-Item -LiteralPath "$root\sky","$root\skyClosed"
    if (Test-Path "$root\closed") { Remove-Item -LiteralPath "$root\closed" }
    $child=Start-Process -FilePath $fixture -ArgumentList "--codex-update-attempt=$attempt" -PassThru -WindowStyle Hidden
    $row=Get-CimInstance "Name='ChatGPT.exe'"
    $companion=Wait-Companion
    $since=[DateTime]::Now.AddSeconds(-15)
    if (!(Test-CoDirexUpdateHost @($row) $fixture $attempt $since)) {throw 'Update token not recognized'}
    if ((Test-CoDirexUpdateHost @($row) $fixture ([guid]::NewGuid().ToString()) $since) -or
        (Test-CoDirexUpdateHost @($row,$row) $fixture $attempt $since) -or
        (Test-CoDirexUpdateHost @($row) $fixture $attempt ([DateTime]::Now.AddMinutes(1))) -or
        (Test-CoDirexUpdateHost @($row) 'other.exe' $attempt $since)) {throw 'Unsafe candidate accepted'}
    $claim=Join-Path $root 'CoDirex\last-update-attempt.txt'
    Set-Content $claim $attempt
    if ((Exit-CoDirexUpdateHost $row "$root\CoDirex" $attempt) -or $child.HasExited) { throw 'Repeated claim' }
    Remove-Item -LiteralPath $claim
    $probe.Start()
    try {
        & "$PSScriptRoot\Start-CoDirex.ps1" -Launch -Address 127.0.0.1 -Port $probe.LocalEndpoint.Port
        if ($child.HasExited -or (Test-Path $claim)) {throw 'Ignored occupied port'}
    } finally { $probe.Stop() }
    $env:CODIREX_RESUME='1'
    $env:CODIREX_UPDATE_ATTEMPT=$attempt
    $env:CODEX_DESKTOP_RELAUNCH_OPEN_EVENTS='stale'
    $result=& "$PSScriptRoot\Start-CoDirex.ps1" -Launch -Address 127.0.0.1 -Port $testPort
    $result
    if (!$child.HasExited -or $child.ExitCode -ne 0 -or !(Test-Path "$root\closed") -or !($result -match 'Ready. Listening')) {throw 'Update recovery failed'}
    if (!$companion.HasExited -or !(Test-Path "$root\skyClosed")) {throw 'Update companion exit failed'}
    if ((Get-Content $claim) -ne $attempt) {throw 'Missing claim'}
    $log=Join-Path $root 'CoDirex\restart.log'
    if (!(Select-String -Quiet -Path $log -Pattern 'update ready') -or (Test-Path "$root\events")) {throw 'Invalid recovery state'}
    $client=[Net.Sockets.TcpClient]::new()
    try { $client.Connect('127.0.0.1',$testPort) } finally { $client.Dispose() }
    $bridgeId=[int](Get-Content "$root\pid")
    Set-Content "$root\done" 'stop'
    Wait-Process -Id $bridgeId -Timeout 5 -ErrorAction SilentlyContinue
    Remove-Item -LiteralPath "$root\pid","$root\done"
    $env:CODIREX_RESUME='1'
    $env:CODEX_DESKTOP_RELAUNCH_OPEN_EVENTS='{"filePaths":["test"],"urls":[]}'
    try {
        & "$PSScriptRoot\Start-CoDirex.ps1" -Launch -Address 127.0.0.1 -Port $testPort
        throw 'Fixture failure not detected'
    } catch {
        if (!(Select-String -Quiet -Path $log -Pattern 'exited before readiness code=41')) { throw }
    }
    if ((Get-Content "$root\events" -Raw) -cne $env:CODEX_DESKTOP_RELAUNCH_OPEN_EVENTS) {throw 'Lost launch events'}
    if (Select-String -Quiet -Path $log -Pattern 'filePaths|stale') {throw 'Leaked events'}
    Get-Content $log
    Write-Host 'Graceful exit, TCP recovery, relaunch events and failure diagnostics passed.'
} finally {
    New-Item -ItemType File -Path "$root\done" | Out-Null
    if ($child -and !$child.HasExited) { [void]$child.CloseMainWindow(); [void]$child.WaitForExit(2000) }
    if (Test-Path "$root\pid") { Wait-Process -Id ([int](Get-Content "$root\pid")) -Timeout 5 -ErrorAction SilentlyContinue }
    if ((Split-Path $root -Parent) -eq $env:TEMP -and (Split-Path $root -Leaf) -match '^codirex-update-[a-f0-9]{32}$' -and !(Get-Process | Where-Object Path -like "$root\*")) {
        Remove-Item -LiteralPath $root -Recurse -Force
    }
}
