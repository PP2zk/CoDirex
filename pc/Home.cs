using System;
using System.Diagnostics;
using System.IO;
using System.Linq;
using System.Management.Automation;
using System.Threading;
using System.Xml.Linq;

internal sealed class Home {
    internal static readonly string Bin = AppDomain.CurrentDomain.BaseDirectory;
    internal static readonly string Root = Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "CoDirex", "instances");
    internal static string Launcher { get { return Path.Combine(Bin, "CoDirexLauncher.exe"); } }
    internal string Id = Guid.NewGuid().ToString("N"), Name, Folder, Cli;
    internal int Port;
    internal bool Local;
    internal string State { get { return Path.Combine(Root, Id); } }
    internal string Status { get { return Path.Combine(State, "status.txt"); } }
    internal string Signal { get { return @"Local\CoDirex.Home." + Id; } }
    internal string Config { get { return Path.Combine(Root, Id+".xml"); } }
    internal string Address { get { return Local ? "Local only" : "Trusted adapters"; } }
    public override string ToString() { return Name + "   ·   " + Port; }

    internal static string FindCli() {
        var npm = Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.ApplicationData), @"npm\node_modules\@openai\codex");
        if (Directory.Exists(npm)) {
            var exe = Directory.EnumerateFiles(npm,"codex.exe",SearchOption.AllDirectories).FirstOrDefault();
            if (exe != null) return exe;
        }
        return "";
    }

    internal static Home Load(string id) {
        Guid key;
        if (!Guid.TryParseExact(id,"N",out key)) throw new ArgumentException("Invalid instance ID.");
        var x = XElement.Load(Path.Combine(Root,key.ToString("N")+".xml"));
        return new Home { Id=key.ToString("N"), Name=(string)x.Element("Name"), Folder=(string)x.Element("Home"),
            Cli=(string)x.Element("Cli"), Port=(int)x.Element("Port"), Local=(bool)x.Element("Local") };
    }

    internal static Home[] All() {
        if (!Directory.Exists(Root)) return new Home[0];
        return Directory.GetFiles(Root,"*.xml").Select(f=>Load(Path.GetFileNameWithoutExtension(f))).OrderBy(h=>h.Name).ToArray();
    }

    internal void Validate() {
        if (String.IsNullOrWhiteSpace(Name) || Name.Length>40 || Name.IndexOfAny(Path.GetInvalidFileNameChars())>=0)
            throw new ArgumentException("Enter a valid name up to 40 characters.");
        if (!Path.IsPathRooted(Folder) || !File.Exists(Path.Combine(Folder,"config.toml")))
            throw new ArgumentException("Choose an existing Codex home containing config.toml.");
        Folder=Path.GetFullPath(Folder).TrimEnd('\\');
        if (String.Equals(Folder,Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.UserProfile),".codex"),StringComparison.OrdinalIgnoreCase))
            throw new ArgumentException("Choose a non-default Codex home.");
        if (!Path.IsPathRooted(Cli) || !File.Exists(Cli) || !String.Equals(Path.GetFileName(Cli),"codex.exe",StringComparison.OrdinalIgnoreCase))
            throw new ArgumentException("Choose the installed codex.exe.");
        if (Port<1 || Port>65535 || Port==8731) throw new ArgumentException("Choose a port from 1 to 65535 other than 8731.");
        if (All().Any(h=>h.Id!=Id && (h.Port==Port || String.Equals(h.Name,Name,StringComparison.OrdinalIgnoreCase)
            || String.Equals(h.Folder,Folder,StringComparison.OrdinalIgnoreCase))))
            throw new ArgumentException("Use a unique name, home and port.");
    }

    internal void Save() {
        Validate();
        if (Running) throw new InvalidOperationException("Stop the instance before editing.");
        if (File.Exists(Config) && !String.Equals(Load(Id).Folder, Folder,StringComparison.OrdinalIgnoreCase))
            throw new InvalidOperationException("Create a new instance for a different home to keep pairing separate.");
        Directory.CreateDirectory(State);
        var tmp=Config+"."+Guid.NewGuid().ToString("N")+".tmp";
        try {
            new XElement("Instance",new XElement("Name",Name),new XElement("Home",Folder),new XElement("Cli",Cli),
                new XElement("Port",Port),new XElement("Local",Local)).Save(tmp);
            if (File.Exists(Config)) File.Replace(tmp,Config,null); else File.Move(tmp,Config);
        } finally { File.Delete(tmp); }
    }

    internal bool Running {
        get {
            EventWaitHandle handle;
            if (!EventWaitHandle.TryOpenExisting(Signal,out handle)) return false;
            handle.Dispose();
            return true;
        }
    }
    internal void Stop() { using(var e=EventWaitHandle.OpenExisting(Signal)) e.Set(); }

    internal string Bind() {
        if (Local) return "127.0.0.1:"+Port;
        using(var ps=PowerShell.Create()) {
            ps.AddScript("$ErrorActionPreference='Stop'\n"+Desktop.Resource("Network")+
                "\n$p=Get-AdapterPreference (Join-Path (Get-CoDirexDataPath) 'adapters.json')\nGet-LaunchAddresses @(Get-SettingsAdapters) $p.Default $p.Excluded");
            var ips=ps.Invoke<string>();
            if (ps.HadErrors || ips.Count==0) throw new InvalidOperationException("No selected trusted IPv4 adapter is available.");
            return String.Join(",",ips.Select(ip=>ip+":"+Port));
        }
    }

    internal ProcessStartInfo Bridge(string args) {
        var start=new ProcessStartInfo(Path.Combine(Bin,"CoDirex.exe"),args) {
            UseShellExecute=false, CreateNoWindow=true, WorkingDirectory=State
        };
        var env=start.EnvironmentVariables;
        foreach(string k in env.Keys.Cast<string>().ToArray())
            if (k.StartsWith("DIRECT_") || k.StartsWith("CODIREX_") || k=="CODEX_THREAD_ID" || k=="CODEX_CLI_PATH") env.Remove(k);
        if(args=="--codirex-home") {
            env["DIRECT_HOME_STATE"]=State;
            env["CODEX_HOME"]=env["CODEX_SQLITE_HOME"]=Folder;
            env["DIRECT_BIND"]=Bind();
            env["DIRECT_STATUS"]=Status;
            env["DIRECT_REAL_CLI"]=Cli;
            env["CODIREX_NATIVE_INDEX"]="off";
            start.RedirectStandardInput=true;
        } else env["LOCALAPPDATA"]=State;
        return start;
    }
}
