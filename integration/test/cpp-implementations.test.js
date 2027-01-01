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

for (const indexMode of ['onDemand', 'preload']) {
  test('C++ follows bases across namespace wrappers and intermediate files in ' + indexMode, async t => {
    const header = 'api.h', middle = 'bridge.h', leaf = 'driver.cpp';
    const wrap = lines => ['namespace media {', 'BEGIN_ABI', 'namespace output {',
      ...lines, '}', 'END_ABI', '}', ''].join('\n');
    const common = '#include "version.h"\n' + wrap([
      'struct Writer { virtual int push(int n) const = 0; };',
    ]);
    const derived = '#include "bridge.h"\n' + wrap([
      'namespace {',
      'struct Driver : Bridge { int push(int n) const override {return n;} };',
      '}',
    ]);
    const client = await fixture(t, {
      'version.h': '#define BEGIN_ABI inline namespace abi_v2 {\n#define END_ABI }\n',
      [header]: common,
      [middle]: '#include "api.h"\n' + wrap(['struct Bridge : Writer {};']),
      [leaf]: derived,
      'stray.cpp': '#if ENABLE\n#include "api.h"\n#endif\nstruct Stray : media::output::Writer {};',
      ...Object.fromEntries(Array.from({length: 110}, (_, i) =>
        ['clients/' + i + '.cpp', '#include "../api.h"\nint client' + i + '(int n){ return n; }'])),
      ...Object.fromEntries(Array.from({length: 35}, (_, i) =>
        ['other/' + i + '.cpp', 'struct Unrelated' + i + ' {};'])),
    }, {indexMode, languages: ['cpp'], onProgress: () => {}});
    const sites = async (file, code, token, method = 'implementation') => {
      const before = code.slice(0, code.indexOf(token)).split('\n');
      const hits = await client.query(method, file, before.length - 1, before.at(-1).length);
      return (hits || []).map(h => [h.uri, h.range.start.line, h.range.start.character]);
    };
    const position = (file, code, token) => {
      const before = code.slice(0, code.indexOf(token)).split('\n');
      return [client.uri(file), before.length - 1, before.at(-1).length];
    };
    await client.open(header);
    const expected = [position(leaf, derived, 'push')];
    assert.deepEqual(await sites(header, common, 'push'), expected);
    assert.deepEqual(await sites(header, common, 'Writer'), [
      position(middle, client.read(middle), 'Bridge'), position(leaf, derived, 'Driver'),
    ]);
    assert.deepEqual(await sites(middle, client.read(middle), 'Writer', 'typeDefinition'),
      [position(header, common, 'Writer')]);
    if (indexMode === 'onDemand') {
      const status = await client.send('oneLsp/status', {});
      assert(status.discovered - status.loaded >= 35, JSON.stringify(status));
    }
    await client.open(middle);
    await client.change(middle, 2, client.read(middle).replace('Writer', 'Ghost'));
    assert.deepEqual(await sites(header, common, 'push'), []);
    await client.close(middle);
    assert.deepEqual(await sites(header, common, 'push'), expected);
    await client.stop();
  });
}

for (const indexMode of ['onDemand', 'preload']) {
  test('C++ verifies a separate virtual body against its declaration in ' + indexMode, async t => {
    const src = 'main.cpp', header = 'buffer.hpp', impl = 'buffer.cc', extra = 'unrelated.cpp';
    const code = '#include "input.hpp"\nint run(const data::Input &src) { return src.fetch(1); }';
    const head = '#include "input.hpp"\nnamespace data { struct Buffer : Input { int fetch(int n) const override; }; }';
    const method = 'int data::Buffer::fetch(int count) const { return count; }';
    const full = '#include "buffer.hpp"\n' + method;
    const client = await fixture(t, {
      'input.hpp': 'namespace data { struct Input { virtual int fetch(int n) const = 0; }; }',
      [src]: code, [header]: head, [impl]: full, [extra]: method,
    }, {languages: ['cpp'], indexMode});
    await client.open(src);
    const check = async target => {
      const hits = await client.query('implementation', src, 1, code.split('\n')[1].indexOf('fetch'));
      assert.deepEqual((hits || []).map(h => [h.uri, h.range.start.line, h.range.start.character]),
        [[client.uri(target), 1, client.read(target).split('\n')[1].indexOf('fetch')]]);
    };
    await check(impl);
    await client.open(impl);
    await client.change(impl, 2, full.replace('int count', 'double count'));
    await check(header);
    await client.close(impl);
    await check(impl);
    await client.open(extra);
    await client.change(extra, 2, full);
    await check(header);
    await client.close(extra);
    await check(impl);
    await client.stop();
  });
}
