const {test} = require('node:test');
const assert = require('node:assert/strict');
const {fixture, apply} = require('./edit-fixture');

const options = {languages:['javascript'], indexMode:'onDemand'};
const lib = [
  'export class Invoice {',
  '  /**',
  '   * @param {number} count',
  '   * @param {string} label',
  '   * @returns {string}',
  '   */',
  '  format(count, label) { return label + count; }',
  '}',
].join('\n');
const other = 'export class Box { format() { return "other"; } }';

test('JavaScript class members, signatures and edits use the current receiver', async t => {
  const source = [
    '// @ts-check',
    'import { Invoice } from "./invoice";',
    'import { Box } from "./box";',
    'const invoice = new Invoice();',
    'const box = new Box();',
    'const a = /* 🌐 */ invoice.format(Math.abs(-1), "$");',
    'const b = box.format();',
    'const c = invoice?.format(2, "$");',
  ].join('\n');
  const file = 'main.js';
  const l = await fixture(t, {'invoice.js':lib, 'box.js':other, [file]:source}, options);
  await l.open(file);
  const query = (op, line, token, extra) => l.query(op, file, line, source.split('\n')[line].indexOf(token), extra);
  const go = (line = 5) => query('definition', line, 'format');
  const expected = {line:6, character:2};
  for (const line of [5,7]) {
    const sites = await go(line);
    assert.equal(sites.length, 1);
    assert.equal(sites[0].uri, l.uri('invoice.js'));
    assert.deepEqual(sites[0].range.start, expected);
  }
  assert.equal((await go(6))[0].uri, l.uri('box.js'));
  assert.match((await query('hover', 5, 'format')).contents, /count: number.*label: string/);
  const help = await query('signatureHelp', 5, '"$"');
  assert.equal(help.signatures[0].activeParameter ?? help.activeParameter, 1);
  assert.match(help.signatures[0].label, /count: number.*label: string/);
  const refs = await query('references', 5, 'format', {context:{includeDeclaration:false}});
  assert.deepEqual(refs.map(r=>r.range.start.line).sort(), [5,7]);
  assert.ok(refs.every(r=>r.uri === l.uri(file)));
  const codes = async () => (await l.diag(file)).items.map(x=>String(x.code));
  assert.deepEqual(await codes(), []);
  await l.change(file, 2, source.replace('Math.abs(-1)', '"bad"'));
  assert.ok((await codes()).includes('TS2345'));
  await l.change(file, 3, source.replace('invoice.format', 'invoice.missing'));
  assert.deepEqual(await go(), []);
  await l.change(file, 4, source);
  assert.deepEqual(await codes(), []);
  await l.open('invoice.js');
  await l.change('invoice.js', 2, '');
  assert.deepEqual(await go(), []);
  assert.equal((await go(6))[0].uri, l.uri('box.js'));
  await l.change('invoice.js', 3, '\n'+lib);
  assert.deepEqual((await go())[0].range.start, {line:7, character:2});
  await l.close('invoice.js');
  assert.deepEqual((await go())[0].range.start, expected);
  await l.stop();
});

test('JSX edits preserve tags and reject unknown or ambiguous members', async t => {
  const file='view.jsx';
  const setup="import { Invoice } from './invoice'; import { Box } from './box';\n";
  const line='const panel=<section title="🌐">{new Invoice().format( 2, "$" )}</section>;';
  const src=setup+line;
  const l=await fixture(t, {'invoice.js':lib,'box.js':other,[file]:src},options);
  await l.open(file);
  const format=()=>l.send('textDocument/formatting',{...l.doc(file),options:{tabSize:2,insertSpaces:true}});
  const formatted=apply(src,await format());
  assert.match(formatted, /<section title="🌐">\{new Invoice\(\).format\(2, "\$"\)\}<\/section>/);
  await l.change(file,2,formatted);
  assert.deepEqual(await format(),[]);
  const direct = "const invoice = new Invoice(); invoice.for";
  await l.change(file,3,setup+direct);
  const items=await l.query('completion',file,1,direct.length);
  assert.ok(items.some(x=>x.label==='format'));
  let version=3;
  for(const expr of ['({})','(Math.random() > 0.5 ? new Invoice() : new Box())','undefined','unknown']) {
    const call=expr+'.format(2, "$");';
    await l.change(file,++version,setup+call);
    assert.deepEqual(await l.query('definition',file,1,call.indexOf('format')),[],expr);
  }
  await l.stop();
});

test('CommonJS static methods and constructor properties tolerate Closure type comments', async t => {
  const lib = [
    '/** @typedef {function(number): string} Render */',
    'class Price {',
    '  static label(n) { return String(n); }',
    '  calculate(n) { return n * 2; }',
    '}',
    'Price.Footer = class Footer {};',
    'module.exports = Price;',
  ].join('\n');
  const code = [
    "const Price = require('./price');",
    "const { label } = require('./price');",
    'const a = Price.label(4);',
    'const b = label(5);',
    'const c = new Price.Footer();',
    'const d = new Price().calculate(1);',
    'const e = Price.calculate(1);',
    'const f = new Price().label(1);',
  ].join('\n');
  const l=await fixture(t,{'price.js':lib,'caller.js':code},options);
  await l.open('caller.js');
  const query = (i, word) => l.query('definition','caller.js',i,code.split('\n')[i].indexOf(word));
  for (const [line,name,target,at] of [[2,'label',2,9],[3,'label',2,9],[4,'Footer',5,6],[5,'calculate',3,2]]) {
    const hit = await query(line,name);
    assert.equal(hit.length,1,name);
    assert.equal(hit[0].uri,l.uri('price.js'));
    assert.deepEqual(hit[0].range.start,{line:target,character:at});
  }
  assert.deepEqual(await query(6,'calculate'),[]);
  assert.deepEqual(await query(7,'label'),[]);
  await l.open('price.js');
  await l.change('price.js',2,lib+'\nconst broken = ;');
  assert.deepEqual(await query(2,'label'),[]);
  await l.stop();
});
