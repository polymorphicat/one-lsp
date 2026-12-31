const { test } = require('node:test');
const assert = require('node:assert/strict');
const { execFile } = require('node:child_process');
const { promisify } = require('node:util');
const { once } = require('node:events');
const { pathToFileURL } = require('node:url');
const fs = require('node:fs');
const path = require('node:path');
const net = require('node:net');
const { createMessageConnection, StreamMessageReader, StreamMessageWriter } = require('vscode-jsonrpc/node');

const windows = process.platform === 'win32';
const unix = ['darwin', 'linux'].includes(process.platform);
const exec = promisify(execFile);
const binary = process.env.LSP_BINARY || path.resolve(__dirname, '../bin', windows ? 'one-lsp.exe' : 'one-lsp');

function fixture(t) {
  // Keep AF_UNIX paths short even with the macOS per-user TMPDIR.
  const home = fs.mkdtempSync(path.join(windows ? require('node:os').tmpdir() : '/tmp','one lsp-'));
  const dir = path.join(home, windows ? 'one-lsp' : '.local/share/one-lsp');
  const run = path.join(dir, 'run');
  const server = path.join(dir, windows ? 'one-lsp.exe' : 'one-lsp');
  const db = path.join(home, 'index');
  const env = { ...process.env, HOME: home, LOCALAPPDATA: home, ONE_LSP_INDEX_CACHE: db };
  const service = async (...args) => JSON.parse((await exec(server, ['service', ...args], {env})).stdout);
  fs.mkdirSync(dir, { recursive: true });
  fs.copyFileSync(binary, server);
  t.after(async () => {
    await service('stop').catch(() => {});
    fs.rmSync(home, { recursive: true, force: true, maxRetries: 8 });
  });
  return {home, dir, run, server, db, env, service};
}

test('one service across editors and read-only clients, private snapshots, upgrade and crash recovery',
  {timeout: windows ? 90000 : 30000, skip: !unix && !windows}, async t => {
    const {home, run, db, server, env, service} = fixture(t);
    assert.equal((await service('status')).running, false);
    const starts = await Promise.all(Array.from({length: 10}, () => service('ensure')));
    const {pid, version} = starts[0];
    assert.ok(pid > 1 && version);
    assert.ok(starts.every(s => s.pid === pid));
    if (windows) {
      for (const role of ['workspace', 'snapshot']) {
        const pipe = starts[0][role+'Pipe'];
        assert.ok(pipe.startsWith('\\\\.\\pipe\\one-lsp-') && pipe.endsWith('-'+role));
        assert.ok(starts.every(s => s[role+'Pipe'] === pipe));
      }
    } else {
      for (const name of ['workspace', 'snapshot', 'control']) {
        assert.equal(fs.statSync(path.join(run, name+'.sock')).mode & 0o777, 0o600);
      }
    }
    const root = path.join(home,'project');
    fs.mkdirSync(root);
    const text = 'package demo\nfun hello() = 1\nfun call() = hello()\n';
    const file = path.join(root,'Demo.kt');
    fs.writeFileSync(file,text);
    const uri = pathToFileURL(file).href;
    async function open(type, expectedPID=pid) {
      const endpoint = windows ? (await service('ensure'))[type+'Pipe'] : path.join(run, type+'.sock');
      const stream = net.createConnection(endpoint);
      await once(stream,'connect');
      const closed = once(stream,'close');
      const rpc = createMessageConnection(new StreamMessageReader(stream),new StreamMessageWriter(stream));
      t.after(() => { rpc.dispose(); stream.destroy(); });
      rpc.listen();
      const send = (method,params={}) => rpc.sendRequest(method,params);
      const notify = (method,params={}) => rpc.sendNotification(method,params);
      const {serverInfo} = await send('initialize', { processId:process.pid, rootUri:pathToFileURL(root).href });
      assert.equal(serverInfo.pid,expectedPID);
      assert.equal(serverInfo.version,version);
      await notify('initialized');
      const edit = offset => notify('textDocument/didOpen',{textDocument:{uri,version:1,text:'\n'.repeat(offset)+text}});
      const hit = async offset => {
        const defs = await send('textDocument/definition',{textDocument:{uri},position:{line:offset+2,character:15}});
        assert.deepEqual(defs.map(d => [d.uri,d.range.start.line]),[[uri,offset+1]]);
      };
      return {edit,hit,send,closed,stream};
    }
    const [v1,v2] = await Promise.all([open('snapshot'),open('snapshot')]);
    await v1.edit(2);
    await Promise.all([v1.hit(2),v2.hit(0)]);
    for (const method of ['oneLsp/status','oneLsp/rpc','oneLsp/reloadClasspath','workspace/symbol']) {
      await assert.rejects(v1.send(method), {code:-32601});
    }
    await assert.rejects(v2.send('textDocument/definition', {
      textDocument:{uri:pathToFileURL(path.join(home,'outside.kt')).href},position:{line:0,character:0},
    }), {code:-32602});
    assert.equal(fs.existsSync(db),false);
    const [a,b] = await Promise.all([open('workspace'), open('workspace')]);
    await a.edit(3);
    await b.edit(4);
    await Promise.all([a.hit(3),b.hit(4),v1.hit(2),v2.hit(0)]);
    assert.equal((await a.send('oneLsp/status')).sharedIndex.residentFiles,1);
    assert.deepEqual(await service('status'), {...starts[0],workspaceSessions:2,snapshotSessions:2});
    const enabled = await service('memory', 'on');
    assert.equal(enabled.pid, pid);
    assert.equal(enabled.memory.current.workspaceScans.jvm.files, 1);
    assert.equal(enabled.memory.current.workspaceScans.multiSession.files, 1);
    assert(enabled.memory.current.workspaceScans.jvm.estimatedBytes > 0);
    assert(!JSON.stringify(enabled).includes('Demo.kt'));
    assert.equal((await a.send('oneLsp/status')).processMemory, undefined);
    await assert.rejects(a.send('oneLsp/memory'), {code:-32601});
    await assert.rejects(v1.send('oneLsp/status', {includeMemory:true}), {code:-32601});
    assert.equal((await service('memory','off')).memory.enabled, false);
    if (windows) {
      a.stream.destroy();
      b.stream.destroy();
      await Promise.all([a.closed,b.closed]);
      await v1.hit(2);
      await v2.hit(0);
      const next = await service('restart');
      assert.notEqual(next.pid,pid);
      assert.notEqual(next.workspacePipe,starts[0].workspacePipe);
      await Promise.all([v1.closed,v2.closed]);
      const fresh = await open('workspace',next.pid);
      await fresh.hit(0);
      assert.equal((await service('stop')).running,false);
      await fresh.closed;
      return;
    }
    const stage = path.join(home, 'candidate');
    fs.mkdirSync(stage);
    fs.writeFileSync(path.join(stage,'THIRD_PARTY_NOTICES.txt'),'');
    const install = (locale = 'en') => exec(path.resolve(__dirname,'../../scripts/install-server.sh'),
      [stage], {env:{...env,LC_ALL:'',LC_MESSAGES:locale}});
    fs.writeFileSync(path.join(stage,'one-lsp'),'#!/bin/sh\nexit 1\n');
    await assert.rejects(install());
    assert.equal((await service('status')).pid,pid);
    await a.hit(3);
    // A candidate may pass its parser self-test but fail service startup.
    fs.writeFileSync(path.join(stage,'one-lsp'),'#!/bin/sh\n[ "$1" = --self-test ]\n');
    await assert.rejects(install('zh_CN'), /已恢复原程序/);
    await assert.rejects(install(), /Restored the previous server/);
    assert.equal((await service('status')).pid,pid);
    await b.hit(4);
    fs.copyFileSync(binary,path.join(stage,'one-lsp'));
    const inode = fs.statSync(server).ino;
    await install();
    await Promise.all([v1.closed,v2.closed,a.closed,b.closed]);
    const next = await service('status');
    assert.ok(next.running && next.pid !== pid);
    assert.notEqual(fs.statSync(server).ino,inode);
    const fresh = await open('snapshot',next.pid);
    await fresh.hit(0);
    fresh.stream.destroy();
    await fresh.closed;
    process.kill(next.pid,'SIGKILL');
    // Wait until the dead service stops answering before racing a fresh start.
    for (let i=0; i<50; i++) {
      if (!(await service('status').catch(() => ({running:true}))).running) break;
    }
    const again = await service('ensure');
    assert.ok(again.running && again.pid !== next.pid);
    assert.equal((await service('stop')).running,false);
    assert.equal(fs.existsSync(path.join(run,'snapshot.sock')),false);
  });

