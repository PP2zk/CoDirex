# CoDirex

**Pick up your Windows Codex chats on Android.**

Start a task in the ChatGPT desktop app, step away, and approve a tool request from your phone. When you return to your PC, the conversation and file changes are already there. Your PC keeps doing the work.

[Download for Android and Windows](https://github.com/PP2zk/CoDirex/releases/latest) · [Pair your phone](#first-connection) · [Build Android](android/README.md) · [Report a bug](https://github.com/PP2zk/CoDirex/issues)

<p align="center">
  <a href="docs/demo/live.svg"><img src="docs/demo/live.svg" width="31%" alt="Follow a checkout fix with three expanded tool calls"></a>
  <a href="docs/demo/queue.svg"><img src="docs/demo/queue.svg" width="31%" alt="Edit, steer or cancel a queued follow-up"></a>
  <a href="docs/demo/review.svg"><img src="docs/demo/review.svg" width="31%" alt="Review the test result and three changed files"></a>
</p>

<p align="center"><em>Follow a task · Manage the queue · Review changes</em><br><sub>Illustrated Android screens with sample data. Tap any screen to enlarge.</sub></p>

## Why CoDirex?

- **Keep your existing chats.** Launch ChatGPT with CoDirex once per desktop session. Open a recent conversation from your phone, even if you haven't opened it on the PC since restarting. CoDirex loads it on demand.
- **Connect directly.** The free, open-source native Android app talks to your Windows companion over HTTPS and secure WebSockets. Use your LAN or private VPN. You don't need a CoDirex account, relay or separate server.
- **Follow work as it happens.** Read live replies and activity titles, expand tool calls, inspect file changes and answer questions. Spot **Needs input** and **Needs approval** in Recent chats. Get background alerts for requests and completed replies, or switch between paired PCs.
- **Change course from your phone.** Steer a running task, queue a follow-up or branch a chat. Preview files and add or remove attachments when editing queued or previously sent messages.
- **Use your desktop settings.** Choose a model and reasoning effort from your PC's catalog, check usage limits and dictate a message with ChatGPT.

## What changes on Windows?

Android renders inline and display math offline. Wide display equations scroll horizontally. Unsupported input stays readable as source.

The companion also improves the desktop experience while your phone is disconnected. On compatible builds, long chats open with recent turns first and load older history as needed. The Windows companion uses the installed CLI with a [history directory cache](pc/history-cache/README.md) to speed up eligible long chat edits. The effort picker shows the levels each model offers, and encrypted reply suggestions can survive a desktop restart.

CoDirex is an independent project unaffiliated with OpenAI. You need your own desktop installation and provider access. Provider requests, including title generation and dictation, can consume usage.

**Windows setup** requests administrator approval to install the local Skydive submission helper even without a proxy. A program running as your Windows user can then submit tasks to Skydive without another prompt. Install only on a trusted PC. The helper uses Windows UI Automation and leaves the clipboard untouched. Skydive may take focus when opened.

When a compatible local Clash system proxy is enabled at launch, the same setup can install the Windows Packet Filter driver and an on-demand helper, even before you open Skydive. Setup may briefly disconnect network adapters. It saves and restores matching network profiles. Forwarding starts only for a verified Skydive session. Turn off System Proxy before launch to skip proxy setup. See [installation, driver licensing and removal](pc/skydive/README.md).

## Before you connect

Use Android 8+ and Windows x64 with the OpenAI.Codex desktop package. CoDirex checks the desktop modules and history format it needs. Updates can still break individual enhancements. If a tray warning appears, click the icon to review it or right-click to locate the log.

For new chats, **Computer default** follows the desktop account's saved local permission choice, subject to project and policy restrictions. If the PC has **Full access** selected, a new phone-created chat can run commands without asking for approval. Choose **Read only** on the phone to restrict that chat.

**Pair only a phone you trust with your computer.** A paired phone can read conversations, access files linked in chats, send tasks and answer approvals under your existing account and permissions. The default adapter selection includes active private IPv4 addresses, even on shared Wi-Fi, and Tailscale IPv4 addresses on Windows Tailscale Tunnel adapters. Choose a trusted adapter before launching. On networks marked Public, setup can request administrator approval to allow the phone listener (default TCP 8731) for private IPv4 and CGNAT addresses and narrow the matching Windows-generated block for this executable. This approval also covers proxy setup when applicable. Do not forward port 8731 to the internet.

## First connection

1. Download the Windows ZIP, Android APK and SHA256SUMS.txt from the same release. Compare the hashes with `Get-FileHash` in PowerShell. The Windows programs are unsigned.
2. Extract the ZIP to a permanent folder. From that folder run `.\CoDirexLauncher.exe -Install` in PowerShell to add two Start menu shortcuts. Keep the executables, CoDirexRoute.dll, icons and notices together.
3. Open **CoDirex Settings** and check the network selection. Save any work and quit ChatGPT completely. Start **ChatGPT with CoDirex** and note the reachable IPv4 address and port.
   For Tailscale, connect both devices to your tailnet before launching CoDirex and use the PC’s Tailscale IPv4 address.
4. Install the APK. Enter the PC address and port (default **8731**) on your phone and tap **Connect**. On the PC, enter the six-digit PIN shown on your phone within two minutes. Cancel unsolicited pairing requests.
5. Try a disposable chat first. Open **Settings** on Android to enable chat notifications. Background questions and approvals use the **Completed chats** channel. Tap a notification to open the chat. If alerts arrive late, use **Battery settings** to review background usage. On HyperOS, choose **No restrictions** under Battery saver. If your phone offers **Autostart settings**, allow CoDirex to start in the background. Check lock-screen privacy if conversation titles are sensitive.

## Optional standalone Codex instances

Open **CoDirex Settings** and choose **Standalone instances**. Give the instance a name, choose its Codex home folder and Codex executable, and assign an unused phone TCP port. Start any local model service yourself. For phone access, clear **Local only** and check the trusted adapters before you save.

Choose **Start** or create a **Desktop shortcut**. Add the address and port as another computer on Android and pair it separately. Each instance uses its own Codex configuration for permissions. You can respond to approval requests from the phone. Stop standalone instances before updating the companion.

Android keeps unsent text in memory by computer and chat. Switching chats or recreating the screen keeps the draft while the process survives. Ending the process discards it.

## Optional SillyTavern connection

Use matching Android and Windows builds with `CoDirexLauncher.exe` beside `CoDirex.exe`. This mode supports an installed SillyTavern 1.18.0 with its dependencies, Node on PATH and the default single user. Start the model backend yourself. Save work and stop any other Tavern server on port 8000 first.

1. From the companion directory run `.\CoDirex.exe --tavern "D:\Apps\SillyTavern" 192.168.1.10:8733`. Substitute the installation folder and a trusted PC IPv4 address reachable from Android. No firewall rule is installed.
2. Open or reload [the local Tavern tab](http://127.0.0.1:8000/) in your existing browser. Keep it running and connected to the model. The companion starts the server with an in-memory adapter without launching Chrome or modifying installed scripts. A frozen or closed tab interrupts access. Resume or reload it and reopen the conversation before retrying.
3. On Android add a computer using the chosen IP and port and pair by PIN. Select a character and open a conversation or tap **New chat**. The phone controls the connected tab, including its active conversation. Messages use Tavern generation and save to its normal history. Finish desktop edits and clear the desktop draft before switching or sending.
4. Use Ctrl+C after generation and saving finish. Run `.\CoDirex.exe --tavern --devices` or `.\CoDirex.exe --tavern --unpair <ID>` to manage this separate pairing store. The normal Codex companion can run alongside it on a different port.

Only single-character text is supported. No group chat, attachments, slash commands, macro input or background alerts. Check history before retrying an uncertain send. For isolated testing append a data directory and a config YAML path, in that order, to the startup command.

## Operation and recovery

- Each phone remembers the latest completed reply it has seen in each chat. Its blue dot stays until you read that reply on the phone or 24 hours pass, even if a queued task starts. Forgetting a computer clears its read history. CoDirex only sends notifications for replies less than an hour old, including after reconnecting. Delivered notifications have no automatic timeout. Reading the reply on this phone clears both. Dismissing a notification leaves the dot intact.
- Switching desktop accounts can leave local conversations and their linked files accessible to paired phones. Review paired devices before sharing a PC.
- Keep the PC awake and the companion running. For connection failures, check the selected address, phone route and Windows firewall. After an uncertain send, check the chat before retrying.
- In a new chat, applying a model or effort saves the desktop defaults. In an existing local chat, changing only effort stays in that chat. Switching models within a provider updates the chat and defaults.
- The launcher uses privileged local debugging pipes to integrate with the running desktop UI. It can change history loading, effort labels, activity titles and reply suggestions. Start ChatGPT normally after quitting the integrated instance to run without these changes.
- The PC displays the phone model and a short pairing ID. Android sends a model label and a per-PC identifier derived from the app package, Android ID and PC certificate. Open the chat list once after updating both devices to register an existing pairing. Reinstalling the same signed app in the same Android profile normally preserves this identifier. A fresh PIN approval replaces the matching login. Unmatched older entries stay separate.
- Local state under `%LOCALAPPDATA%\CoDirex` can include uploaded files, previews and encrypted suggestion data. Saved replies follow the local chat and turn across ChatGPT account switches. Anyone using the same Windows login with access to that chat may see its suggestion. Unpairing does not erase previously transferred files. To revoke a phone, select it in **CoDirex Settings → Paired devices → Unpair**.
- **Desktop restarts.** Save your work before confirming a manual restart. CoDirex can force quit the listed instances if they do not close normally. When ChatGPT hands a restart to CoDirex, the launcher reconnects it automatically. After a Windows Store update, you may see ChatGPT open twice. CoDirex checks the update ID and the new installation, then asks the matching instance to exit normally once so it can reopen with phone access. If access stays offline, save your work, quit ChatGPT and reopen **ChatGPT with CoDirex**.
- For updates, quit the integrated desktop app and replace files in place. Install the new APK over the same signed package. Other application IDs require separate pairing.

## Build and test

Prepare the [native helper build inputs](pc/skydive/README.md) and [Detours source archive](pc/history-cache/README.md) first. On Windows x64, install Go 1.26, GNU windres for MinGW x64, Visual Studio MSBuild with Roslyn and the .NET Framework 4.x C# compiler with WPF and Windows PowerShell. Use Node.js for the JavaScript tests. See the [Android build instructions](android/README.md) for Gradle and SDK versions.

```powershell
cd pc
.\Build-CoDirex.ps1
.\Test-Network.ps1
powershell.exe -NoProfile -File .\Test-Update.ps1
.\Test-PairWindow.ps1
node --test *.test.cjs
$env:DIRECT_TEST_EXE = (Resolve-Path ../dist/CoDirex.exe).Path
go test -count=1 ./...
```

Set DIRECT_TEST_CLI to the matching desktop CLI executable for isolated integration tests. Set DIRECT_JAVA_TEST to 1 for the optional Java transport check with a cached org.json JAR.

## Security and licensing

[Report a vulnerability privately](https://github.com/PP2zk/CoDirex/security/advisories/new). Keep PINs, tokens, private chats and personal paths out of public issues.

CoDirex is [MIT licensed](LICENSE). The separately downloaded Windows Packet Filter driver has [its own license](https://www.ntkernel.com/windows-packet-filter/licensing/). Preserve the bundled NDISAPI and GSL license files, [Windows notices](dist/NOTICE.txt) and [Android notices](android/app/src/main/assets) with redistributions. ChatGPT and Codex belong to their respective owners and are distributed separately.
