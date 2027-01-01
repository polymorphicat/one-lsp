const {test} = require('node:test');
const assert = require('node:assert/strict');
const {fixture} = require('./edit-fixture');

const api = 'public/measure.h', caller = 'src/client.c', body = 'src/measure.c';
const config = 'compile_commands.json';
const include = '#include <measure.h>\n';
const source = include +
  'int run(Row value, struct Row *ptr) {\n' +
  '  int n = /* 😀 */ width(value);\n' +
  '  return n + width(value) + ptr->length;\n' +
  '}\n';
const declaration = [
  '#if COMPACT', 'typedef struct Row { int length; } Row;',
  '#else', 'typedef struct Row { long length; } Row;', '#endif',
  'int width(Row);', '',
].join('\n');
const implementation = include +
  '#if COMPACT\nint width(Row data) { return data.length; }\n' +
  '#else\nint width(Row data) { return (int)data.length; }\n#endif\n';
const profile = (...flags) => JSON.stringify([caller, body].map(file => ({
  directory: '.', file, arguments: ['cc', '-std=c17', '-Ipublic', ...flags, '-c', file],
})));
const files = {
  [config]: profile('-DCOMPACT=1'), [caller]: source, [body]: implementation, [api]: declaration,
  'src/noise.c': 'static int width(int x) { return x; } static int other(int n) { return n; }',
  'other/measure.h': 'int width(Row);',
  'other/measure.c': '#include "measure.h"\nint width(Row data) { return 0; }',
  ...Object.fromEntries(Array.from({length: 34}, (_, i) => ['extra/' + i + '.c', 'int n' + i + ';'])),
};

for (const indexMode of ['onDemand', 'preload']) {
  for (const snapshot of [false, true]) {
    test('C links a prototype to one visible body in ' + indexMode +
      (snapshot ? ' snapshot' : ' workspace'), async t => {
      const client = await fixture(t, files, {indexMode, snapshot, languages: ['c']});
      const at = (file, line, token) => {
        const col = files[file].split('\n')[line].indexOf(token);
        assert(col >= 0, token);
        return [file, line, col];
      };
      const check = async (op, from, ...targets) => {
        const result = await client.query(op, ...from, {context: {includeDeclaration: false}});
        assert.deepEqual((result || []).map(h => [h.uri, h.range.start.line, h.range.start.character]),
          targets.map(([file, line, col]) => [client.uri(file), line, col]), op + ' from ' + from);
      };
      const use = at(caller, 2, 'value'), call = at(caller, 2, 'width'), proto = at(api, 5, 'width');
      await client.open(caller);
      const verify = async (row, line) => {
        const impl = at(body, line, 'width');
        await check('definition', call, impl);
        await check('declaration', call, proto);
        await check('declaration', impl, proto);
        if (snapshot) return;
        await check('implementation', proto, impl);
        await check('implementation', call, impl);
        await check('typeDefinition', use, at(api, row, 'Row;'));
        await check('typeDefinition', at(caller, 3, 'ptr'), at(api, row, 'Row {'));
        await check('typeDefinition', at(caller, 3, 'n +'));
        await check('references', proto, call, at(caller, 3, 'width'));
      };
      await verify(1, 2);
      await client.open(config);
      await client.change(config, 2, profile('-DCOMPACT=0'));
      await verify(3, 4);
      await client.change(config, 3, profile());
      await check('definition', call, proto);
      if (!snapshot) {
        await check('implementation', proto);
        await check('typeDefinition', use);
      }
      await client.close(config);
      await verify(1, 2);
      await client.open(body);
      await client.change(body, 2, implementation.replaceAll('Row data', 'double data'));
      await check('definition', call, proto);
      if (!snapshot) await check('implementation', proto);
      await client.close(body);
      await client.change(caller, 2, source.replace('width', 'other'));
      await check('definition', call);
      await check('declaration', call);
      if (!snapshot) await check('implementation', call);
      await client.change(caller, 3, source);
      await verify(1, 2);
      await client.stop();
    });
  }
}
