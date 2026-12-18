# CoDirex for Android

CoDirex is a native English-language Android client for paired Windows computers. It requires Android 8.0 (API 26) or later and an IPv4 route from the phone to the PC.

Each phone remembers the latest completed reply it has seen in each chat. Its blue dot stays until you read that reply on the phone or 24 hours pass, even if a queued task starts. Forgetting a computer clears its read history. CoDirex only sends notifications for replies less than an hour old, including after reconnecting. Delivered notifications have no automatic timeout. Reading the reply on this phone clears both. Dismissing a notification leaves the dot intact.

## Build

Use JDK 21, Gradle 9.2.1, Android SDK platform 36 and build-tools 36.0.0. Set `ANDROID_HOME` to your SDK directory. From the repository root, run

```powershell
gradle -p android --no-daemon --max-workers=1 '-Dorg.gradle.jvmargs=-Xms32m -Xmx512m -XX:+UseSerialGC -XX:ActiveProcessorCount=2' :app:assembleDebug
& "$env:ANDROID_HOME\build-tools\36.0.0\apksigner.bat" verify --verbose android/app/build/outputs/apk/debug/app-debug.apk
```

Use `--offline` if Android Gradle Plugin 9.0.1, AndroidX Core 1.13.1, OkHttp 4.12.0 and the [CommonMark Java](https://github.com/commonmark/commonmark-java) core and GFM tables 0.33.0 dependencies are already cached. The debug APK is for personal testing. Reuse the same signing key for upgrades.

For an unsigned release build, run `gradle -p android :app:assembleRelease`. Sign the resulting APK with your own external key using Android SDK apksigner. A local build and the official release use different signing certificates. Use a different application ID for side-by-side testing.

See [First connection](../README.md#first-connection) for pairing.

## Transport check on Windows

Run `checks/Smoke.ps1` without arguments to test IP and port validation and saved address compatibility offline.

`checks/Smoke.ps1 -Address 127.0.0.1:PORT` compiles the actual Java transport with a cached `org.json` jar. Run it against an isolated test server, since it creates a new pairing. It checks pairing, reusing the certificate and token, listing chats, reading the first chat if present and rejecting a mismatched certificate. It does not exercise the Android UI or Android Keystore.
