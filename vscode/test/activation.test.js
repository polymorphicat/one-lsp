const { test } = require('node:test');
const assert = require('node:assert/strict');
const { EventEmitter } = require('node:events');
const { matchesGlob } = require('node:path');
const { activateWhenTrusted, enabledLanguages, selectors, watchPatterns } = require('../activation');
const manifest = require('../package.json');

function document(languageId, path = '', scheme = 'file') {
  return { languageId, uri: { scheme, path } };
}
function match(items, doc) {
  return Number(items.some(s => s.scheme === doc.uri.scheme &&
    (s.language ? s.language === doc.languageId : matchesGlob(doc.uri.path, s.pattern))));
}
function fixture(trusted, installed, docs) {
  const events = new EventEmitter();
  const listen = name => fn => {
    events.on(name, fn);
    return { dispose: () => events.off(name, fn) };
  };
  const calls = [];
  const context = { subscriptions: [] };
  const vscode = {
    workspace: { isTrusted: trusted, textDocuments: docs,
      getConfiguration: () => ({ inspect: () => undefined }),
      onDidChangeConfiguration: listen('configuration'),
      onDidGrantWorkspaceTrust: listen('trust'), onDidOpenTextDocument: listen('open') },
    extensions: { onDidChange: listen('install'), getExtension: id =>
      installed.has(id.replace('rivetcat.one-code-', '')) ?
        { isActive: false, packageJSON: { extensionDependencies: ['rivetcat.one-lsp'] } } : undefined },
    commands: { registerCommand: (name, fn) => listen(name)(fn), executeCommand: async cmd => calls.push(cmd) },
    window: { showInformationMessage: async (_, action) => action },
    languages: { match },
  };
  const activate = () => activateWhenTrusted(vscode, context, async (_, languages) => { calls.push(languages); });
  return { events, calls, vscode, activate, context };
}

test('core owns commands but does not register any language resources', () => {
  assert.equal(manifest.publisher + '.' + manifest.name, 'rivetcat.one-lsp');
  for (const key of ['languages', 'snippets', 'grammars']) assert.equal(manifest.contributes[key], undefined);
  for (const command of manifest.contributes.commands) assert.match(command.enablement, /isWorkspaceTrusted/);
  assert.deepEqual(enabledLanguages({getExtension: () => ({packageJSON:{version:'0.1.0'}})}), []);
  assert.deepEqual(selectors(['go']), [{scheme:'file', language:'go'}]);
  for (const id of ['java', 'kotlin']) {
    const list = selectors([id]);
    assert.deepEqual(list.filter(s => s.scheme === 'one-lsp').map(s => s.language), ['java', 'kotlin']);
    assert.deepEqual(list.filter(s => s.scheme === 'file' && s.language).map(s => s.language), [id]);
  }
  for (const id of ['java','kotlin','scala']) assert(selectors([id]).some(s => s.pattern === '**/{pom.xml,*.gradle}'));
  assert(selectors(['kotlin']).some(s => s.pattern === '**/gradle/libs.versions.toml'));
  assert(selectors(['scala']).some(s => s.pattern === '**/*.{scala,sbt}'));
  assert(selectors(['cpp']).some(s => s.pattern === '**/{CMakeLists.txt,*.cmake}'));
});
test('trust gate runs once, even after opening several languages', async () => {
  const { activate, events, vscode, calls } = fixture(false, new Set(['java','go']), [document('java'), document('go')]);
  await activate();
  assert.deepEqual(events.eventNames(), ['trust']);
  events.emit('open', document('java'));
  assert.deepEqual(calls, []);
  vscode.workspace.isTrusted = true;
  events.emit('trust');
  events.emit('trust');
  events.emit('open', document('go'));
  assert.deepEqual(calls, [['go','java']]);
});
test('TypeScript and TSX require user opt-in and trust, with no additional language pack', async () => {
  const setting = manifest.contributes.configuration.properties['one-lsp.typescriptNavigation'];
  assert.equal(setting.default, false);
  assert.equal(setting.scope, 'machine');
  const { vscode, calls, events, activate } = fixture(true, new Set(), [document('typescriptreact')]);
  const option = { workspaceValue: true };
  vscode.workspace.getConfiguration = () => ({ inspect: key => key === 'typescriptNavigation' ? option : undefined });
  await activate();
  events.emit('open', document('typescript'));
  assert.deepEqual(calls, []);
  option.globalValue = true;
  events.emit('open', document('typescriptreact'));
  events.emit('open', document('typescript'));
  assert.deepEqual(calls, [['typescript']]);
  assert.deepEqual(selectors(calls[0]).filter(item => item.language), [
    { scheme: 'file', language: 'typescript' }, { scheme: 'file', language: 'typescriptreact' },
  ]);
  vscode.workspace.isTrusted = false;
  assert.deepEqual(enabledLanguages(vscode.extensions, vscode.workspace), []);
  for (const id of ['typescript', 'typescriptreact']) assert(manifest.activationEvents.includes('onLanguage:' + id));
});
test('without a matching extension, wait for a supported document or a new install', async () => {
  const installed = new Set();
  const { activate, events, calls } = fixture(true, installed, [document('java')]);
  await activate();
  installed.add('kotlin');
  events.emit('install');
  events.emit('open', document('java'));
  assert.deepEqual(calls, []);
  events.emit('open', document('kotlin'));
  events.emit('open', document('kotlin'));
  assert.deepEqual(calls, [['kotlin']]);
  installed.add('java');
  events.emit('install');
  await Promise.resolve();
  assert.deepEqual(calls, [['kotlin'], 'workbench.action.reloadWindow']);
});

