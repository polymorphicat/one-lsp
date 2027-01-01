const {test} = require('node:test');
const assert = require('node:assert/strict');
const {fixture} = require('./edit-fixture');

const caller = 'main.cpp';
const api = 'palette.hpp';
const impl = 'palette.cc';
const declaration = [
  '#pragma once',
  'namespace palette {',
  'int tint(int shade);',
  'int tint(const char* text);',
  '}',
  '',
];
const body = [
  '#include "bridge.hpp"',
  'int palette::tint(int level) { return level; }',
  'int palette::tint(const char*) { return 42; }',
  '',
];
const source = [
  '#include "palette.hpp"',
  'namespace other { int tint(int x) { return x; } }',
  'int apply(int x, const char* s) {',
  '  int n = /* 😀 */ palette::tint(x);',
  '  return n + palette::tint(s);',
  '}',
  '',
];
const files = {
  [caller]: source.join('\n'),
  [api]: declaration.join('\n'),
  [impl]: body.join('\n'),
  'bridge.hpp': '#include "palette.hpp"\n',
  'other/alternate.hpp': declaration.join('\n'),
  'other/alternate.cpp': '#include "alternate.hpp"\nint palette::tint(int x) { return 1; }\n',
  'other/unrelated.cpp': 'int palette::tint(int x) { return 0; }\n',
  ...Object.fromEntries(Array.from({length: 36}, (_, i) => ['extra/' + i + '.cpp', 'int value' + i + ' = 0;\n'])),
};

for (const indexMode of ['onDemand','preload']) {
  for (const snapshot of [false, true]) {
    test('C++ call distinguishes an out-of-line body from its declaration in ' + indexMode +
      (snapshot ? ' snapshot' : ' workspace'), async t => {
      const client = await fixture(t, files, {indexMode, snapshot, languages: ['cpp']});
      await client.open(caller);
      const check = async (method, at, file, line, text = files[file]) => {
        const hits = await client.query(method, caller, at, source[at].indexOf('tint') + 1);
        assert.deepEqual((hits || []).map(h => [h.uri, h.range.start.line, h.range.start.character]),
          !file ? [] : [[client.uri(file), line, text.split('\n')[line].indexOf('tint')]], method + ' line ' + at);
      };
      // The first request must work with both destination files closed.
      if (snapshot) await check('declaration', 3, api, 2);
      await check('definition', 3, impl, 1);
      await check('declaration', 3, api, 2);
      await check('definition', 4, impl, 2);
      await check('declaration', 4, api, 3);
      await client.open(impl);
      await client.change(impl, 2, '\n' + files[impl]);
      await check('definition', 3, impl, 2, '\n' + files[impl]);
      await check('declaration', 3, api, 2);
      for (const [version, text] of [
        [3, body[0] + '\n' + body[2]],
        [4, files[impl].replace('int level', 'double level')],
        [5, files[impl].replace('int palette', 'double palette')],
        [6, body[0] + '\n#if OPTIONAL\n' + body[1] + '\n#endif\n'],
        [7, body[1] + '\n' + body[0]],
      ]) {
        await client.change(impl, version, text);
        await check('definition', 3, api, 2);
      }
      await client.close(impl);
      await check('definition', 3, impl, 1);
      await client.open('other/unrelated.cpp');
      await client.change('other/unrelated.cpp', 2, '#include "../palette.hpp"\n' + files['other/unrelated.cpp']);
      await check('definition', 3, api, 2);
      await client.close('other/unrelated.cpp');
      await check('definition', 3, impl, 1);
      await client.change(caller, 2, files[caller].replace('tint(x)', 'tint(s)'));
      await check('definition', 3, impl, 2);
      await check('declaration', 3, api, 3);
      await client.change(caller, 3, files[caller].replace('tint(x)', 'tint(missing)'));
      await check('definition', 3, null);
      await check('declaration', 3, null);
      await client.change(caller, 4, files[caller]);
      await client.open(api);
      await client.change(api, 2, files[api].replace(declaration[2], ''));
      await check('definition', 3, null);
      await check('declaration', 3, null);
      await check('definition', 4, impl, 2);
      await client.change(api, 3, files[api].replace(declaration[3], ''));
      await check('definition', 3, impl, 1);
      await check('definition', 4, null);
      await check('declaration', 4, null);
      await client.change(api, 4, '');
      await check('definition', 3, null);
      await check('declaration', 3, null);
      await client.close(api);
      await check('definition', 3, impl, 1);
      await client.stop();
    });
  }
}

