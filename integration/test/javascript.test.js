const {test} = require('node:test');
const assert = require('node:assert/strict');
const {fixture, apply} = require('./edit-fixture');

const options = {languages:['javascript'], indexMode:'onDemand'};
const helper = `/**
 * @param {number} count
 * @param {string} label
 * @returns {string}
 */
exports.describe = (count, label) => label + count;`;
const binding = "const { describe: show } = require('./helper');";

test('JavaScript CommonJS JSDoc and local alias use only the live documents', async t => {
  const l = await fixture(t, {'helper.js':helper, 'use.js':'// disk version'}, options);
  await l.open('use.js');
  const call = 'const s = /*🌳*/ show(Math.abs(-3), "x");';
  const source = [
    binding,
    'const unrelated = {show: false}; unrelated.show;',
    'function run(show) { return show(); }',
    call,
  ].join('\n');
  await l.change('use.js', 3, source);
  const at = call.indexOf('show');
  const query = (op, extra) => l.query(op, 'use.js', 3, at + 1, extra);
  const [target] = await query('definition');
  assert.equal(target.uri, l.uri('helper.js'));
  assert.equal(target.range.start.line, 5);
  const hover = await query('hover');
  assert.match(hover.contents, /show.*count: number, label: string.*string/);
  assert.deepEqual(hover.range.start, {line:3, character:at});
  const signature = () => l.query('signatureHelp','use.js',3,call.indexOf('"x"'));
  const help = await signature();
  assert.equal(help.signatures[0].label, 'show(count: number, label: string): string');
  assert.equal(help.signatures[0].activeParameter ?? help.activeParameter, 1);
  await l.open('helper.js');
  await l.change('helper.js', 2, helper.replace('{number}', '{boolean}'));
  assert.match((await signature()).signatures[0].label, /count: boolean/);
  await l.close('helper.js');
  assert.match((await query('hover')).contents, /count: number/);
  const prepared = await query('prepareRename');
  assert.equal(prepared.placeholder, 'show');
  assert.deepEqual(prepared.range.start, {line:3, character:at});
  const {documentChanges} = await query('rename', {newName:'render'});
  assert.equal(documentChanges.length, 1);
  const [edit] = documentChanges;
  assert.deepEqual(edit.textDocument, {uri:l.uri('use.js'), version:3});
  assert.equal(edit.edits.length, 2);
  assert.equal(apply(source, edit.edits), source.replace('describe: show','describe: render').replace('show(Math', 'render(Math'));
  assert.equal(l.read('helper.js'), helper);
  l.write('helper.js', '// changed outside the session\n' + helper);
  await assert.rejects(query('rename', {newName:'render'}), {code:-32803});
  await l.stop();
});

test('JavaScript alias rename rejects capture, public shorthand and syntax recovery', async t => {
  const l = await fixture(t, {'helper.js':helper, 'use.js':binding}, options);
  await l.open('use.js');
  let version = 1;
  for (const body of [
    'const render = 0; show(1, "x");',
    'function nested(render) { return show(1, "x"); }',
    'render(1); show(1);',
    'const obj = {show};',
    'module.exports = {show};',
    'export {show};',
    'const broken = show(',
  ]) {
    await l.change('use.js', ++version, binding + '\n' + body);
    await assert.rejects(l.query('rename', 'use.js', 0, binding.indexOf('show'), {newName:'render'}), {code:-32803}, body);
  }
  await l.stop();
});

test('JavaScript local import edits preserve public names', async t => {
  const file = 'use.js';
  const source = "import {square as area} from './math';\nconst o = {compute: true}; area(3);";
  const l = await fixture(t, {'math.js':'export const square = x => x*x;', [file]:source}, options);
  await l.open(file);
  const {documentChanges} = await l.query('rename', file, 0, source.indexOf('area'), {newName:'compute'});
  assert.equal(documentChanges.length, 1);
  assert.equal(apply(source, documentChanges[0].edits), source.replaceAll('area', 'compute'));
  const exported = "export const {square: area} = require('./math'); area(3);";
  await l.change(file, 2, exported);
  await assert.rejects(l.query('rename', file, 0, exported.indexOf('area'), {newName:'compute'}), {code:-32803});
  await l.stop();
});

test('JavaScript and JSX distinguish CommonJS properties from local scopes and erased exports', async t => {
  const lib = 'exports.scale = n => 2 * n;\nconst scale = () => 0;\nscale();';
  const caller = "const api = require('./lib');\nconst result = api.scale(7);";
  const l = await fixture(t, {
    'lib.js':lib, 'use.jsx':caller, 'other.js':'exports.scale = () => 3;',
    'view.js':'export function link(){} export function Link(){}',
  }, options);
  await l.open('use.jsx');
  const where = (file, line, text, name) => l.query('definition', file, line, text.indexOf(name));
  const lookup = () => where('use.jsx', 1, caller.split('\n')[1], 'scale');
  const check = async (query, name, line, character) => {
    const sites = await query;
    assert.equal(sites.length, 1);
    assert.equal(sites[0].uri, l.uri(name));
    assert.deepEqual(sites[0].range.start, {line, character});
  };
  await check(lookup(), 'lib.js', 0, 8);
  await check(where('lib.js', 2, 'scale()', 'scale'), 'lib.js', 1, 6);
  await l.open('lib.js');
  let v = 1;
  for (const source of ['', 'exports.scale=n=>n; module.exports={};',
    'module.exports={}; exports.scale=n=>n;', 'const exports={}; exports.scale=n=>n;']) {
    await l.change('lib.js', ++v, source);
    assert.deepEqual(await lookup(), [], source);
  }
  await l.change('lib.js', ++v, 'module.exports = {scale(n) { return 2*n; }}');
  await check(lookup(), 'lib.js', 0, 18);
  await l.close('lib.js');
  await check(lookup(), 'lib.js', 0, 8);
  const shadow = "function f(require) { const api = require('./lib'); return api.scale(1); }";
  await l.change('use.jsx', 2, shadow);
  assert.deepEqual(await where('use.jsx', 0, shadow, 'scale'), []);
  const tags = "import {link,Link} from './view';\nconst el = <Link><link href={link()}/></Link>;";
  await l.change('use.jsx', 3, tags);
  const line = tags.split('\n')[1];
  assert.deepEqual(await where('use.jsx', 1, line, 'link href'), []);
  await check(where('use.jsx', 1, line, 'Link'), 'view.js', 0, 41);
  await check(where('use.jsx', 1, line, 'link()'), 'view.js', 0, 16);
  await l.stop();
});
