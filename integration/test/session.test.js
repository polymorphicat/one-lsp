const { test } = require('node:test');
const assert = require('node:assert/strict');
const { spawn } = require('node:child_process');
const { once } = require('node:events');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { pathToFileURL } = require('node:url');
const { createMessageConnection, StreamMessageReader, StreamMessageWriter } = require('vscode-jsonrpc/node');

test('one server handles Java and Kotlin, overlays and disk changes', { timeout: 15000 }, async (t) => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'one lsp-'));
  const rootUri = pathToFileURL(dir).href;
  const java = 'package demo;\npublic class Greeter {\n  public String greet(Person p) { return "你好" + p.getName(); }\n}\n';
  const kotlin = 'package demo\ndata class Person(val name: String)\nfun say(p: Person) = Greeter().greet(p)\n';
  const src = path.join(dir, 'Person.kt');
  fs.writeFileSync(src, kotlin);
  fs.writeFileSync(path.join(dir, 'Greeter.java'), java);
  const javaDoc = { uri: rootUri + '/Greeter.java' };
  const kt = { uri: rootUri + '/Person.kt' };
  const child = spawn(process.env.LSP_BINARY || path.resolve(__dirname, '../bin/one-lsp' + (process.platform === 'win32' ? '.exe' : '')), [], {
    stdio: ['pipe', 'pipe', 'inherit'],
    env: { ...process.env, ONE_LSP_INDEX_CACHE: path.join(dir, '.go', 'index') },
  });
  const exited = once(child, 'exit');
  const client = createMessageConnection(new StreamMessageReader(child.stdout), new StreamMessageWriter(child.stdin));
  t.after(() => {
    client.dispose();
    child.kill();
    fs.rmSync(dir, { recursive: true, force: true });
  });
  client.listen();
  const init = await client.sendRequest('initialize', { processId: process.pid, rootUri, capabilities: {} });
  assert.equal(init.capabilities.textDocumentSync.change, 1);
  await client.sendNotification('initialized', {});
  for (const [doc, languageId, text] of [[javaDoc, 'java', java], [kt, 'kotlin', kotlin]]) {
    await client.sendNotification('textDocument/didOpen', { textDocument: { ...doc, languageId, version: 1, text } });
  }
  const fromJava = { textDocument: javaDoc, position: { line: 2, character: java.split('\n')[2].indexOf('getName') } };
  const fromKT = { textDocument: kt, position: { line: 2, character: kotlin.split('\n')[2].indexOf('greet') } };
  const definition = (params) => client.sendRequest('textDocument/definition', params);
  const [prop] = await definition(fromJava);
  assert.equal(prop.uri, kt.uri);
  assert.deepEqual(prop.range.start, { line: 1, character: 22 });
  const [method] = await definition(fromKT);
  assert.equal(method.uri, javaDoc.uri);
  assert.equal(method.range.start.line, 2);
  const refs = await client.sendRequest('textDocument/references', {
    textDocument: kt, position: prop.range.start, context: { includeDeclaration: false },
  });
  assert.deepEqual(refs.map(r => r.uri), [javaDoc.uri]);
  assert.match((await client.sendRequest('textDocument/hover', fromKT)).contents, /String greet/);
  const [greet] = await client.sendRequest('textDocument/prepareCallHierarchy', fromKT);
  const [incoming] = await client.sendRequest('callHierarchy/incomingCalls', { item: greet });
  assert.equal(incoming.from.name, 'say');
  assert.equal(incoming.from.uri, kt.uri);
  const [outgoing] = await client.sendRequest('callHierarchy/outgoingCalls', { item: incoming.from });
  assert.deepEqual(outgoing.to, greet);
  assert.deepEqual(outgoing.fromRanges[0].start, fromKT.position);
  const update = (version, text) => client.sendNotification('textDocument/didChange', {
    textDocument: { ...kt, version }, contentChanges: [{ text }],
  });
  const notifyDisk = (type) => client.sendNotification('workspace/didChangeWatchedFiles', { changes: [{ ...kt, type }] });
  await update(3, kotlin.replace('val name', 'val alias'));
  await update(2, kotlin);
  await notifyDisk(2);
  assert.deepEqual(await definition(fromJava), []);
  await client.sendNotification('textDocument/didClose', { textDocument: kt });
  assert.deepEqual(await definition(fromJava), [prop]);
  fs.unlinkSync(src);
  await notifyDisk(3);
  assert.deepEqual(await definition(fromJava), []);
  fs.writeFileSync(src, kotlin);
  await notifyDisk(1);
  assert.deepEqual(await definition(fromJava), [prop]);
  await client.sendRequest('shutdown');
  await client.sendNotification('exit');
  assert.deepEqual(await exited, [0, null]);
});