for (const indexMode of ['onDemand', 'preload']) {
  for (const valid of [true, false]) {
    test('C++ cold declaration with ' + (valid ? 'a reopened' : 'an unknown') +
      ' namespace in ' + indexMode, async t => {
      const header = 'namespace text { namespace parse_detail { int width(int value); } }\n';
      const extras = [
        '#ifdef WITH_EXTRA',
        'namespace text {',
        'TEXT_NAMESPACE_BEGIN',
        'namespace parse_detail {',
        '',
        'int known(int x);',
        '}  // namespace parse_detail',
        'TEXT_NAMESPACE_END',
        '}  // namespace text',
        '#endif',
        '',
      ].join('\n');
      const program = [
        '#include "text.hpp"',
        '#include "extra.h"',
        'int use(int n) { return text::parse_detail::width(n); }',
        '',
      ].join('\n');
      const unknown = program.replace('parse_detail', 'other_detail');
      const client = await fixture(t, {
        'use.cc': valid ? program : unknown,
        'text.hpp': header,
        'extra.h': extras,
        'unrelated.hpp': header.replace('parse_detail', 'other_detail'),
      }, {indexMode, languages: ['cpp']});
      await client.open('use.cc');
      const check = async (text, found) => {
        for (const method of ['declaration', 'definition']) {
          const hits = await client.query(method, 'use.cc', 2, text.split('\n')[2].indexOf('width'));
          assert.deepEqual((hits || []).map(h => [h.uri, h.range.start.line, h.range.start.character]),
            found ? [[client.uri('text.hpp'), 0, header.indexOf('width')]] : [], method);
        }
      };
      // Ask for the declaration first, before opening either header.
      await check(valid ? program : unknown, valid);
      await client.change('use.cc', 2, valid ? unknown : program);
      await check(valid ? unknown : program, !valid);
      await client.change('use.cc', 3, valid ? program : unknown);
      await check(valid ? program : unknown, valid);
      await client.stop();
    });
  }
}

for (const indexMode of ['onDemand', 'preload']) {
  for (const [flag, selected] of [[1, 2], [0, 4], [null, null]]) {
    test('C++ function body with a partial caller in ' + indexMode + ' and FAST=' + flag, async t => {
      const header = 'namespace text { int measure(int count); }\n';
      const program = [
        '#include "measure.h"',
        'int unfinished = ;',
        'int use(int n) { return text::measure(n); }',
        '',
      ].join('\n');
      const implementation = [
        '#include "measure.h"',
        '#if FAST',
        'int text::measure(int v) { return v; }',
        '#else',
        'int text::measure(int v) { return v + 1; }',
        '#endif',
        '',
      ].join('\n');
      const command = {
        directory: '.', file: 'measure.cc',
        arguments: ['unavailable-driver', ...(flag == null ? [] : ['-DFAST=' + flag]), '-c', 'measure.cc'],
      };
      const client = await fixture(t, {
        'use.cpp': program,
        'measure.h': header,
        'measure.cc': implementation,
        'decoy.cpp': '#include "measure.h"\nnamespace other { int measure(int n) { return n; } }',
        'duplicate.h': header,
        'unrelated.cpp': implementation.replace('measure.h', 'duplicate.h'),
        'compile_commands.json': JSON.stringify([command]),
        ...Object.fromEntries(Array.from({length: 36}, (_, i) => ['extra/' + i + '.cpp', 'int value' + i + ';\n'])),
      }, {indexMode, languages: ['cpp']});
      const check = async (method, file, line, code, target) => {
        const hits = await client.query(method, file, line, code.split('\n')[line].indexOf('measure'));
        assert.deepEqual((hits || []).map(h => [h.uri, h.range.start.line, h.range.start.character]),
          target == null ? [] : [target], method + ' from ' + file);
      };
      const decl = [client.uri('measure.h'), 0, header.indexOf('measure')];
      const body = selected == null ? null :
        [client.uri('measure.cc'), selected, implementation.split('\n')[selected].indexOf('measure')];
      await client.open('use.cpp');
      const verify = async (code, prototype, target) => {
        await check('implementation', 'use.cpp', 2, code, target);
        await check('definition', 'use.cpp', 2, code, target || prototype);
        await check('declaration', 'use.cpp', 2, code, prototype);
      };
      await verify(program, decl, body);
      await check('implementation', 'measure.h', 0, header, body);
      let version = 1;
      for (const [call, expected] of [
        ['text::measure(3.5)', decl], ['text::measure(missing)', decl],
        ['text::measure("bad")', null], ['other::measure(n)', null],
      ]) {
        const code = program.replace('text::measure(n)', call);
        await client.change('use.cpp', ++version, code);
        await verify(code, expected, null);
      }
      await client.change('use.cpp', ++version, program);
      await verify(program, decl, body);
      await client.stop();
    });
  }
}

