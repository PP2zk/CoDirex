using System;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Markup;
using System.Windows.Threading;
using System.Text.RegularExpressions;

internal static class PairWindow {
    internal static int Run() {
        try {
            if (!Console.IsInputRedirected) return 1;
            string ip = Console.ReadLine(), pin = Console.ReadLine();
            var expiry = DateTimeOffset.FromUnixTimeSeconds(long.Parse(Console.ReadLine()));
            if (!Regex.IsMatch(pin, @"^[0-9]{6}$") || expiry <= DateTimeOffset.UtcNow) return 1;
            return Create(ip, pin, expiry).ShowDialog() == true ? 42 : 2;
        } catch (Exception) { return 1; }
    }

    internal static Window Create(string ip, string pin, DateTimeOffset expiry) {
        var window = (Window)XamlReader.Parse(@"
<Window xmlns='http://schemas.microsoft.com/winfx/2006/xaml/presentation'
 Title='CoDirex' Width='430' SizeToContent='Height' ResizeMode='NoResize'
 WindowStartupLocation='CenterScreen' Background='#FAFAF8' FontFamily='Segoe UI'
 TextElement.Foreground='#172421' FontSize='14'>
 <Window.Resources>
  <Style TargetType='Button'>
   <Setter Property='Padding' Value='22,9'/>
   <Setter Property='Template'>
    <Setter.Value>
     <ControlTemplate TargetType='Button'>
      <Border CornerRadius='8' Background='{TemplateBinding Background}' Padding='{TemplateBinding Padding}'>
       <ContentPresenter HorizontalAlignment='Center'/>
      </Border>
      <ControlTemplate.Triggers>
       <Trigger Property='IsMouseOver' Value='True'><Setter Property='Opacity' Value='0.85'/></Trigger>
       <Trigger Property='IsPressed' Value='True'><Setter Property='Opacity' Value='0.65'/></Trigger>
       <Trigger Property='IsEnabled' Value='False'><Setter Property='Opacity' Value='0.45'/></Trigger>
      </ControlTemplate.Triggers>
     </ControlTemplate>
    </Setter.Value>
   </Setter>
  </Style>
 </Window.Resources>
 <ScrollViewer Background='#FAFAF8' VerticalScrollBarVisibility='Auto' HorizontalScrollBarVisibility='Disabled'>
  <StackPanel Margin='24'>
   <TextBlock FontSize='23' FontWeight='SemiBold' Text='Pair a phone'/>
   <TextBlock Name='Address' Foreground='#076454' Margin='0,6,0,12'/>
   <TextBlock TextWrapping='Wrap' Text='This phone will be able to read your chats and control Codex tasks on this computer.'/>
   <TextBlock Margin='0,20,0,8' FontWeight='SemiBold' Text='Enter the 6-digit PIN shown on your phone'/>
   <Border Background='White' CornerRadius='10' BorderThickness='1' BorderBrush='#076454'>
    <TextBox Name='Pin' AutomationProperties.Name='Pairing PIN' BorderThickness='0' Background='Transparent'
     FontFamily='Consolas' FontSize='30' FontWeight='Bold' Foreground='#172421' Padding='0,9' TextAlignment='Center'
     MaxLength='6' InputMethod.IsInputMethodEnabled='False' IsUndoEnabled='False'/>
   </Border>
   <DockPanel Margin='0,8,0,22' TextElement.FontSize='13' TextElement.Foreground='#566761'>
    <TextBlock Name='Time' DockPanel.Dock='Right'/>
    <TextBlock Name='Status' TextWrapping='Wrap' Foreground='#A8302B'/>
   </DockPanel>
   <StackPanel Orientation='Horizontal' HorizontalAlignment='Right'>
    <Button IsCancel='True' Name='Cancel' Background='Transparent' Foreground='#172421'>Cancel</Button>
    <Button IsDefault='True' Name='Pair' Background='#076454' Foreground='White' IsEnabled='False'>Pair</Button>
   </StackPanel>
  </StackPanel>
 </ScrollViewer>
</Window>");
        window.MaxHeight = SystemParameters.WorkArea.Height - 16;
        var input = (TextBox)window.FindName("Pin");
        var pair = (Button)window.FindName("Pair");
        var status = (TextBlock)window.FindName("Status");
        var time = (TextBlock)window.FindName("Time");
        ((TextBlock)window.FindName("Address")).Text = "Request from " + ip;
        var timer = new DispatcherTimer { Interval = TimeSpan.FromMilliseconds(250) };
        int left = 3;
        Action tick = delegate {
            int seconds = (int)Math.Ceiling((expiry - DateTimeOffset.UtcNow).TotalSeconds);
            if (seconds <= 0) { window.DialogResult = false; return; }
            time.Text = String.Format("Expires in {0}:{1:00}", seconds / 60, seconds % 60);
        };
        timer.Tick += delegate { tick(); };
        window.Loaded += delegate { input.Focus(); timer.Start(); tick(); };
        window.Closed += delegate { timer.Stop(); };
        input.PreviewTextInput += (s,e) => e.Handled = Regex.IsMatch(e.Text, "[^0-9]");
        input.TextChanged += delegate {
            if (input.Text.Length > 0) status.Text = "";
            pair.IsEnabled = Regex.IsMatch(input.Text, @"^[0-9]{6}$");
        };
        pair.Click += delegate {
            if (DateTimeOffset.UtcNow >= expiry) { window.DialogResult = false; return; }
            if (input.Text == pin) { window.DialogResult = true; return; }
            if (--left == 0) { window.DialogResult = false; return; }
            input.Clear();
            input.Focus();
            status.Text = left == 1 ? "Incorrect PIN. Last attempt." : "Incorrect PIN. 2 attempts left.";
        };
        return window;
    }
}
