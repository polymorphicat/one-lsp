const {test} = require('node:test');
const assert = require('node:assert/strict');
const {fixture} = require('./edit-fixture');

for (const indexMode of ['onDemand', 'preload']) {
  test('C++ rechecks field, function object and standard macro arguments in ' + indexMode, async t => {
    const caller = [
      '#include "measurement.hpp"',
      '#include "sample.hpp"',
      'int read(Sample sample, Meter meter) {',
      '  int a = image::measure(sample.level);',
      '  int b = image::measure(meter());',
      '  return a + b + image::measure(ERANGE);',
      '}',
      '',
    ];
    const sample = [
      '#include <cerrno>',
      'struct Sample { int level; };',
      'struct Meter { int operator()() const { return 1; } };',
      '',
    ].join('\n');
    const prototype = 'namespace image { int measure(int level); }';
    const body = 'int image::measure(int value) { return value; }';
    const client = await fixture(t, {
      'use.cc': caller.join('\n'),
      'measurement.hpp': prototype + '\n',
      'measurement.cc': '#include "measurement.hpp"\n' + body + '\n',
      'sample.hpp': sample,
      ...Object.fromEntries(Array.from({length: 36}, (_, i) => ['extra/' + i + '.cpp', 'int v' + i + ';\n'])),
      'alternative.hpp': sample.replace('int level', 'double level'),
      'unused.cc': '#include "alternative.hpp"\nstruct Other { int level; };\n',
    }, {indexMode, languages: ['cpp']});
    const decl = [client.uri('measurement.hpp'), 0, prototype.indexOf('measure')];
    const impl = [client.uri('measurement.cc'), 1, body.indexOf('measure')];
    const verify = async (line, exact) => {
      for (const [method, expected] of [
        ['definition', exact ? impl : decl],
        ['declaration', decl],
        ['implementation', exact ? impl : null],
      ]) {
        const hits = await client.query(method, 'use.cc', line, caller[line].indexOf('measure'));
        assert.deepEqual((hits || []).map(h => [h.uri, h.range.start.line, h.range.start.character]),
          expected ? [expected] : [], method + ' line ' + line);
      }
    };
    await client.open('use.cc');
    for (const line of [3, 4, 5]) await verify(line, true);
    await client.open('sample.hpp');
    for (const [i, modified] of [
      sample.replace('int level', 'double level'),
      sample.replace('struct Meter', 'class Meter'),
      sample.replace('#include <cerrno>', '#include <cerrno>\n#undef ERANGE'),
    ].entries()) {
      await client.change('sample.hpp', i + 2, modified);
      for (const line of [3, 4, 5]) await verify(line, line !== i + 3);
    }
    await client.close('sample.hpp');
    for (const line of [3, 4, 5]) await verify(line, true);
    await client.stop();
  });
}

for (const indexMode of ['onDemand', 'preload']) {
  test('C++ member address and pointee qualification in ' + indexMode, async t => {
    const use = 'namespace image { Pipe::~Pipe() { publish(head, &tail); } }';
    const api = 'namespace image { void publish(io::Range<char> start, const io::Range<char>* end);';
    const pipe = 'class Pipe { io::Range<char> head; io::Range<char> tail; public: ~Pipe(); }; }';
    const shape = 'namespace io { template<class T> class Range {}; }\n';
    const body = 'namespace image { void publish(io::Range<char> a, const io::Range<char>* b) {} }';
    const client = await fixture(t, {
      'pipe.cc': '#include "channel.hpp"\n' + use + '\n',
      'channel.hpp': '#include "shape.hpp"\n' + api + '\n' + pipe + '\n',
      'channel.cc': '#include "channel.hpp"\n' + body + '\n',
      'shape.hpp': shape,
    }, {indexMode, languages: ['cpp']});
    const decl = [client.uri('channel.hpp'), 1, api.indexOf('publish')];
    const impl = [client.uri('channel.cc'), 1, body.indexOf('publish')];
    const verify = async exact => {
      for (const [method, expected] of [
        ['definition', exact ? impl : decl],
        ['declaration', decl],
        ['implementation', exact ? impl : null],
      ]) {
        const hits = await client.query(method, 'pipe.cc', 1, use.indexOf('publish'));
        assert.deepEqual((hits || []).map(h => [h.uri, h.range.start.line, h.range.start.character]),
          expected ? [expected] : [], method);
      }
    };
    await client.open('pipe.cc');
    await verify(true);
    await client.open('shape.hpp');
    await client.change('shape.hpp', 2, shape + 'namespace io { int* operator&(Range<char>&); }\n');
    await verify(false);
    await client.close('shape.hpp');
    await verify(true);
    await client.open('channel.cc');
    await client.change('channel.cc', 2, '');
    await verify(false);
    await client.close('channel.cc');
    await verify(true);
    await client.stop();
  });
}
