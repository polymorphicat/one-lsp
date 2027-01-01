const {test} = require('node:test');
const assert = require('node:assert/strict');
const {fixture} = require('./edit-fixture');

for (const indexMode of ['onDemand', 'preload']) {
  test('C++ explicit integer instantiation follows its visible declaration in ' + indexMode, async t => {
    const caller = 'io::Code write(Tag<const char*> data, Mode mode) { return io::pack<8>(data, mode); }';
    const proto = 'template<int N> Code pack(const char* data, image::Mode flag);';
    const body = 'template<int bits> io::Code pack(const char* p, Mode flag) { return {}; }';
    const impl = [
      '#include "codec.hpp"',
      'namespace image { namespace io {',
      body,
      'template Code pack<4>(const char* p, Mode flag);',
      'template Code pack<8>(const char* p, Mode flag);',
      '} }',
      '',
    ].join('\n');
    const types = 'namespace image { struct Mode {}; template<class T> using Tag = T; }\n';
    const client = await fixture(t, {
      'use.cc': '#include "codec.hpp"\nnamespace image {\n' + caller + '\n}\n',
      'types.hpp': types,
      'codec.hpp': [
        '#include "types.hpp"',
        'namespace image { namespace io { struct Code {};',
        proto,
        'extern template Code pack<4>(const char* data, image::Mode flag);',
        'extern template Code pack<8>(const char* data, image::Mode flag);',
        '} }',
        '',
      ].join('\n'),
      'codec.cc': impl,
      'noise.cc': impl.replace('namespace image { namespace io {',
        'namespace other { struct Mode {}; namespace io { struct Code {};'),
    }, {indexMode, languages: ['cpp']});
    const decl = [client.uri('codec.hpp'), 2, proto.indexOf('pack')];
    const target = [client.uri('codec.cc'), 2, body.indexOf('pack')];
    const verify = async exact => {
      for (const [method, expected] of [
        ['definition', exact ? target : decl],
        ['declaration', decl],
        ['implementation', exact ? target : null],
      ]) {
        const hits = await client.query(method, 'use.cc', 2, caller.indexOf('pack'));
        assert.deepEqual((hits || []).map(h => [h.uri, h.range.start.line, h.range.start.character]),
          expected ? [expected] : [], method);
      }
    };
    const verifyPrimary = async exact => {
      for (const [method, from, to] of [
        ['implementation', decl, target],
        ['declaration', target, decl],
      ]) {
        const name = method === 'implementation' ? 'codec.hpp' : 'codec.cc';
        const hits = await client.query(method, name, from[1], from[2]);
        assert.deepEqual((hits || []).map(h => [h.uri, h.range.start.line, h.range.start.character]),
          exact ? [to] : [], method + ' on the primary template');
      }
    };
    await client.open('use.cc');
    await verify(true);
    await client.open('codec.hpp');
    await client.open('codec.cc');
    await verifyPrimary(true);
    await client.change('codec.cc', 2, impl.replace('pack<8>', 'pack<7>'));
    await verify(false);
    await verifyPrimary(false);
    await client.change('codec.cc', 3, '');
    await verify(false);
    await client.change('codec.cc', 4, impl);
    await verify(true);
    await verifyPrimary(true);
    await client.open('types.hpp');
    await client.change('types.hpp', 2, types.replace('Tag = T', 'Tag = T*'));
    await verify(false);
    await client.close('types.hpp');
    await verify(true);
    await client.stop();
  });
}
