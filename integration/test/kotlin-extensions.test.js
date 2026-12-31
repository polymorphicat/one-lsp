const {test} = require('node:test');
const assert = require('node:assert/strict');
const {fixture, apply} = require('./edit-fixture');

const decl = 'Names.kt';
const src = 'Use.kt';
const api = [
  'package demo',
  'class Book(val title: String)',
  'class Film(val duration: Int)',
  'fun Book.info() = title',
  'fun Film.info() = duration',
].join('\n');
const caller = [
  'package demo',
  'fun book(b: Book?) = b?.info()',
  'fun film(f: Film) = f.info()',
].join('\n');

for (const indexMode of ['onDemand', 'preload']) {
  test('Kotlin parameter nullability follows unsaved changes from a KTS caller ' + indexMode, async t => {
    const script = 'Send.kts';
    const body = 'fun run(name: String?) { println("👋"); send(name) }';
    const send = 'package demo\nfun send(name: String?) {}';
    const l = await fixture(t, {[script]: 'package demo\n' + body, [decl]: send}, {languages: ['kotlin'], indexMode});
    await l.open(script);
    await l.open(decl);
    const clean = await l.diag(script);
    assert.deepEqual(clean.items, []);
    await l.change(decl, 2, send.replace('String?', 'String'));
    const problem = await l.diag(script, clean.resultId);
    const offset = body.lastIndexOf('name');
    assert.equal(problem.version, 1);
    assert.deepEqual(problem.items.map(d => [d.code, d.range]), [
      ['jvm.argument', {start: {line: 1, character: offset}, end: {line: 1, character: offset+4}}],
    ]);
    await l.close(decl);
    assert.deepEqual((await l.diag(script, problem.resultId)).items, []);
    await l.stop();
  });

  test('Kotlin extension identity and nullable receiver overlays ' + indexMode, async t => {
    const l = await fixture(t, {[src]: caller, [decl]: api}, {languages: ['kotlin'], indexMode});
    await l.open(src);
    const broken = caller.replace('b?.', 'b.');
    await l.change(src, 2, broken);
    const problems = await l.diag(src);
    const dot = broken.split('\n')[1].lastIndexOf('.');
    assert.equal(problems.version, 2);
    assert.deepEqual(problems.items.map(d => [d.code, d.range]), [
      ['UNSAFE_CALL', {start: {line: 1, character: dot}, end: {line: 1, character: dot+1}}],
    ]);
    const fixed = caller.replace('b?.info()', 'if (b != null) b.info() else ""');
    await l.change(src, 3, fixed);
    assert.deepEqual((await l.diag(src, problems.resultId)).items, []);
    await l.change(src, 4, caller);
    const query = (method, extra) => l.query(method, src, 1, caller.split('\n')[1].indexOf('info'), extra);
    assert.equal((await query('prepareRename')).placeholder, 'info');
    const rename = () => query('rename', {newName: 'summary'});
    const {documentChanges} = await rename();
    assert.equal(documentChanges.length, 2);
    for (const [name, text, version] of [[src, caller, 4], [decl, api, null]]) {
      const doc = documentChanges.find(c => c.textDocument.uri === l.uri(name));
      assert.equal(doc.textDocument.version, version);
      assert.equal(apply(text, doc.edits), text.replace('info', 'summary'));
    }
    // The receiver class changed on disk after the last successful query.
    l.write(decl, api.replace('Book.info', 'Unknown.info'));
    await assert.rejects(rename(), /changed since indexing/);
    await l.open(decl);
    await assert.rejects(rename());
    await l.change(decl, 7, api.replace('Book.info', 'Book?.info'));
    await l.change(src, 5, broken);
    assert.deepEqual((await l.diag(src)).items, []);
    assert.equal((await rename()).documentChanges.length, 2);
    await l.stop();
  });
}

test('cold extension rename also edits a Gradle script and Java facade call', async t => {
  const docs = {
    [src]: caller, [decl]: api,
    'build.gradle.kts': 'import demo.*\nval item = Book("one").info()',
    'Use.java': 'package demo; class Use { String name(Book b) { return NamesKt.info(b); } }',
  };
  const l = await fixture(t, docs, {languages: ['java', 'kotlin'], indexMode: 'onDemand'});
  const {documentChanges} = await l.query('rename', src, 1, caller.split('\n')[1].indexOf('info'), {newName:'summary'});
  assert.equal(documentChanges.length, Object.keys(docs).length);
  for (const [name, body] of Object.entries(docs)) {
    const doc = documentChanges.find(c => c.textDocument.uri === l.uri(name));
    assert.equal(apply(body, doc.edits), body.replace('info', 'summary'));
  }
  await l.stop();
});
