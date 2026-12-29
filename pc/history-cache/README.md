# Lightweight Windows history acceleration

The regular Windows x64 build embeds a launcher, a directory cache and the
[Detours license](LICENSE.md). It runs the installed Codex CLI. Exclude any
legacy `dist/native-index` tree when packaging. Leave files mapped by an
older running desktop untouched.

## Build

Use the Visual Studio x64 C++ tools and Windows SDK. Save the
[Microsoft Detours 4.0.1 source zip](https://codeload.github.com/microsoft/Detours/zip/refs/tags/v4.0.1)
as `.inspect/detours401.zip` at the repository root. The build checks the
archive digest. Run `pc/Build-CoDirex.ps1 -Stage` as usual. For development
from pc, run `./history-cache/build.ps1` before `go test -tags historycache ./...`.
Untagged Go builds use the ordinary CLI.

## Scope and recovery

Only CoDirex-launched local stdio app servers use the cache. The desktop
retains all entries in native order. Only complete enumerations are reused.
Changes under either history root invalidate cached listings. Existing
enumeration handles finish their own snapshot.

For a paginated session with at least 1,000 inherited ordinals, the bridge
requests immediate unload on unsubscribe unless the resume already sets
a delay. A dedicated process is eligible for an idle edit after backfill,
with at least eight history segments and no stored goal. Missing, ambiguous
or unreadable chain entries keep the operation on the desktop. The worker
uses a temporary omission list gated after initialization and only after
desktop release. It never starts a turn. The desktop resumes the new path
and receives the revert event and result before submitting the edited turn.

Set `CODIREX_NATIVE_INDEX=off` before launching to disable both optimizations.
The desktop passes a single-use bridge marker alongside its edit pipe.
Clearing the source version during restart preparation does not disable the cache.
In history.log, client=activation records initialization. Look for path=indexed
after the CLI attaches and confirms the history root. Other paths identify an
opt-out, an unmarked launch, or the failing initialization step.
On activation, `prepare_ms` includes helper staging attempts (`stage_ms`,
`staged_files`) and hash checks (`verify_ms`). A reused cache skips staging.
`start_ms` measures the first process start, and `fallback_start_ms` measures
a second attempt only if the OS rejected the first launch. `initialize_ms`
runs from successful launch to the matching CLI reply, including any wait
for the desktop request. Durations are truncated to whole milliseconds.
Check `%LOCALAPPDATA%\CoDirex\history.log` for `client=handoff`. A successful
handoff logs `path=indexed`. If the outcome is uncertain, inspect the latest
history before retrying. The bridge never retries a dispatched revert.
