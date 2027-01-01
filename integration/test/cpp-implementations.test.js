const {test} = require('node:test');
const assert = require('node:assert/strict');
const {fixture} = require('./edit-fixture');

const api = 'stream.hpp', caller = 'use.cpp', disk = 'disk.cpp', pipe = 'pipe.cpp';
const include = '#include "stream.hpp"\n';
const declaration = [
  'namespace io {',
  '#if FAST', 'struct Stream { virtual int send(int n) const = 0; };',
  '#else', 'struct Stream { virtual int send(int n) const = 0; virtual int wait() = 0; };',
  '#endif', '}', '',
].join('\n');
const source = include + 'int copy(const io::Stream &out) {\n' +
  '  int a = out.send(1);\n  return a + /* 😀 */ out.send(2);\n}\n';
const files = {
  [caller]: source, [api]: declaration,
  [disk]: include + 'namespace io { struct Disk : public Stream { int send(int n) const override {return n;} }; }',
  [pipe]: include + 'struct Pipe : io::Stream { int send(int n) const override {return n;} };',
  'unrelated.cpp': include + 'struct Other { int send(int x) const {return x;} int skip(int x) const {return x;} };',
  'other/stream.hpp': declaration,
  'other/device.cpp': include + 'struct Device : io::Stream { int send(int n) const override {return n;} };',
};

for (const indexMode of ['onDemand', 'preload']) {
  for (const [mode, row] of [['-DFAST=1', 2], ['-UFAST', 4], [null, null]]) {
    test('C++ resolves qualified virtual bases in ' + indexMode + ' with ' + (mode || 'unknown macro'), async t => {
      const client = await fixture(t, files, {indexMode, languages: ['cpp'], fallbackFlags: mode ? [mode] : []});
      await client.open(caller);
      const point = (file, line, token) => {
        const col = files[file].split('\n')[line].indexOf(token);
        assert(col >= 0, token);
        return [file, line, col];
      };
      const check = async (op, at, ...want) => {
        const hits = await client.query(op, ...at, {context: {includeDeclaration: false}});
        assert.deepEqual((hits || []).map(l => [l.uri, l.range.start.line, l.range.start.character]),
          want.map(([file, line, col]) => [client.uri(file), line, col]), op + ' from ' + at);
      };
      const call = point(caller, 2, 'send'), type = point(caller, 1, 'Stream'), use = point(caller, 2, 'out');
      const verify = async () => {
        const methods = row ? [point(disk, 1, 'send'), point(pipe, 1, 'send')] : [];
        const classes = row ? [point(disk, 1, 'Disk'), point(pipe, 1, 'Pipe')] : [];
        await check('implementation', call, ...methods);
        await check('implementation', type, ...classes);
        await check('typeDefinition', use, ...row ? [point(api, row, 'Stream')] : []);
        for (const op of ['definition', 'declaration']) {
          await check(op, call, ...row ? [point(api, row, 'send')] : []);
          await check(op, use, point(caller, 1, 'out'));
        }
        await check('references', use, use, point(caller, 3, 'out'));
        await check('implementation', use);
        await check('typeDefinition', point(caller, 3, 'a +'));
      };
      await verify();
      if (row) {
        await client.open(pipe);
        await client.change(pipe, 2, files[pipe].replace('io::Stream', 'missing::Stream'));
        await check('implementation', call, point(disk, 1, 'send'));
        await check('implementation', type, point(disk, 1, 'Disk'));
        await client.change(pipe, 3, files[pipe].replace('int n', 'double n'));
        await check('implementation', call, point(disk, 1, 'send'));
        await client.close(pipe);
        await client.change(caller, 2, source.replace('send', 'skip'));
        for (const method of ['definition', 'declaration', 'implementation']) await check(method, call);
        await client.change(caller, 3, source);
        await verify();
      }
      await client.stop();
    });
  }
}
