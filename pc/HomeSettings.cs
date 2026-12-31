using System;
using System.Diagnostics;
using System.IO;
using System.Linq;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Media;
using System.Windows.Threading;


internal static class HomeSettings {
    internal static void Show(Window owner) {
        var window=new Window {Title="CoDirex settings", Width=526, SizeToContent=SizeToContent.Height,
            MaxHeight=SystemParameters.WorkArea.Height-16, Background=Brushes.WhiteSmoke, FontSize=14,
            WindowStartupLocation=owner==null?WindowStartupLocation.CenterScreen:WindowStartupLocation.CenterOwner };
        if(owner!=null) window.Owner=owner;
        var stack=new StackPanel {Margin=new Thickness(24)};
        window.Content=new ScrollViewer {Background=window.Background,Content=stack,VerticalScrollBarVisibility=ScrollBarVisibility.Auto};
        Action<string> label=text=>stack.Children.Add(new TextBlock { Text=text,Margin=new Thickness(0,12,0,5),TextWrapping=TextWrapping.Wrap });
        stack.Children.Add(new TextBlock {Text="Standalone instances", FontSize=23,FontWeight=FontWeights.SemiBold});
        label("Start your model service separately. Stop an instance to edit it.");
        var list=new ComboBox {Padding=new Thickness(8)};
        stack.Children.Add(list);
        var state=new TextBlock {Margin=new Thickness(0,8,0,0),TextWrapping=TextWrapping.Wrap,Foreground=Brushes.DarkSlateGray};
        stack.Children.Add(state);
        var actions=new WrapPanel();
        stack.Children.Add(actions);
        Func<string,TextBox> field=title=>{
            label(title);
            var box=new TextBox {Padding=new Thickness(7)};
            stack.Children.Add(box);
            return box;
        };
        var name=field("Instance name");
        var folder=field("Codex home folder");
        var cli=field("Codex executable");
        var port=field("Phone TCP port");
        var local=new CheckBox {Content="Local only  ·  clear to use saved trusted adapters",Margin=new Thickness(0,16,0,8)};
        stack.Children.Add(local);
        var bottom=new WrapPanel();
        stack.Children.Add(bottom);
        var info=new TextBlock {TextWrapping=TextWrapping.Wrap,Margin=new Thickness(0,10,0,0),Foreground=Brushes.DarkSlateGray};
        stack.Children.Add(info);
        Func<Panel,string,Action,Button> button=(parent,title,action)=>{
            var b=new Button {Content=title,Padding=new Thickness(12,7,12,7),Margin=new Thickness(0,8,7,0),BorderThickness=new Thickness(0),
                Background=title=="Save"?Brushes.Teal:Brushes.Gainsboro,Foreground=title=="Save"?Brushes.White:Brushes.Black};
            b.Click+=delegate {try {info.Text="";action();} catch(Exception e){info.Text=e.Message;}};
            parent.Children.Add(b);
            return b;
        };
        Home selected=null;
        Action<string> reload=id=>{
            var all=Home.All();
            list.ItemsSource=null;
            list.Items.Clear();
            foreach(var h in all) list.Items.Add(h);
            list.Items.Add("+  New instance");
            list.SelectedIndex=id==null?all.Length:Math.Max(0,Array.FindIndex(all,h=>h.Id==id));
        };
        var run=button(actions,"Start",()=>{
            if(selected.Running) selected.Stop();
            else Process.Start(Home.Launcher,"-Instance "+selected.Id);
        });
        var shortcut=button(actions,"Desktop shortcut",()=>{
            var file=Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.DesktopDirectory),selected.Name+" with CoDirex.lnk");
            if(File.Exists(file)) throw new IOException("A shortcut with that name already exists.");
            dynamic shell=Activator.CreateInstance(Type.GetTypeFromProgID("WScript.Shell"));
            dynamic link=shell.CreateShortcut(file);
            link.TargetPath=Home.Launcher;
            link.Arguments="-Instance "+selected.Id;
            link.WorkingDirectory=Home.Bin;
            link.Save();
            info.Text="Created "+file;
        });
        var devices=button(actions,"Paired phones",()=>Phones(selected,window));
        var save=button(bottom,"Save",()=>{
            int number;
            if(!Int32.TryParse(port.Text,out number)) throw new ArgumentException("Enter a numeric TCP port.");
            var h=new Home {Name=name.Text.Trim(),Folder=folder.Text.Trim(),Cli=cli.Text.Trim(),Port=number,Local=local.IsChecked==true};
            if(selected!=null) h.Id=selected.Id;
            h.Save();
            reload(h.Id);
            info.Text="Saved. Start this instance to pair a phone.";
        });
        button(bottom,"Close",()=>window.Close());
        Action refresh=()=>{
            bool running=selected!=null && selected.Running;
            run.Content=running?"Stop":"Start";
            run.IsEnabled=shortcut.IsEnabled=devices.IsEnabled=selected!=null;
            folder.IsEnabled=selected==null;
            save.IsEnabled=name.IsEnabled=port.IsEnabled=cli.IsEnabled=local.IsEnabled=!running;
            state.Text=selected==null?"Enter a new configuration below.":running?"Starting…":"Stopped  ·  "+selected.Address;
            if(running && File.Exists(selected.Status)) {
                try {state.Text=File.ReadAllText(selected.Status).Trim();} catch(IOException) {}
            }
        };
        list.SelectionChanged+=delegate {
            if(list.SelectedIndex<0) return;
            selected=list.SelectedItem as Home;
            name.Text=selected==null?"":selected.Name;
            folder.Text=selected==null?"":selected.Folder;
            cli.Text=selected==null?Home.FindCli():selected.Cli;
            port.Text=selected==null?Enumerable.Range(8732,56804).First(n=>!list.Items.OfType<Home>().Any(h=>h.Port==n)).ToString():selected.Port.ToString();
            local.IsChecked=selected==null || selected.Local;
            info.Text="";
            refresh();
        };
        reload("");
        var timer=new DispatcherTimer {Interval=TimeSpan.FromSeconds(1)};
        timer.Tick+=delegate {refresh();};
        timer.Start();
        try {window.ShowDialog();} finally {timer.Stop();}
    }

    static void Phones(Home home,Window owner) {
        var rows=Devices(home,"--codirex-devices");
        if(rows.Length==0) { MessageBox.Show(owner,"No paired phones.",home.Name);return; }
        var dialog=new Window {Owner=owner,Title=home.Name,Width=400,SizeToContent=SizeToContent.Height,WindowStartupLocation=WindowStartupLocation.CenterOwner};
        var stack=new StackPanel {Margin=new Thickness(20)};
        dialog.Content=stack;
        var list=new ComboBox {ItemsSource=rows,DisplayMemberPath="Label",SelectedIndex=0,Padding=new Thickness(7)};
        stack.Children.Add(list);
        var remove=new Button {Content="Unpair selected phone",Margin=new Thickness(0,12,0,0),Padding=new Thickness(8)};
        stack.Children.Add(remove);
        remove.Click+=delegate {
            if(MessageBox.Show(dialog,"Disconnect this phone from "+home.Name+"?", "Unpair",MessageBoxButton.YesNo,MessageBoxImage.Question,MessageBoxResult.No)!=MessageBoxResult.Yes)return;
            try {Devices(home,"--codirex-unpair "+rows[list.SelectedIndex].ID);dialog.Close();}
            catch(Exception e){MessageBox.Show(dialog,e.Message);}
        };
        dialog.ShowDialog();
    }
    public class Device {public string ID {get;set;} public string Label {get;set;}}
    static Device[] Devices(Home home,string args) {
        var start=home.Bridge(args);
        start.RedirectStandardOutput=true;
        start.StandardOutputEncoding=System.Text.Encoding.UTF8;
        using(var p=Process.Start(start)) {
            var text=p.StandardOutput.ReadToEndAsync();
            if(!p.WaitForExit(5000)||p.ExitCode!=0) throw new IOException("Could not read paired phones.");
            return new System.Web.Script.Serialization.JavaScriptSerializer().Deserialize<Device[]>(text.Result);
        }
    }
}
