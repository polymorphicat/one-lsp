const {test} = require('node:test');
const assert = require('node:assert/strict');
const {fixture} = require('./edit-fixture');

const api = 'palette.dart';
const main = 'app.dart';
const library = [
  'class Chip {',
  '  Chip();',
  '  Chip.named();',
  '  Chip tint() => this;',
  '  Chip get selected => this;',
  '}',
  'class Ink {}',
  'Chip make() => Chip();',
  'typedef Shade = Chip;',
].join('\n');
const app = [
  "import 'palette.dart' as p;",
  'void render(p.Chip value, p.Shade other) {',
  '  final direct = p.Chip();',
  '  final named = p.Chip.named();',
  '  final member = value.tint();',
  '  final getter = value.selected;',
  '  final local = p.make();',
  '  final callback = value.tint;',
  '  print([direct, named, member, getter, local, callback, other]);',
  '}',
].join('\n');

for (const indexMode of ['onDemand', 'preload']) {
  test('Dart type definition separates callable names from values in ' + indexMode, async t => {
    const client = await fixture(t, {[api]: library, [main]: app}, {indexMode, languages: ['dart']});
    await client.open(main);
    const check = async (method, line, token, to, target, text = library) => {
      const column = app.split('\n')[line].indexOf(token);
      assert.ok(column >= 0);
      const hits = await client.query(method, main, line, column);
      const expected = to === null ? [] : [[client.uri(api), to, text.split('\n')[to].indexOf(target)]];
      assert.deepEqual((hits || []).map(h => [h.uri, h.range.start.line, h.range.start.character]),
        expected, method + ' ' + token);
    };
    const empty = (line, token) => check('typeDefinition', line, token, null);
    const chip = (line, token) => check('typeDefinition', line, token, 0, 'Chip');
    await empty(4, 'tint');
    await check('definition', 4, 'tint', 3, 'tint');
    await empty(3, 'named()');
    await check('definition', 3, 'named()', 2, 'named');
    await empty(6, 'make');
    await check('definition', 6, 'make', 7, 'make');
    await empty(1, 'Shade');
    await empty(7, 'tint');
    await empty(8, 'callback');
    await chip(2, 'Chip');
    await chip(3, 'Chip');
    await chip(5, 'selected');
    for (const token of ['direct', 'named', 'member', 'getter', 'local', 'other']) {
      await chip(8, token);
    }
    await client.open(api);
    const changed = library.replace('Chip tint() => this', 'Ink tint() => Ink()')
      .replace('get selected', 'selected()');
    await client.change(api, 2, changed);
    await empty(4, 'tint');
    await check('definition', 4, 'tint', 3, 'tint', changed);
    await check('typeDefinition', 8, 'member', 6, 'Ink', changed);
    await empty(5, 'selected');
    await empty(8, 'getter');
    await client.change(main, 2, app.replace('value.selected;', 'value.selected();'));
    await empty(5, 'selected');
    await chip(8, 'getter');
    await client.change(main, 3, app);
    await client.close(api);
    await chip(5, 'selected');
    await chip(8, 'getter');
    await chip(8, 'member');
    await client.stop();
  });
}
