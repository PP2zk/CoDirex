using System;
using System.IO;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Markup;
using System.Windows.Threading;
using System.Runtime.InteropServices;
using Forms = System.Windows.Forms;
using Drawing = System.Drawing;

internal static class EnhancementTray {
    [DllImport("user32.dll")]
    static extern bool DestroyIcon(IntPtr icon);

    // A non-activating preview (or a rejected Activate request) never gets Deactivated.
    // Observe button presses only while visible and pass the original click through.
    sealed class OutsideClick {
        const int WH_MOUSE_LL = 14;
        const int LeftDown = 0x201, RightDown = 0x204, MiddleDown = 0x207, ExtraDown = 0x20B;
        delegate IntPtr MouseProc(int code, IntPtr message, IntPtr data);
        [DllImport("user32.dll")]
        static extern IntPtr SetWindowsHookEx(int type, MouseProc callback, IntPtr module, uint thread);
        [DllImport("user32.dll")]
        static extern bool UnhookWindowsHookEx(IntPtr hook);
        [DllImport("user32.dll")]
        static extern IntPtr CallNextHookEx(IntPtr hook, int code, IntPtr message, IntPtr data);
        [DllImport("kernel32.dll")]
        static extern IntPtr GetModuleHandle(string name);
        [DllImport("user32.dll")]
        static extern IntPtr WindowFromPoint(Drawing.Point point);

        readonly Window panel;
        readonly MouseProc callback;
        IntPtr hook, window;
        DispatcherOperation pending;

        internal OutsideClick(Window panel) {
            this.panel = panel;
            callback = OnMouse;
            panel.IsVisibleChanged += delegate {
                if (panel.IsVisible) {
                    window = new System.Windows.Interop.WindowInteropHelper(panel).Handle;
                    hook = SetWindowsHookEx(WH_MOUSE_LL, callback, GetModuleHandle(null), 0);
                } else Stop();
            };
            panel.Dispatcher.ShutdownStarted += delegate { Stop(); };
        }

        void Stop() {
            if (hook != IntPtr.Zero) UnhookWindowsHookEx(hook);
            hook = IntPtr.Zero;
            if (pending != null) pending.Abort();
            pending = null;
        }

        IntPtr OnMouse(int code, IntPtr message, IntPtr data) {
            int button = (int)message;
            if (code >= 0 && pending == null &&
                (button == LeftDown || button == RightDown || button == MiddleDown || button == ExtraDown)) {
                var point = new Drawing.Point(Marshal.ReadInt32(data), Marshal.ReadInt32(data, 4));
                if (WindowFromPoint(point) != window)
                    pending = panel.Dispatcher.BeginInvoke(new Action(panel.Hide));
            }
            return CallNextHookEx(IntPtr.Zero, code, message, data);
        }
    }

    static Drawing.Icon WarningIcon() {
        using (var source = Drawing.Icon.ExtractAssociatedIcon(Forms.Application.ExecutablePath))
        using (var bitmap = new Drawing.Bitmap(32, 32))
        using (var g = Drawing.Graphics.FromImage(bitmap)) {
            g.SmoothingMode = Drawing.Drawing2D.SmoothingMode.AntiAlias;
            g.DrawIcon(source, new Drawing.Rectangle(0, 0, 30, 30));
            g.FillEllipse(Drawing.Brushes.White, 14, 14, 18, 18);
            g.FillEllipse(Drawing.Brushes.DarkOrange, 16, 16, 14, 14);
            g.FillRectangle(Drawing.Brushes.Black, 22, 18, 2, 6);
            g.FillRectangle(Drawing.Brushes.Black, 22, 26, 2, 2);
            IntPtr handle = bitmap.GetHicon();
            try { return (Drawing.Icon)Drawing.Icon.FromHandle(handle).Clone(); }
            finally { DestroyIcon(handle); }
        }
    }

