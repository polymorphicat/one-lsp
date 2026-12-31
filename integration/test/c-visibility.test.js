const {test} = require('node:test');
const assert = require('node:assert/strict');
const {fixture, apply} = require('./edit-fixture');

for (const indexMode of ['onDemand', 'preload']) {
  test('C uses explicit include paths and conditional declarations in ' + indexMode, async t => {
    const api = 'configured/api.h';
    const caller = 'src/use.c';
    const source = '#include <api.h>\nint use(void) { return score("name"); }\n';
    const header = '#if defined(INTEGER) && !defined(LEGACY)\nint score(int value);\n#else\nint score(const char *value);\n#endif\n';
    const l = await fixture(t, {
      [api]: header, [caller]: source,
      'src/api.h': 'int score(int wrong);\n',
      'include/api.h': 'int score(int wrong);\n',
      'other/api.h': 'int score(int wrong);\n',
    }, {languages: ['c'], indexMode, fallbackFlags: ['-Iconfigured', '-I', 'other', '-DINTEGER', '-ULEGACY']});
    await l.open(caller);
    await l.open('other/api.h');
    const check = async (line, diagnostics) => {
      const at = source.split('\n')[1].indexOf('score');
      const hits = await l.query('definition', caller, 1, at);
      assert.deepEqual(hits.map(x => [x.uri, x.range.start.line]), line === null ? [] : [[l.uri(api), line]]);
      const problems = (await l.diag(caller)).items.filter(x => x.code === 'native.argument');
      assert.equal(problems.length, diagnostics);
    };
    await check(1, 1);
    await l.open(api);
    await l.change(api, 2, '#undef INTEGER\n' + header);
    await check(4, 0);
    await l.change(api, 3, '');
    await check(null, 0);
    await l.close(api);
    await check(1, 1);
    await l.stop();
  });

  test('C binds the selected include and unsaved branch in ' + indexMode, async t => {
    const api = 'src/api.h';
    const other = 'other/api.h';
    const caller = 'src/main.c';
    const source = '#include "api.h"\nint call(void) { return score("name"); }\n';
    const header = '#if 0\n#include "../other/api.h"\n#else\nint score(int n);\n#endif\n';
    const otherCaller = 'other/use.c';
    const l = await fixture(t, {
      [api]: header, [caller]: source,
      [other]: 'int score(const char *s);\n', [otherCaller]: source,
    }, {languages: ['c'], indexMode});
    await l.open(caller);
    await l.open(otherCaller);
    const at = source.split('\n')[1].indexOf('score');
    const query = (op, file = caller, options) => l.query(op, file, 1, at, options);
    const expectDefinition = async (file, dest, line) => {
      const got = await query('definition', file);
      assert.deepEqual(got.map(x => [x.uri, x.range.start.line, x.range.start.character]),
        dest ? [[l.uri(dest), line, 4]] : []);
    };
    const errors = async () => (await l.diag(caller)).items.filter(x => x.code === 'native.argument');
    const refs = async () => (await query('references', caller, {context: {includeDeclaration: false}}))
      .map(x => x.uri).sort();

    await expectDefinition(caller, api, 3);
    await expectDefinition(otherCaller, other, 0);
    assert.deepEqual(await refs(), [l.uri(caller)]);
    assert.equal((await errors()).length, 1);
    await l.open(api);
    await l.change(api, 2, '');
    await expectDefinition(caller, null);
    await expectDefinition(otherCaller, other, 0);
    assert.deepEqual(await refs(), []);
    assert.deepEqual(await errors(), []);
    await assert.rejects(query('rename', caller, {newName: 'rank'}));

    await l.change(api, 3, header.replace('#if 0', '#if 1'));
    await expectDefinition(caller, other, 0);
    assert.deepEqual(await refs(), [l.uri(caller), l.uri(otherCaller)].sort());
    assert.deepEqual(await errors(), []);

    await l.close(api);
    await expectDefinition(caller, api, 3);
    assert.equal((await errors()).length, 1);
    await l.change(caller, 2, source.replace('score', 'scored'));
    await expectDefinition(caller, null);
    await l.change(caller, 3, source);
    await expectDefinition(caller, api, 3);
    assert.equal(l.read(api), header);
    await l.stop();
  });

  test('C type positions, typedefs and fields stay distinct in ' + indexMode, async t => {
    const api = 'pair.h';
    const caller = 'use.c';
    const header = 'typedef struct Pair {\n#if 0\nint original;\n#else\nint order;\n#endif\n} Pair;\n';
    const line = 'int size(struct Pair a, Pair b) { return a.order + b.order; }';
    const source = '#include "pair.h"\n' + line + '\n';
    const l = await fixture(t, {[api]: header, [caller]: source}, {languages: ['c'], indexMode});
    await l.open(caller);
    const target = async ch => {
      const hits = await l.query('definition', caller, 1, ch);
      assert.equal(hits.length, 1);
      assert.equal(hits[0].uri, l.uri(api));
      return hits[0].range.start;
    };
    assert.deepEqual(await target(line.indexOf('Pair')), {line: 0, character: 15});
    assert.deepEqual(await target(line.lastIndexOf('Pair')), {line: 6, character: 2});
    assert.deepEqual(await target(line.indexOf('order')), {line: 4, character: 4});
    assert.deepEqual(await target(line.lastIndexOf('order')), {line: 4, character: 4});
    const edit = await l.query('rename', caller, 1, line.indexOf('order'), {newName: 'amount'});
    assert.equal(edit.documentChanges.length, 2);
    for (const {textDocument, edits} of edit.documentChanges) {
      const body = textDocument.uri === l.uri(caller) ? source : header;
      assert.equal(apply(body, edits), body.replaceAll('order', 'amount'));
    }

    await l.change(caller, 2, source.replace('a.order', 'a.or'));
    const labels = async () => (await l.query('completion', caller, 1, line.indexOf('order') + 2) ?? []).map(x => x.label);
    assert.deepEqual(await labels(), ['order']);
    await l.open(api);
    await l.change(api, 2, header.replace('#if 0', '#if 1'));
    assert.deepEqual(await labels(), ['original']);
    await l.change(api, 3, '');
    assert.deepEqual(await labels(), []);
    await l.close(api);
    assert.deepEqual(await labels(), ['order']);
    await l.stop();
  });
}

