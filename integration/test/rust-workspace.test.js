const {test} = require('node:test');
const assert = require('node:assert/strict');
const {fixture, apply} = require('./edit-fixture');

const embedded = {skip: process.env.ONE_LSP_TEST_RUST !== '1'};
const options = {languages: ['rust'], indexMode: 'onDemand'};
const manifest = name => '[package]\nname="' + name + '"\nversion="1.0.0"\nedition="2021"\n';
const api = 'model/src/lib.rs';
const caller = 'view/src/lib.rs';
const checked = 'view/tests/call.rs';
const code = [
  'pub struct Meter;',
  '#[cfg(feature="numeric")]',
  'impl Meter { pub fn count(&self, n: i32) -> i32 { n } }',
  '#[cfg(not(feature="numeric"))]',
  'impl Meter { pub fn count(&self, n: bool) -> i32 { n as i32 } }',
  'pub struct Other;',
  'impl Other { pub fn count(&self, n: i32) -> i32 { n } }',
].join('\n');
const use = [
  'use model::{Meter, Other};',
  'pub fn read() -> i32 { Meter.count(4) }',
  'pub fn other() -> i32 { Other.count(4) }',
  '#[cfg(test)] fn local() { let _: bool = 7; }',
].join('\n');
const column = use.split('\n')[1].indexOf('count');
const project = {
  'Cargo.toml': '[workspace]\nmembers=["model", "view"]\nresolver="2"',
  'model/Cargo.toml': manifest('model') + '[features]\nnumeric=[]',
  'view/Cargo.toml': manifest('view') + '[dependencies]\nmodel={path="../model"}',
  [api]: code, [caller]: use,
  [checked]: 'use model::Meter;\n#[test] fn check() { Meter.count(7); }',
};
const errorLines = async l => (await l.diag(caller)).items.filter(d => d.code === 'E0308').map(d => d.range.start.line);
const sites = async l => {
  const refs = await l.query('references', caller, 1, column, {context:{includeDeclaration:false}});
  return refs.map(r => [r.uri, r.range.start.line]).sort();
};

async function aliasProject(t, files, snapshot) {
  const l = await fixture(t, files, {...options, snapshot});
  const at = (file, line, word, occurrence = 0) => {
    const text = files[file].split('\n')[line];
    const character = Array.from(text.matchAll(new RegExp(word, 'g')))[occurrence].index;
    return {uri:l.uri(file), range:{start:{line, character}, end:{line, character:character + word.length}}};
  };
  const check = async (method, cursor, expected, includeDeclaration = false) => {
    const params = l.point(cursor.uri, cursor.range.start);
    if (method === 'references') params.context = {includeDeclaration};
    const actual = await l.send('textDocument/' + method, params);
    assert.equal(actual.length, expected.length, JSON.stringify(actual));
    assert.deepEqual(new Set(actual), new Set(expected));
  };
  return {l, at, check};
}