test('only trusted JVM workspaces can use the user source download policy', () => {
  const { sourceDownloadGroups } = require('../activation');
  const settings = {
    autoDownloadSources: { defaultValue: true, workspaceValue: true },
    sourceDownloadGroups: { defaultValue: manifest.contributes.configuration.properties['one-lsp.sourceDownloadGroups'].default,
      workspaceValue: ['local.private'] },
  };
  const workspace = { isTrusted: false, getConfiguration: () => ({ inspect: key => settings[key] }) };
  const groups = () => sourceDownloadGroups(workspace, ['kotlin']);
  assert.deepEqual(groups(), []);
  workspace.isTrusted = true;
  assert.deepEqual(sourceDownloadGroups(workspace, ['go']), []);
  assert(groups().includes('org.jetbrains.kotlin') && groups().includes('org.springframework'));
  assert(!groups().includes('local.private'));
  settings.sourceDownloadGroups.globalValue = ['io.example'];
  assert.deepEqual(groups(), ['io.example']);
  settings.autoDownloadSources.globalValue = false;
  assert.deepEqual(groups(), []);
});

test('optional language navigation uses one trusted client, ignores workspace overrides and handles JSX and headers', async () => {
  const setting = manifest.contributes.configuration.properties['one-lsp.navigationLanguages'];
  assert.deepEqual(setting.default, []);
  assert.equal(setting.scope,'machine');
  const ids = ['javascript','python','c','cpp','rust','csharp','php','shellscript','scala'];
  assert.deepEqual(setting.items.enum,ids);
  for (const id of [...ids,'javascriptreact']) assert(manifest.activationEvents.includes('onLanguage:'+id));
  const {vscode,calls,events,activate}=fixture(true,new Set(),[document('javascriptreact')]);
  const option = {workspaceValue:ids};
  vscode.workspace.getConfiguration = () => ({inspect: key=>key==='navigationLanguages'?option:undefined});
  await activate();
  assert.deepEqual(calls,[]);
  option.globalValue=[...ids,'java','go','python','unrecognized'];
  events.emit('open', document('javascriptreact'));
  events.emit('open', document('python'));
  assert.deepEqual(calls,[ids]);
  assert(selectors(['cpp']).some(s=>s.pattern==='**/*.h'));
  vscode.workspace.isTrusted=false;
  assert.deepEqual(enabledLanguages(vscode.extensions,vscode.workspace),[]);
});

