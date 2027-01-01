const {test} = require('node:test');
const assert = require('node:assert/strict');
const {fixture} = require('./edit-fixture');

const main = 'bin/app.dart';
const api = 'lib/tool.dart';
const impl = 'lib/tools.dart';
const alias = 'lib/names.dart';
const app = [
  "import 'package:paint/api.dart' as api;",
  'void use(api.Brush brush, int level) {',
  '  /* 🎨 */ brush.paint(level);',
  '  final defaultBrush = api.Brush();',
  '  api.Brush.clear();',
  '}',
].join('\n');
const prototype = [
  'class Brush {',
  '  Brush();',
  '  int paint(int amount) => amount;',
  '  static void clear() {}',
  '}',
].join('\n');
const tools = [
  "import 'api.dart' as api;",
  "import 'names.dart';",
  'class Basic extends api.Brush {}',
  'class Fine extends Basic { int paint(int x) => x + 1; }',
  'class Soft implements Local { int paint(int x) => 2; }',
  'class Special extends Fine { int paint(int x) => 3; }',
  'class Plain { int paint(int x) => x; }',
].join('\n');
const names = "import 'api.dart' as p;\ntypedef Local = p.Brush;\n";
const project = {
  'pubspec.yaml': 'name: paint\n',
  [main]: app, [api]: prototype, [impl]: tools, [alias]: names,
  'lib/api.dart': "export 'tool.dart' show Brush;\n",
  'lib/other.dart': prototype,
  'lib/decoys.dart': "import 'other.dart' as api; class Unrelated extends api.Brush { int paint(int x) => x; }",
  'lib/hidden.dart': "import 'tool.dart' hide Brush; class Hidden implements Brush { int paint(int x) => x; }",
  ...Object.fromEntries(Array.from({length: 34}, (_, i) => ['noise/' + i + '.dart', 'int local' + i + ' = 0;'])),
};

for (const indexMode of ['onDemand', 'preload']) {
  test('Dart implementation follows the bound receiver and live subtype edits in ' + indexMode, async t => {
    const client = await fixture(t, project, {indexMode, languages: ['dart']});
    const point = (text, line, token) => text.split('\n')[line].indexOf(token);
    const site = (file, line, token, text = project[file]) => [client.uri(file), line, point(text, line, token)];
    const check = async (method, line, token, expected, text = app) => {
      const hits = await client.query(method, main, line, point(text, line, token));
      assert.deepEqual((hits || []).map(h => [h.uri, h.range.start.line, h.range.start.character]), expected,
        method + ' on ' + token);
    };
    const methods = (lines, text = tools) => lines.map(line => site(impl, line, 'paint', text));
    const checkPaint = (lines, text = tools) => check('implementation', 2, 'paint', methods(lines, text));
    const checkDeclaration = () => check('definition', 2, 'paint', [site(api, 2, 'paint')]);
    await client.open(main);
    // No earlier definition, references or target document open to warm the index.
    await checkPaint([3, 4, 5]);
    await checkDeclaration();
    await check('implementation', 3, 'Brush()', [
      site(impl, 2, 'Basic'), site(impl, 3, 'Fine'), site(impl, 4, 'Soft'), site(impl, 5, 'Special'),
    ]);
    await check('definition', 3, 'Brush()', [site(api, 1, 'Brush')]);
    await check('implementation', 4, 'clear', []);
    await check('implementation', 2, 'level', []);
    await client.open(alias);
    await client.change(alias, 2, names.replace('api.dart', 'other.dart'));
    await checkPaint([3, 5]);
    await checkDeclaration();
    await client.close(alias);
    await checkPaint([3, 4, 5]);
    await client.open(impl);
    const unrelated = tools.replace('extends Basic', 'extends Plain');
    await client.change(impl, 2, unrelated);
    await checkPaint([4], unrelated);
    await client.change(impl, 3, '\n' + tools);
    await checkPaint([4, 5, 6], '\n' + tools);
    await client.close(impl);
    await checkPaint([3, 4, 5]);
    const unknown = app.replace('api.Brush brush', 'Missing brush');
    await client.change(main, 2, unknown);
    await check('implementation', 2, 'paint', [], unknown);
    await client.change(main, 3, app);
    await client.open(api);
    await client.change(api, 2, prototype.replace('int paint(', 'int apply('));
    await checkPaint([]);
    await client.close(api);
    await checkPaint([3, 4, 5]);
    await checkDeclaration();
    await client.stop();
  });
}