for (const snapshot of [false, true]) {
  const mode = snapshot ? 'snapshot' : 'workspace';
  test('Rust ' + mode + ' follows chained function aliases without collecting shadowed calls', embedded, async t => {
    const main = 'src/lib.rs', tools = 'src/tools.rs', api = 'src/api.rs';
    const files = {
      'Cargo.toml': manifest('aliases'),
      [tools]: 'pub fn ping() {}',
      [api]: 'pub use crate::tools::{ping as relay};',
      [main]: [
        'mod tools; mod api;',
        'use crate::api::relay as run;',
        'pub fn start() { run(); }',
        'fn unrelated() { fn run() {} run(); }',
        'mod other { pub fn ping() {} }',
        'mod client { use crate::other::ping as run; pub fn call() { run(); } }',
      ].join('\n'),
    };
    const {l, at, check} = await aliasProject(t, files, snapshot);
    const decl = at(tools, 0, 'ping');
    const expected = [
      at(api, 0, 'ping'), at(api, 0, 'relay'),
      at(main, 1, 'relay'), at(main, 1, 'run'), at(main, 2, 'run'),
    ];
    if (!snapshot) await l.open(main);
    await check('references', decl, expected);
    if (!snapshot) assert(await l.query('hover', tools, 0, decl.range.start.character));
    const call = expected[4];
    await check('definition', call, [decl]);
    await check('references', decl, [decl, ...expected], true);
    await check('references', call, expected);
    if (!snapshot) {
      await l.change(main, 2, files[main].replace('start() { run(); }', 'start() {}'));
      await check('references', decl, expected.slice(0, 4));
      await l.change(main, 3, files[main]);
      await check('references', decl, expected);
    }
    await l.stop();
  });

  test('Rust ' + mode + ' keeps the type and value of a re-exported alias separate', embedded, async t => {
    const api = 'src/api.rs', model = 'src/model.rs', main = 'src/main.rs';
    const files = {
      'Cargo.toml': manifest('namespaces'),
      [model]: [
        'pub struct Item { pub value: u32 }',
        '#[allow(non_snake_case)]',
        'pub fn Item() -> Item { Item { value: 2 } }',
      ].join('\n'),
      [api]: 'pub use crate::model::{Item as Export};',
      [main]: [
        'mod model; mod api;',
        'use crate::api::Export as Handle;',
        'fn main() { let obj: Handle = Handle(); let _ = obj.value; }',
      ].join('\n'),
    };
    const {l, at, check} = await aliasProject(t, files, snapshot);
    const both = [
      at(api, 0, 'Item'), at(api, 0, 'Export'),
      at(main, 1, 'Export'), at(main, 1, 'Handle'),
    ];
    const type = at(model, 0, 'Item'), value = at(model, 2, 'Item');
    const annotation = at(main, 2, 'Handle'), call = at(main, 2, 'Handle', 1);
    await check('references', value, [...both, call]);
    await check('references', type, [...both, at(model, 2, 'Item', 1), at(model, 2, 'Item', 2), annotation]);
    for (const middle of both) await check('definition', middle, [type, value]);
    await check('definition', call, [value]);
    await check('definition', annotation, [type]);
    await l.stop();
  });
}

test('Rust method references work before any diagnostic or hover, and distinguish receiver types', embedded, async t => {
  const l = await fixture(t, project, options);
  await l.open(caller);
  assert.deepEqual(await sites(l), [[l.uri(caller), 1]]);
  await l.stop();
});

test('Rust workspace features, target visibility and test cfg stay independent', embedded, async t => {
  const l = await fixture(t, project, {...options, cargo:{allFeatures:true, allTargets:true}, cfg:{setTest:true}});
  await l.open(caller);
  assert.deepEqual(await errorLines(l), [3]);
  assert.deepEqual(await sites(l), [[l.uri(caller), 1], [l.uri(checked), 1]].sort());
  const def = await l.query('definition', caller, 1, column);
  assert.equal(def[0].uri, l.uri(api));
  assert.equal(def[0].range.start.line, 2);
  const help = await l.query('signatureHelp', caller, 1, column + 6);
  assert.match(help.signatures[0].label, /n: i32/);
  const hover = await l.query('hover', caller, 1, column);
  assert.match(hover.contents.value, /n: i32/);
  await l.change(caller, 2, use.replace('bool = 7', 'bool = false'));
  assert.deepEqual(await errorLines(l), []);
  await l.change(caller, 3, use.replace('Meter.count(4)', 'Meter.count(false)'));
  assert.deepEqual((await errorLines(l)).sort(), [1, 3]);
  await l.open(api);
  await l.change(api, 2, code.replace('n: i32) -> i32 { n }','n: bool) -> i32 { n as i32 }'));
  assert.deepEqual(await errorLines(l), [3]);
  await l.close(api);
  assert((await l.send('oneLsp/status', {})).rustAnalysis, 'closing one overlay must preserve the caller graph');
  assert.deepEqual((await errorLines(l)).sort(), [1, 3]);
  await l.change(caller, 4, use.replace('Meter.count', 'Meter.cou'));
  const completion = await l.query('completion', caller, 1, column + 3);
  const item = (completion.items || completion).find(row => row.filterText === 'count');
  assert(item, 'typed completion should find the active method');
  assert.equal(apply(use.replace('Meter.count', 'Meter.cou'), [item.textEdit]), use);
  assert.equal(l.read(caller), use);
  await l.close(caller);
  assert.equal((await l.send('oneLsp/status', {})).rustAnalysis, undefined);
  await l.stop();
});

test('Rust first references query from a method declaration finds only bound receivers', embedded, async t => {
  const src = 'src/lib.rs';
  const text = [
    'pub struct Meter;',
    'impl Meter { pub fn count(&self) -> u8 { 1 } }',
    'pub struct Other;',
    'impl Other { pub fn count(&self) -> u8 { 2 } }',
    'pub fn read() { Meter.count(); Other.count(); }',
  ].join('\n');
  const l = await fixture(t, {'Cargo.toml': manifest('demo'), [src]:text}, options);
  await l.open(src);
  const refs = await l.query('references', src, 1, text.split('\n')[1].indexOf('count'), {context:{includeDeclaration:false}});
  assert.deepEqual(refs.map(r => r.range.start), [{line:4, character:text.split('\n')[4].indexOf('count')}]);
  await l.stop();
});