const packs = {
  go: ['main.go'],
  java: ['App.java'],
  kotlin: ['Main.kt', 'script.kts', 'settings.gradle.kts'],
  typescript: ['a.ts', 'a.mts', 'a.cts', 'a.tsx'],
  javascript: ['b.js', 'b.mjs', 'b.cjs', 'b.jsx'],
  python: ['api.py', 'api.pyi'],
  c: ['server.c'],
  cpp: ['main.cpp', 'a.cxx', 'b.cc', 'src.C', 'b.hpp', 'a.hxx', 'a.hh', 'c.H'],
  rust: ['lib.rs'],
  csharp: ['app.cs'],
  php: ['index.php'],
  shellscript: ['run.sh', 'run.bash'],
  scala: ['Main.scala', 'build.sbt'],
};

test('each declarative language pack starts independently and watches only its sources', async () => {
  for (const [id, files] of Object.entries(packs)) {
    assert(manifest.activationEvents.includes('onLanguage:' + id));
    const { activate, calls, events } = fixture(true, new Set([id]), [document(id, '/src/' + files[0])]);
    await activate();
    events.emit('open', document(id));
    assert.deepEqual(calls, [[id]]);
    for (const [other, names] of Object.entries(packs)) {
      for (const name of names) {
        const hits = watchPatterns([id]).filter(pattern => matchesGlob('/src/' + name, pattern));
        const watched = id === other || (['java', 'scala'].includes(id) && name === 'settings.gradle.kts');
        assert.equal(hits.length, Number(watched), id + ' watching ' + name);
      }
    }
  }
});

test('a matching build file or alternate language ID alone can start one client without workspace scans', async () => {
  assert(manifest.activationEvents.every(event => event.startsWith('onLanguage:')));
  for (const [pack, language, path] of [
    ['javascript', 'javascriptreact', 'view.jsx'],
    ['typescript', 'typescriptreact', 'view.tsx'],
    ['javascript', 'json', 'jsconfig.json'],
    ['typescript', 'jsonc', 'tsconfig.json'],
    ['typescript', 'jsonc', 'settings/tsconfig.base.json'],
    ['javascript', 'json', 'tsconfig.web.dev.json'],
    ['rust', 'toml', 'Cargo.toml'],
    ['rust', 'plaintext', 'Cargo.lock'],
    ['scala', 'sbt', 'build.sbt'],
    ['scala', 'plaintext', 'build.sbt'],
    ['java', 'xml', 'pom.xml'],
    ['kotlin', 'groovy', 'settings.gradle'],
    ['scala', 'gradle', 'build.gradle'],
    ['kotlin', 'gradle-kotlin-dsl', 'build.gradle.kts'],
    ['kotlin', 'plaintext', 'deps.kts'],
    ['kotlin', 'toml', 'gradle/libs.versions.toml'],
    ['c', 'cmake', 'CMakeLists.txt'],
    ['cpp', 'plaintext', 'CMakeLists.txt'],
    ['cpp', 'cmake', 'build/paths.cmake'],
    ['cpp', 'c', 'stdio.h'],
    ['c', 'cpp', 'math.h'],
  ]) {
    assert(manifest.activationEvents.includes('onLanguage:' + language));
    const doc = document(language, '/src/' + path);
    const { activate, calls, events } = fixture(true, new Set([pack]), [doc]);
    await activate();
    events.emit('open', doc);
    assert.deepEqual(calls, [[pack]], pack + ' should start on ' + path);
    assert.equal(watchPatterns([pack]).filter(pattern => matchesGlob(doc.uri.path, pattern)).length, 1, path);
  }
});

test('unrelated files, unsupported schemes and disabled DSLs do not launch the server', async () => {
  const { activate, calls, events } = fixture(true, new Set(['java', 'cpp', 'typescript', 'go']), [
    document('java', '/lib/Example.java', 'one-lsp'),
    document('typescript', '/src/app.ts', 'git'),
    document('go', '/src/file.go', 'untitled'),
    document('plaintext', '/README.txt'),
    document('xml', '/other.xml'),
    document('json', '/package.json'),
    document('toml', '/Cargo.toml'),
    document('gradle-kotlin-dsl', '/build.gradle.kts'),
    document('sbt', '/build.sbt'),
    document('go.mod', '/go.mod'),
  ]);
  await activate();
  events.emit('open', document('sbt', '/build.sbt'));
  assert.deepEqual(calls, []);
  events.emit('open', document('xml', '/pom.xml'));
  assert.deepEqual(calls, [['go', 'java', 'typescript', 'cpp']]);
});

