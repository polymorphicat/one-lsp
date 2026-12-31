const vscode = require('vscode');
const { translator } = require('./i18n');
const { spawn } = require('node:child_process');
const { once } = require('node:events');
const { installedServer, workspaceTransport } = require('./shared');
const { createStatus } = require('./status');
const { activateWhenTrusted, sourceDownloadGroups, hasJVM, watchPatterns } = require('./activation');

const { existsSync } = require('node:fs');
const { join } = require('node:path');

const t = translator(vscode.env.language);
let client;
let syncProcess;
let lifetime;

async function buildArguments(folder) {
  const root = folder.uri.fsPath;
  const config = vscode.workspace.getConfiguration('one-lsp', folder.uri);
  const choices = [];
  const add = (tool, program, wrapper) => {
    const extra = config.get(tool + 'Arguments', []);
    const append = (label, flags) => choices.push({
      label, description: extra.join(' '),
      args: ['import', '--tool', tool, ...flags, root, ...extra],
    });
    append(program + ' (PATH)', []);
    if (existsSync(join(root, wrapper))) append(t('action.wrapper', wrapper), ['--wrapper']);
  };
  if (existsSync(join(root, 'pom.xml'))) add('maven', 'mvn', process.platform === 'win32' ? 'mvnw.cmd' : 'mvnw');
  if (['settings.gradle', 'settings.gradle.kts', 'build.gradle', 'build.gradle.kts'].some(f => existsSync(join(root, f)))) {
    add('gradle', 'gradle', process.platform === 'win32' ? 'gradlew.bat' : 'gradlew');
  }
  if (!choices.length) {
    vscode.window.showWarningMessage(t('action.noBuild', root));
    return;
  }
  const choice = await vscode.window.showQuickPick(choices, {
    title: t('action.pickTitle', folder.name),
    placeHolder: t('action.pickDetail'),
  });
  return choice?.args;
}

// Only a user setting can select variables. Never look up a name supplied
// by a source annotation or a workspace setting in the editor process.
function rpcEnvironment() {
  const values = Object.create(null);
  if (!vscode.workspace.isTrusted) return values;
  const allowed = vscode.workspace.getConfiguration('one-lsp').inspect('rpcEnvironment')?.globalValue;
  for (const [service, keys] of Object.entries(allowed || {})) {
    if (!Array.isArray(keys)) continue;
    const endpoints = Object.create(null);
    for (const key of keys) {
      if (typeof key !== 'string' || !/^[A-Za-z_][A-Za-z0-9_]*$/.test(key)) continue;
      const value = process.env[key];
      if (value && /^(?:(?:https?|grpcs?):\/\/|dns:\/\/\/)?[a-z0-9.-]+(?::[0-9]+)?\/?$/i.test(value)) {
        endpoints[key] = value;
      }
    }
    values[service] = endpoints;
  }
  return values;
}

function activate(context) {
  return activateWhenTrusted(vscode, context, start);
}

