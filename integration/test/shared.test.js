const { test } = require('node:test');
const assert = require('node:assert/strict');
const { spawn } = require('node:child_process');
const { once } = require('node:events');
const { setTimeout: delay } = require('node:timers/promises');
const { pathToFileURL } = require('node:url');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const net = require('node:net');
const { createMessageConnection, StreamMessageReader, StreamMessageWriter } = require('vscode-jsonrpc/node');

async function until(check) {
  for (let i = 0; i < 120; i++) {
    if (await check()) return;
    await delay(25);
  }
  assert.fail('Timed out waiting for workspace state');
}

test('A(X,Y) and B(Y,Z) share Y, isolate unsaved edits and release only the last reference',
  { timeout: 60000, skip: !['linux','darwin'].includes(process.platform) }, async t => {
    const dir = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'lsp-')));
    const socket = path.join(dir,'s.sock');
    const binary = process.env.LSP_BINARY || path.resolve(__dirname, '../bin/one-lsp');
    const worker = spawn(binary, ['--socket', socket], {
      stdio: ['ignore','ignore','inherit'], env: { ...process.env, ONE_LSP_INDEX_CACHE: path.join(dir, 'db') },
    });
    const exited = once(worker, 'exit');
    const owner = spawn(process.execPath, ['-e', 'process.stdin.resume()'], { stdio: ['pipe','ignore','inherit'] });
    const lost = once(owner, 'exit');
    t.after(() => {
      if (worker.exitCode === null) worker.kill();
      if (owner.signalCode === null) owner.kill();
      fs.rmSync(dir, { recursive:true,force:true });
    });
    const uri = (root, name='') => pathToFileURL(path.join(dir, root, name)).href;
    for (const root of ['x','y','z']) {
      const file = name => path.join(dir,root,name);
      fs.mkdirSync(file(''));
      fs.writeFileSync(file('Demo.kt'), 'package '+root+'\nfun hello() = 42\nfun call() = hello()\n');
      fs.writeFileSync(file('Hello.java'), 'package '+root+';\nclass Hello { int answer() { return 42; } }');
      fs.writeFileSync(file('go.mod'), 'module example.org/'+root+'\n\ngo 1.24\n');
      fs.writeFileSync(file('hello.go'), 'package '+root+'\nfunc Hello() {}\nfunc Call() { Hello() }\n');
    }
    await until(() => fs.existsSync(socket));
    async function client(roots, processId, languages, goBuild) {
      const stream = net.createConnection(socket);
      await once(stream,'connect');
      const rpc = createMessageConnection(new StreamMessageReader(stream),new StreamMessageWriter(stream));
      t.after(() => { rpc.dispose(); stream.destroy(); });
      rpc.listen();
      const send = (method,params={}) => rpc.sendRequest(method,params);
      const notify = (method,params={}) => rpc.sendNotification(method,params);
      await send('initialize', { processId, initializationOptions: { languages,goBuild }, workspaceFolders:roots.map(name => ({ uri:uri(name), name })) });
      await notify('initialized');
      const status = () => send('oneLsp/status');
      const hit = async (root, file='Demo.kt', line=2) => {
        const url = uri(root,file);
        const result = await send('textDocument/definition', {
          textDocument:{uri:url}, position:{line,character:15},
        });
        assert.deepEqual(result.map(d => [d.uri,d.range.start.line]), [[url,line-1]]);
      };
      const stop = async () => {
        await send('shutdown');
        await notify('exit');
        await once(stream,'close');
      };
      return {status,send,notify,hit,stop,stream};
    }
    const a = await client(['x','y'],owner.pid);
    assert.equal((await a.status()).sharedIndex.residentFiles, 6);
    const b = await client(['y','z'],process.pid);
    const before = await b.status();
    assert.equal(before.pid,worker.pid);
    assert.equal((await a.status()).pid,worker.pid);
    assert.deepEqual(before.sharedIndex, { residentFiles:9,sessionFiles:6,reuseHits:3 });
    await Promise.all([a.hit('x'),a.hit('y'),b.hit('y'),b.hit('z'),a.hit('y','hello.go'),b.hit('y','hello.go')]);
    const doc = {uri:uri('y','hello.go')};
    const check = c=>c.send('textDocument/diagnostic',{textDocument:doc});
    const good = await check(b);
    assert.equal(good.oneLsp.state,'checked');
    await a.notify('textDocument/didOpen',{textDocument:{...doc,version:10,text:'package y\nvar X int = "bad"'}});
    assert.equal((await check(a)).items[0].code,'go.type');
    assert.deepEqual(await check(b),good);
    // Each editor sees a different unsaved line offset for the same path.
    const y = uri('y','Demo.kt');
    const text = fs.readFileSync(path.join(dir,'y','Demo.kt'),'utf8');
    for (const [c,offset] of [[a,1],[b,3]]) {
      await c.notify('textDocument/didOpen',{textDocument:{uri:y,version:1,text:'\n'.repeat(offset)+text}});
    }
    await Promise.all([a.hit('y','Demo.kt',3),b.hit('y','Demo.kt',5)]);
    await b.notify('textDocument/didClose',{textDocument:{uri:y}});
    await b.hit('y');
    const disk = (await b.status()).cache;
    // Kill only the client process. The test intentionally keeps its socket open.
    owner.kill('SIGKILL');
    await lost;
    await until(async () => (await b.status()).sharedIndex.residentFiles === 6);
    await Promise.all([b.hit('y'), b.hit('z'), b.hit('y','hello.go'), b.hit('z','hello.go')]);
    const after = await b.status();
    assert.equal(after.files,6);
    assert.deepEqual(after.cache.files, disk.files);
    assert.equal(after.cache.writes,disk.writes);
    // Observe the final release from an empty, independent client.
    const observer = await client([],null);
    const again = await client(['y'],process.pid);
    assert.equal((await again.status()).sharedIndex.reuseHits,3);
    again.stream.destroy();
    await b.stop();
    await until(async () => (await observer.status()).sharedIndex.residentFiles === 0);
    fs.writeFileSync(path.join(dir,'y','pro.go'),'//go:build pro\n\npackage y\nfunc Plan() {}');
    fs.writeFileSync(path.join(dir,'y','free.go'),'//go:build !pro\n\npackage y\nfunc Plan() {}');
    fs.writeFileSync(path.join(dir,'y','plan.go'),'package y\nfunc Use(){ Plan() }');
    const pro = await client(['y'],process.pid,['go'],{tags:['pro']});
    const free = await client(['y'],process.pid,['go']);
    for (const [c,expected] of [[pro,'pro.go'],[free,'free.go'],[pro,'pro.go']]) {
      const hits = await c.send('textDocument/definition',{textDocument:{uri:uri('y','plan.go')},position:{line:1,character:13}});
      assert.deepEqual(hits.map(h=>h.uri),[uri('y',expected)]);
    }
    await pro.stop();
    await free.stop();
    // Keep the real service alive and alternate graceful shutdown with
    // transport loss. Reopen the same project and replace its overlay often.
    const calls = Array.from({length: 120}, (_, i) => 'def run'+i+'(): return '+i).join('\n');
    fs.writeFileSync(path.join(dir,'x','api.py'),calls);
    fs.writeFileSync(path.join(dir,'x','use.py'),'from api import run42\nrun42()');
    const scala = Array.from({length: 80}, (_,i)=>'case class Entry'+i+'(v: Int)').join('\n');
    fs.writeFileSync(path.join(dir,'x','Types.scala'), 'package x\n'+scala);
    fs.writeFileSync(path.join(dir,'x','Use.java'), 'package y;\nimport x.Entry42;\nclass Use { Entry42 value; }');
    fs.writeFileSync(path.join(dir,'x','build.sbt'), 'lazy val api = project\nlazy val root = project.dependsOn(api)');
    fs.writeFileSync(path.join(dir,'x','box.hpp'), 'template<typename T> struct Box { T v; };');
    fs.writeFileSync(path.join(dir,'x','CMakeLists.txt'), 'project(api)\nset(SOURCES box.hpp)');
    const rounds = process.env.ONE_LSP_TEST_MEMORY === '1' ? 100 : 20;
    const samples = [];
    for (let i = 0; i < rounds + 5; i++) {
      const c = await client(['x'], process.pid, ['go','python','scala','java','cpp']);
      assert.equal((await c.status()).sharedIndex.residentFiles, 9);
      const file = uri('x','hello.go');
      await c.notify('textDocument/didOpen',{textDocument:{uri:file,version:1,text:'package x\nvar X int = "bad"'}});
      const problem = await c.send('textDocument/diagnostic',{textDocument:{uri:file}});
      assert.equal(problem.items[0].code,'go.type');
      await c.notify('textDocument/didClose',{textDocument:{uri:file}});
      const edits = await c.send('textDocument/rename',{textDocument:{uri:file},position:{line:1,character:6},newName:'Updated'});
      assert.equal(edits.changes[file].length,2);
      const types = uri('x','Types.scala');
      await c.notify('textDocument/didOpen',{textDocument:{uri:types,version:1,text:'package x\n\n'+scala}});
      const target = await c.send('textDocument/definition',
        {textDocument:{uri:uri('x','Use.java')},position:{line:2,character:13}});
      assert.deepEqual(target.map(l=>[l.uri,l.range.start.line]),[[types,44]]);
      if (i%3===0) await c.notify('textDocument/didClose',{textDocument:{uri:types}});
      const doc = {uri:uri('x','api.py'),version:1,text:'\n'+calls};
      await c.notify('textDocument/didOpen',{textDocument:doc});
      for (let version=2; version <= 5; version++) {
        await c.notify('textDocument/didChange',{textDocument:{uri:doc.uri,version},
          contentChanges:[{text:'\n'.repeat(version)+calls}]});
      }
      const results = await c.send('textDocument/definition',
        {textDocument:{uri:uri('x','use.py')},position:{line:1,character:2}});
      assert.deepEqual(results.map(l=>[l.uri,l.range.start.line]),[[doc.uri,47]]);
      if (i%2) c.stream.destroy();
      else await c.stop();
      await until(async () => (await observer.status()).sharedIndex.residentFiles === 0);
      const sample = await observer.status();
      assert.equal(sample.pid,worker.pid);
      if (i>=5) samples.push(sample.memoryBytes);
    }
    const delta = samples.at(-1)-samples[0];
    t.diagnostic(rounds+' socket cycles after warm-up, '+before.memoryKind+' bytes '+samples[0]+
      ' -> '+samples.at(-1)+', peak '+Math.max(...samples));
    assert(delta < 64*1024*1024, 'retained memory grew by '+delta+' bytes');
    await observer.stop();
    assert.deepEqual(await exited,[0,null]);
    assert(!fs.existsSync(socket));
  });
