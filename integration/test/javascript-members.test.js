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

test('Closure JSDoc callback inference reports the invalid return and preserves valid code', async t => {
  const helper = [
    '// @ts-check',
    '/**',
    ' * @template T, K',
    ' * @typedef {function(T): K} Key',
    ' */',
    '/**',
    ' * @param {Key<number, string>} callback',
    ' * @returns {string}',
    ' */',
    'exports.render = callback => callback(3);',
    '/** @typedef {function(): number} Numeric */',
  ].join('\n');
  const caller = '// @ts-check\nconst api = require("./helper");\napi.render(n=>String(n));\napi.render(n=>n * 3);';
  const l=await fixture(t, {'helper.js':helper, 'main.js':caller}, options);
  await l.open('helper.js');
  await l.open('main.js');
  assert.deepEqual((await l.diag('helper.js')).items, []);
  const result=(await l.diag('main.js')).items;
  assert.equal(result.length, 1);
  assert.equal(result[0].code,'TS2322');
  assert.deepEqual(result[0].range.start,{line:3,character:14});
  await l.change('main.js',2,caller.replace('n * 3','String(n * 3)'));
  assert.deepEqual((await l.diag('main.js')).items,[]);
  await l.change('helper.js',2,helper+'\nconst broken = ;');
  assert.ok((await l.diag('helper.js')).items.some(d=>d.range.start.line===11));
  assert.equal(l.read('helper.js'), helper);
  await l.stop();
});

test('JSDoc imports a class assigned after a CommonJS default class', async t => {
  const data = 'class Store { open() {} }\nclass Item { valid() { return true; } }\nmodule.exports = Store;\nmodule.exports.Item = Item;';
  const main = [
    '// @ts-check',
    '/** @typedef {import("./data").Item} Item */',
    '/**',
    ' * @typedef {object} Hooks',
    ' * @property {function(Item): boolean} accept',
    ' */',
    '/** @type {Hooks} */',
    'const hooks = { accept: item => item.valid() };',
    'const Store = require("./data");',
    'new Store().open();',
  ].join('\n');
  const l=await fixture(t, {'data.js':data,'main.js':main,'other.js':data}, options);
  await l.open('main.js');
  const go=(line,name)=>l.query('definition','main.js',line,main.split('\n')[line].indexOf(name));
  const item=()=>go(7,'valid');
  assert.deepEqual((await l.diag('main.js')).items, []);
  assert.deepEqual((await item())[0].range.start,{line:1,character:13});
  assert.deepEqual((await go(9,'open'))[0].range.start,{line:0,character:14});
  await l.open('data.js');
  await l.change('data.js',2,'/** @typedef {object} Options */\n'+data);
  assert.deepEqual((await item())[0].range.start,{line:2,character:13});
  assert.deepEqual((await l.diag('main.js')).items, []);
  await l.change('data.js',3,data.replace('module.exports.Item', 'module.exports.Other'));
  assert.deepEqual(await item(),[]);
  assert.ok((await l.diag('main.js')).items.some(d=>d.code==='TS2694'));
  await l.close('data.js');
  assert.equal((await item())[0].uri,l.uri('data.js'));
  await l.stop();
});

test('JavaScript rejects stale exports, shadowed require calls and overwritten prototypes', async t => {
  const data = 'class Widget { size() {return 42;} } module.exports=Widget;';
  const call = "const C=require('./data'); const Alias=C; new Alias().size();";
  const l=await fixture(t, {'data.js':data,'main.js':call,'other.js':data}, options);
  await l.open('main.js');
  const go = src => l.query('definition','main.js',0,src.lastIndexOf('size'));
  assert.equal((await go(call))[0].uri,l.uri('data.js'));
  let v=1;
  for (const src of [
    'function invoke(require) {'+call+'}',
    'require=custom;'+call,
    "const C=require('./data'); C.prototype.size=undefined;new C().size();",
    "const C=require('./data'); const Alias=C; delete Alias.prototype.size; new Alias().size();",
    "let C=require('./data'); C=class {}; new C().size();",
    "function invoke(require){const C=require('./data'); const obj=new C(); obj.size();}",
  ]) {
    await l.change('main.js',++v,src);
    assert.deepEqual(await go(src), [], src);
  }
  await l.change('main.js',++v,call);
  await l.open('data.js');
  let version=1;
  await l.change('data.js', ++version, data+"Object.defineProperty(Widget.prototype,'label',{ get() {return 'abc'} });");
  assert.equal((await go(call))[0].uri,l.uri('data.js'));
  for (const suffix of [
    "Object.defineProperty(Widget.prototype,'size',{ get() {return 0} });",
    "Object.defineProperty(Widget.prototype,prop,{ get() {return 0} });",
    'Widget.prototype.size=undefined;',
    'delete Widget.prototype.size;',
    'if (flag) module.exports=class {};',
    'Object.assign(Widget.prototype,other);',
  ]) {
    await l.change('data.js',++version,data+suffix);
    assert.deepEqual(await go(call), [], suffix);
  }
  await l.close('data.js');
  assert.equal((await go(call))[0].uri,l.uri('data.js'));
  await l.stop();
});

