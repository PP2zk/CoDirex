using System;
using System.Collections.Generic;
using System.IO;
using System.Linq;
using System.Management.Automation;
using System.Threading.Tasks;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Markup;
using System.Windows.Media.Imaging;

[assembly: System.Reflection.AssemblyTitle("CoDirex Settings")]

internal sealed class SettingsWindow {
    [STAThread]
    static int Main(string[] args) {
        try {
            Environment.SetEnvironmentVariable("PSModulePath",
                Path.Combine(Environment.SystemDirectory, @"WindowsPowerShell\v1.0\Modules"));
            if(args.Length==1 && args[0]=="-Instances") HomeSettings.Show(null);
            else new SettingsWindow().Show();
            return 0;
        } catch (Exception error) {
            MessageBox.Show(error.Message, "CoDirex Settings", MessageBoxButton.OK, MessageBoxImage.Warning);
            return 1;
        }
    }

    readonly Window window = (Window)XamlReader.Parse(Desktop.Resource("Settings"));
    readonly string folder = AppDomain.CurrentDomain.BaseDirectory;
    // Settings may remain open across the first upgraded launch.
    string path {
        get {
            string home = Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData);
            return Path.Combine(home, Directory.Exists(Path.Combine(home, "DirectCodex")) ? "DirectCodex" : "CoDirex", "adapters.json");
        }
    }
    readonly ComboBox options, devices;
    readonly Button save, retry, refresh, unpair;
    readonly TextBlock error, hint;
    readonly StackPanel adapters;
    readonly List<string> ids = new List<string>();
    bool started;

    internal SettingsWindow() {
        window.MaxHeight = SystemParameters.WorkArea.Height - 16;
        window.Icon = BitmapFrame.Create(new Uri(Path.Combine(folder, "CoDirex-Settings.ico")));
        ((Button)window.FindName("Instances")).Click += delegate { HomeSettings.Show(window); };
        options = (ComboBox)window.FindName("Options");
        devices = (ComboBox)window.FindName("Devices");
        save = (Button)window.FindName("Save");
        retry = (Button)window.FindName("Retry");
        refresh = (Button)window.FindName("RefreshDevices");
        unpair = (Button)window.FindName("Unpair");
        error = (TextBlock)window.FindName("LoadError");
        hint = (TextBlock)window.FindName("DeviceHint");
        adapters = (StackPanel)window.FindName("Adapters");
        var exclusions = (StackPanel)window.FindName("Exclusions");
        options.SelectionChanged += delegate {
            exclusions.Visibility = options.SelectedIndex == 0 ? Visibility.Visible : Visibility.Collapsed;
        };
        window.ContentRendered += delegate {
            if (started) return;
            started = true;
            LoadAdapters();
            LoadDevices(null);
        };
        retry.Click += delegate { LoadAdapters(); };
        refresh.Click += delegate { LoadDevices(null); };
        unpair.Click += delegate {
            var row = devices.SelectedItem as PSObject;
            if (row == null) return;
            string message = "Unpair " + Field(row, "Label") +
                "? This device will lose access immediately. Other devices will stay connected.";
            if (MessageBox.Show(window, message, "CoDirex", MessageBoxButton.YesNo,
                MessageBoxImage.Question, MessageBoxResult.No) == MessageBoxResult.Yes)
                LoadDevices(Field(row, "ID"));
        };
        save.Click += delegate {
            var excluded = adapters.Children.Cast<CheckBox>().Where(c => c.IsChecked == true)
                .Select(c => (string)c.Tag).ToArray();
            try {
                Run("Save-AdapterPreference", path, ids[options.SelectedIndex], excluded);
                window.DialogResult = true;
            } catch (Exception e) { MessageBox.Show(window, e.Message, "CoDirex"); }
        };
    }

    internal void Show() { window.ShowDialog(); }

    // Each background operation owns its runspace. No WPF objects cross threads.
    PSObject[] Run(string command, params object[] args) {
        using (var ps = PowerShell.Create()) {
            ps.AddScript("$ErrorActionPreference='Stop'\n$AppFolder=$args[0]\n" + Desktop.Resource("Network"))
                .AddArgument(folder).AddStatement().AddCommand(command);
            foreach (object arg in args) ps.AddArgument(arg);
            var rows = ps.Invoke();
            if (ps.HadErrors) throw new Exception(ps.Streams.Error[0].ToString());
            return rows.ToArray();
        }
    }

    static string Field(PSObject row, string name) { return (string)row.Properties[name].Value; }

    async void LoadAdapters() {
        error.Visibility = retry.Visibility = Visibility.Collapsed;
        if (options.Items.Count == 0) {
            options.Items.Add("Loading adapters...");
            options.SelectedIndex = 0;
        }
        try {
            var data = await Task.Run(() => new {
                Preferences = Run("Get-AdapterPreference", path).Single(),
                Trusted = Run("Get-SettingsAdapters")
            });
            if (!window.IsVisible) return;
            string selection = Field(data.Preferences, "Default");
            if (String.IsNullOrEmpty(selection)) throw new InvalidDataException("Missing default adapter.");
            var excluded = LanguagePrimitives.ConvertTo<string[]>(data.Preferences.Properties["Excluded"].Value)
                ?? new string[0];
            ids.Clear();
            ids.Add("all");
            options.Items.Clear();
            options.Items.Add("All trusted adapters");
            adapters.Children.Clear();
            foreach (var row in data.Trusted) {
                string id = Field(row, "Id");
                if (ids.Contains(id)) continue;
                ids.Add(id);
                options.Items.Add(Field(row, "Adapter"));
            }
            if (!ids.Contains(selection)) {
                ids.Add(selection);
                options.Items.Add("Saved adapter (unavailable)");
            }
            foreach (string id in ids.Skip(1).Union(excluded, StringComparer.OrdinalIgnoreCase)) {
                var row = data.Trusted.FirstOrDefault(r => Field(r, "Id") == id);
                adapters.Children.Add(new CheckBox {
                    Tag = id, IsChecked = excluded.Contains(id, StringComparer.OrdinalIgnoreCase),
                    Margin = new Thickness(0,4,0,4),
                    Content = new TextBlock { TextWrapping = TextWrapping.Wrap, MaxWidth = 388,
                        Text = row == null ? "Offline: " + id : Field(row, "Adapter") }
                });
            }
            options.SelectedIndex = ids.IndexOf(selection);
            options.IsEnabled = save.IsEnabled = true;
        } catch (Exception e) {
            if (!window.IsVisible) return;
            options.Items.Clear();
            error.Text = "Could not load adapters. " + e.Message;
            error.Visibility = retry.Visibility = Visibility.Visible;
        }
    }

    async void LoadDevices(string removeId) {
        refresh.IsEnabled = unpair.IsEnabled = false;
        try {
            var rows = await Task.Run(() => Run("Get-CoDirexDevices", removeId));
            if (!window.IsVisible) return;
            devices.ItemsSource = rows;
            if (rows.Length > 0) devices.SelectedIndex = 0;
            unpair.IsEnabled = rows.Length > 0;
            hint.Text = rows.Length == 0 ? "No paired devices. Connect from CoDirex on your phone."
                : "Phone model when available, ID suffix, pairing IP and local time. Unpair takes effect immediately.";
        } catch (Exception e) {
            if (!window.IsVisible) return;
            devices.ItemsSource = null;
            hint.Text = e.Message;
        } finally { if (window.IsVisible) refresh.IsEnabled = true; }
    }
}