test('packs and machine settings form a stable union with no duplicated watchers or reload', async () => {
  const ids = Object.keys(packs);
  const installed = new Set(ids);
  const { activate, calls, events, vscode } = fixture(true, installed, [document('go')]);
  vscode.workspace.getConfiguration = () => ({
    inspect: key => ({ globalValue: key === 'typescriptNavigation' ? true : [...ids, 'scala'] }),
  });
  await activate();
  installed.delete('scala');
  installed.delete('typescript');
  events.emit('install');
  await Promise.resolve();
  assert.deepEqual(calls, [ids]);
  const patterns = watchPatterns(ids);
  for (const path of ['header.h', 'build.gradle.kts', 'pom.xml', 'build.gradle', 'gradle/libs.versions.toml',
    'tsconfig.json', 'tsconfig.base.json', 'jsconfig.json', 'CMakeLists.txt', 'go.work', 'go.work.sum', 'go.mod', 'go.sum',
    'Cargo.lock', 'Cargo.toml', 'libs/api.jar', 'buildSrc/X.groovy', '.one-lsp/rpc.json', 'config.yml']) {
    assert.equal(patterns.filter(pattern => matchesGlob('/repo/' + path, pattern)).length, 1, path);
  }
});

test('a newly enabled machine setting wakes an already open file once', async () => {
  const { activate, calls, events, vscode } = fixture(true, new Set(), [document('typescriptreact')]);
  const option = { workspaceValue: true };
  vscode.workspace.getConfiguration = () => ({ inspect: key => key === 'typescriptNavigation' ? option : undefined });
  await activate();
  const change = { affectsConfiguration: key => key === 'one-lsp.typescriptNavigation' };
  events.emit('configuration', change);
  assert.deepEqual(calls, []);
  option.globalValue = true;
  events.emit('configuration', change);
  events.emit('configuration', change);
  assert.deepEqual(calls, [['typescript']]);
});

test('localized activation prompts keep command identities and reload behavior', async () => {
  const installed = new Set(['go']);
  const { vscode, events, activate, calls } = fixture(true, installed, []);
  vscode.env = { language: 'es-MX' };
  const messages = [];
  vscode.window.showInformationMessage = async (text, button) => {
    messages.push({ text, button });
    return button;
  };
  await activate();
  events.emit('one-lsp.showStatus');
  assert.match(messages[0].text, /^Habilite una extensión/);
  events.emit('open', document('go'));
  installed.add('java');
  events.emit('install');
  await Promise.resolve();
  assert.equal(messages[1].button, 'Recargar ventana');
  assert.deepEqual(calls, [['go'], 'workbench.action.reloadWindow']);
});

test('missing server is actionable once and a late installation starts a single client', async () => {
  const doc = document('java');
  const { vscode, context, events } = fixture(true, new Set(['java']), [doc]);
  const messages = [];
  vscode.window.showInformationMessage = text => messages.push(text);
  vscode.window.showErrorMessage = assert.fail;
  const starts = [];
  let server;
  const activate = () => activateWhenTrusted(vscode, context,
    (_, langs, selector, path) => starts.push([langs, path]), async () => server);
  await activate();
  events.emit('open', doc);
  await new Promise(setImmediate);
  assert.deepEqual(starts, []);
  assert.equal(messages.length, 1);
  assert.match(messages[0], /one-lsp.serverPath/);
  server = process.execPath;
  events.emit('one-lsp.showStatus');
  events.emit('install');
  events.emit('open', doc);
  await new Promise(setImmediate);
  assert.deepEqual(starts, [[['java'], server]]);
  assert.equal(events.listenerCount('one-lsp.showStatus'), 0);
});
