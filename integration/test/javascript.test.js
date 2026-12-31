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
