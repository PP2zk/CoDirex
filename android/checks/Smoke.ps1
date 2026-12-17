param([string]$Address)
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$json = (Get-ChildItem "$env:USERPROFILE\.gradle\caches\modules-2\files-2.1\org.json\json" -Recurse -Filter 'json-*.jar' | Where-Object { $_.Name -match '^json-\d+.jar$' } | Select-Object -First 1).FullName
if (-not $json) { throw 'A cached org.json jar is required for this JVM-only test' }
$out = Join-Path $root 'build/smoke'
javac -encoding UTF-8 -d $out -cp $json "$root/app/src/main/java/dev/direct/codex/Pc.java" "$root/app/src/main/java/dev/direct/codex/TurnPager.java" "$root/app/src/main/java/dev/direct/codex/TurnActivity.java" "$root/app/src/main/java/dev/direct/codex/ChatState.java" "$root/app/src/main/java/dev/direct/codex/LinkTargets.java" "$PSScriptRoot/LinkSmoke.java" "$PSScriptRoot/Smoke.java"
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
java -cp "$out;$json" dev.direct.codex.LinkSmoke
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
if ($Address) { java -cp "$out;$json" dev.direct.codex.Smoke $Address }
else { java -cp "$out;$json" dev.direct.codex.Smoke }
exit $LASTEXITCODE
