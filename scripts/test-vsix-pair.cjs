// Exercise the shipped modules directly. No editor, user profile or global service.
const assert = require('node:assert/strict');
const { execFileSync } = require('node:child_process');
const fs = require('node:fs');
const { createRequire } = require('node:module');
const { join, resolve } = require('node:path');
const { test } = require('node:test');
const { pathToFileURL } = require('node:url');

test('separate VSIXs support an external installation, optional provisioning and a shared daemon',
  { timeout: 90000 }, async t => {
    const home = fs.mkdtempSync('/tmp/one-pair-');
    process.env.HOME = home;
    process.env.ONE_LSP_INDEX_CACHE = join(home, 'index');
    process.env.ONE_LSP_CACHE = join(home, 'cache');
    const exe = join(home, '.local/share/one-lsp/one-lsp');
    const run = (...args) => execFileSync(exe, args, { encoding: 'utf8', timeout: 20000 }).trim();
    const status = () => JSON.parse(run('service', 'status'));
    const connections = [];
    t.after(() => {
      for (const { rpc, reader } of connections) { rpc.dispose(); reader.destroy(); }
      try { run('service', 'stop'); } catch {}
      fs.rmSync(home, { recursive: true, force: true });
    });
    function unpack(vsix, name) {
      const dir = join(home, name);
      execFileSync('unzip', ['-q', resolve(vsix), '-d', dir]);
      return join(dir, 'extension');
    }
    const client = unpack(process.argv[2], 'client package');
    const server = unpack(process.argv[3], 'server package');
    const use = createRequire(join(client, 'extension.js'));
    const load = createRequire(join(server, 'extension.js'));
    const { findServer, workspaceTransport } = use('./shared');
    const { enabledLanguages } = use('./activation');
    const translate = use('./i18n').translator('en');
    const provider = load('./extension');
    const serverPkg = load('./package.json');
    const extensions = { getExtension: () => undefined };
    let custom, update, consent = false;
    const api = {
      env: { language: 'en' }, extensions,
      commands: { registerCommand(id, handler) {
        assert.equal(id, 'one-lsp-server.install');
        update = handler;
      } },
      window: {
        showErrorMessage: assert.fail, showInformationMessage() {},
        showWarningMessage: async (_, opts, choice) => {
          assert.equal(opts.modal, true);
          if (consent) return choice;
        },
      },
      workspace: {
        isTrusted: true,
        getConfiguration: () => ({ inspect: key => key === 'serverPath' ? { globalValue: custom } : {} }),
      },
    };
    const activate = () => provider.activate({
      extension: { packageJSON: serverPkg }, extensionPath: server,
      asAbsolutePath: path => join(server, path), subscriptions: [],
    }, api);
    const languages = enabledLanguages(extensions, api.workspace);
    assert.equal(languages.length, 13);
    assert.equal(await findServer(api), undefined);
    api.workspace.isTrusted = false;
    await activate();
    assert(!fs.existsSync(exe));
    assert.deepEqual(enabledLanguages(extensions, api.workspace), []);
    api.workspace.isTrusted = true;
    custom = join(home, 'external server');
    fs.copyFileSync(join(server, 'bin/one-lsp'), custom);
    fs.chmodSync(custom, 0o755);
    await activate();
    const external = await findServer(api);
    assert.equal(external, custom);
    const standalone = await workspaceTransport(external, new AbortController().signal, translate)();
    standalone.reader.destroy();
    execFileSync(external, ['service', 'stop'], { timeout: 20000 });
    assert(!fs.existsSync(exe));
    custom = undefined;
    extensions.getExtension = id => {
      assert.equal(id, 'rivetcat.one-lsp-server');
      return { activate };
    };
    assert.equal(await findServer(api), exe);
    assert.equal(run('--version'), serverPkg.version);
    assert.equal(status().running, false);
    const previous = fs.statSync(exe).ino;
    await activate();
    await update();
    assert.equal(fs.statSync(exe).ino, previous);
    consent = true;
    await update();
    assert.notEqual(fs.statSync(exe).ino, previous);

    // Connect one client via each executable. Both should see the same process.
    const { createMessageConnection, StreamMessageReader, StreamMessageWriter } = use('vscode-jsonrpc/node');
    const root = join(home, 'sample');
    fs.mkdirSync(root);
    const source = join(root, 'A.kt'), target = join(root, 'B.kt');
    const text = 'package demo\nfun caller() = answer()\n';
    fs.writeFileSync(source, text);
    fs.writeFileSync(target, 'package demo\nfun answer() = 42\n');
    const uri = pathToFileURL(source).href;
    async function open(executable) {
      const { reader, writer } = await workspaceTransport(executable, new AbortController().signal, translate)();
      const rpc = createMessageConnection(new StreamMessageReader(reader), new StreamMessageWriter(writer));
      connections.push({ rpc, reader });
      rpc.listen();
      const init = await rpc.sendRequest('initialize', {
        processId: process.pid, rootUri: pathToFileURL(root).href, capabilities: {},
        initializationOptions: { indexMode: 'onDemand', languages },
      });
      await rpc.sendNotification('initialized', {});
      await rpc.sendNotification('textDocument/didOpen', { textDocument: { uri, text, version: 1, languageId: 'kotlin' } });
      const found = await rpc.sendRequest('textDocument/definition',
        { textDocument: { uri }, position: { line: 1, character: 16 } });
      assert.deepEqual(found.map(d => [d.uri, d.range.start.line]), [[pathToFileURL(target).href, 1]]);
      return init.serverInfo.pid;
    }
    const [a, b] = await Promise.all([open(external), open(exe)]);
    assert.equal(a, b);
    assert.equal(status().workspaceSessions, 2);
    assert.equal(status().pid, a);
  });
