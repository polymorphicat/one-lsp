const { test } = require('node:test');
const assert = require('node:assert/strict');
const { spawn, spawnSync } = require('node:child_process');
const { once } = require('node:events');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { pathToFileURL } = require('node:url');
const { createMessageConnection, StreamMessageReader, StreamMessageWriter } = require('vscode-jsonrpc/node');

const binary = process.env.LSP_BINARY || path.resolve(__dirname, '../bin/one-lsp');
function install(t) {
  const home = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'One LSP 用户 ')));
  t.after(() => fs.rmSync(home, { recursive: true, force: true }));
  const exe = path.join(home, '.local/share/one-lsp/one-lsp');
  fs.mkdirSync(path.dirname(exe), { recursive: true });
  fs.copyFileSync(binary, exe);
  fs.chmodSync(exe, 0o755);
  const env = { ...process.env, HOME: home, ONE_LSP_INDEX_CACHE: path.join(home, 'index') };
  const run = spawnSync(exe, ['--snapshot-command'], { env, encoding: 'utf8', cwd: home });
  assert.equal(run.status, 0, run.stderr);
  assert.equal(run.stderr, '');
  assert.equal(run.stdout.trim().split('\n').length, 1);
  const args = JSON.parse(run.stdout);
  assert.deepEqual(args, [fs.realpathSync(exe), '--stdio', '--snapshot']);
  const legacy = spawnSync(exe, ['--plot-command'], { env, encoding: 'utf8', cwd: home });
  assert.equal(legacy.status, 0, legacy.stderr);
  assert.equal(legacy.stdout, run.stdout);
  return { home, args, env };
}

test('Snapshot discovery provides one absolute argv and invalid arguments fail on stderr', t => {
  const { args, env } = install(t);
  const fail = spawnSync(args[0], ['--snapshot-command', 'bad-argument'], { env, encoding: 'utf8' });
  assert.notEqual(fail.status, 0);
  assert.equal(fail.stdout, '');
  assert(fail.stderr.length > 0);
});

async function session(t, config, revision, processId, snapshot) {
  const { home, args, env } = config;
  const root = path.join(home, '快照 ' + revision);
  fs.mkdirSync(root);
  const source = path.join(root, 'Main.kt');
  fs.writeFileSync(source, '\n'.repeat(revision) + 'fun greet() = 1\nfun result() = greet()\n');
  const child = spawn(args[0], snapshot ? args.slice(1) : [], { cwd: root, env, stdio: ['pipe','pipe','inherit'] });
  const exited = once(child, 'exit');
  const rpc = createMessageConnection(new StreamMessageReader(child.stdout), new StreamMessageWriter(child.stdin));
  t.after(() => { rpc.dispose(); if (child.exitCode === null) child.kill(); });
  rpc.listen();
  const initialize = { processId, rootUri: pathToFileURL(root).href, capabilities: {} };
  await rpc.sendRequest('initialize', initialize);
  await rpc.sendNotification('initialized', {});
  const query = { textDocument: { uri: pathToFileURL(source).href }, position: { line: revision+1, character: 16 } };
  const check = async () => {
    const [hit] = await rpc.sendRequest('textDocument/definition', query);
    assert.equal(hit.uri, query.textDocument.uri);
    assert.equal(hit.range.start.line, revision);
    const refs = await rpc.sendRequest('textDocument/references', { ...query, context: { includeDeclaration: false } });
    assert.deepEqual(refs.map(r => r.range.start.line), [revision+1]);
  };
  await check();
  return { rpc, child, exited, check, initialize };
}

test('lost clients release their own workspace and snapshots even if pipes remain open',
  { timeout: 15000, skip: process.platform === 'win32' }, async t => {
    const config = install(t);
    const owner = spawn(process.execPath, ['-e', 'process.stdin.resume()'], { stdio: ['pipe','ignore','inherit'] });
    const lost = once(owner, 'exit');
    t.after(() => { if (owner.exitCode === null && owner.signalCode === null) owner.kill(); });
    const [a, b, live] = await Promise.all([
      session(t, config, 1, owner.pid, true), session(t, config, 2, owner.pid, false),
      session(t, config, 3, process.pid, true),
    ]);
    // A second initialize cannot replace the first owner.
    await assert.rejects(live.rpc.sendRequest('initialize', a.initialize), { code: -32600 });
    owner.kill('SIGKILL');
    await lost;
    assert.deepEqual(await Promise.all([a.exited, b.exited]), [[0, null], [0, null]]);
    await live.check();
    await live.rpc.sendRequest('shutdown', {});
    await live.rpc.sendNotification('exit');
    assert.deepEqual(await live.exited, [0, null]);
  });

test('closing stdin without shutdown also ends clients with no processId', { timeout: 10000 }, async t => {
  const config = install(t);
  for (const snapshot of [true, false]) {
    const { child, exited } = await session(t, config, Number(snapshot), null, snapshot);
    child.stdin.end();
    assert.deepEqual(await exited, [0, null]);
  }
});
