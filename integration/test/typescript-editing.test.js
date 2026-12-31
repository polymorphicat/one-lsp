const {test} = require('node:test');
const assert = require('node:assert/strict');
const {fixture, apply} = require('./edit-fixture');

const options = {languages:['typescript'], indexMode:'onDemand'};
const lib = `export function convert(x: string, fmt: 'hex'): number;
export function convert(x: number, fmt: 'string'): string;
export function convert(x: string | number, fmt: 'hex' | 'string') {
  return fmt === 'hex' ? parseInt(String(x), 16) : String(x);
}
export type Item = {id: number, label: string};`;
const view = `import { convert as render, type Item as Row } from './lib';
const text = /*🙂*/ render(18, 'string');
const result = render('ff', 'hex');
const row: Row = { id: result, label: text };`;
const app = {'lib.ts':lib, 'view.tsx':view};

test('TypeScript signatures and hover resolve overloaded imports from live buffers', async t => {
  const l = await fixture(t, app, options);
  await l.open('view.tsx');
  const lines = view.split('\n');
  const at = (op, line, needle) => l.query(op, 'view.tsx', line, lines[line].indexOf(needle));
  const numeric = () => at('signatureHelp', 1, "'string'");
  const check = (reply, index, expected) => {
    assert.equal(reply.signatures.length, 2);
    assert.equal(reply.activeSignature, index);
    const active = reply.signatures[index];
    assert.equal(active.activeParameter ?? reply.activeParameter, 1);
    assert.match(active.label, expected);
  };
  check(await numeric(), 1, /render\(x: number, fmt: ['"]string['"]\): string/);
  check(await at('signatureHelp', 2, "'hex'"), 0, /render\(x: string, fmt: ['"]hex['"]\): number/);
  const hover = await at('hover', 1, 'render');
  assert.match(hover.contents, /\(x: number, fmt: .*string.*\): string/);
  assert.deepEqual(hover.range.start, {line:1, character:lines[1].indexOf('render')});
  assert.match((await at('hover', 3, 'text')).contents, /text: string/);
  await l.open('lib.ts');
  await l.change('lib.ts', 2, lib.replace("fmt: 'string'): string", "fmt: 'string'): number"));
  check(await numeric(), 1, /\): number/);
  assert.match((await at('hover', 3, 'text')).contents, /text: number/);
  assert.deepEqual((await l.diag('view.tsx')).items.map(d => d.code), ['TS2322']);
  await l.close('lib.ts');
  assert.deepEqual((await l.diag('view.tsx')).items, []);
  check(await numeric(), 1, /\): string/);
  const invalid = view.replace("render(18", "render('ff'");
  await l.change('view.tsx', 2, invalid);
  assert.deepEqual((await l.diag('view.tsx')).items.map(d => d.code), ['TS2769']);
  await l.change('view.tsx', 3, view);
  assert.deepEqual((await l.diag('view.tsx')).items, []);
  await l.stop();
});

test('TypeScript value and type aliases rename locally and reject capture in either namespace', async t => {
  const file = 'view.tsx';
  const l = await fixture(t, app, options);
  await l.open(file);
  const rename = (line, original, newName) =>
    l.query('rename', file, line, view.split('\n')[line].indexOf(original), {newName});
  const prepared = await l.query('prepareRename', file, 1, view.split('\n')[1].indexOf('render'));
  assert.equal(prepared?.placeholder, 'render');
  for (const [line, original, replacement] of [[1,'render','show'], [3,'Row','Entry']]) {
    const {documentChanges} = await rename(line, original, replacement);
    assert.equal(documentChanges.length, 1);
    assert.deepEqual(documentChanges[0].textDocument, {uri:l.uri(file), version:1});
    assert.equal(apply(view, documentChanges[0].edits), view.replaceAll(original, replacement));
  }
  await assert.rejects(rename(1, 'render', 'text'), {code:-32803});
  let version = 1;
  for (const tail of [
    'interface Entry {}',
    'type Wrap<Entry> = [Row, Entry];',
    'type Unbound = Entry;',
    'export {type Row};',
  ]) {
    await l.change(file, ++version, view + '\n' + tail);
    await assert.rejects(rename(3, 'Row', 'Entry'), {code:-32803}, tail);
  }
  await l.stop();
});

test('TSX checks, completions and hover follow configured ambient declarations across edits', async t => {
  const file = 'src/view.tsx';
  const declarations = 'src/types/ui.d.ts';
  const ambient = `declare namespace JSX {
  interface IntrinsicElements { panel: { value: number } }
}
declare const client: { length: number; greet: string };`;
  const source = "export const Widget = () => /*🙂*/ <panel value={client.length}/>;";
  const config = JSON.stringify({
    compilerOptions:{strict:true, jsx:'preserve', target:'ES2022'},
    include:['src'], exclude:['src/ignored'],
  });
  const l = await fixture(t, {
    'tsconfig.json':config, [file]:source, [declarations]:ambient,
    'src/ignored/unused.d.ts':'declare namespace JSX {interface IntrinsicElements { broken: {} }}',
    'other/extra.d.ts':'declare const hidden: number;',
  }, options);
  await l.open(file);
  const at = source.indexOf('client.') + 'client.'.length;
  const check = async (expected, absent) => {
    const items = await l.query('completion', file, 0, at);
    assert(items.some(i => i.label === expected));
    assert(!items.some(i => i.label === absent));
  };
  assert.deepEqual((await l.diag(file)).items, []);
  await check('greet', 'label');
  assert.match((await l.query('hover', file, 0, at + 1)).contents, /length: number/);
  await l.open(declarations);
  await l.change(declarations, 2, ambient.replace('length: number; greet', 'length: string; label'));
  const changed = await l.diag(file);
  assert.deepEqual(changed.items.map(d => d.code), ['TS2322']);
  assert.deepEqual(changed.items[0].range.start, {line:0, character:source.indexOf('value')});
  await check('label', 'greet');
  await l.close(declarations);
  assert.deepEqual((await l.diag(file, changed.resultId)).items, []);
  await check('greet', 'label');
  await l.change(file, 2, source.replace('panel', 'broken') + '\nvoid hidden;');
  assert.deepEqual((await l.diag(file)).items.map(d => d.code), ['TS2339', 'TS2304']);
  await l.stop();
});
