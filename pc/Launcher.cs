using System;
using System.IO;
using System.Management.Automation;
using System.Management.Automation.Runspaces;
using System.Reflection;
using System.Threading;
using System.Runtime.InteropServices;
using System.Windows.Forms;

[assembly: AssemblyTitle("ChatGPT with CoDirex")]

// Register only the verified Electron host, never files, services or a process tree.
public static class CoDirexUpdate {
    [StructLayout(LayoutKind.Sequential, Pack = 4)]
    struct UniqueProcess { public int Id; public long Created; }

    [DllImport("rstrtmgr.dll", CharSet = CharSet.Unicode, ExactSpelling = true)]
    static extern int RmStartSession(out uint session, int flags, System.Text.StringBuilder key);
    [DllImport("rstrtmgr.dll")]
    static extern int RmEndSession(uint session);
    [DllImport("rstrtmgr.dll")]
    static extern int RmRegisterResources(uint session, int files, IntPtr paths, int count,
        ref UniqueProcess process, int services, IntPtr names);
    [DllImport("rstrtmgr.dll")]
    static extern int RmShutdown(uint session, int flags, IntPtr callback);

    [DllImport("kernel32.dll", ExactSpelling = true)]
    static extern int GetApplicationRestartSettings(IntPtr process, System.Text.StringBuilder args,
        ref uint size, out uint flags);

    public static bool Registered(int pid) {
        using (var process = System.Diagnostics.Process.GetProcessById(pid)) {
            uint size = 2048, flags;
            return GetApplicationRestartSettings(process.Handle, new System.Text.StringBuilder((int)size),
                ref size, out flags) == 0;
        }
    }

    public static bool RequestExit(System.Diagnostics.Process process) {
        var target = new UniqueProcess { Id = process.Id, Created = process.StartTime.ToFileTimeUtc() };
        uint session;
        if (RmStartSession(out session, 0, new System.Text.StringBuilder(33)) != 0) return false;
        try {
            if (RmRegisterResources(session, 0, IntPtr.Zero, 1, ref target, 0, IntPtr.Zero) != 0) return false;
            const int ShutdownOnlyRegistered = 0x10; // Never RmForceShutdown or RmRestart.
            return RmShutdown(session, ShutdownOnlyRegistered, IntPtr.Zero) == 0 && process.WaitForExit(15000);
        } finally { RmEndSession(session); }
    }
}

internal static class Launcher {
    [DllImport("kernel32.dll")]
    static extern IntPtr GetStdHandle(int handle);

    static bool Redirected() {
        IntPtr stdout = GetStdHandle(-11);
        return stdout != IntPtr.Zero && stdout != new IntPtr(-1) && Console.IsOutputRedirected;
    }

    static void Report(string text, bool error) {
        if (Redirected()) Console.WriteLine(text);
        else MessageBox.Show(text, "CoDirex", MessageBoxButtons.OK,
            error ? MessageBoxIcon.Warning : MessageBoxIcon.Information);
    }

    static Mutex LaunchGate(bool resume, out bool first) {
        // The previous launcher can still be draining its startup loop.
        for (int i = 0; ; i++) {
            var gate = new Mutex(false, @"Local\CoDirex.DesktopLaunch", out first);
            if (first || !resume || i >= 50) return gate;
            gate.Dispose();
            Thread.Sleep(100);
        }
    }

    [STAThread]
    static int Main(string[] args) {
        if (args.Length == 1 && args[0] == "-EnhancementTray") return EnhancementTray.Run(false);
        if (args.Length == 1 && args[0] == "-TrayDemo") return EnhancementTray.Run(true);
        if (args.Length == 1 && args[0] == "-PairPhone") return PairWindow.Run();
        try {
            string mode = null, address = null, port = null;
            for (int i = 0; i < args.Length; i++) {
                string option = args[i].ToLowerInvariant();
                if (option == "-address" || option == "-port") {
                    if (++i == args.Length || String.IsNullOrWhiteSpace(args[i]))
                        throw new ArgumentException("Missing value for " + option);
                    if (option == "-address") address = args[i];
                    else port = args[i];
                } else {
                    if (mode != null || Array.IndexOf(new[] { "-install", "-settings", "-check", "-resetpairing", "-launch" }, option) < 0)
                        throw new ArgumentException("Choose one of -Install, -Settings, -Check, -ResetPairing or -Launch.");
                    mode = option;
                }
            }
            if (mode == null && args.Length == 0 && (Control.ModifierKeys & Keys.Shift) != 0)
                mode = "-settings";
            if (mode != null && mode != "-launch" && (address != null || port != null))
                throw new ArgumentException("Use -Address and -Port only when launching.");

            // A PowerShell 7 parent may put incompatible module versions first.
            string originalModules = Environment.GetEnvironmentVariable("PSModulePath");
            Environment.SetEnvironmentVariable("PSModulePath",
                Path.Combine(Environment.SystemDirectory, @"WindowsPowerShell\v1.0\Modules"));

            if (mode == "-settings") {
                System.Diagnostics.Process.Start(new System.Diagnostics.ProcessStartInfo {
                    FileName = Path.Combine(AppDomain.CurrentDomain.BaseDirectory, "CoDirexSettings.exe"),
                    UseShellExecute = false
                });
                return 0;
            }

            // Run only embedded resources. Arguments are bound as data, never parsed as code.
            bool first = true;
            using (var launch = (mode == null || mode == "-launch")
                ? LaunchGate(Environment.GetEnvironmentVariable("CODIREX_RESUME") == "1", out first) : null)
            using (var runspace = RunspaceFactory.CreateRunspace(InitialSessionState.CreateDefault2()))
            using (var ps = PowerShell.Create()) {
                if (!first) throw new InvalidOperationException("CoDirex is already starting ChatGPT. Please wait.");
                runspace.ApartmentState = ApartmentState.STA;
                runspace.ThreadOptions = PSThreadOptions.UseCurrentThread;
                runspace.Open();
                ps.Runspace = runspace;
                runspace.SessionStateProxy.SetVariable("OfferRestart",
                    (mode == null || mode == "-launch") && Environment.UserInteractive && !Redirected());
                runspace.SessionStateProxy.SetVariable("OriginalModules", originalModules);
                runspace.SessionStateProxy.SetVariable("AppFolder", Path.GetDirectoryName(Assembly.GetExecutingAssembly().Location));
                if (mode == "-install") {
                    ps.AddScript(Desktop.Resource("Install"));
                } else {
                    ps.AddScript(Desktop.Resource("Network")).AddStatement().AddScript(Desktop.Resource("Startup"));
                    if (mode != null) ps.AddParameter(mode.Substring(1));
                    else if (address == null && port == null) ps.AddParameter("Launch");
                    if (address != null) ps.AddParameter("Address", address);
                    if (port != null) ps.AddParameter("Port", port);
                }
                var output = ps.AddCommand("Out-String").Invoke<string>();
                if (ps.HadErrors && ps.Streams.Error.Count != 0)
                    throw new Exception(ps.Streams.Error[0].ToString());
                if (mode == "-check" || mode == "-install" || mode == "-resetpairing")
                    Report(String.Join("", output).Trim(), false);
            }
            return 0;
        } catch (Exception error) {
            Report(error.Message, true);
            return 1;
        }
    }
}