test('service refuses insecure directories and preserves unrelated files',
  {timeout: 10000, skip: !unix}, async t => {
    const {run,service} = fixture(t);
    fs.mkdirSync(run);
    fs.chmodSync(run,0o755);
    await assert.rejects(service('ensure'), /private socket directory/);
    fs.chmodSync(run,0o700);
    const occupied = path.join(run,'snapshot.sock');
    fs.writeFileSync(occupied,'leave alone');
    await assert.rejects(service('ensure'));
    assert.equal(fs.readFileSync(occupied,'utf8'),'leave alone');
    assert.equal(fs.existsSync(path.join(run,'workspace.sock')),false);
  });


test('daemon memory opt-in is local, bounded and resets without restarting', {skip:!unix && !windows, timeout:windows ? 60000 : 15000}, async t=>{
  const {service} = fixture(t);
  assert.equal((await service('memory','on')).running, false);
  assert.equal((await service('status')).running, false);
  const {pid} = await service('ensure');
  const read = async (...args) => {
    const state = await service('memory', ...args);
    assert.equal(state.pid, pid);
    return state.memory;
  };
  const once = await read();
  assert.equal(once.enabled, false);
  assert.equal(once.peak, undefined);
  assert.equal(once.current.workspaceScans, undefined);
  assert(once.current.rssBytes > 0 && once.current.goObjectsBytes > 0);
  const start = await read('on');
  assert(start.enabled && start.intervalMs >= 250);
  assert.equal(start.samples, 1);
  await new Promise(resolve=>setTimeout(resolve,start.intervalMs * 2 + 40));
  const sample = await read('on');
  assert(sample.samples >= 3);
  assert(sample.peak.rssBytes >= sample.current.rssBytes);
  assert(sample.current.elapsedMs >= start.intervalMs);
  assert(sample.current.goCumulativeAllocBytes >= start.current.goCumulativeAllocBytes);
  const last = await read('off');
  assert.equal(last.enabled, false);
  assert(last.samples > sample.samples);
  assert.equal((await read()).peak, undefined);
  assert.equal((await read('on')).samples, 1);
  await assert.rejects(service('memory', 'bad'), /usage/);
  assert.equal((await service('status')).pid, pid);
});
