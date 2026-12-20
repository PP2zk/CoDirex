using System;
using System.Diagnostics;
using System.IO;
using System.IO.Pipes;
using System.Management;
using System.Runtime.InteropServices;
using System.Security.AccessControl;
using System.Security.Principal;
using System.Text;
using System.Threading;
using System.Windows.Automation;
using System.Windows.Forms;

// One local request, no shell, no caller-supplied paths or input events.
internal static class Submit {
    [DllImport("user32.dll")] static extern bool SetProcessDPIAware();
    [DllImport("user32.dll")] static extern IntPtr GetForegroundWindow();
    [DllImport("user32.dll")] static extern uint GetWindowThreadProcessId(IntPtr h, out int pid);
    [DllImport("kernel32.dll", CharSet=CharSet.Unicode)]
    static extern int GetPackageFamilyName(IntPtr process, ref int size, StringBuilder family);
    static Process sky;
    static int session = Process.GetCurrentProcess().SessionId;

    static int Parent(Process p) {
        using(var row=new ManagementObject("Win32_Process.Handle='"+p.Id+"'"))
            return Convert.ToInt32(row["ParentProcessId"]);
    }
    static bool Target(int pid, int host) {
        sky=Process.GetProcessById(pid);
        using(var desktop=Process.GetProcessById(host)) {
            int size=256;
            var family=new StringBuilder(size);
            if(GetPackageFamilyName(desktop.Handle,ref size,family)!=0 ||
               family.ToString()!="OpenAI.Codex_2p2nqsd0c76g0") return false;
            string app=desktop.MainModule.FileName;
            return sky.SessionId==session && desktop.SessionId==session &&
                Path.GetFileName(app).Equals("ChatGPT.exe",StringComparison.OrdinalIgnoreCase) &&
                sky.MainModule.FileName.Equals(Path.Combine(Path.GetDirectoryName(app),@"resources\skydive\Skydive.exe"),StringComparison.OrdinalIgnoreCase) &&
                Parent(sky)==host && !desktop.HasExited && !sky.HasExited;
        }
    }
    static AutomationElement Find(string id) {
        var windows=AutomationElement.RootElement.FindAll(TreeScope.Children,
            new PropertyCondition(AutomationElement.ProcessIdProperty,sky.Id));
        AutomationElement found=null;
        foreach(AutomationElement w in windows) {
            if(w.Current.ClassName!="WinUIDesktopWin32WindowClass") continue;
            foreach(AutomationElement e in w.FindAll(TreeScope.Descendants,Condition.TrueCondition)) {
                var c=e.Current;
                if(c.ProcessId!=sky.Id || c.IsOffscreen) continue;
                if(c.Name=="Stop Skydive") throw new InvalidOperationException("Busy");
                if(id=="TaskText" ? c.ControlType!=ControlType.Edit ||
                    (c.AutomationId!=id && c.Name!="Control computer") : c.AutomationId!=id) continue;
                if(found!=null) throw new InvalidOperationException("Ambiguous");
                found=e;
            }
        }
        return found;
    }
    static bool Focused(AutomationElement e) {
        int pid;
        GetWindowThreadProcessId(GetForegroundWindow(),out pid);
        return pid==sky.Id && !sky.HasExited && e.Current.HasKeyboardFocus;
    }
    static string Send(string text) {
        var editor=Find("TaskText");
        if(editor==null) {
            var rest=Find("Rest");
            object invoke;
            if(rest!=null && rest.TryGetCurrentPattern(InvokePattern.Pattern,out invoke))
                ((InvokePattern)invoke).Invoke();
            else SendKeys.SendWait("^+ ");
            for(int i=0;i<12 && editor==null;i++) {
                Thread.Sleep(140);
                editor=Find("TaskText");
            }
        }
        if(editor==null) return "no-editor";
        object pattern;
        if(!editor.TryGetCurrentPattern(ValuePattern.Pattern,out pattern)) return "no-value-pattern";
        var value=(ValuePattern)pattern;
        if(value.Current.IsReadOnly) return "read-only";
        if(value.Current.Value!="") return "draft";
        if(!Focused(editor)) { editor.SetFocus(); Thread.Sleep(250); }
        if(!Focused(editor)) return "focus";
        if(value.Current.Value!="") return "draft";
        value.SetValue(text);
        Thread.Sleep(550);
        if(value.Current.Value.Replace("\r\n","\n").Replace('\r','\n')!=text) return "readback";
        if(!Focused(editor)) return "focus";
        SendKeys.SendWait("{ENTER}");
        return "sent";
    }

    [STAThread]
    static int Main() {
        SetProcessDPIAware();
        // Bound lifetime even if an accessibility provider or client stops responding.
        var watchdog=new Thread(delegate() { Thread.Sleep(30000); Environment.Exit(9); });
        watchdog.IsBackground=true;
        watchdog.Start();
        var sid=WindowsIdentity.GetCurrent().User;
        var acl=new PipeSecurity();
        acl.AddAccessRule(new PipeAccessRule(new SecurityIdentifier(WellKnownSidType.NetworkSid,null),
            PipeAccessRights.FullControl,AccessControlType.Deny));
        acl.AddAccessRule(new PipeAccessRule(sid,PipeAccessRights.ReadWrite,AccessControlType.Allow));
        try {
            using(var pipe=new NamedPipeServerStream("CoDirex-Submit-"+sid.Value+"-"+session,
                  PipeDirection.InOut,1,PipeTransmissionMode.Byte,PipeOptions.None,4096,4096,acl)) {
                pipe.WaitForConnection();
                var reader=new BinaryReader(pipe);
                int pid=reader.ReadInt32(),host=reader.ReadInt32(),length=reader.ReadInt32();
                if(length<1 || length>262144) return 2;
                var bytes=reader.ReadBytes(length);
                if(bytes.Length!=length) return 2;
                string text=new UTF8Encoding(false,true).GetString(bytes);
                string result="invalid-target";
                try {
                    if(!String.IsNullOrWhiteSpace(text) && text.IndexOf('\0')<0 && Target(pid,host))
                        result=Send(text);
                } catch(Exception e) { result=e.GetType().Name+"-"+e.HResult.ToString("X"); }
                var reply=Encoding.ASCII.GetBytes(result);
                pipe.Write(reply,0,reply.Length);
                return result=="sent" ? 0 : 3;
            }
        } catch(Exception) { return 4; }
    }
}
