const {test} = require('node:test');
const assert = require('node:assert/strict');
const {fixture, apply} = require('./edit-fixture');

const api = 'Numbers.java';
const caller = 'Service.java';
const method = 'public static void pair(int code, long amount) {}';
const source = 'Numbers.pair(42, /* 👋 */ 7);';
const docs = {
  [api]: ['package app;', 'public class Numbers {', method, '}'].join('\n'),
  [caller]: ['package app;', 'class Service { void send() {', source, '} }'].join('\n'),
};

for (const indexMode of ['onDemand', 'preload']) {
  test('Java method calls follow the current numeric parameter type ' + indexMode, async t => {
    const l = await fixture(t, docs, {languages:['java'], indexMode});
    await l.open(caller);
    await l.open(api);
    const clean = await l.diag(caller);
    assert.deepEqual(clean.items, []);
    const offset = source.indexOf('7');
    const query = (op, column, extra) => l.query(op, caller, 2, column, extra);
    const signature = () => query('signatureHelp', offset);
    const before = await signature();
    assert.equal(before.activeParameter, 1);
    assert.match(before.signatures[0].label, /long amount/);
    const edited = docs[api].replace('long', 'byte');
    await l.change(api, 2, edited);
    const problem = await l.diag(caller, clean.resultId);
    assert.equal(problem.version, 1);
    assert.deepEqual(problem.items.map(item => [item.code, item.range]), [
      ['jvm.argument', {start:{line:2, character:offset}, end:{line:2, character:offset+1}}],
    ]);
    assert.match((await signature()).signatures[0].label, /byte amount/);
    await l.close(api);
    assert.deepEqual((await l.diag(caller, problem.resultId)).items, []);
    assert.match((await signature()).signatures[0].label, /long amount/);

    const name = source.indexOf('pair');
    const completions = await query('completion', name + 2);
    assert(completions.some(c => c.label === 'pair'));
    const {documentChanges} = await query('rename', name, {newName:'recordAmount'});
    assert.equal(documentChanges.length, 2);
    for (const [file, text] of Object.entries(docs)) {
      const change = documentChanges.find(c => c.textDocument.uri === l.uri(file));
      assert.equal(apply(text, change.edits), text.replace('pair', 'recordAmount'));
    }
    await l.stop();
  });
}

// Opt-in cross-check using a local JDK. Generate each numeric conversion in
// invocation, initialization and reassignment contexts. Match diagnostics by
// source line because javac anchors some errors on the method name.
test('Java numeric conversions agree with javac', {
  skip: process.env.ONE_LSP_TEST_JAVAC !== '1', timeout: 60000,
}, async t => {
  const {spawnSync} = require('node:child_process');
  const types = [
    'byte', 'short', 'char', 'int', 'long', 'float', 'double',
    'Byte', 'Short', 'Character', 'Integer', 'Long', 'Float', 'Double',
  ];
  const files = {};
  for (const [i, from] of types.entries()) {
    const name = 'Conversion' + i;
    const lines = [
      'class ' + name + ' {',
      ...types.map((to, n) => 'static void send' + n + '(' + to + ' value) {}'),
      'void test(' + from + ' source) {',
    ];
    for (const [j, to] of types.entries()) {
      lines.push('send' + j + '(source);', to + ' temp' + j + ' = source;', 'temp' + j + ' = source;');
    }
    files[name + '.java'] = [...lines, '}}'].join('\n');
  }
  const l = await fixture(t, files, {languages:['java'], indexMode:'preload'});
  const javac = spawnSync('javac', ['-Xmaxerrs', '900', '-proc:none', '-XDrawDiagnostics', ...Object.keys(files)], {
    cwd: l.root, timeout: 30000, encoding: 'utf8',
  });
  assert.ifError(javac.error);
  assert.equal(javac.status, 1);
  const expected = Array.from(javac.stderr.matchAll(/^(\w+\.java):(\d+):\d+: compiler\.err/gm),
    ([, file, line]) => file + ':' + line);
  assert.equal(expected.length, 390);
  const actual = [];
  for (const file of Object.keys(files)) {
    await l.open(file);
    for (const d of (await l.diag(file)).items) actual.push(file + ':' + (d.range.start.line + 1));
  }
  assert.deepEqual(actual.sort(), expected.sort());
  await l.stop();
});
