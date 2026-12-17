param([string]$PreviewFolder)
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName PresentationFramework
$assembly = [Reflection.Assembly]::LoadFrom((Resolve-Path "$PSScriptRoot\..\dist\CoDirexLauncher.exe").Path)
$create = $assembly.GetType('PairWindow').GetMethod('Create',[Reflection.BindingFlags]'NonPublic,Static')
foreach ($case in 'success','wrong','cancel','close','expire') {
    $expiry = [DateTimeOffset]::UtcNow.AddSeconds($(if ($case -eq 'expire') { 1 } else { 120 }))
    $window = $create.Invoke($null,@('192.0.2.10','001234',$expiry))
    $window.ShowActivated = $false
    $window.ShowInTaskbar = $false
    $window.Opacity = 0
    $pin = $window.FindName('Pin')
    $pair = $window.FindName('Pair')
    $cancel = $window.FindName('Cancel')
    function Invoke-Button($button) {
        [Windows.Automation.Peers.ButtonAutomationPeer]::new($button).GetPattern('Invoke').Invoke()
    }
    $window.Add_ContentRendered({
        if ($case -eq 'expire') { return }
        if (!$pair.IsDefault -or !$cancel.IsCancel -or $pair.IsEnabled) { throw 'Keyboard defaults' }
        if ($case -eq 'cancel') { Invoke-Button $cancel; return }
        if ($case -eq 'close') { $window.Close(); return }
        $pin.Text = '000000'
        $event = [Windows.RoutedEventArgs]::new([Windows.Controls.Button]::ClickEvent)
        $pair.RaiseEvent($event)
        if ($pin.Text -or $window.FindName('Status').Text -notlike '*2 attempts*') { throw 'Wrong PIN feedback' }
        if ($case -eq 'wrong') {
            $pin.Text = '111111'
            $pair.RaiseEvent($event)
            $pin.Text = '222222'
        } else {
            $pin.Text = '001234'
            if ($PreviewFolder) {
                $view = $window.Content
                $view.UpdateLayout()
                foreach ($scale in 1,1.5) {
                    $image = [Windows.Media.Imaging.RenderTargetBitmap]::new([int]($scale*$view.ActualWidth),[int]($scale*$view.ActualHeight),96*$scale,96*$scale,[Windows.Media.PixelFormats]::Pbgra32)
                    $image.Render($view)
                    $png = New-Object Windows.Media.Imaging.PngBitmapEncoder
                    $png.Frames.Add([Windows.Media.Imaging.BitmapFrame]::Create($image))
                    $stream = [IO.File]::Create((Join-Path $PreviewFolder "pair-$scale.png"))
                    try { $png.Save($stream) } finally { $stream.Dispose() }
                }
            }
        }
        Invoke-Button $pair
    })
    if ($window.ShowDialog() -ne ($case -eq 'success')) { throw $case }
    Write-Host "Passed $case"
}
