const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { start } = require('./rpc-client');

// The 11 distinct searches in the 20-file TypeScript performance trace.
// Include same-name declarations, non-declarations and a UTF-16 prefix.
const files = {
  'a.ts': 'export function reset() {}\nexport class Extra { Set() {} }',
  'numbers.ts': 'export function clamp(n: number) { return n; }',
  'id.ts': 'export class TestId { /*🌙*/ public toString() { return ""; } }',
  'lifecycle.ts': [
    'export class Store<K, V> {',
    '  public add<T extends V>(obj: T): T { return obj; }',
    '  set(key: K, value: V): void {}',
    '}',
  ].join('\n'),
  'helpers.ts': 'export function ensureNoDisposablesAreLeakedInTestSuite() {}',
  'api.ts': [
    'export interface Service {',
    '  createInstance<T>(ctor: new () => T): T;',
    '  createInstance(key: string): unknown;',
    '}',
  ].join('\n'),
  'mapper.ts': 'export function assertMapping() {}\nexport function assertResolveKeybinding() {}',
  'host.ts': 'export class Host { $acceptDocumentsAndEditorsDelta(delta: unknown): void {} }',
  'editor.ts': 'export abstract class Editor { abstract getTitle(): string; }',
  'worker.ts': 'export interface Worker { findSectionHeaders(uri: string): Promise<string[]>; }',
  'other.ts': 'export class Other { getTitle() { return "elsewhere"; } }',
  'uses.ts': [
    'import { Other } from "./other";',
    'const value = new Other().getTitle();',
    'function outer() { class Hidden { getTitle() {} } return Hidden; }',
    'const literal = { getTitle() {} };',
  ].join('\n'),
};

function fixture(root) {
  for (const [name, text] of Object.entries(files)) fs.writeFileSync(path.join(root, name), text);
  // Exercise the pending-file filter in on-demand mode.
  for (let n = 0; n < 50; n++) fs.writeFileSync(path.join(root, 'more' + n + '.ts'), 'export const k' + n + ' = 0;');
}

function hit(name, uri, file, container, kind, line, text = files[file]) {
  const character = text.split('\n')[line].indexOf(name);
  assert.notEqual(character, -1);
  return {
    name, containerName: container, kind,
    location: { uri: uri(file), range: { start: { line, character }, end: { line, character: character + name.length } } },
  };
}

test('workspace symbols find typed members at their declarations after edits and a cache restart', async t => {
  const db = fs.mkdtempSync(path.join(os.tmpdir(), 'one-member-cache-'));
  t.after(() => fs.rmSync(db, { recursive: true, force: true }));
  for (const mode of ['onDemand', 'preload']) {
    const { send, notify, uri, stop } = await start(t, fixture, undefined, db, ['typescript'], undefined, mode);
    const find = async name => (await send('workspace/symbol', { query: name })).filter(s => s.name === name);
    const targets = {
      clamp: [['numbers.ts', '', 12, 0]],
      toString: [['id.ts', 'TestId', 6, 0]],
      set: [['lifecycle.ts', 'Store', 6, 2]],
      add: [['lifecycle.ts', 'Store', 6, 1]],
      ensureNoDisposablesAreLeakedInTestSuite: [['helpers.ts', '', 12, 0]],
      createInstance: [['api.ts', 'Service', 6, 1], ['api.ts', 'Service', 6, 2]],
      assertMapping: [['mapper.ts', '', 12, 0]],
      $acceptDocumentsAndEditorsDelta: [['host.ts', 'Host', 6, 0]],
      getTitle: [['editor.ts', 'Editor', 6, 0], ['other.ts', 'Other', 6, 0]],
      findSectionHeaders: [['worker.ts', 'Worker', 6, 0]],
      assertResolveKeybinding: [['mapper.ts', '', 12, 1]],
    };
    for (const [name, rows] of Object.entries(targets)) {
      assert.deepEqual(await find(name), rows.map(row => hit(name, uri, ...row)), mode + ' ' + name);
    }
    const short = await send('workspace/symbol', { query: 'set' });
    assert.deepEqual(short.map(s => s.name), ['set', 'Set', 'reset']);
    assert.deepEqual((await send('workspace/symbol', { query: 'Set' })).map(s => s.name),
      ['Set', 'set', 'reset']);
    if (mode === 'preload') assert((await send('oneLsp/status', {})).cache.files.hits >= 9);
    const textDocument = { uri: uri('editor.ts') };
    const changed = '\n' + files['editor.ts'].replace('getTitle', 'editedCaption');
    await notify('textDocument/didOpen', { textDocument: { ...textDocument, version: 1, text: files['editor.ts'] } });
    await notify('textDocument/didChange', { textDocument: { ...textDocument, version: 2 }, contentChanges: [{ text: changed }] });
    assert.deepEqual(await find('getTitle'), [hit('getTitle', uri, 'other.ts', 'Other', 6, 0)]);
    assert.deepEqual(await send('workspace/symbol', { query: 'EDCAPT' }),
      [hit('editedCaption', uri, 'editor.ts', 'Editor', 6, 1, changed)]);
    await notify('textDocument/didClose', { textDocument });
    assert.deepEqual(await find('editedCaption'), []);
    assert.deepEqual(await find('getTitle'), targets.getTitle.map(row => hit('getTitle', uri, ...row)));
    await stop();
  }
});