test('JavaScript checks a constant exported alongside a default class', async t => {
  const data = [
    '/** @typedef {object} Options */',
    'const State=Object.freeze({ ready: 1 });',
    'class Store {}',
    'module.exports = Store;',
    'module.exports.State = State;',
  ].join('\n');
  const main = '// @ts-check\nconst { State } = require("./data");\nState.ready.toFixed(2);';
  const l=await fixture(t, {'data.js':data, 'main.js':main}, options);
  await l.open('main.js');
  assert.deepEqual((await l.diag('main.js')).items, []);
  await l.change('main.js', 2, main.replace('ready','missing'));
  assert.ok((await l.diag('main.js')).items.some(d=>d.code==='TS2339'));
  await l.change('main.js', 3, main);
  await l.open('data.js');
  await l.change('data.js', 2, data.replace('exports.State','exports.Other'));
  assert.ok((await l.diag('main.js')).items.some(d=>d.code==='TS2305'));
  await l.close('data.js');
  assert.deepEqual((await l.diag('main.js')).items, []);
  await l.stop();
});

test('JavaScript retains nearby quick info when a side import exceeds the file budget', async t => {
  const helper = '/** @param {number} count */\nconst render = count => String(count);\nmodule.exports=render;';
  const source = 'require("./busy");\nconst render = require("./helper");\nrender(3);';
  const files = {'helper.js':helper,'main.js':source,'busy.js':''};
  for (let i=0;i<260;i++) {
    files['busy.js'] += 'require("./other'+i+'");\n';
    files['other'+i+'.js'] = 'module.exports = {};';
  }
  const l=await fixture(t, files, options);
  await l.open('main.js');
  const hover=()=>l.query('hover', 'main.js', 2, 0);
  const sig=()=>l.query('signatureHelp', 'main.js', 2, 7);
  assert.match((await hover())?.contents ?? '', /count: number/);
  assert.match((await sig())?.signatures?.[0].label ?? '', /count: number/);
  await l.open('helper.js');
  await l.change('helper.js', 2, helper.replace('number','string'));
  assert.match((await hover())?.contents ?? '', /count: string/);
  assert.match((await sig())?.signatures?.[0].label ?? '', /count: string/);
  await l.change('helper.js', 3, '');
  assert.equal(await sig(), null);
  await l.close('helper.js');
  assert.match((await sig())?.signatures?.[0].label ?? '', /count: number/);
  // Both the direct imports and the full graph exceed the completion budget.
  const wide = Array.from({length:36},(_,i)=>'require("./other'+i+'");').join('');
  await l.change('main.js', 2, wide+source);
  assert.match((await hover())?.contents ?? '', /count: number/);
  assert.match((await sig())?.signatures?.[0].label ?? '', /count: number/);
  await l.stop();
});

test('JavaScript distinguishes unrelated writes from replacement of inherited methods', async t => {
  const base='class Base { attach(group) {return group;} } module.exports = Base;';
  const child='const Base=require("./base"); class Child extends Base {} module.exports=Child;';
  const init='const Child=require("./child"); const part=new Child();';
  const call='part.attach(42);';
  const l=await fixture(t, {'base.js':base,'child.js':child,'main.js':init+call}, options);
  await l.open('main.js');
  let version=1;
  for (const [edit,present] of [
    ['part.id=42;part.runtime=null;',true],
    ['part.attach=undefined;',false],
    ['part[prop]=null;',false],
    ['Object.defineProperty(part,"label",{value:3});',true],
    ['Object.defineProperty(part,"attach",{value:null});',false],
    ['Object.assign(part,other);',false],
    ['part.id=42;',true],
  ]) {
    const text=init+edit+call;
    await l.change('main.js',++version,text);
    const hits=await l.query('definition','main.js',0,text.lastIndexOf('attach'));
    assert.equal(hits.length, Number(present), edit);
    if (present) {
      assert.equal(hits[0].uri,l.uri('base.js'));
      assert.deepEqual(hits[0].range.start,{line:0,character:base.indexOf('attach')});
    }
  }
  await l.stop();
});
