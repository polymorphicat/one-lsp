const {test} = require('node:test');
const assert = require('node:assert/strict');
const {fixture, apply} = require('./edit-fixture');

const embedded = {skip: process.env.ONE_LSP_TEST_RUST !== '1'};
const manifest = '[package]\nname="demo"\nversion="0.1.0"\nedition="2021"';
const defs = 'src/units.rs';
const src = 'src/lib.rs';
const types = [
  'pub trait Rate { fn price(&self) -> i32; fn existing(&self) -> i32 { 0 } }',
  'pub struct Unit(pub i32);',
  'impl Rate for Unit { fn price(&self) -> i32 { self.0 } }',
  'impl Unit { pub fn taken(&self) {} }',
  'pub trait Competing { fn occupied(&self) {} }',
  'impl Competing for Unit {}',
  'pub struct Other;',
  'impl Other { pub fn price(&self) -> i32 { 3 } }',
].join('\n');
const code = [
  'mod units; use units::{Unit, Other, Rate};',
  'macro_rules! make { ($n:expr) => { Unit($n) }; }',
  'pub fn total() -> i32 {',
  '    let _="😀"; let item = make!(5);',
  '    item.price() + Other.price()',
  '}',
].join('\n');
const point = (line, character=0) => ({line, character});
const setup = (t, extra={}) => fixture(t, {
  'Cargo.toml':manifest, [src]:code, [defs]:types, ...extra,
}, {languages:['rust'], indexMode:'onDemand'});

test('Rust inlay hints respect UTF-16, the requested range and unsaved types',embedded,async t=>{
  const l = await setup(t);
  assert(l.capabilities.inlayHintProvider);
  await l.open(src);
  const hints = (start,end)=>l.send('textDocument/inlayHint',{...l.doc(src),range:{start,end}});
  const here = point(3,code.split('\n')[3].indexOf(' = make'));
  const atItem = h=>h.kind===1 && h.position.line===here.line && h.position.character===here.character;
  const macro = l.point(l.uri(src),point(3,code.split('\n')[3].indexOf('make!')));
  assert.deepEqual(await l.send('rust-analyzer/expandMacro',macro),await l.send('oneLsp/expandMacro',macro));
  const all = await hints(point(0),point(6));
  assert.equal(all.find(atItem)?.label,': Unit');
  assert(!(await hints(point(0),point(3))).some(atItem));
  assert.deepEqual(await hints(point(4),point(2)),[]);
  await l.change(src,2,code.replace('make!(5)','Other'));
  assert.equal((await hints(point(3),point(4))).find(atItem)?.label,': Other');
  await l.stop();
});

test('Rust trait rename binds the declaration, implementation and macro-created receiver only',embedded,async t=>{
  const l = await setup(t);
  await l.open(src);
  const edited = code.replace('item.price()', '/*😀*/ item.price() + item.price()');
  await l.change(src,7,edited);
  for (const [file,line,body] of [[defs,0,types],[defs,2,types],[src,4,edited]]) {
    const character = body.split('\n')[line].indexOf('price');
    const prepared = await l.query('prepareRename',file,line,character);
    assert.deepEqual(prepared,{placeholder:'price',range:{start:point(line,character),end:point(line,character+5)}});
    const {documentChanges} = await l.query('rename',file,line,character,{newName:'amount'});
    assert.equal(documentChanges.length,2);
    const calls = documentChanges.find(doc=>doc.textDocument.uri===l.uri(src));
    const declarations = documentChanges.find(doc=>doc.textDocument.uri===l.uri(defs));
    assert.equal(calls.textDocument.version,7);
    assert.equal(declarations.textDocument.version,null);
    assert.equal(apply(edited,calls.edits),edited.replaceAll('item.price','item.amount'));
    assert.equal(apply(types,declarations.edits),types.replace('price','amount').replace('price','amount'));
  }
  assert.equal(l.read(src),code);
  assert.equal(l.read(defs),types);
  await l.stop();
});

test('Rust methods reject existing trait and inherent names, stale manifests and callers',embedded,async t=>{
  const l = await setup(t);
  const rename = newName => l.query('rename',defs,0,types.indexOf('price'),{newName});
  for (const name of ['existing','taken','occupied']) await assert.rejects(rename(name),/conflict/);
  l.write('Cargo.toml',manifest+'\n[features]\ndefault=[]');
  await assert.rejects(rename('amount'),/Cargo inputs changed/);
  l.write('Cargo.toml',manifest);
  l.write(src,code.replace('item.price()', 'item.price()+item.price()'));
  await assert.rejects(rename('amount'),/changed since indexing/);
  await l.stop();
});

test('Rust refuses a partial rename when an unloaded target may contain a caller',embedded,async t=>{
  const l = await setup(t,{'tests/external.rs':'use demo::*; fn run(x:Unit) { x.price(); }'});
  await assert.rejects(l.query('rename',defs,0,types.indexOf('price'),{newName:'amount'}));
  await l.stop();
});

test('Rust rejects changes between semantic and lexical loading of closed files',embedded,async t=>{
  const l = await setup(t);
  const at = types.indexOf('price');
  assert.equal((await l.query('prepareRename',defs,0,at)).placeholder,'price');
  l.write(src,code.replace('item.price()', 'item.price()+item.price()'));
  await assert.rejects(l.query('rename',defs,0,at,{newName:'amount'}),/changed since indexing/);
  await l.stop();
});

test('Renaming a module-level Rust function does not warm the semantic database',embedded,async t=>{
  const body = 'mod units; fn run() { units::invoke(); }';
  const l = await setup(t,{[src]:body,[defs]:'pub fn invoke() {}'});
  for (const [file,character] of [[src,body.indexOf('invoke')],[defs,7]]) {
    assert.equal((await l.query('prepareRename',file,0,character)).placeholder,'invoke');
    const {documentChanges} = await l.query('rename',file,0,character,{newName:'another'});
    assert.equal(documentChanges.length,2);
  }
  assert.equal((await l.send('oneLsp/status',{})).rustAnalysis,undefined);
  await l.stop();
});
