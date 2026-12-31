#!/bin/bash
# Exercise Core in a real VS Code extension host, with no installed language
# extensions or service. The only workspace opened is generated below.
set -euo pipefail
cd "$(dirname "$0")/.."
code="${ONE_LSP_VSCODE:-code}"
work=$(mktemp -d "${TMPDIR:-/tmp}/one-lsp-host.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
work=$(cd "$work" && pwd -P)
ext="$work/extensions/rivetcat.one-lsp"
mkdir -p "$ext" "$work/probe" "$work/src" "$work/home"
cp vscode/{package.json,package-lock.json,activation.js,status.js,extension.js,shared.js,i18n.js,package.nls*.json} "$ext/"
cp -R vscode/schemas "$ext/"
npm --prefix "$ext" ci --ignore-scripts --omit=dev --no-audit --no-fund
./scripts/build-server.sh "$work/home/.local/share/one-lsp"
export HOME="$work/home" ONE_LSP_INDEX_CACHE="$work/cache"
echo '{"name":"one-lsp-host-probe","version":"0.0.1","publisher":"local","engines":{"vscode":"^1.82.0"}}' > "$work/probe/package.json"
node - "$work/src" <<'NODE'
const {cases,unmark}=require('./integration/test/navigation-cases');
const fs=require('node:fs'),path=require('node:path');
for (const [,from,src,to,dest] of cases) {
  for (const [name,text] of [[from,src],[to,dest]]) {
    const file=path.join(process.argv[2],name);
    fs.mkdirSync(path.dirname(file),{recursive:true});
    fs.writeFileSync(file,unmark(text));
  }
}
NODE
for state in false true; do
  profile="$work/profile-$state"
  mkdir -p "$profile/User"
  export ONE_LSP_TEST_ENABLED="$state"
  node - > "$profile/User/settings.json" <<'NODE'
const {languages}=require('./integration/test/navigation-cases');
console.log(JSON.stringify({
  'update.mode':'none', 'telemetry.telemetryLevel':'off', 'extensions.autoUpdate':false,
  'extensions.autoCheckUpdates':false, 'git.enabled':false, 'one-lsp.shareWorkspaceIndex':false,
  'one-lsp.navigationLanguages':process.env.ONE_LSP_TEST_ENABLED==='true'?languages:undefined,
}));
NODE
  "$code" --user-data-dir="$profile" --extensions-dir="$work/extensions" --disable-gpu \
    --skip-welcome --skip-release-notes --disable-workspace-trust --disable-extension vscode.typescript-language-features \
    --disable-extension vscode.php-language-features --extensionDevelopmentPath="$work/probe" \
    --extensionTestsPath="$PWD/vscode/test/navigation-host.cjs" "$work/src" > "$work/log" 2>&1 || { tail -40 "$work/log"; exit 1; }
  grep 'PASS ' "$work/log"
  grep -q "PASS VS Code .* enabled $state" "$work/log"
done