for (const indexMode of ['onDemand', 'preload']) {
  test('C++ static factory follows its unique body across edits in ' + indexMode, async t => {
    const header = [
      'namespace image { class Frame {',
      ' public:',
      '  static int create();',
      '  static int create(int level);',
      '}; }',
      '',
    ].join('\n');
    const implementation = [
      '#include "frame.hpp"',
      'namespace image {',
      'int Frame::create(int level) { return level; }',
      'int Frame::create() { return 1; }',
      '}',
      '',
    ].join('\n');
    const program = [
      '#include "frame.hpp"',
      'namespace image {',
      'struct Page { Page(); int scale; };',
      'Page::Page() : scale(Frame::create()) {}',
      '}',
      '',
    ].join('\n');
    const client = await fixture(t, {
      'use.cc': program,
      'frame.hpp': header,
      'frame.cc': implementation,
      'unrelated.cpp': implementation.replace('frame.hpp', 'shadow.hpp'),
      'shadow.hpp': header,
      'other.cc': '#include "frame.hpp"\nnamespace other { int Frame::create() { return 7; } }\n',
      ...Object.fromEntries(Array.from({length: 36}, (_, i) => ['extra/' + i + '.cpp', 'int v' + i + ';\n'])),
    }, {indexMode, languages: ['cpp']});
    const token = (file, code, line) => [client.uri(file), line, code.split('\n')[line].indexOf('create')];
    const decl = token('frame.hpp', header, 2);
    const body = token('frame.cc', implementation, 3);
    const check = async (method, target, fromHeader = false) => {
      const [file, line, column] = fromHeader ? ['frame.hpp', 2, decl[2]] :
        ['use.cc', 3, program.split('\n')[3].indexOf('create')];
      const hits = await client.query(method, file, line, column);
      assert.deepEqual((hits || []).map(h => [h.uri, h.range.start.line, h.range.start.character]),
        target ? [target] : [], method + ' from ' + file);
    };
    const verify = async (prototype, target) => {
      await check('definition', target || prototype);
      await check('declaration', prototype);
      await check('implementation', target);
    };
    await client.open('use.cc');
    await verify(decl, body);
    await check('implementation', body, true);
    await client.open('frame.cc');
    const zero = implementation.split('\n')[3];
    let version = 1;
    for (const edit of [
      '', implementation.replace(zero, ''), implementation.replace(zero, zero + '\n' + zero),
      implementation.replace(zero, '#if UNKNOWN\n' + zero + '\n#endif'),
      implementation.replace('namespace image', 'namespace other'),
    ]) {
      await client.change('frame.cc', ++version, edit);
      await verify(decl, null);
      await check('implementation', null, true);
    }
    await client.close('frame.cc');
    await verify(decl, body);
    await client.change('use.cc', 2, program.replace('create()', 'create(7)'));
    await verify(token('frame.hpp', header, 3), token('frame.cc', implementation, 2));
    await client.change('use.cc', 3, program.replace('Frame::', 'Other::'));
    await verify(null, null);
    await client.change('use.cc', 4, program);
    await verify(decl, body);
    await client.stop();
  });
}