test('Rust formatting leaves macro token streams and damaged buffers alone', async t => {
  const src = 'src/lib.rs';
  const text =
    'pub fn run<T:Copy+Send>(value:T)->T{ trace!(  value +1  ); helper( value ) }\n';
  const l = await fixture(t, {'Cargo.toml': manifest('demo'), [src]:text}, options);
  await l.open(src);
  const format = () => l.send('textDocument/formatting', {...l.doc(src),options:{tabSize:4,insertSpaces:true}});
  const actual = apply(text, await format());
  assert.equal(actual, 'pub fn run<T: Copy + Send>(value: T) -> T { trace!(  value +1  ); helper(value) }\n');
  await l.change(src, 2, actual);
  assert.deepEqual(await format(), []);
  await l.change(src, 3, text.replace('helper( value )', 'helper( value '));
  assert.deepEqual(await format(), []);
  assert.equal(l.read(src), text);
  await l.stop();
});

for (const [name, cfgs, line] of [
  ['default', undefined, 1], ['enabled', ['alternate'], 0], ['disabled', ['!alternate'], 1],
]) test('Rust cold cross-file definition follows ' + name + ' cfg and rejects inactive targets', embedded, async t => {
  const src = 'src/lib.rs';
  const selected = 'src/model.rs';
  const call = 'pub fn run() { model::select(); model::gated(); model::Unit.missing(); }';
  const files = {
    'Cargo.toml': manifest('switch'),
    [src]: 'mod model;\n' + call,
    [selected]: [
      '#[cfg(alternate)] pub fn select() {}',
      '#[cfg(not(alternate))] pub fn select() {}',
      '#[cfg(alternate)] pub fn gated() {}',
      'pub struct Unit;',
      'pub struct Wrong;',
      'impl Wrong { pub fn missing(&self) {} }',
    ].join('\n'),
  };
  const l = await fixture(t, files, {...options, cargo:{cfgs}});
  await l.open(src);
  const query = async token => (await l.query('definition', src, 1, call.indexOf(token)))
    .map(r => [r.uri, r.range.start.line]);
  assert.deepEqual(await query('select'), [[l.uri(selected), line]]);
  assert.deepEqual(await query('gated'), line === 0 ? [[l.uri(selected), 2]] : []);
  assert.deepEqual(await query('missing'), []);
  await l.stop();
});

test('Rust checks the parent module gate before following a path to an existing file', embedded, async t => {
  const root = 'src/lib.rs', from = 'src/from.rs', to = 'src/to.rs';
  const call = 'pub fn run() { crate::to::gated(); }';
  const l = await fixture(t, {
    'Cargo.toml': manifest('gated'),
    [root]: '#[cfg(hidden)] mod to;\nmod from;',
    [from]: call, [to]: 'pub fn gated() {}',
  }, options);
  const query = async () => (await l.query('definition', from, 0, call.indexOf('gated'))).map(r => r.uri);
  await l.open(from);
  assert.deepEqual(await query(), []);
  await l.open(root);
  await l.change(root, 2, 'mod to;\nmod from;');
  assert.deepEqual(await query(), [l.uri(to)]);
  await l.close(root);
  assert.deepEqual(await query(), []);
  await l.stop();
});

