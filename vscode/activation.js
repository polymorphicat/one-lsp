const { translator } = require('./i18n');

// Keep in sync with internal/server/languages.go and internal/lexical/languages.go.
// The key order also keeps the initialization options stable across installs.
const sources = {
  go: '**/*.go',
  java: '**/*.java',
  kotlin: '**/*.{kt,kts}',
  typescript: '**/*.{ts,tsx,mts,cts}',
  javascript: '**/*.{js,jsx,mjs,cjs}',
  python: '**/*.{py,pyi}',
  c: '**/*.c',
  cpp: '**/*.{cpp,cc,cxx,hpp,hh,hxx,C,H}',
  rust: '**/*.rs',
  csharp: '**/*.cs',
  php: '**/*.php',
  shellscript: '**/*.{sh,bash}',
  scala: '**/*.{scala,sbt}',
};
const properties = require('./package.json').contributes.configuration.properties;
const bundled = properties['one-lsp.bundledLanguages']?.default;
const optional = properties['one-lsp.navigationLanguages']?.items.enum || [];

function enabledLanguages(extensions, workspace) {
  if (bundled) {
    if (!workspace?.isTrusted) return [];
    const selected = workspace?.getConfiguration('one-lsp').inspect('bundledLanguages')?.globalValue;
    const enabled = Array.isArray(selected) ? selected : bundled;
    return Object.keys(sources).filter(id => bundled.includes(id) && enabled.includes(id));
  }
  // Only machine settings can opt into navigation without a language pack.
  const legacy = new Set();
  if (workspace?.isTrusted) {
    const settings = workspace.getConfiguration('one-lsp');
    if (settings.inspect('typescriptNavigation')?.globalValue === true) legacy.add('typescript');
    const selected = settings.inspect('navigationLanguages')?.globalValue;
    if (Array.isArray(selected)) {
      for (const id of optional) if (selected.includes(id)) legacy.add(id);
    }
  }
  // The packs are declarative. Check the enabled registry, not isActive.
  // The older syntax-only Kotlin VSIX shares the Kotlin ID but has no dependency.
  return Object.keys(sources).filter(id => {
    const deps = extensions.getExtension('rivetcat.one-code-' + id)?.packageJSON.extensionDependencies;
    return legacy.has(id) || (Array.isArray(deps) && deps.includes('rivetcat.one-lsp'));
  });
}

function hasJVM(enabled) {
  return enabled.some(id => ['java', 'kotlin', 'scala'].includes(id));
}

// Build inputs with server-side support for unsaved text, plus shared headers.
// Keep metadata handled only on disk in watchPatterns instead.
function sharedPatterns(enabled) {
  const patterns = [];
  if (enabled.includes('c') || enabled.includes('cpp')) patterns.push('**/*.h', '**/{CMakeLists.txt,*.cmake}');
  if (enabled.includes('rust')) patterns.push('**/{Cargo.toml,Cargo.lock}');
  if (enabled.includes('typescript') || enabled.includes('javascript')) patterns.push('**/{tsconfig,tsconfig.*,jsconfig}.json');
  if (hasJVM(enabled)) patterns.push('**/{pom.xml,*.gradle}');
  return patterns;
}

function selectors(enabled) {
  const result = enabled.map(language => ({ scheme: 'file', language }));
  if (enabled.includes('typescript')) result.push({ scheme: 'file', language: 'typescriptreact' });
  if (enabled.includes('javascript')) result.push({ scheme: 'file', language: 'javascriptreact' });
  const patterns = sharedPatterns(enabled);
  // These files may open as plain text or in a third-party DSL language.
  if (enabled.includes('scala')) patterns.push(sources.scala);
  if (enabled.includes('kotlin')) patterns.push('**/*.kts', '**/gradle/libs.versions.toml');
  for (const pattern of patterns) result.push({ scheme: 'file', pattern });
  // JVM imports can open either kind of virtual source without enabling
  // the other language for workspace files.
  if (hasJVM(enabled)) {
    result.push({ scheme: 'one-lsp', language: 'java' }, { scheme: 'one-lsp', language: 'kotlin' });
  }
  return result;
}