    internal static Window Create(bool demo) {
        var panel = (Window)XamlReader.Parse(@"
<Window xmlns='http://schemas.microsoft.com/winfx/2006/xaml/presentation'
 Title='CoDirex' Width='328' SizeToContent='Height' WindowStyle='None' AllowsTransparency='True'
 Background='Transparent' ResizeMode='NoResize' ShowInTaskbar='False' Topmost='True'
 FontFamily='Segoe UI' FontSize='14' Foreground='#172421'>
 <Border CornerRadius='10' Background='#FAFAF8' BorderThickness='1' BorderBrush='#CCD6D2' Padding='18,15'>
  <StackPanel>
   <DockPanel>
    <TextBlock Name='Tag' DockPanel.Dock='Right' Foreground='#955300' FontWeight='SemiBold' VerticalAlignment='Center'>Needs attention</TextBlock>
    <TextBlock FontSize='18' FontWeight='SemiBold'>CoDirex</TextBlock>
   </DockPanel>
   <TextBlock Margin='0,13,0,6' Foreground='#576762'>Unavailable in ChatGPT</TextBlock>
   <TextBlock Name='Features' FontWeight='SemiBold' TextWrapping='Wrap' LineHeight='23'/>
   <Button Name='Action' HorizontalAlignment='Right' Margin='0,15,0,0' Foreground='White' Padding='14,7' Cursor='Hand'>
    <Button.Template>
     <ControlTemplate TargetType='Button'>
      <Border Name='Shell' Background='#106357' CornerRadius='6' Padding='{TemplateBinding Padding}'>
       <ContentPresenter/>
      </Border>
      <ControlTemplate.Triggers>
       <Trigger Property='IsMouseOver' Value='True'><Setter TargetName='Shell' Property='Background' Value='#0A4B42'/></Trigger>
      </ControlTemplate.Triggers>
     </ControlTemplate>
    </Button.Template>
    Open log
   </Button>
  </StackPanel>
 </Border>
</Window>");
        var action = (Button)panel.FindName("Action");
        if (demo) {
            ((TextBlock)panel.FindName("Tag")).Text = "Demo";
            action.Content = "End demo";
        }
        action.Click += delegate {
            panel.Hide();
            if (demo) { panel.Dispatcher.InvokeShutdown(); return; }
            var file = LogPath;
            if (File.Exists(file)) System.Diagnostics.Process.Start(Path.Combine(Environment.SystemDirectory, "notepad.exe"), "\"" + file + "\"");
        };
        panel.SizeChanged += delegate {
            if (panel.IsVisible) {
                var handle = new System.Windows.Interop.WindowInteropHelper(panel).Handle;
                AlignBottom(panel, handle, Forms.Screen.FromHandle(handle).WorkingArea, panel.ActualHeight);
            }
        };
        new OutsideClick(panel);
        panel.Deactivated += delegate { panel.Hide(); };
        panel.PreviewKeyDown += (s,e) => { if (e.Key == System.Windows.Input.Key.Escape) panel.Hide(); };
        return panel;
    }

    static void AlignBottom(Window panel, IntPtr handle, Drawing.Rectangle area, double height) {
        var transform = System.Windows.Interop.HwndSource.FromHwnd(handle).CompositionTarget.TransformFromDevice;
        double bottom = transform.Transform(new Point(area.Right, area.Bottom)).Y;
        double top = transform.Transform(new Point(area.Left, area.Top)).Y;
        panel.Top = Math.Max(top, bottom - height);
    }

    static void Show(Window panel, bool preview) {
        var cursor = Forms.Cursor.Position;
        var area = (preview ? Forms.Screen.PrimaryScreen : Forms.Screen.FromPoint(cursor)).WorkingArea;
        if (preview) cursor = new Drawing.Point(area.Right, area.Bottom);
        var handle = new System.Windows.Interop.WindowInteropHelper(panel).EnsureHandle();
        var transform = System.Windows.Interop.HwndSource.FromHwnd(handle).CompositionTarget.TransformFromDevice;
        var anchor = transform.Transform(new Point(cursor.X, cursor.Y));
        var min = transform.Transform(new Point(area.Left, area.Top));
        var max = transform.Transform(new Point(area.Right, area.Bottom));
        ((FrameworkElement)panel.Content).Measure(new Size(panel.Width, double.PositiveInfinity));
        panel.Left = Math.Max(min.X + 8, Math.Min(anchor.X - panel.Width / 2, max.X - panel.Width - 8));
        double height = ((FrameworkElement)panel.Content).DesiredSize.Height;
        AlignBottom(panel, handle, area, height);
        panel.ShowActivated = !preview;
        panel.Show();
        if (!preview) panel.Activate();
    }

    static readonly string LogPath = Path.Combine(
        Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "CoDirex", "enhancements.log");

    static string ExplorerArguments(string file) {
        return File.Exists(file) ? "/select,\"" + file + "\"" : "\"" + Path.GetDirectoryName(file) + "\"";
    }

    static Forms.ContextMenu CreateMenu(Window panel, Forms.NotifyIcon tray) {
        var menu = new Forms.ContextMenu();
        menu.MenuItems.Add("Open in Explorer", delegate {
            try {
                System.Diagnostics.Process.Start(Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.Windows),
                    "explorer.exe"), ExplorerArguments(LogPath));
            } catch (System.ComponentModel.Win32Exception ex) {
                MessageBox.Show(ex.Message, "CoDirex", MessageBoxButton.OK, MessageBoxImage.Warning);
            }
        });
        menu.MenuItems.Add("Exit", delegate {
            // Keep the status pipe alive so the bridge won't recreate this same warning.
            panel.Hide();
            tray.Visible = false;
        });
        return menu;
    }

    static Action<string> Bind(Window panel, Forms.NotifyIcon tray) {
        var features = (TextBlock)panel.FindName("Features");
        var hide = new DispatcherTimer { Interval = TimeSpan.FromSeconds(3) };
        hide.Tick += delegate { hide.Stop(); panel.Hide(); };
        panel.IsVisibleChanged += delegate { if (!panel.IsVisible) hide.Stop(); };
        panel.Activated += delegate { hide.Stop(); };
        tray.MouseClick += (sender, e) => {
            if (e.Button != Forms.MouseButtons.Left) return;
            hide.Stop();
            Show(panel, false);
        };

        string[] previous = new string[0];
        return line => {
            var current = line.Split('\t');
            bool added = Array.Exists(current, name => Array.IndexOf(previous, name) < 0);
            previous = current;
            features.Text = String.Join("\n", current);
            if (!added || (panel.IsVisible && !hide.IsEnabled)) return;
            tray.Visible = true;
            hide.Stop();
            Show(panel, true);
            hide.Start();
        };
    }

    internal static int Run(bool demo) {
        try {
            string first = demo ? "Effort picker\tActivity titles" : Console.ReadLine();
            if (String.IsNullOrEmpty(first)) return 0;
            var panel = Create(demo);
            using (var icon = WarningIcon())
            using (var tray = new Forms.NotifyIcon())
            using (var menu = demo ? null : CreateMenu(panel, tray)) {
                tray.ContextMenu = menu;
                var update = Bind(panel, tray);
                tray.Icon = icon;
                tray.Text = demo ? "CoDirex - Demo" : "CoDirex - Click to review unavailable features";
                update(first);
                var dispatcher = panel.Dispatcher;
                if (demo) {
                    var timeout = new DispatcherTimer { Interval = TimeSpan.FromMinutes(3) };
                    timeout.Tick += delegate { dispatcher.InvokeShutdown(); };
                    timeout.Start();
                } else {
                    System.Threading.ThreadPool.QueueUserWorkItem(delegate {
                        try {
                            string line;
                            while ((line = Console.ReadLine()) != null) {
                                dispatcher.Invoke(update, line);
                            }
                        } finally { dispatcher.BeginInvokeShutdown(DispatcherPriority.Normal); }
                    });
                }
                Dispatcher.Run();
            }
            return 0;
        } catch { return 1; }
    }
}
