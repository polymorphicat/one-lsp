const {test} = require('node:test');
const assert = require('node:assert/strict');
const {fixture} = require('./edit-fixture');

for (const indexMode of ['onDemand', 'preload']) {
  test('C++ follows a const method and an inherited call under a header flag in ' + indexMode, async t => {
    const header = [
      '#define HAS_FILTER 1',
      'namespace image {',
      'class Channel { public:',
      '  int read() const;',
      '};',
      'class Base { protected:',
      '  static void pause();',
      '};',
      'template<class T> struct Worker : Base {};',
      'struct Filter : Worker<Filter> { int run(Channel ch); };',
      '}',
      '',
    ];
    const source = [
      '#include "filter.hpp"',
      '#ifdef HAS_FILTER',
      'namespace image {',
      'int Filter::run(Channel ch) {',
      '  pause();',
      '  return ch.read();',
      '}',
      '}',
      '#endif',
      '',
    ];
    const implementation = [
      '#include "filter.hpp"',
      'namespace image {',
      'int Channel::read() const { return 1; }',
      'void Base::pause() {}',
      '}',
      '',
    ];
    const client = await fixture(t, {
      'filter.hpp': header.join('\n'),
      'use.cc': source.join('\n'),
      'body.cc': implementation.join('\n'),
      'shadow.hpp': header.join('\n'),
      'shadow.cc': implementation.join('\n').replace('filter.hpp', 'shadow.hpp'),
      ...Object.fromEntries(Array.from({length: 36}, (_, i) => ['extra/' + i + '.cc', 'int v' + i + ';\n'])),
    }, {indexMode, languages: ['cpp']});
    await client.open('use.cc');
    const check = async (line, name, decl, body, available = true) => {
      const headerTarget = [client.uri('filter.hpp'), decl, header[decl].indexOf(name)];
      const bodyTarget = [client.uri('body.cc'), body, implementation[body].indexOf(name)];
      for (const [method, expected] of [
        ['definition', available ? bodyTarget : headerTarget],
        ['declaration', headerTarget],
        ['implementation', available ? bodyTarget : null],
      ]) {
        const hits = await client.query(method, 'use.cc', line, source[line].indexOf(name) + 1);
        assert.deepEqual((hits || []).map(h => [h.uri, h.range.start.line, h.range.start.character]),
          expected ? [expected] : [], method + ' of ' + name);
      }
    };
    const verify = async (instance, inherited) => {
      await check(5, 'read', 3, 2, instance);
      await check(4, 'pause', 6, 3, inherited);
    };
    await verify(true, true);
    await client.open('body.cc');
    await client.change('body.cc', 2, implementation.join('\n').replace(' const ', ' '));
    await verify(false, true);
    await client.change('body.cc', 3, implementation.join('\n').replace('Base::', 'Other::'));
    await verify(true, false);
    await client.change('body.cc', 4, '');
    await verify(false, false);
    await client.close('body.cc');
    await verify(true, true);
    await client.open('filter.hpp');
    await client.change('filter.hpp', 2, header.slice(1).join('\n'));
    for (const line of [4, 5]) {
      const token = line === 4 ? 'pause' : 'read';
      for (const method of ['definition', 'declaration', 'implementation']) {
        const hits = await client.query(method, 'use.cc', line, source[line].indexOf(token));
        assert.deepEqual(hits || [], [], method + ' without the flag');
      }
    }
    await client.close('filter.hpp');
    await verify(true, true);
    await client.stop();
  });
}