function watchPatterns(enabled) {
  const patterns = [
    ...enabled.map(id => sources[id]),
    ...sharedPatterns(enabled),
    '**/.one-lsp/{rpc,rpc-bindings}.json',
    '**/*.{yaml,yml}',
  ];
  if (enabled.includes('go')) patterns.push('**/{go.mod,go.work,go.sum,go.work.sum}');
  if (hasJVM(enabled)) {
    // The Kotlin source watcher already covers all .gradle.kts files.
    if (!enabled.includes('kotlin')) patterns.push('**/*.gradle.kts');
    patterns.push(
      '**/{gradle.properties,*.versions.toml,gradle.lockfile,maven.config,extensions.xml,gradle-wrapper.properties,maven-wrapper.properties}',
      '**/buildSrc/**/*.groovy',
      '**/{lib,libs}/*.{jar,aar}',
    );
  }
  return patterns;
}

// Workspace and language-specific settings cannot grant permission to
// send dependency coordinates to public repositories.
function sourceDownloadGroups(workspace, enabled) {
  if (!workspace.isTrusted || !hasJVM(enabled)) return [];
  const settings = workspace.getConfiguration('one-lsp');
  if (settings.inspect('autoDownloadSources')?.globalValue === false) return [];
  const groups = settings.inspect('sourceDownloadGroups');
  const allowed = groups?.globalValue ?? groups?.defaultValue;
  return Array.isArray(allowed) ? allowed.filter(id => typeof id === 'string') : [];
}

// Activation can precede didOpen. Wait for both trust and a document covered
// by an installed language extension. Never start one client per language.
function activateWhenTrusted(vscode, context, start, findServer) {
  const { workspace, extensions, commands, window } = vscode;
  const t = translator(vscode.env?.language);
  const failed = err => window.showErrorMessage(t('activation.failed', err.message));
  if (!workspace.isTrusted) {
    const grant = workspace.onDidGrantWorkspaceTrust(() => {
      if (!workspace.isTrusted) return;
      grant.dispose();
      activateWhenTrusted(vscode, context, start, findServer)?.catch(failed);
    });
    context.subscriptions.push(grant);
    return;
  }
  let active;
  let checking = false;
  let missing = false;
  const tryStart = async (doc, manual = false) => {
    if (active || checking || !workspace.isTrusted) return;
    const enabled = enabledLanguages(extensions, workspace);
    if (!enabled.length) return;
    const selector = selectors(enabled);
    const matches = d => d.uri.scheme === 'file' && vscode.languages.match(selector, d) > 0;
    if (!(doc && matches(doc)) && !workspace.textDocuments.some(matches)) return;
    let executable;
    if (findServer) {
      checking = true;
      try {
        executable = await findServer(vscode);
      } finally {
        checking = false;
      }
      if (!workspace.isTrusted || active) return;
      if (!executable) {
        if (!missing || manual) window.showInformationMessage(t('activation.missingServer'));
        missing = true;
        return;
      }
    }
    active = enabled;
    help.dispose();
    return start(context, enabled, selector, executable);
  };
  const wake = doc => tryStart(doc)?.catch(failed);
  const help = commands.registerCommand('one-lsp.showStatus', () => missing
    ? tryStart(undefined, true).catch(failed)
    : window.showInformationMessage(t('activation.enable')));
  const refresh = async () => {
    if (!active) return wake();
    if (enabledLanguages(extensions, workspace).join() === active.join()) return;
    const action = t('activation.reload');
    if (await window.showInformationMessage(t('activation.changed'), action) === action) {
      await commands.executeCommand('workbench.action.reloadWindow');
    }
  };
  context.subscriptions.push(help, workspace.onDidOpenTextDocument(wake), extensions.onDidChange(refresh),
    workspace.onDidChangeConfiguration(event => {
      if (event.affectsConfiguration('one-lsp.serverPath') && !active) return wake();
      if (event.affectsConfiguration('one-lsp.bundledLanguages') ||
          event.affectsConfiguration('one-lsp.typescriptNavigation') ||
          event.affectsConfiguration('one-lsp.navigationLanguages')) return refresh();
    }));
  return tryStart().catch(failed);
}
module.exports = { enabledLanguages, selectors, watchPatterns, hasJVM, activateWhenTrusted, sourceDownloadGroups };
