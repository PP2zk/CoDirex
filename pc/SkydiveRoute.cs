using System;
using System.IO;
using System.Management.Automation;
using System.Management.Automation.Runspaces;
using System.Diagnostics;
using System.Reflection;
using System.Runtime.InteropServices;
using System.Security.AccessControl;
using System.Security.Principal;
using System.Threading;
using System.Security.Cryptography;
using Microsoft.Win32;

// Only this launcher's embedded payload is installable. The task never runs
// from the writable portable installation and accepts no caller arguments.
internal static class SkydiveRoute {
    static readonly string Sid = WindowsIdentity.GetCurrent().User.Value;
    static readonly string Name = "CoDirex-Skydive-" + Sid;
    static readonly string Folder = Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.ProgramFiles), Name);
    static readonly string[] Files = { "CoDirexSkydive.exe", "WinDivert.dll", "WinDivert64.sys" };
    const string SubmitFile="CoDirexSubmit.exe";
    static readonly string SubmitName="CoDirex-Submit-"+Sid;
    static readonly string SubmitPath=Path.Combine(Folder,SubmitFile);
    static string Relay { get { return Path.Combine(Folder, Files[0]); } }

    static string Hash(Stream input) {
        using(input)
        using(var sha=SHA256.Create()) return Convert.ToBase64String(sha.ComputeHash(input));
    }
    static Stream Embedded() { return Assembly.GetExecutingAssembly().GetManifestResourceStream(Files[0]); }
    static bool Current() { return File.Exists(Relay) && Hash(File.OpenRead(Relay))==Hash(Embedded()); }
    static bool DriverPresent() {
        using(var key=Registry.LocalMachine.OpenSubKey(@"SYSTEM\CurrentControlSet\Services\ndisrd")) return key!=null;
    }
    // Match the Windows-generated public inbound block seen after a private-only
    // firewall prompt. The UDP rule can have the same display name.
    static bool AppBlock(dynamic rule,string program,int port,bool repair) {
        return ExcludePort((object)rule,program,port,repair,new System.Collections.Generic.List<int>());
    }

    // Only extend a previous exception if every gap matches an existing CoDirex allow.
    static string BlockRanges(System.Collections.Generic.List<int> gaps) {
        var ranges=new System.Collections.Generic.List<string>();
        int first=1;
        foreach(int next in new System.Collections.Generic.SortedSet<int>(gaps) {65536}) {
            if(first<next) ranges.Add(first==next-1 ? first.ToString() : first+"-"+(next-1));
            first=next+1;
        }
        return String.Join(",",ranges);
    }
    static bool ExcludePort(dynamic rule,string program,int port,bool repair,System.Collections.Generic.List<int> prior) {
        if(!String.Equals((string)rule.ApplicationName,program,StringComparison.OrdinalIgnoreCase) ||
           !(bool)rule.Enabled || (int)rule.Direction!=1 || (int)rule.Action!=0 ||
           (int)rule.Protocol!=6 || (int)rule.Profiles!=4 ||
           !String.Equals((string)rule.Name,Path.GetFileName(program),StringComparison.OrdinalIgnoreCase) ||
           !String.Equals((string)rule.Description,Path.GetFileName(program),StringComparison.OrdinalIgnoreCase) ||
           !String.IsNullOrEmpty((string)rule.ServiceName) || !String.IsNullOrEmpty((string)rule.Grouping) ||
           (string)rule.RemotePorts!="*" || (string)rule.LocalAddresses!="*" ||
           (string)rule.RemoteAddresses!="*" || rule.Interfaces!=null ||
           !String.Equals((string)rule.InterfaceTypes,"All",StringComparison.OrdinalIgnoreCase)) return false;
        var gaps=new System.Collections.Generic.List<int>();
        string current=rule.LocalPorts;
        if(current!="*") {
            foreach(int p in prior) if(!InRanges(current,p)) gaps.Add(p);
            if(gaps.Count==0 || gaps.Contains(port) || BlockRanges(gaps)!=current) return false;
        }
        gaps.Add(port);
        if(repair) rule.LocalPorts=BlockRanges(gaps);
        return true;
    }
    static bool InRanges(string ranges,int port) {
        foreach(string part in ranges.Split(',')) {
            var pair=part.Split('-');
            int lo,hi;
            if(Int32.TryParse(pair[0],out lo) && Int32.TryParse(pair[pair.Length-1],out hi) &&
                lo<=port && port<=hi) return true;
        }
        return false;
    }
    static bool RelayBlock(dynamic rule,bool repair) {
        return AppBlock(rule,Relay,34010,repair);
    }

    static readonly string AppFolder=Path.GetDirectoryName(Assembly.GetExecutingAssembly().Location);
    static readonly string Phone=Path.Combine(AppFolder,"CoDirex.exe");
    const string PrivateRanges="10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,100.64.0.0/10";
    static void ConfigurePhoneRule(dynamic rule,int port) {
        rule.Name="CoDirex phone TCP "+port+" ("+Phone+")";
        rule.ApplicationName=Phone;
        rule.Protocol=6;
        rule.LocalPorts=port.ToString();
        rule.LocalAddresses=PrivateRanges;
        rule.RemoteAddresses=PrivateRanges;
        rule.Profiles=4;
        rule.Direction=1;
        rule.Action=1;
        rule.Enabled=true;
    }
    static bool PhoneSetup(bool repair,int homeProcess=0) {
        var ports=NetworkQuery("PhoneListener",null,homeProcess);
        ushort port;
        if(ports.Length!=1 || !UInt16.TryParse(ports[0],out port) || port==0) return false;
        dynamic policy=Activator.CreateInstance(Type.GetTypeFromProgID("HNetCfg.FwPolicy2"));
        var blocks=new System.Collections.Generic.List<object>();
        var prior=new System.Collections.Generic.List<int>();
        bool allowed=false;
        foreach(dynamic rule in policy.Rules) {
            if(!String.Equals((string)rule.ApplicationName,Phone,StringComparison.OrdinalIgnoreCase)) continue;
            if((int)rule.Action==0) blocks.Add(rule);
            ushort previous;
            if((bool)rule.Enabled && (int)rule.Direction==1 && (int)rule.Action==1 && (int)rule.Profiles==4 &&
                (int)rule.Protocol==6 && UInt16.TryParse((string)rule.LocalPorts,out previous) &&
                (string)rule.Name=="CoDirex phone TCP "+previous+" ("+Phone+")") prior.Add(previous);
            if((bool)rule.Enabled && (int)rule.Direction==1 && (int)rule.Action==1 &&
                ((int)rule.Profiles&4)!=0 && (int)rule.Protocol==6 &&
                ((string)rule.LocalPorts=="*" || (string)rule.LocalPorts==port.ToString())) allowed=true;
        }
        blocks.RemoveAll(r=>!ExcludePort(r,Phone,port,false,prior));
        if(!repair) return blocks.Count!=0 || !allowed;
        if(!allowed) {
            dynamic allow=Activator.CreateInstance(Type.GetTypeFromProgID("HNetCfg.FWRule"));
            ConfigurePhoneRule(allow,port);
            policy.Rules.Add(allow);
        }
        foreach(object block in blocks) ExcludePort(block,Phone,port,true,prior);
        return false;
    }
    public static int HomeFirewall(int pid,bool elevated) {
        if(pid<=0) return 5;
        bool admin=new WindowsPrincipal(WindowsIdentity.GetCurrent()).IsInRole(WindowsBuiltInRole.Administrator);
        if(elevated && !admin) return 5;
        if(admin) PhoneSetup(true,pid);
        else if(PhoneSetup(false,pid)) return Elevate("-HomeFirewall "+pid);
        return 0;
    }

    public static int SetupPhoneFirewall(bool elevated) {
        try {
            bool admin=new WindowsPrincipal(WindowsIdentity.GetCurrent()).IsInRole(WindowsBuiltInRole.Administrator);
            if(elevated && !admin) return 5;
            if(!admin && (!SubmitCurrent() || PhoneSetup(false))) return Elevate("-SetupPhoneFirewall");
            if(admin) { InstallSubmit(false); PhoneSetup(true); }
            return 0;
        } catch(System.ComponentModel.Win32Exception e) {
            if(e.NativeErrorCode==1223) return 1223;
            System.Windows.Forms.MessageBox.Show(e.Message,"CoDirex phone access");
            return 1;
        } catch(Exception e) {
            System.Windows.Forms.MessageBox.Show(e.Message,"CoDirex phone access");
            return 1;
        }
    }

    static bool FirewallConflict(bool repair) {
        dynamic policy=Activator.CreateInstance(Type.GetTypeFromProgID("HNetCfg.FwPolicy2"));
        bool found=false;
        foreach(object rule in policy.Rules) {
            if(!RelayBlock(rule,repair)) continue;
            if(!repair) return true;
            found=true;
        }
        return found;
    }
    static bool Expected(dynamic task, string path=null) {
        var d=task.Definition;
        return d.Actions.Count==1 && d.Triggers.Count==0 &&
            String.IsNullOrEmpty((string)d.Actions[1].Arguments) &&
            String.Equals((string)d.Actions[1].Path,path ?? Relay,StringComparison.OrdinalIgnoreCase) &&
            String.Equals((string)d.Actions[1].WorkingDirectory,Folder,StringComparison.OrdinalIgnoreCase);
    }
    const string Package="Windows.Packet.Filter.3.6.2.1.x64.msi";
    const string Source="https://github.com/wiresock/ndisapi/releases/download/v3.6.2/"+Package;
    // Pin the exact Authenticode-verified vendor release, including its signature.
    const string DriverHash="9C388C0B7F189F7FA98720BAE2CAECF7D64F30910838B80B438ECF8956B8502C";
    static readonly string Cache=Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData),"CoDirex",Package);

    static byte[] ReadPackage(Stream input) {
        using(input)
        using(var sha=SHA256.Create()) {
            var bytes=new byte[819200];
            int offset=0;
            while(offset<bytes.Length) {
                int count=input.Read(bytes,offset,bytes.Length-offset);
                if(count==0) throw new InvalidDataException("Incomplete Windows Packet Filter installer.");
                offset+=count;
            }
            if(input.ReadByte()!=-1 || BitConverter.ToString(sha.ComputeHash(bytes)).Replace("-","")!=DriverHash)
                throw new InvalidDataException("Unexpected Windows Packet Filter installer.");
            return bytes;
        }
    }
    static void PrepareDriver() {
        if(File.Exists(Cache)) {
            try { ReadPackage(File.OpenRead(Cache)); return; }
            catch(InvalidDataException) { }
        }
        // Download with the interactive user's proxy before requesting elevation.
        System.Net.ServicePointManager.SecurityProtocol=System.Net.SecurityProtocolType.Tls12;
        using(var client=new System.Net.WebClient()) {
            client.Headers["User-Agent"]="CoDirex";
            var bytes=ReadPackage(client.OpenRead(Source));
            Directory.CreateDirectory(Path.GetDirectoryName(Cache));
            File.WriteAllBytes(Cache,bytes);
        }
    }
    static string[] NetworkQuery(string resource, string[] previous=null,int homeProcess=0) {
        Environment.SetEnvironmentVariable("PSModulePath",
            Path.Combine(Environment.SystemDirectory,@"WindowsPowerShell\v1.0\Modules"));
        using(var runspace=RunspaceFactory.CreateRunspace(InitialSessionState.CreateDefault2()))
        using(var ps=PowerShell.Create()) {
            runspace.Open();
            ps.Runspace=runspace;
            if(resource=="PhoneListener") {
                runspace.SessionStateProxy.SetVariable("AppFolder",AppFolder);
                runspace.SessionStateProxy.SetVariable("HomeProcess",homeProcess);
                ps.AddScript(Desktop.Resource("Network")).AddStatement();
            }
            ps.AddScript(Desktop.Resource(resource));
            if(previous!=null) ps.AddParameter("Previous",previous);
            var result=ps.Invoke<string>();
            if(ps.HadErrors) throw new Exception(ps.Streams.Error[0].ToString());
            return new System.Collections.Generic.List<string>(result).ToArray();
        }
    }
    static void InstallDriver() {
        var previous=NetworkQuery("NetworkProfiles");
        Exception installError=null;
        try { InstallVerifiedDriver(); }
        catch(Exception ex) { installError=ex; throw; }
        finally {
            if(previous.Length!=0) {
                try { NetworkQuery("NetworkProfiles",previous); }
                catch(Exception recovery) {
                    if(installError==null) throw;
                    throw new Exception(installError.Message+" "+recovery.Message);
                }
            }
        }
    }
    static void InstallVerifiedDriver() {
        // Only verified bytes are staged in the ACL-checked Program Files directory.
        byte[] bytes=ReadPackage(File.OpenRead(Cache));
        string path=Path.Combine(Folder,Guid.NewGuid().ToString("N")+".msi");
        try {
            using(var output=new FileStream(path,FileMode.CreateNew,FileAccess.Write,FileShare.None))
                output.Write(bytes,0,bytes.Length);
            using(var setup=Process.Start(new ProcessStartInfo(Path.Combine(Environment.SystemDirectory,"msiexec.exe"),
                "/i \""+path+"\" /passive /norestart") { WorkingDirectory=Folder, UseShellExecute=false })) {
                setup.WaitForExit();
                if(setup.ExitCode==3010) throw new Exception("Restart Windows to finish Windows Packet Filter setup.");
                if(setup.ExitCode!=0 || !DriverPresent())
                    throw new Exception("Windows Packet Filter setup failed ("+setup.ExitCode+").");
            }
        } finally { File.Delete(path); }
    }

    [StructLayout(LayoutKind.Sequential)]
    struct Route { public uint Sky, Core, Port; }
    [DllImport("CoDirexRoute.dll", CallingConvention=CallingConvention.Cdecl)]
    [DefaultDllImportSearchPaths(DllImportSearchPath.AssemblyDirectory | DllImportSearchPath.System32)]
    static extern int CheckRoute(int pid, out Route route, [MarshalAs(UnmanagedType.I1)] bool probe);
    [DllImport("CoDirexRoute.dll", CallingConvention=CallingConvention.Cdecl)]
    [DefaultDllImportSearchPaths(DllImportSearchPath.AssemblyDirectory | DllImportSearchPath.System32)]
    static extern int CheckClash();

    static bool Eligible(int pid) {
        Route r;
        return CheckRoute(pid,out r,true)!=0;
    }

    static dynamic Root() {
        dynamic service = Activator.CreateInstance(Type.GetTypeFromProgID("Schedule.Service"));
        service.Connect();
        return service;
    }
    static dynamic Task(dynamic root,string name=null) {
        try { return root.GetTask(name ?? Name); }
        catch (FileNotFoundException) { return null; }
        catch (COMException e) { if (e.ErrorCode == unchecked((int)0x80070002)) return null; throw; }
    }

    static int Elevate(string option) {
        using (var p=Process.Start(new ProcessStartInfo(Assembly.GetExecutingAssembly().Location,option) {
            UseShellExecute=true, Verb="runas", WorkingDirectory=Environment.SystemDirectory
        })) { p.WaitForExit(); return p.ExitCode; }
    }

    static int RunTask(dynamic task) {
        dynamic instance=task.Run(null);
        Thread.Sleep(1800);
        try { instance.Refresh(); } catch (COMException) { return (int)task.LastTaskResult; }
        return (int)instance.State==4 ? 0 : (int)task.LastTaskResult;
    }

    // A fresh NDIS binding can briefly leave Windows without a default route
    // (relay exit 5) or without the matching adapter in the SDK (exit 8).
    static int StartBoundRelay(bool newDriver, Func<int> run, Func<bool> eligible, Action<int> delay) {
        int result=run();
        for(int i=0; newDriver && i<5 && (result==5 || result==8); i++) {
            delay(2000);
            if(!eligible()) return 0;
            result=run();
        }
        return result;
    }

    // The desktop watcher may see Skydive while the startup UAC is open.
    // Re-read the installed state under the same gate in both callers.
    static int Serialized(Func<int> action) {
        using(var gate=new Mutex(false,Name+"-Setup")) {
            try { if(!gate.WaitOne(TimeSpan.FromMinutes(5))) return 1460; }
            catch(AbandonedMutexException) { }
            try { return action(); }
            finally { gate.ReleaseMutex(); }
        }
    }

    static bool NeedsSetup(dynamic task,bool needsDriver) {
        if(task!=null && !Expected(task)) throw new Exception("Unexpected Skydive task configuration.");
        return needsDriver || task==null || !Current() || FirewallConflict(false);
    }

    public static int SetupOnLaunch() {
        return Serialized(delegate {
            try {
                if(CheckClash()!=0) {
                    bool missing=!DriverPresent();
                    if(NeedsSetup(Task(Root().GetFolder("\\")),missing)) {
                        if(missing) PrepareDriver();
                        if(CheckClash()!=0) return Elevate("-InstallSkydive");
                    }
                }
            } catch(System.ComponentModel.Win32Exception e) {
                if(e.NativeErrorCode==1223) return 1223;
                System.Windows.Forms.MessageBox.Show(e.Message,"CoDirex Skydive setup");
            } catch(Exception e) {
                System.Windows.Forms.MessageBox.Show(e.Message,"CoDirex Skydive setup");
            }
            return SetupPhoneFirewall(false);
        });
    }

    public static int Start(int pid, bool setup) {
        return Serialized(() => StartAfterSetup(pid,setup));
    }

    static int StartAfterSetup(int pid, bool setup) {
        try {
            if (!Eligible(pid)) return 0;
            dynamic root=Root().GetFolder("\\");
            dynamic task=Task(root);
            bool needsDriver=!DriverPresent();
            if (NeedsSetup(task,needsDriver)) {
                if (!setup) return 740; // Automatic recovery never prompts for elevation.
                if (needsDriver) PrepareDriver();
                if (!Eligible(pid)) return 0;
                int code=Elevate("-InstallSkydive");
                if (code!=0) return code;
                task=Task(root);
            }
            if (task==null) return 2;
            if (!Eligible(pid)) return 0;
            if (!Expected(task) || !Current() || !DriverPresent()) return 5;
            // IgnoreNew rejects duplicate Run calls, including during a fast desktop restart.
            // Allow the previous worker to observe a changed route and release its handles.
            if ((int)task.State==4) {
                Thread.Sleep(2200);
                if ((int)task.State==4 || !Eligible(pid)) return 0;
            }
            return StartBoundRelay(needsDriver, () => RunTask(task), () => Eligible(pid), Thread.Sleep);
        } catch (System.ComponentModel.Win32Exception e) {
            return e.NativeErrorCode==1223 ? 1223 : e.HResult;
        } catch (Exception e) {
            return e.HResult;
        }
    }

    static void Register(dynamic service,dynamic root,bool submit) {
        dynamic def=service.NewTask(0);
        def.RegistrationInfo.Description=submit ? "Submit one task to the local Skydive composer." : "Forward this user's active CoDirex Skydive session to the enabled local Clash system proxy.";
        def.Principal.UserId=Sid;
        def.Principal.LogonType=3; // interactive token only
        def.Principal.RunLevel=1;
        def.Settings.DisallowStartIfOnBatteries=false;
        def.Settings.StopIfGoingOnBatteries=false;
        def.Settings.ExecutionTimeLimit=submit ? "PT1M" : "PT0S";
        def.Settings.MultipleInstances=2;
        def.Settings.AllowDemandStart=true;
        dynamic action=def.Actions.Create(0);
        action.Path=submit ? SubmitPath : Relay;
        action.WorkingDirectory=Folder;
        root.RegisterTaskDefinition(submit ? SubmitName : Name,def,2, Sid,null,3,
            "O:BAD:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;GRGX;;;"+Sid+")");
    }

    static void PrepareFolder() {
        var acl=new DirectorySecurity();
        acl.SetSecurityDescriptorSddlForm("O:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FRFX;;;"+Sid+")");
        if(!Directory.Exists(Folder)) Directory.CreateDirectory(Folder,acl);
        var flags=AccessControlSections.Access|AccessControlSections.Owner;
        if((File.GetAttributes(Folder)&FileAttributes.ReparsePoint)!=0 ||
            Directory.GetAccessControl(Folder).GetSecurityDescriptorSddlForm(flags)!=acl.GetSecurityDescriptorSddlForm(flags))
            throw new Exception("Unexpected relay directory permissions.");
    }

    static Stream SubmitPayload() {
        return Assembly.GetExecutingAssembly().GetManifestResourceStream(SubmitFile);
    }

    static bool SubmitCurrent() {
        dynamic task=Task(Root().GetFolder("\\"),SubmitName);
        return task!=null && Expected(task,SubmitPath) && File.Exists(SubmitPath) &&
               Hash(File.OpenRead(SubmitPath))==Hash(SubmitPayload());
    }

    static void InstallSubmit(bool remove) {
        dynamic service=Root(),root=service.GetFolder("\\");
        dynamic task=Task(root,SubmitName);
        if(task!=null && !Expected(task,SubmitPath)) throw new Exception("Unexpected submission task.");
        if(!remove) { PrepareFolder(); if(SubmitCurrent()) return; }
        if(task!=null && (int)task.State==4) throw new Exception("Wait for the Skydive submission to finish.");
        if(remove) {
            if(task!=null) root.DeleteTask(SubmitName,0);
            if(Directory.Exists(Folder)) { PrepareFolder(); File.Delete(SubmitPath); }
            return;
        }
        string staged=SubmitPath+"."+Guid.NewGuid().ToString("N");
        try {
            using(var input=SubmitPayload())
            using(var output=new FileStream(staged,FileMode.CreateNew,FileAccess.Write,FileShare.None))
                input.CopyTo(output);
            if(File.Exists(SubmitPath)) File.Replace(staged,SubmitPath,null);
            else File.Move(staged,SubmitPath);
            if(task==null) Register(service,root,true);
        } finally { File.Delete(staged); }
    }

    public static int Install(bool remove) {
        try {
            if (!new WindowsPrincipal(WindowsIdentity.GetCurrent()).IsInRole(WindowsBuiltInRole.Administrator))
                return remove ? Elevate("-RemoveSkydive") : 5;
            dynamic service=Root();
            dynamic root=service.GetFolder("\\");
            dynamic existing=Task(root);
            if (existing!=null && !Expected(existing)) throw new Exception("Unexpected Skydive task configuration.");
            if (remove) {
                InstallSubmit(true);
                if (existing!=null) {
                    if ((int)existing.State==4) throw new Exception("Quit ChatGPT with CoDirex before removing the relay.");
                    root.DeleteTask(Name,0);
                }
                if (Directory.Exists(Folder) && (File.GetAttributes(Folder)&FileAttributes.ReparsePoint)==0) {
                    foreach(string file in Files) File.Delete(Path.Combine(Folder,file));
                    Directory.Delete(Folder,false);
                }
                return 0;
            }
            bool current=existing!=null && Current();
            if (!current && existing!=null && (int)existing.State==4) throw new Exception("Quit ChatGPT with CoDirex before upgrading the relay.");
            InstallSubmit(false);
            if (!DriverPresent()) InstallDriver();
            // Recheck the live objects after elevation. Never accept a rule name or path from a caller.
            if(FirewallConflict(true) && FirewallConflict(false))
                throw new Exception("The public TCP block still covers the Skydive relay on port 34010.");
            PhoneSetup(true);
            if(current) return 0;
            string staged=Relay+"."+Guid.NewGuid().ToString("N");
            try {
                using(var input=Embedded())
                using(var output=new FileStream(staged,FileMode.CreateNew,FileAccess.Write,FileShare.None))
                    input.CopyTo(output);
                if(File.Exists(Relay)) File.Replace(staged,Relay,null);
                else File.Move(staged,Relay);
                // Retire only the two legacy payload files in this user's protected directory.
                for(int i=1;i<Files.Length;i++) File.Delete(Path.Combine(Folder,Files[i]));
                if(existing!=null) return 0;
                Register(service,root,false);
            } finally {
                File.Delete(staged);
            }
            return 0;
        } catch (Exception e) {
            System.Windows.Forms.MessageBox.Show(e.Message,"CoDirex Skydive");
            return 1;
        }
    }
}
