const {test} = require('node:test');
const assert = require('node:assert/strict');
const {fixture} = require('./edit-fixture');

for (const indexMode of ['onDemand', 'preload']) {
  test('C++ overloads use the actual receiver and live header in ' + indexMode, async t => {
    const api = 'lib/shape.hpp', src = 'main.cpp';
    const header = [
      'namespace plotter {',
      'struct Shape {',
      '  int draw(int);',
      '  int draw(int) const;',
      '  int disabled(int) = delete;',
      '  int dirty();',
      ' private: int danger();',
      '};',
      'template<class T> struct Brush { T draw(T); };',
      '}',
      'struct Shape { int draw(int) const; };',
      'int draw(int);',
      '',
    ].join('\n');
    const source = [
      '#include "lib/shape.hpp"',
      'int run(const plotter::Shape& fixed, plotter::Shape& shape, plotter::Brush<int>* p){',
      '  int first = /* 😀 */ fixed.draw(1);',
      '  int second = shape.draw(2);',
      '  int third = p->draw(3);',
      '  return first + second + third;',
      '}',
      '',
    ].join('\n');
    const l = await fixture(t, {[api]: header, [src]: source, 'other/shape.hpp': header},
      {languages: ['cpp'], indexMode});
    await l.open(src);
    const query = (op, line, token = 'draw', opts = {}) =>
      l.query(op, src, line, source.split('\n')[line].indexOf(token), opts);
    const check = async (line, target) => {
      const hits = await query('definition', line);
      assert.deepEqual(hits.map(x => [x.uri, x.range.start.line, x.range.start.character]),
        target === undefined ? [] : [[l.uri(api), target, header.split('\n')[target].indexOf('draw')]]);
    };
    const complete = async () => (await l.query('completion', src, 2,
      source.split('\n')[2].indexOf('draw') + 1) ?? []).map(x => x.label);
    await check(2, 3);
    await check(3, 2);
    await check(4, 8);
    const refs = await query('references', 2, 'draw', {context: {includeDeclaration: false}});
    assert.deepEqual(refs.map(x => [x.uri, x.range.start.line]), [[l.uri(src), 2]]);
    assert.match((await query('hover', 2)).contents, /plotter::Shape::draw\(int\) const/);
    assert.deepEqual(await complete(), ['draw']);
    await l.open(api);
    await l.change(api, 2, header.replace('draw(int) const', 'drop(int) const'));
    await check(2);
    await check(3, 2);
    assert.deepEqual(await complete(), ['drop']);
    await l.change(api, 3, '');
    await check(2);
    await check(3);
    await check(4);
    assert.deepEqual(await complete(), []);
    await l.close(api);
    await check(2, 3);
    await check(4, 8);
    await l.change(src, 2, source.replace('fixed.draw', 'ghost.draw'));
    await check(2);
    await assert.rejects(query('rename', 2, 'draw', {newName: 'render'}));
    await l.change(src, 3, source);
    await check(2, 3);
    await l.stop();
  });

  test('C++ macro visibility and exact call shapes in ' + indexMode, async t => {
    const api = 'api.hpp', src = 'main.cpp';
    const header = [
      '#if FEATURE', '#define SELECT(x) (x)', '#else', '#define SELECT(x) 0', '#endif',
      'template<class T> T pick(T);', 'int pick(int);', 'int value(int);', '',
    ].join('\n');
    const source = [
      '#include "api.hpp"', 'int one = SELECT(2);', '#undef SELECT', 'int two = SELECT(2);',
      'int three = pick<int>(1);', 'int four = pick(2);', 'int five = value();',
      'int six = value<int>(2);', 'int seven = value("bad");', '',
    ].join('\n');
    const l = await fixture(t, {[api]: header, [src]: source},
      {languages: ['cpp'], indexMode, fallbackFlags: ['-DFEATURE=1']});
    await l.open(src);
    const check = async (line, target) => {
      const at = source.split('\n')[line].indexOf('= ') + 2;
      const hits = await l.query('definition', src, line, at);
      assert.deepEqual(hits.map(x => [x.uri, x.range.start.line]),
        target === undefined ? [] : [[l.uri(api), target]]);
    };
    await check(1, 1);
    await check(3);
    await check(4, 5);
    await check(5, 6);
    await check(6);
    await check(7);
    const problems = async () => (await l.diag(src)).items.filter(x => x.code === 'native.argument');
    assert.equal((await problems()).length, 1);
    await l.open(api);
    await l.change(api, 2, header.replace('#if FEATURE', '#if 0').replace('int value(int);', 'int value();'));
    await check(1, 3);
    await check(6, 7);
    assert.deepEqual(await problems(), []);
    await l.change(api, 3, header.replace('#if FEATURE', '#if UNKNOWN'));
    await check(1);
    await l.close(api);
    await check(1, 1);
    await check(6);
    await l.stop();
  });
}

for (const indexMode of ['onDemand', 'preload']) {
  test('C++ out-of-line definitions select the exact visible prototype in ' + indexMode, async t => {
    const api = 'io/sink.hpp', src = 'io/sink.cpp';
    const header = [
      '#pragma once',
      'namespace stream {',
      'struct Sink {',
      '  int write(double value);',
      '  int write(int value) const;',
      '};',
      'int write(int value);',
      '}',
      'struct Sink { int write(int value) const; };',
      '',
    ].join('\n');
    const source = [
      '#include "sink.hpp"',
      'namespace stream {',
      'int Sink::write(int n) const { return n; }',
      'int write(int n) { return n; }',
      '}',
      '',
    ].join('\n');
    const decoys = Object.fromEntries(Array.from({length: 35},
      (_, i) => [`other${i}/sink.hpp`, header]));
    const l = await fixture(t, {[api]: header, [src]: source, ...decoys}, {languages: ['cpp'], indexMode});
    await l.open(src);
    const check = async (line, target, path = api) => {
      const at = source.split('\n')[line].indexOf('write');
      const hits = await l.query('definition', src, line, at);
      const expected = target === undefined ? [] : [
        [l.uri(path), target, (path === api ? header : source).split('\n')[target].indexOf('write')],
      ];
      assert.deepEqual(hits.map(x => [x.uri, x.range.start.line, x.range.start.character]), expected);
    };
    await check(2, 4);
    await check(3, 6);
    await l.open(api);
    await l.change(api, 2, header.replace('write(int value) const', 'write(int value)'));
    await check(2);
    await check(3, 6);
    await l.change(api, 3, '');
    // Removing the header invalidates Sink::write, but the free function
    // still defines itself. clangd 19.1.7 agrees after a TU refresh.
    await check(2);
    await check(3, 3, src);
    await l.close(api);
    await check(2, 4);
    await check(3, 6);
    await l.stop();
  });
}