test('Rust trait dispatch separates inferred destinations from unknown ones', embedded, async t => {
  const src = 'src/lib.rs';
  const lines = [
    'pub trait Cast<D> { fn cast(self) -> D; }',
    'impl<S, D: Produce<S>> Cast<D> for S { fn cast(self) -> D { D::make(self) } }',
    'pub fn known(n:u8) -> u32 { n.cast() }',
    'pub fn missing(n:u8) { absent(|_| n.cast()); }',
    'pub fn unknown(n:u8) { let _ = n.cast(); }',
    'pub fn generic<D: Produce<u8>>(n:u8) -> D { n.cast() }',
    'pub trait Produce<S> { fn make(s: S) -> Self; }',
    'impl Produce<u8> for u32 { fn make(s: u8) -> Self { s as u32 } }',
    'impl Produce<u8> for i32 { fn make(s: u8) -> Self { s as i32 } }',
    'pub trait Maker { fn create<X>(self) -> X; }',
    'impl<S> Maker for S { fn create<X>(self) -> X { loop {} } }',
    'pub fn another(n:u8) { let _ = n.create(); }',
  ];
  const l = await fixture(t, {'Cargo.toml': manifest('dispatch'), [src]:lines.join('\n')}, options);
  await l.open(src);
  const at = async (op, line, token) => {
    const reply = await l.query(op, src, line, lines[line].indexOf(token), {context:{includeDeclaration:false}});
    return reply.map(it => it.range.start.line).sort((a,b)=>a-b);
  };
  assert.deepEqual(await at('references', 2, 'cast'), [2, 5]);
  for (const line of [2, 5]) assert.deepEqual(await at('definition', line, 'cast'), [1]);
  for (const line of [3, 4]) assert.deepEqual(await at('definition', line, 'cast'), [0]);
  assert.deepEqual(await at('references', 3, 'cast'), [1, 2, 3, 4, 5]);
  // A method generic is independent of the chosen trait implementation.
  assert.deepEqual(await at('definition', 11, 'create'), [10]);
  assert.deepEqual(await at('references', 10, 'create'), [11]);
  await l.stop();
});

test('Rust does not replace a missing conversion destination with a generic trait', embedded, async t => {
  const src = 'src/lib.rs', output = 'src/output.rs';
  const lines = [
    'mod output;',
    'pub trait Cast<D> { fn cast(self) -> D; }',
    'impl<S, D: Produce<S>> Cast<D> for S { fn cast(self) -> D { D::make(self) } }',
    'pub trait Produce<S> { fn make(s: S) -> Self; }',
    'pub fn field(n:u8) { let _ = output::Record { value: n.cast() }; }',
    'pub fn typed(n:u8) { let _: output::Value = n.cast(); }',
    'pub fn open(n:u8) { let _ = n.cast(); }',
  ];
  const model = [
    'pub struct Record { pub value: Value }',
    'pub struct Value(pub u8);',
    'impl super::Produce<u8> for Value { fn make(n:u8) -> Self { Value(n) } }',
  ].join('\n');
  const l = await fixture(t, {'Cargo.toml': manifest('conversions'), [src]:lines.join('\n'), [output]:model}, options);
  await l.open(src);
  const query = async (line, op='definition') => {
    const hits = await l.query(op, src, line, lines[line].indexOf('cast'), {context:{includeDeclaration:false}});
    return hits.map(it=>[it.uri, it.range.start.line]);
  };
  for (const line of [4,5]) assert.deepEqual(await query(line), [[l.uri(src), 2]]);
  await l.open(output);
  await l.change(output, 2, '');
  for (const line of [4,5]) {
    assert.deepEqual(await query(line), []);
    assert.deepEqual(await query(line, 'references'), []);
  }
  assert.deepEqual(await query(6), [[l.uri(src), 1]]);
  await l.close(output);
  for (const line of [4,5]) assert.deepEqual(await query(line), [[l.uri(src), 2]]);
  await l.stop();
});

for (const enabled of [false, true]) test('Rust first references respect module membership, cfg=' + enabled, embedded, async t => {
  const entry = 'src/lib.rs', calls = 'src/extra.rs', child = 'src/extra/child.rs';
  const files = {
    'Cargo.toml': manifest('conditions'),
    [entry]: 'pub fn pick() {}\nmod extra;\npub fn run() { extra::optional(); }',
    [calls]: [
      '#[cfg(hidden)] pub fn optional() { crate::pick(); }',
      'pub fn live() { crate::pick(); }',
      '#[cfg(hidden)] mod child;',
    ].join('\n'),
    [child]: 'pub fn use_it() { crate::pick(); }',
  };
  const l = await fixture(t, files, enabled ? {...options, cargo:{cfgs:['hidden']}} : options);
  await l.open(entry);
  // Like rust-analyzer, references include the source of a gated function
  // in an active file, but not files outside the active module tree.
  const refs = await l.query('references', entry, 0, 8, {context:{includeDeclaration:false}});
  const expected = [[l.uri(calls), 0], [l.uri(calls), 1]];
  if (enabled) expected.push([l.uri(child), 0]);
  assert.deepEqual(refs.map(r => [r.uri, r.range.start.line]).sort(), expected.sort());
  const hits = await l.query('definition', entry, 2, files[entry].split('\n')[2].indexOf('optional'));
  assert.deepEqual(hits.map(r=>r.uri), enabled ? [l.uri(calls)] : []);
  await l.stop();
});
