const {test} = require('node:test');
const assert = require('node:assert/strict');
const {fixture} = require('./edit-fixture');

const flag = '#define HAS_ROW 1\n';
const model = 'struct Row { int run(); };\n';
const caller = [
  '#include "feature.hpp"',
  '#ifdef HAS_ROW',
  '#include "model.hpp"',
  'int use(Row r){return /* 😀 */ r.run();}',
  '#else',
  'int fallback(Row r){return r.run();}',
  '#endif',
  '',
];

for (const indexMode of ['onDemand', 'preload']) {
  for (const snapshot of [false, true]) {
    test('C++ feature toggled by an unsaved first header in ' + indexMode +
      (snapshot ? ' snapshot' : ' session'), async t => {
      const client = await fixture(t, {
        'caller.cpp': caller.join('\n'),
        'feature.hpp': flag,
        'model.hpp': model,
        'other/feature.hpp': flag,
        'other/model.hpp': model,
      }, {languages: ['cpp'], indexMode, snapshot});
      const check = async (line, expected = false) => {
        const hits = await client.query('definition', 'caller.cpp', line, caller[line].indexOf('run'));
        assert.deepEqual(hits.map(x => [x.uri, x.range.start.line, x.range.start.character]),
          expected ? [[client.uri('model.hpp'), 0, model.indexOf('run')]] : []);
      };
      await client.open('caller.cpp');
      await check(3, true);
      await check(5);
      await client.open('feature.hpp');
      await client.change('feature.hpp', 2, flag + '#undef HAS_ROW\n');
      await check(3);
      await client.change('feature.hpp', 3, '#ifdef MAYBE\n' + flag + '#endif\n');
      await check(3);
      await client.change('feature.hpp', 4, '#ifndef API_H\n#define API_H\n' + flag + '#endif  // API_H\n');
      await check(3, true);
      await client.open('model.hpp');
      await client.change('model.hpp', 2, model.replace('run', 'step'));
      await check(3);
      await client.close('model.hpp');
      await check(3, true);
      await client.change('feature.hpp', 5, '');
      await check(3);
      await client.close('feature.hpp');
      await check(3, true);
      await check(5);
      await client.stop();
    });
  }
}
