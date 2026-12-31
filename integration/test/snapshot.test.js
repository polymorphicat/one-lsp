const { test } = require('node:test');
const assert = require('node:assert/strict');
const { execFile } = require('node:child_process');
const { promisify } = require('node:util');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { openSnapshot } = require('./rpc-client');

const call = 'var Message = "你好😀" + greet()';
const main = 'package demo\n' + call + '\n';

function location(uri, line, character) {
  return { uri, range: { start: { line, character }, end: { line, character: character + 'greet'.length } } };
}

async function check(session, declarationLine) {
  const { send, uri, point } = session;
  const definition = location(uri('a.go'), declarationLine, 5);
  const usage = location(uri('b.go'), 1, call.indexOf('greet'));
  const query = point(usage.uri, usage.range.start);
  assert.deepEqual(await send('textDocument/definition', query), [definition]);
  for (const includeDeclaration of [false, true]) {
    const refs = await send('textDocument/references', { ...query, context: { includeDeclaration } });
    assert.deepEqual(refs, includeDeclaration ? [definition, usage] : [usage]);
  }
}

test('two read-only revisions survive a concurrent local build, didClose and same-root restart', { timeout: 30000 }, async t => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'one-lsp revisions-'));
  const cache = path.join(dir, 'unexpected-index');
  const revisions = [];
  t.after(() => {
    for (const { root } of revisions) fs.chmodSync(root, 0o700);
    fs.rmSync(dir, { recursive: true, force: true });
  });
  for (const line of [1, 3]) {
    const root = path.join(dir, 'review-' + line);
    const build = path.join(dir, 'writable-' + line);
    const source = 'package demo\n' + '\n'.repeat(line - 1) + 'func greet() string { return "ok" }\n';
    const files = { 'a.go': source, 'b.go': main, 'go.mod': 'module example.org/demo\n\ngo 1.21\n' };
    fs.mkdirSync(root);
    fs.mkdirSync(build);
    for (const [name, contents] of Object.entries(files)) {
      fs.writeFileSync(path.join(root, name), contents, { mode: 0o400 });
      fs.writeFileSync(path.join(build, name), contents);
    }
    const rev = { root, build, line, files };
    revisions.push(rev);
    fs.chmodSync(root, 0o500);
    rev.session = await openSnapshot(t, root, cache);
    await check(rev.session, line);
  }
  for (const { build, files } of revisions) {
    fs.writeFileSync(path.join(build, 'a.go'), '\n' + files['a.go']);
    // Compile only the self-contained fixture. Never run an input project's scripts.
    await Promise.all([
      promisify(execFile)('go', ['build', '-buildvcs=false', '-o', 'demo.a', '.'], {
        cwd: build, timeout: 15000,
        env: { ...process.env, GOWORK: 'off', GOFLAGS: '', GOPROXY: 'off', GOTOOLCHAIN: 'local' },
      }),
      ...revisions.map(r => check(r.session, r.line)),
    ]);
    assert(fs.statSync(path.join(build, 'demo.a')).size > 0);
  }
  for (const { root, files, line, session } of revisions) {
    const uri = session.uri('a.go');
    await session.notify('textDocument/didOpen', { textDocument: {
      uri, languageId: 'go', version: 1, text: '\n\n\n' + files['a.go'],
    } });
    await check(session, line + 3);
    await session.notify('textDocument/didClose', { textDocument: { uri } });
    await check(session, line);
    await session.stop();
    const restarted = await openSnapshot(t, root, cache);
    await check(restarted, line);
    await restarted.stop();
    assert.deepEqual(fs.readdirSync(root).sort(), Object.keys(files).sort());
    for (const [name, bytes] of Object.entries(files)) assert.equal(restarted.read(name), bytes);
  }
  assert(!fs.existsSync(cache));
});
