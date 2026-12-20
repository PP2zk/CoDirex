# Skydive integration

## Native launch

The local Skydive skill checks the CoDirex, ChatGPT and Skydive process chain. If no child exists, it requests a native launch through the existing desktop pipe. The desktop selects one ChatGPT renderer and calls its companion service once without sidebar coordinates. ChatGPT can stay minimized, but Skydive may take focus. No sidebar clicks or keyboard shortcut are used for startup.

The skill verifies the child separately. On a missing service, ambiguous window or uncertain dispatch, inspect status before retrying. Existing children are reused. The native launcher does not send task text or stop a running task.

## Task submission

The launcher installs CoDirexSubmit under Program Files with phone setup, including on direct connections. When the relay needs installation, the same elevated process installs both. Build the embedded helper with Visual Studio MSBuild and Roslyn. Changes to the installed binary require fresh approval.

An on-demand task runs in the interactive session for one request. A local program running under that user can request submission without another dialog. Grant setup only on a trusted desktop. The helper accepts a Skydive PID, ChatGPT PID and up to 256 KiB of UTF-8 text through a local user-scoped pipe. It checks the package, session, parent and executable path, writes an empty editor via UI Automation ValuePattern and checks text and focus before pressing Enter. Keep the desktop available. If interrupted, check the draft and task history before retrying. No clipboard fallback. Verify task completion separately.

## Optional local Clash system proxy

Use ChatGPT with CoDirex. The Windows companion checks the current user's manual proxy switch every two seconds. A disabled proxy leaves the relay and driver alone. Phone access has its own firewall check. For an enabled proxy, the launcher requires a loopback IPv4 or localhost endpoint for HTTPS, a recognized Clash or Mihomo listener, and a successful SOCKS5 no-auth greeting. Once the phone listener is ready, a matching proxy triggers setup even if Skydive is closed. Only the packaged ChatGPT desktop’s own Skydive child can trigger forwarding. PAC, remote endpoints, HTTP-only proxies and unknown core names are skipped. See route.h for the exact tests. A running Clash UI alone is insufficient.

On first eligible use without a driver, CoDirex retrieves the official [Windows Packet Filter 3.6.2.1 x64 installer](https://github.com/wiresock/ndisapi/releases/tag/v3.6.2) through the user proxy. It checks the pinned SHA-256 before elevation and again before staging the verified bytes under Program Files. The MSI is cached in %LOCALAPPDATA%\CoDirex and is not bundled. Check the [vendor license](https://www.ntkernel.com/windows-packet-filter/licensing/) before use. The system-wide driver remains installed and setup may briefly interrupt networking.

Before running the driver MSI, the elevated launcher records Public and Private profiles in memory. After setup, including on failure, it checks them for up to 20 seconds. It restores changed categories on the same adapter GUID and network name (ZeroTier network ID for standard ZeroTier adapters). Domain profiles and new networks are excluded. Check any networks that did not return manually.

One UAC approval covers driver installation, profile recovery, helper setup and firewall repair for the relay and the active CoDirex phone listener. Phone setup can request its own approval when launching independently. The MSI shows progress and does not force a restart. Existing driver installations are left alone. An existing idle CoDirex task is reused after checking the action and directory permissions. The launcher replaces the old helper and retires its WinDivert files. A changed helper requires fresh approval. After cancelling, toggle System Proxy or restart the desktop to retry.

Setup checks for the Windows private-only prompt's matching public inbound TCP block on this user's exact relay executable. It permanently excludes only TCP 34010 from that all-port block. UDP, other applications, custom port lists and other profiles stay unchanged. If the same conflict appears later, the next eligible launch can request repair without reinstalling the driver. A matching rule already repaired needs no approval. Only the running relay adds an allow rule, limited to its application and adapter.

The relay verifies the actual Skydive parent against the desktop launched by CoDirex. Temporary desktop processes opened by conversation links do not select the route. With a valid route, the monitor checks the installed helper's TCP 34010 listener every two seconds. If the listener disappears, recovery uses the existing task without elevation and backs off to one minute on repeated failures. A forced exit can leave a temporary rule behind. The replacement relay only reclaims its marked inbound allow rule for the same executable and port.

Check %LOCALAPPDATA%\CoDirex\enhancements.log for relay exits, launcher results and listener PIDs. Recovery supports new connections. It cannot migrate established TCP streams or resubmit interrupted tasks.

While active, the SDK filter processes traffic on the default IPv4 adapter. Only new TCP 443 connections owned by the verified Skydive child are redirected. The temporary application firewall rule covers TCP 34010 on this interface and active profiles. Only mapped peers are accepted. Visible TLS SNI goes to Clash over SOCKS5. Without a usable name the relay uses the original IP. It does not decrypt TLS. IPv6 and UDP are outside scope. Limits are 64 concurrent streams and 256 tracked connections. Toggle System Proxy after changing adapters.

Exit ChatGPT with CoDirex and run `./CoDirexLauncher.exe -RemoveSkydive` to remove both helpers and their tasks. Remove the driver separately in Windows Apps only if no other software needs it.

## Build

Cache [NDISAPI v3.6.2](https://codeload.github.com/wiresock/ndisapi/zip/refs/tags/v3.6.2) as sdk.zip and [Microsoft GSL v4.2.0](https://codeload.github.com/microsoft/GSL/zip/refs/tags/v4.2.0) as gsl.zip in %LOCALAPPDATA%\CoDirex-build. Use MSVC x64 with ATL, Windows SDK, tar and Python. Run pc\Build-CoDirex.ps1 -Stage -TestRelay for checksum verification, synthetic flow replay, isolated firewall rules, TLS and route tests. Deploy CoDirexRoute.dll beside CoDirexLauncher.exe and include both SDK license notices from dist/skydive.
