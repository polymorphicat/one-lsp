const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { start } = require('./rpc-client');

function storage(t) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'one lsp 索引 #'));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  return dir;
}

test('two processes share saved indexes, rebind worktree paths and check one changed file', async t => {
  const db = storage(t);
  const a = await start(t, 'kotlin', null, db);
  const stats = client => client.send('oneLsp/status', {});
  const first = await stats(a);
  assert(first.cache.enabled && first.cache.diskBytes > 0);
  assert.deepEqual(first.cache.files, { hits: 0, misses: 6 });
  const source = 'src/main/kotlin/demo/Main.kt';
  const caller = 'src/main/java/demo/Greeter.java';
  const def = (client, name, term) => {
    const text = client.read(name);
    const prefix = text.slice(0, text.indexOf(term)).split('\n');
    return client.send('textDocument/definition', client.point(client.uri(name), {
      line: prefix.length - 1, character: prefix.at(-1).length,
    }));
  };
  const b = await start(t, 'kotlin', null, db);
  assert.deepEqual((await stats(b)).cache.files, { hits: 6, misses: 0 });
  assert.equal((await def(b, source, 'greet(person)'))[0].uri, b.uri(caller));
  assert.equal((await def(b, 'build.gradle.kts', 'libs.kotlin.test'))[0].uri, b.uri('gradle/libs.versions.toml'));
  const target = path.join(b.root, caller);
  const original = b.read(caller);
  fs.writeFileSync(target, original.replace('greet(', 'other('));
  const rescan = () => b.send('oneLsp/rescan', {});
  const changed = await rescan();
  assert.deepEqual(changed.cache.files, { hits: 6, misses: 1 });
  assert.deepEqual(await def(b, source, 'greet(person)'), []);
  assert.equal((await def(a, source, 'greet(person)'))[0].uri, a.uri(caller));
  fs.writeFileSync(target, original);
  assert.deepEqual((await rescan()).cache.files, { hits: 7, misses: 1 });
  assert.equal((await def(b, source, 'greet(person)'))[0].uri, b.uri(caller));
  fs.unlinkSync(target);
  assert.equal((await rescan()).files, 5);
  assert.deepEqual(await def(b, source, 'greet(person)'), []);
  await a.stop();
  await b.stop();
});

test('Go cache survives new processes, edits, stale saves, deletes and failed parses', async t => {
  const db = storage(t);
  const old = 'package foo\nfunc Call() {}\n';
  const edited = old.replace('Call', 'Read');
  const project = src => root => {
    fs.writeFileSync(path.join(root, 'go.mod'), 'module demo\n\ngo 1.24\n');
    fs.writeFileSync(path.join(root, 'a.go'), src);
    fs.writeFileSync(path.join(root, 'b.go'), 'package foo\nfunc Use() { Call() }');
  };
  const a = await start(t, project(old), null, db);
  const doc = { uri: a.uri('a.go'), version: 1, text: old };
  await a.notify('textDocument/didOpen', { textDocument: doc });
  await a.notify('textDocument/didChange', { textDocument: { uri: doc.uri, version: 2 }, contentChanges: [{ text: edited }] });
  const save = () => a.notify('textDocument/didSave', { textDocument: { uri: doc.uri } });
  const status = () => a.send('oneLsp/status', { textDocument: { uri: doc.uri } });
  await save();
  assert.equal((await status()).cache.writes, 2, 'a save racing the editor must not persist dirty text');
  const p = path.join(a.root, 'a.go');
  fs.writeFileSync(p, edited);
  await save();
  assert.equal((await status()).cache.writes, 3);
  await a.stop();
  const b = await start(t, project(edited), null, db);
  assert.deepEqual((await b.send('oneLsp/status', {})).cache.files, { hits: 2, misses: 0 });
  const change = async text => {
    fs.writeFileSync(path.join(b.root, 'a.go'), text);
    await b.notify('workspace/didChangeWatchedFiles', { changes: [{ uri: b.uri('a.go'), type: 2 }] });
    return b.send('oneLsp/status', {});
  };
  assert.equal((await change(old)).cache.files.hits, 3);
  assert.equal((await change(old)).cache.files.hits, 3, 'unchanged notification');
  assert.equal((await change('')).files, 1);
  assert.equal((await change(old)).files, 2);
  const refs = await b.send('textDocument/references', {
    ...b.point(b.uri('a.go'), {line: 1, character: 5}), context: {includeDeclaration: false},
  });
  assert.equal(refs[0].uri, b.uri('b.go'));
  await b.stop();
});

test('storage failure and opt-out leave navigation available', async t => {
  const file = path.join(storage(t), 'blocked');
  fs.writeFileSync(file, 'keep');
  for (const dir of [file, 'off']) {
    const client = await start(t, 'kotlin', null, dir);
    const { files, cache } = await client.send('oneLsp/status', {});
    assert.equal(files, 6);
    assert.equal(cache.enabled, false);
    assert.equal(cache.errors, dir === file ? 1 : 0);
    assert((await client.send('workspace/symbol', {query:'welcome'})).length > 0);
    await client.stop();
  }
  assert.equal(fs.readFileSync(file, 'utf8'), 'keep');
});