async function start(context, languages, documentSelector) {
  const { LanguageClient, State, ErrorAction, CloseAction } = require('vscode-languageclient/node');
  const name = process.platform === 'win32' ? 'one-lsp.exe' : 'one-lsp';
  const bundled = context.asAbsolutePath('bin/' + name);
  const shared = ['darwin', 'linux'].includes(process.platform) &&
    vscode.workspace.getConfiguration('one-lsp').get('shareWorkspaceIndex', true);
  const executable = shared ? installedServer(bundled) : bundled;
  lifetime = new AbortController();
  const jvm = hasJVM(languages);
  const goBuild = () => vscode.workspace.getConfiguration('one-lsp').get('goBuild', {});
  const watchers = watchPatterns(languages).map(glob => vscode.workspace.createFileSystemWatcher(glob));
  const output = vscode.window.createOutputChannel(t('action.output'));
  const rpc = vscode.window.createOutputChannel('One LSP RPC');
  context.subscriptions.push(...watchers, output, rpc);

  client = new LanguageClient(
    'one-lsp',
    'One LSP',
    shared ? workspaceTransport(executable, lifetime.signal, t) : { command: executable },
    {
      // Restart the whole LSP session so languageclient replays didOpen with
      // current unsaved text and registers file watchers after initialize.
      errorHandler: shared ? {
        error: () => ({ action: ErrorAction.Continue, handled: true }),
        closed: () => ({
          action: lifetime.signal.aborted ? CloseAction.DoNotRestart : CloseAction.Restart,
          handled: true,
        }),
      } : undefined,
      initializationOptions: {
        indexMode: vscode.workspace.getConfiguration('one-lsp').get('indexMode', 'onDemand'),
        languages, status: true, indexStatusVersion: 1, rpcEnvironment: rpcEnvironment(),
        goBuild: languages.includes('go') ? goBuild() : undefined,
        goToolchain: shared && languages.includes('go') ? {
          root: process.env.GOROOT, searchPath: process.env.PATH,
          goPath: process.env.GOPATH, moduleCache: process.env.GOMODCACHE,
        } : undefined,
        sourceDownloadGroups: sourceDownloadGroups(vscode.workspace, languages),
        disableIndexCache: !vscode.workspace.getConfiguration('one-lsp').get('indexCache', true),
      },
      documentSelector,
      synchronize: { fileEvents: watchers },
    },
  );

  async function showRPC() {
    const report = await client.sendRequest('oneLsp/rpc', {});
    rpc.clear();
    for (const issue of report.issues) rpc.appendLine(issue);
    for (const link of report.links) {
      const file = vscode.workspace.asRelativePath(vscode.Uri.parse(link.uri));
      rpc.appendLine(file + ':' + (link.range.start.line + 1) + '  ' + (link.operation || 'RPC') + ' [' + link.source + ']');
      rpc.appendLine('  ' + (link.from || '?') + ' → ' + (link.to || '?') + '  ' +
        (link.handler?.name || link.issue || ''));
      if (link.bindings) rpc.appendLine('  ' + link.bindings.join(', '));
      if (link.evidence) rpc.appendLine('  ' + link.evidence.join(' → '));
    }
    if (!report.links.length && !report.issues.length) rpc.appendLine(t('action.noRpc'));
    rpc.show(true);
  }

  async function previewRPCBindings() {
    const folders = vscode.workspace.workspaceFolders || [];
    if (!folders.length) return vscode.window.showWarningMessage(t('action.openFolder'));
    const active = vscode.window.activeTextEditor?.document.uri;
    const folder = (active && vscode.workspace.getWorkspaceFolder(active)) ||
      (folders.length === 1 ? folders[0] : await vscode.window.showWorkspaceFolderPick());
    if (!folder) return;
    const { bindings, issues } = await client.sendRequest('oneLsp/previewRPCBindings', { uri: folder.uri.toString() });
    if (issues.length) {
      rpc.clear();
      for (const issue of issues) rpc.appendLine(issue);
      rpc.show(true);
    }
    if (!bindings.calls.length && !bindings.handlers.length) {
      if (!issues.length) vscode.window.showInformationMessage(t('action.noInlineRpc', folder.name));
      return;
    }
    const doc = await vscode.workspace.openTextDocument({ language: 'json', content: JSON.stringify(bindings, null, 2) + '\n' });
    await vscode.window.showTextDocument(doc, { preview: false });
    const message = t('action.reviewRpc', folder.name);
    if (issues.length) vscode.window.showWarningMessage(t('action.skipped', message));
    else vscode.window.showInformationMessage(message);
  }

  async function openRPC(uri, position) {
    const results = await client.sendRequest('oneLsp/rpcTarget', { textDocument: { uri }, position });
    if (results.length !== 1) return showRPC();
    const { start, end } = results[0].range;
    await vscode.window.showTextDocument(vscode.Uri.parse(results[0].uri), {
      selection: new vscode.Range(start.line, start.character, end.line, end.character),
    });
  }

  async function reload() {
    const reports = await client.sendRequest('oneLsp/reloadClasspath', {});
    for (const [root, report] of Object.entries(reports || {})) {
      output.appendLine(root);
      if (report.tool) output.appendLine(t('action.build', report.tool, report.modules));
      output.appendLine(t('action.jars', report.jars, report.classes));
      for (const missing of report.missing || []) output.appendLine(t('action.missing', missing));
      for (const issue of report.issues || []) output.appendLine(issue);
    }
    output.show(true);
  }

  async function run(action) {
    if (!jvm) return vscode.window.showWarningMessage(t('action.requireJvm'));
    if (!vscode.workspace.isTrusted) {
      return vscode.window.showWarningMessage(t('action.requireTrust'));
    }
    const folders = vscode.workspace.workspaceFolders || [];
    const folder = folders.length === 1 ? folders[0] : await vscode.window.showWorkspaceFolderPick();
    if (!folder) return;
    if (folder.uri.scheme !== 'file') {
      return vscode.window.showWarningMessage(t('action.requireLocal'));
    }
    const args = action === 'import' ? await buildArguments(folder) : [action, folder.uri.fsPath];
    if (!args) return;
    const title = t('action.' + action);
    if (syncProcess) return vscode.window.showInformationMessage(t('action.busy'));
    return vscode.window.withProgress(
      { location: vscode.ProgressLocation.Notification, title: 'One LSP · ' + title, cancellable: true },
      async (_, token) => {
        const child = spawn(executable, args, { stdio: ['ignore', 'pipe', 'pipe'] });
        syncProcess = child;
        const cancel = token.onCancellationRequested(() => child.kill());
        try {
          output.clear();
          for (const stream of [child.stdout, child.stderr]) {
            stream.setEncoding('utf8').on('data', (data) => output.append(data));
          }
          const [code] = await once(child, 'close');
          if (token.isCancellationRequested) output.appendLine(t('action.cancelled'));
          else if (code !== 0) {
            output.appendLine(t('action.failed'));
            vscode.window.showWarningMessage(t('action.seeOutput', output.name));
          }
          await reload();
        } finally {
          cancel.dispose();
          syncProcess = undefined;
        }
      },
    );
  }

  context.subscriptions.push(
    vscode.workspace.registerTextDocumentContentProvider('one-lsp', {
      provideTextDocumentContent: (uri) => client.sendRequest('oneLsp/readClass', { uri: uri.toString(true) }),
    }),
    vscode.commands.registerCommand('one-lsp.openRPC', openRPC),
    vscode.commands.registerCommand('one-lsp.showRPC', showRPC),
    vscode.commands.registerCommand('one-lsp.previewRPCBindings', previewRPCBindings),
    vscode.commands.registerCommand('one-lsp.rescan', () => client.sendRequest('oneLsp/rescan', {})),
    vscode.commands.registerCommand('one-lsp.reloadClasspath', reload),
    vscode.commands.registerCommand('one-lsp.syncSources', () => run('sync-sources')),
    vscode.commands.registerCommand('one-lsp.syncDependencies', () => run('sync')),
    vscode.commands.registerCommand('one-lsp.importBuild', () => run('import')),
    vscode.commands.registerCommand('one-lsp.forgetBuild', () => run('forget')),
  );
  context.subscriptions.push(createStatus(vscode, client, State, languages));
  await client.start();
  if (languages.includes('go')) {
    context.subscriptions.push(vscode.workspace.onDidChangeConfiguration(async event => {
      if (!event.affectsConfiguration('one-lsp.goBuild')) return;
      const options = goBuild();
      try {
        if (client.isRunning()) await client.sendRequest('oneLsp/setGoBuild', {goBuild:options});
        client.clientOptions.initializationOptions.goBuild = options;
      } catch (err) {
        vscode.window.showErrorMessage(t('action.goBuild', err.message));
      }
    }));
  }
  await vscode.commands.executeCommand('setContext', 'oneLsp.running', true);
  await vscode.commands.executeCommand('setContext', 'oneLsp.jvm', jvm);
}

async function deactivate() {
  syncProcess?.kill();
  lifetime?.abort();
  if (client?.isRunning()) await client.stop();
}

module.exports = { activate, deactivate };
