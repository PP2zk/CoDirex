using System;
using System.Diagnostics;
using System.IO;
using System.Threading;
using System.Windows.Forms;

internal static class HomeTray {
    internal static int Run(string id) {
        var home=Home.Load(id);
        bool created;
        using (var stop=new EventWaitHandle(false,EventResetMode.ManualReset,home.Signal,out created)) {
            if (!created) return 0;
            home.Validate();
            Directory.CreateDirectory(home.State);
            File.Delete(home.Status);
            Environment.SetEnvironmentVariable("PSModulePath",Path.Combine(Environment.SystemDirectory,@"WindowsPowerShell\v1.0\Modules"));
            var start=home.Bridge("--codirex-home");
            if(new Version(FileVersionInfo.GetVersionInfo(start.FileName).ProductVersion)<new Version(0,4,1))
                throw new InvalidOperationException("Restart ChatGPT through CoDirex to apply the pending companion update first.");
            using (var child=Process.Start(start))
            using (var icon=System.Drawing.Icon.ExtractAssociatedIcon(Home.Launcher))
            using (var menu=new ContextMenuStrip())
            using (var tray=new NotifyIcon { Text="CoDirex · "+home.Name, Icon=icon, ContextMenuStrip=menu })
            using (var timer=new System.Windows.Forms.Timer { Interval=400 }) {
                var line=menu.Items.Add("Starting…");
                line.Enabled=false;
                menu.Items.Add("Manage instances",null,delegate { Process.Start(Path.Combine(Home.Bin,"CoDirexSettings.exe"),"-Instances"); });
                menu.Items.Add("Stop "+home.Name,null,delegate { stop.Set(); });
                bool ready=false;
                string error=null;
                timer.Tick+=delegate {
                    if(stop.WaitOne(0)) { Application.ExitThread(); return; }
                    if(!ready && File.Exists(home.Status)) {
                        string status;
                        try {status=File.ReadAllText(home.Status).Trim();} catch(IOException) {return;}
                        if(status.StartsWith("Ready at ")) {
                            ready=true;
                            line.Text=status;
                            if(!home.Local) {
                                int pid=child.Id;
                                System.Threading.Tasks.Task.Run(delegate {
                                    try {
                                        if(SkydiveRoute.HomeFirewall(pid,false)==0) return;
                                    } catch(Exception) {}
                                    MessageBox.Show("Check Windows Firewall for TCP port "+home.Port+".",home.Name);
                                });
                            }
                            tray.ShowBalloonTip(2500,home.Name,status,ToolTipIcon.Info);
                        } else if(status.Length>0) error=status;
                    }
                    if(child.HasExited || error!=null) {
                        if(error==null) error="Codex stopped unexpectedly. Check the CLI and home configuration.";
                        Application.ExitThread();
                    }
                };
                try {
                    tray.Visible=true;
                    timer.Start();
                    Application.Run();
                } finally {
                    timer.Stop();
                    tray.Visible=false;
                    child.StandardInput.Close();
                    if (!child.WaitForExit(15000)) error="Codex is still shutting down. Check active tasks before restarting.";
                }
                if(error!=null) throw new InvalidOperationException(error);
                return 0;
            }
        }
    }
}
