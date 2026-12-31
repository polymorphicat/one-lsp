const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { start } = require('./rpc-client');

test('Kotlin import bindings survive cache restore and follow unsaved edits', async t => {
  const cache = fs.mkdtempSync(path.join(os.tmpdir(), 'one-lsp-import-'));
  t.after(() => fs.rmSync(cache, { recursive: true, force: true }));
  const text = 'import demo.First as Alias\nval item = Alias()\n';
  const project = root => {
    fs.writeFileSync(path.join(root, 'Main.kts'), text);
    fs.writeFileSync(path.join(root, 'Api.kt'), 'package demo\nclass First\nclass Other\n');
  };
  for (const hits of [0, 2]) {
    const { send, notify, uri, point, stop } = await start(t, project, null, cache, ['kotlin']);
    assert.equal((await send('oneLsp/status', {})).cache.files.hits, hits);
    const script = uri('Main.kts');
    async function check(target) {
      for (const [line, character] of [[0, 8], [0, 14], [0, 22], [1, 12]]) {
        const got = await send('textDocument/definition', point(script, { line, character }));
        assert.equal(got.length, 1);
        assert.equal(got[0].uri, uri('Api.kt'));
        assert.equal(got[0].range.start.line, target);
      }
    }
    await check(1);
    await notify('textDocument/didOpen', { textDocument: { uri: script, version: 1, languageId: 'kotlin', text } });
    await notify('textDocument/didChange', { textDocument: { uri: script, version: 2 },
      contentChanges: [{ text: text.replace('First', 'Other') }] });
    await check(2);
    await notify('textDocument/didClose', { textDocument: { uri: script } });
    await check(1);
    await stop();
  }
});

// After "one-lsp sync-sources ." at the repo root. The test itself is offline.
test('every example import opens its dependency source in Kotlin-only mode',
  { skip: !process.env.ONE_LSP_TEST_SOURCES }, async t => {
    const projects = {
      kotlin: 'src/test/kotlin/demo/GreeterTest.kt',
      rpc: 'catalog/Catalog.kt',
      'rpc-external': 'catalog/Catalog.kt',
    };
    const files = { Test: 'Annotations.kt', assertEquals: 'Assertions.kt' };
    for (const name of [...Object.keys(projects), '.']) {
      const { send, read, uri, point, stop } = await start(t, name, null, undefined, ['kotlin'], undefined, 'onDemand');
      for (const [project, file] of Object.entries(projects)) {
        if (name !== '.' && name !== project) continue;
        const source = name === '.' ? project + '/' + file : file;
        const lines = read(source).split('\n');
        for (const [line, text] of lines.entries()) {
          if (!text.startsWith('import ')) continue;
          const symbol = text.split('.').at(-1);
          let locations;
          for (const token of text.matchAll(/\w+/g)) {
            if (token[0] === 'import') continue;
            const got = await send('textDocument/definition', point(uri(source), { line, character: token.index }));
            assert.equal(got.length, symbol === 'assertEquals' ? 3 : 1, text);
            locations ??= got;
            assert.deepEqual(got, locations, text);
          }
          for (const loc of locations) {
            assert(loc.uri.startsWith('one-lsp:/sources/'), loc.uri);
            assert.equal(path.basename(loc.uri), files[symbol] || symbol + '.java');
            const body = await send('oneLsp/readClass', { uri: loc.uri });
            const p = loc.range.start;
            assert.equal(body.split('\n')[p.line].slice(p.character, loc.range.end.character), symbol);
            const refs = await send('textDocument/references', { ...point(loc.uri, p), context: { includeDeclaration: false } });
            assert(refs.some(ref => ref.uri === uri(source) && ref.range.start.line === line), text);
          }
          t.diagnostic(name + '/' + source + ' ' + symbol + ' -> ' + path.basename(locations[0].uri) +
            ' ' + locations.map(loc => loc.range.start.line + 1).join(', '));
        }
      }
      await stop();
    }
  });

// Network access is opt-in for this check. Use the same allowlist as the
// extension and never read or modify the developer's existing repositories.
test('cold import downloads one dependency, persists it and reuses its sources',
  { skip: process.env.ONE_LSP_TEST_DOWNLOADS !== '1', timeout: 60000 }, async t => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'one-lsp-download-'));
    t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
    for (const key of ['ONE_LSP_CACHE', 'MAVEN_REPO_LOCAL', 'GRADLE_USER_HOME']) {
      const old = process.env[key];
      t.after(() => {
        if (old === undefined) delete process.env[key];
        else process.env[key] = old;
      });
      process.env[key] = path.join(dir, key);
    }
    const groups = require('../../vscode/package.json').contributes.configuration.properties['one-lsp.sourceDownloadGroups'].default;
    const cache = process.env.ONE_LSP_CACHE;
    const jars = () => fs.existsSync(cache) ? fs.readdirSync(cache, { recursive: true })
      .filter(file => file.endsWith('.jar')).map(file => path.basename(file)).sort() : [];
    const test = 'kotlin/src/test/kotlin/demo/GreeterTest.kt';
    for (const cold of [true, false]) {
      const progress = [];
      const { send, uri, point, stop } = await start(t, '.', p => progress.push(p.phase), null, ['kotlin'], groups, 'onDemand');
      const click = (file, line) => point(uri(file), { line, character: 8 });
      await send('textDocument/hover', click(test, 2));
      if (cold) assert.deepEqual(jars(), []);
      const defs = await send('textDocument/definition', click(test, 2));
      assert.equal(defs.length, 1);
      assert.match(defs[0].uri, /^one-lsp:\/sources\/.*\/Annotations\.kt$/);
      if (cold) assert.deepEqual(jars(), ['kotlin-test-junit5-2.2.21-sources.jar', 'kotlin-test-junit5-2.2.21.jar']);
      assert.equal((await send('textDocument/definition', click(test, 3))).length, 3);
      for (const dir of ['rpc', 'rpc-external']) {
        for (const line of [2, 3, 4]) {
          const [d] = await send('textDocument/definition', click(dir + '/catalog/Catalog.kt', line));
          assert(d.uri.startsWith('one-lsp:/sources/'));
        }
      }
      assert.equal(jars().length, 6);
      assert.equal(progress.filter(p => p === 'download').length, cold ? 3 : 0);
      await stop();
    }
  });