test('C rename ignores an unrelated static helper but rejects co-visible copies', async t => {
  const header = 'static inline int scale(int n) { return n * 2; }';
  const source = '#include "helper.h"\nint result(void) { return scale(7); }';
  const l = await fixture(t, {
    'a/helper.h': header, 'a/use.c': source,
    'b/helper.h': header, 'b/use.c': source,
  }, {languages: ['c'], indexMode: 'onDemand'});
  await l.open('a/use.c');
  await l.open('b/helper.h');
  const rename = () => l.query('rename', 'a/use.c', 1, source.split('\n')[1].indexOf('scale'), {newName: 'size'});
  const edits = (await rename()).documentChanges;
  assert.deepEqual(edits.map(c => c.textDocument.uri).sort(), [l.uri('a/helper.h'), l.uri('a/use.c')]);
  await l.open('b/use.c');
  await l.change('b/use.c', 2, '#include "../a/helper.h"\n' + source);
  await assert.rejects(rename());
  await l.close('b/use.c');
  assert.equal((await rename()).documentChanges.length, 2);
  await l.stop();
});

test('C waits for build conditions before navigating and renaming through a wrapper', async t => {
  const files = {
    'api.h': 'int pick(int value);\n',
    'wrapper.h': '#ifdef ACTIVE\n#include "api.h"\n#endif\n',
    'use.c': '#include "wrapper.h"\nint result(void) { return pick(3); }\n',
  };
  const l = await fixture(t, files, {languages: ['c'], indexMode: 'onDemand'});
  await l.open('use.c');
  await l.open('api.h');
  const at = files['use.c'].split('\n')[1].indexOf('pick');
  const hits = async () => (await l.query('definition', 'use.c', 1, at)).map(hit => hit.uri);
  const rename = () => l.query('rename', 'api.h', 0, 4, {newName: 'choose'});
  assert.deepEqual(await hits(), []);
  await assert.rejects(rename());
  await l.open('wrapper.h');
  await l.change('wrapper.h', 2, '#define ACTIVE\n' + files['wrapper.h']);
  assert.deepEqual(await hits(), [l.uri('api.h')]);
  assert.equal((await rename()).documentChanges.length, 2);
  await l.change('wrapper.h', 3, '#undef ACTIVE\n' + files['wrapper.h']);
  assert.deepEqual(await hits(), []);
  await l.close('wrapper.h');
  assert.deepEqual(await hits(), []);
  await l.stop();
});