test('workspace search keeps source spelling and follows watched JS and TS files', async t => {
  const name = 'api.tsx';
  const escaped = '\\u0067etTitle';
  const content = 'export class View { /* 🌙 */ ' + escaped + '() {} }';
  const jsx = 'export class Other { KelvinView() {} }';
  for (const mode of ['onDemand', 'preload']) {
    const { root, uri, send, notify, stop } = await start(t, dir => {
      for (let n = 0; n < 40; n++) fs.writeFileSync(path.join(dir, 'f' + n + '.ts'), 'export {};');
      fs.writeFileSync(path.join(dir, name), content);
      fs.writeFileSync(path.join(dir, 'ui.jsx'), jsx);
    }, undefined, undefined, ['typescript', 'javascript'], undefined, mode);
    const search = query => send('workspace/symbol', { query });
    const watch = type => notify('workspace/didChangeWatchedFiles', { changes: [{ uri: uri(name), type }] });
    const expectSource = async (query, display, owner, file, text, spelling = display) => {
      const expected = hit(spelling, uri, file, owner, 6, 0, text);
      assert.deepEqual(await search(query), [{ ...expected, name: display }], mode + ' ' + query);
    };

    // Exercise both the pending-file and already indexed name filters.
    await expectSource('GETtitle', 'getTitle', 'View', name, content, escaped);
    await expectSource('etTit', 'getTitle', 'View', name, content, escaped);
    await expectSource('kelvin', 'KelvinView', 'Other', 'ui.jsx', jsx);
    const updated = content.replace(escaped, 'readTitle');
    fs.writeFileSync(path.join(root, name), updated);
    await watch(2);
    assert.deepEqual(await search('getTitle'), []);
    await expectSource('readTitle', 'readTitle', 'View', name, updated);
    fs.unlinkSync(path.join(root, name));
    await watch(3);
    assert.deepEqual(await search('readTitle'), []);
    fs.writeFileSync(path.join(root, name), content);
    await watch(1);
    await expectSource('getTitle', 'getTitle', 'View', name, content, escaped);
    await stop();
  }
});

test('workspace search distinguishes declaration labels from the spelling at the call site', async t => {
  const sources = {
    'labels.py': 'def gettext_noop(message):\n    return message\n',
    'display.py': "from labels import gettext_noop as _\nlabel = _('Title')\n",
    'model.dart': 'class PackageId {\n  PackageId(this.name);\n  final String name;\n}\n',
    'main.dart': "import 'model.dart';\nfinal pkg = PackageId('local');\n",
  };
  for (const mode of ['onDemand', 'preload']) {
    const { send, point, uri, stop } = await start(t, dir => {
      for (const [pathName, text] of Object.entries(sources)) fs.writeFileSync(path.join(dir, pathName), text);
    }, undefined, undefined, ['python', 'dart'], undefined, mode);
    const search = query => send('workspace/symbol', { query });
    const definition = (file, name) => send('textDocument/definition', point(uri(file),
      { line: 1, character: sources[file].split('\n')[1].indexOf(name) }));
    const fn = hit('gettext_noop', uri, 'labels.py', '', 12, 0, sources['labels.py']);
    assert.deepEqual((await search('_')).filter(x => x.location.uri === uri('labels.py')), [fn]);
    assert.deepEqual(await search('gettext_noop'), [fn]);
    assert.deepEqual(await definition('display.py', '_'), [fn.location]);

    // The class and unnamed constructor have different declaration positions.
    const ctor = { ...hit('PackageId', uri, 'model.dart', '', 9, 1, sources['model.dart']), name: 'PackageId.new' };
    const hits = await search('PackageId');
    assert.deepEqual(hits.map(x => x.name), ['PackageId', 'PackageId.new', 'PackageId.name']);
    assert.deepEqual(hits[0], hit('PackageId', uri, 'model.dart', '', 5, 0, sources['model.dart']));
    assert.deepEqual(hits[1], ctor);
    assert.deepEqual(await search('PackageId.new'), [ctor]);
    assert.deepEqual(await definition('main.dart', 'PackageId'), [ctor.location]);
    await stop();
  }
});
