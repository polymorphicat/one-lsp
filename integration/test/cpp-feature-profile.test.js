const {test} = require('node:test');
const assert = require('node:assert/strict');
const {fixture} = require('./edit-fixture');

const source = 'run.cpp';
const api = 'api.hpp';
const settings = 'config.hpp';
const database = 'compile_commands.json';
const before = '#define HAS(x) CHECK(x)\n';
const code = [
  '#include "api.hpp"',
  'model::Word word;',
  'int f() { return /* 😀 */ SELECT(2); }',
  '',
];
const header = [
  '// A configuration header selects both names.',
  '#include "config.hpp"',
  'namespace model {',
  '#if HAS(fast)',
  'using Word = long;',
  '#define SELECT(x) (x)',
  '#else',
  'using Word = int;',
  '#define SELECT(x) (-(x))',
  '#endif',
  '}',
  '',
];
const files = {
  // Exercise the lazy spelling filter even though config.hpp never names
  // the requested declarations.
  ...Object.fromEntries(Array.from({length: 36}, (_, i) => ['decoy/' + i + '.hpp', 'struct Unrelated' + i + ' {};\n'])),
  [source]: code.join('\n'),
  [api]: header.join('\n'),
  [settings]: before,
  'other/config.hpp': '#define HAS(x) 1\n',
  'other/api.hpp': 'namespace model { using Word = double; }\n#define SELECT(x) 42\n',
};
const flags = value => ['-DCHECK(x)=CHOICE_##x', '-DCHOICE_faster=1', ...(value == null ? [] : ['-DCHOICE_fast=' + value])];
const entry = (value, file = source) => ({directory: '.', file, arguments: ['compiler-not-installed', ...flags(value), '-c', file]});
const db = value => JSON.stringify([entry(value)]);
const check = async (client, expected, file = source, shift = 0) => {
  for (const [line, name, offset] of [[1, 'Word', 0], [2, 'SELECT', 1]]) {
    const hits = await client.query('definition', file, line + shift, code[line].indexOf(name));
    const target = expected + offset;
    assert.deepEqual(hits.map(h => [h.uri, h.range.start.line, h.range.start.character]),
      expected == null ? [] : [[client.uri(api), target, header[target].indexOf(name)]], name);
  }
};

for (const indexMode of ['onDemand', 'preload']) {
  test('C++ callers with different flags share a header in ' + indexMode, async t => {
    const commands = JSON.stringify([entry(1), entry(0, 'slow.cpp'), entry(null, 'unknown.cpp')]);
    const client = await fixture(t, {...files, 'slow.cpp': files[source], 'unknown.cpp': files[source],
      [database]: commands}, {indexMode, languages: ['cpp'], fallbackFlags: flags(1)});
    for (const file of [source, 'slow.cpp', 'unknown.cpp']) await client.open(file);
    await check(client, 4);
    await check(client, 7, 'slow.cpp');
    await check(client, null, 'unknown.cpp');
    await check(client, 4);
    await client.change(source, 2, '#undef CHOICE_fast\n#define CHOICE_fast 0\n' + files[source]);
    await check(client, 7, source, 2);
    await client.change(source, 3, '#if UNSET\n#undef CHOICE_fast\n#endif\n' + files[source]);
    await check(client, null, source, 3);
    await check(client, 7, 'slow.cpp');
    await client.change(source, 4, files[source]);
    await check(client, 4);
    await client.stop();
  });

  test('C++ rechecks the caller after a configuration header changes in ' + indexMode, async t => {
    const guarded = [code[0], '#ifdef READY', ...code.slice(1), '#endif', ''].join('\n');
    const client = await fixture(t, {...files, [source]: guarded}, {
      indexMode, languages: ['cpp'], fallbackFlags: [...flags(1), '-DREADY'],
    });
    await client.open(source);
    await check(client, 4, source, 1);
    await client.open(settings);
    await client.change(settings, 2, before + '#undef READY\n');
    await check(client, null, source, 1);
    await client.change(settings, 3, before + '#if FUTURE\n#undef READY\n#endif\n');
    await check(client, null, source, 1);
    await client.close(settings);
    await check(client, 4, source, 1);
    await client.stop();
  });

  for (const snapshot of [false, true]) {
    test('C++ feature flags and live conditional aliases in ' + indexMode +
      (snapshot ? ' snapshot' : ' session'), async t => {
      const client = await fixture(t, {...files, [database]: db(1)}, {
        indexMode, snapshot, languages: ['cpp'], fallbackFlags: flags(0),
      });
      await client.open(source);
      await check(client, 4);
      await client.open(database);
      await client.change(database, 2, db(0));
      await check(client, 7);
      await client.change(database, 3, db(null));
      await check(client, null);
      await client.change(database, 4, JSON.stringify([entry(0), entry(1)]));
      await check(client, null);
      await client.change(database, 5, JSON.stringify([{
        directory: '.', file: source, command: "cc '-DCHECK(x)=CHOICE_##x' -DCHOICE_fast=1 -c run.cpp",
      }]));
      await check(client, 4);
      await client.open(settings);
      await client.change(settings, 2, '#define HAS(x) 0\n');
      await check(client, 7);
      await client.change(settings, 3, '#if UNKNOWN\n' + before + '#endif\n');
      await check(client, null);
      await client.change(settings, 4, '');
      await check(client, null);
      await client.close(settings);
      await check(client, 4);
      await client.open(api);
      await client.change(api, 2, '');
      await check(client, null);
      await client.close(api);
      await check(client, 4);
      await client.change(database, 6, JSON.stringify([{
        directory: '.', file: source, command: "cc @flags.rsp -c run.cpp",
      }]));
      await check(client, null);
      await client.close(database);
      await check(client, 4);
      await client.stop();
    });
  }

  for (const [value, line] of [[0, 7], [1, 4], [null, null]]) {
    test('C++ fallback feature ' + value + ' in ' + indexMode, async t => {
      const client = await fixture(t, files, {indexMode, languages: ['cpp'], fallbackFlags: flags(value)});
      await client.open(source);
      await check(client, line);
      await client.stop();
    });
  }
}
