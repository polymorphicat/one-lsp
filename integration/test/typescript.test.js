const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { start } = require('./rpc-client');

const sources = {
  'main.go': 'package main\nfunc main() {}',
  'Solo.java': 'class Solo {}',
  'api.mts': 'export function hello() {}',
  'api.ts': 'export function hello() { return 42 }',
  'api.cts': 'export { hello as greet } from "./api.mjs"',
  'page.tsx': 'import { greet } from "./api.cjs"\nconst el = <p>😀{greet()}</p>',
  'caller.ts': 'import { hello } from "./api.mjs"\nhello()',
  'node_modules/ignored.ts': 'export function hello() {}',
};

function setup(root) {
  for (const [name, text] of Object.entries(sources)) {
    const file = path.join(root, name);
    fs.mkdirSync(path.dirname(file), { recursive: true });
    fs.writeFileSync(file, text);
  }
}

test('TypeScript respects the default and explicit filters on open, rescan and watcher events', async t => {
  for (const [languages, discovered, tsFiles] of [[undefined, 7, 5], [['go'], 1, 0], [[], 0, 0]]) {
    const { uri, notify, send, stop } = await start(t, setup, undefined, undefined, languages);
    const textDocument = { uri: uri('page.tsx'), text: sources['page.tsx'], version: 1 };
    await notify('textDocument/didOpen', { textDocument });
    await notify('workspace/didChangeWatchedFiles', { changes: [{ uri: uri('api.mts'), type: 2 }] });
    const s = await send('oneLsp/status', { textDocument });
    assert.equal(s.state, tsFiles ? 'parsed' : 'unsupported');
    assert.equal(s.discovered, discovered);
    assert.equal((await send('oneLsp/rescan', {})).indexMemory.typescript.files, tsFiles);
    await stop();
  }
});

test('TSX follows only relative dependencies, rebinds warm scans, and isolates edits', async t => {
  const cache = fs.mkdtempSync(path.join(os.tmpdir(), 'ts-cache-'));
  t.after(() => fs.rmSync(cache, { recursive: true, force: true }));
  for (const warm of [false, true]) {
    const { uri, root, send, notify, stop, point } = await start(t, setup, undefined, cache,
      ['go', 'java', 'typescript'], undefined, 'onDemand');
    const status = name => send('oneLsp/status', { textDocument: { uri: uri(name) } });
    const watch = type => notify('workspace/didChangeWatchedFiles', { changes: [{ uri: uri('api.mts'), type }] });
    const jump = (name, line, character) => send('textDocument/definition', point(uri(name), { line, character }));
    const use = () => jump('page.tsx', 1, 'const el = <p>😀{'.length);
    await watch(2);
    const initial = await status('page.tsx');
    assert.equal(initial.discovered, 7);
    assert.equal(initial.loaded, 0);
    const dst = await use();
    assert.equal(dst[0].uri, uri('api.mts'));
    assert.deepEqual(dst[0].range.start, { line: 0, character: 16 });
    assert.equal((await jump('api.cts', 0, 19))[0].uri, uri('api.mts')); // re-export alias
    assert.equal((await jump('page.tsx', 0, 26))[0].uri, uri('api.cts')); // module string
    const ready = await status('page.tsx');
    assert.equal(ready.loaded, 3);
    assert.equal(ready.indexMemory.typescript.files, 3);
    assert(ready.indexMemory.typescript.estimatedBytes > 0);
    assert.equal(ready.cache.files.hits, warm ? 3 : 0);
    const refs = await send('textDocument/references', point(uri('api.mts'), dst[0].range.start));
    assert(refs.some(l => l.uri === uri('caller.ts')));
    assert(!refs.some(l => l.uri === uri('api.ts')));
    assert.equal((await status('api.mts')).loaded, 5); // no Go or Java
    const symbols = await send('textDocument/documentSymbol', { textDocument: { uri: uri('page.tsx') } });
    assert.deepEqual(symbols.map(s => s.name), ['el']);
    const doc = { uri: uri('api.mts'), version: 1, text: sources['api.mts'] };
    await notify('textDocument/didOpen', { textDocument: doc });
    await notify('textDocument/didChange', { textDocument: { uri: doc.uri, version: 2 },
      contentChanges: [{ text: '\n' + doc.text }] });
    await watch(2);
    assert.equal((await use())[0].range.start.line, 1);
    assert.equal((await status('api.mts')).version, 2);
    await notify('textDocument/didClose', { textDocument: doc });
    assert.deepEqual(await use(), dst);
    const disk = path.join(root, 'api.mts');
    fs.unlinkSync(disk);
    await watch(3);
    assert.deepEqual(await use(), []); // never fall back to api.ts
    fs.writeFileSync(disk, doc.text);
    await watch(1);
    assert.deepEqual(await use(), dst);
    await notify('textDocument/didOpen', { textDocument: { uri: uri('page.tsx'), text: 'const x = <', version: 3 } });
    assert.equal((await status('page.tsx')).state, 'partial');
    const workspace = await send('workspace/symbol', { query: 'hello' });
    assert.deepEqual(workspace.map(s => s.location.uri), [uri('api.mts'), uri('api.ts')]);
    assert.equal((await status('page.tsx')).cache.writes, warm ? 0 : 7);
    await stop();
  }
});
