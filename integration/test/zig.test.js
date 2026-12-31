const {test} = require('node:test');
const assert = require('node:assert/strict');
const {fixture, apply} = require('./edit-fixture');

const lib = 'helper.zig', app = 'caller.zig';
const helper = 'pub fn scale(n: i32) i32 { return n * 2; }';
const caller = 'const helper = @import("helper.zig"); pub fn result() i32 { return helper.scale(7); }';

for (const indexMode of ['onDemand', 'preload']) {
  test('Zig cross-file edits, diagnostics, rename and rollback ' + indexMode, async t => {
    const l = await fixture(t, {[lib]:helper, [app]:caller}, {languages:['zig'], indexMode});
    const at = caller.indexOf('scale');
    const definition = () => l.query('definition', app, 0, at);
    await l.open(app);
    const clean = await l.diag(app);
    assert.equal(clean.oneLsp.engine, 'one-lsp-zig');
    assert.deepEqual(clean.items, []);
    const [location] = await definition();
    assert.equal(location.uri, l.uri(lib));
    assert.deepEqual(location.range.start, {line:0, character:helper.indexOf('scale')});
    assert.equal((await l.query('definition', app, 0, caller.indexOf('helper.zig')))[0].uri, l.uri(lib));
    const refs = await l.query('references', lib, 0, helper.indexOf('scale'), {context:{includeDeclaration:false}});
    assert.deepEqual(refs.map(r => [r.uri, r.range.start.character]), [[l.uri(app), at]]);
    const signature = await l.query('signatureHelp', app, 0, caller.indexOf('7'));
    assert.equal(signature.signatures[0].label, 'pub fn scale(n: i32) i32');
    assert.deepEqual(signature.signatures[0].parameters, [{label:'n: i32'}]);
    const rename = newName => l.query('rename', app, 0, at, {newName});
    await assert.rejects(rename('fn'));
    const {documentChanges} = await rename('doubleValue');
    for (const [file,text] of [[app,caller], [lib,helper]]) {
      const doc = documentChanges.find(d => d.textDocument.uri === l.uri(file));
      assert.equal(apply(text,doc.edits),text.replace('scale','doubleValue'));
    }
    const wrong = caller.replace('return helper.scale(7)', '_ = "🌍"; return helper.scale("wrong")');
    await l.change(app,2,wrong);
    const bad = await l.diag(app,clean.resultId);
    assert.deepEqual(bad.items.map(d => [d.code,d.range.start.character,d.range.end.character]),
      [['zig.argument',wrong.indexOf('"wrong"'),wrong.indexOf('"wrong"') + 7]]);
    const spaced = caller.replace('(7)','(  7  )');
    await l.change(app,3,spaced);
    const edits = await l.send('textDocument/formatting', {...l.doc(app),options:{insertSpaces:true,tabSize:4}});
    assert.equal(apply(spaced,edits),caller);
    assert.deepEqual((await l.diag(app)).items, []);
    await l.change(app,4,caller.replace('scale(7)','sca'));
    assert.deepEqual((await l.query('completion',app,0,at+3)).map(i=>i.label),['scale']);
    await l.change(app,5,caller);
    await l.open(lib);
    await l.change(lib,2,'pub fn scale(n: bool) i32 { return @intFromBool(n); }');
    assert.deepEqual((await l.diag(app)).items.map(d=>d.code),['zig.argument']);
    await l.change(lib,3,helper.replace('scale','gone'));
    assert.deepEqual(await definition(),[]);
    await l.close(lib);
    assert.deepEqual(await definition(),[location]);
    assert.deepEqual((await l.diag(app)).items,[]);
    await l.change(app,6,caller.replace('scale(7);','scale(;'));
    assert((await l.diag(app)).items.some(d=>d.code==='syntax'));
    await l.stop();
  });
}

test('Zig bound signatures omit the implicit receiver only on an instance', async t => {
  const point = 'pub const Point = struct { x: i32, pub fn add(self: Point, y: i32) i32 { return self.x + y; } };';
  const code = 'const P = @import("helper.zig").Point; pub fn run(p: P) i32 { return p.add(1) + P.add(p, 2); }';
  const l = await fixture(t, {[lib]:point, [app]:code}, {languages:['zig'], indexMode:'onDemand'});
  await l.open(app);
  for (const [marker, expected] of [['1', ['y: i32']], ['2);', ['self: Point', 'y: i32']]]) {
    const result = await l.query('signatureHelp', app, 0, code.indexOf(marker));
    assert.deepEqual(result.signatures[0].parameters.map(p => p.label), expected);
  }
  await l.stop();
});

for (const indexMode of ['onDemand', 'preload']) {
  test('Zig import and generic receiver identity survive replacements and deletion ' + indexMode, async t => {
    const source = 'pub const Entry = struct { pub fn score(self: @This()) u32 { _ = self; return 1; } };';
    const empty = 'pub const Entry = struct { id: u8 };';
    const box = 'pub fn Box(comptime T: type) type { return struct { value: T, pub fn get(self: @This()) T { return self.value; } }; }';
    const code = 'const module = @import("a/type.zig"); const Box = @import("box.zig").Box; pub fn read(item: Box(module.Entry)) u32 { return item.get().score(); }';
    const selected = 'a/type.zig', alternate = 'b/type.zig';
    const l = await fixture(t, {[app]:code, 'box.zig':box, [selected]:source, [alternate]:source, 'c/type.zig':empty}, {languages:['zig'], indexMode});
    const go = (text=code) => l.query('definition', app, 0, text.indexOf('score'));
    const where = async (text, target) => {
      const locations = await go(text);
      assert.deepEqual(locations.map(r => [r.uri, r.range.start.character]),
        target ? [[l.uri(target), source.indexOf('score')]] : []);
    };
    await l.open(app);
    await where(code, selected);
    const swapped = code.replace(selected,alternate);
    await l.change(app,2,swapped);
    await where(swapped,alternate);
    const wrong = code.replace(selected,'c/type.zig');
    await l.change(app,3,wrong);
    await where(wrong);
    await l.change(app,4,code);
    await where(code,selected);
    await l.open(selected);
    await l.change(selected,2,empty);
    await where(code);
    await l.change(selected,3,source);
    await where(code,selected);
    await l.change(selected,4,empty);
    await l.close(selected);
    await where(code,selected);
    const watched = type => l.notify('workspace/didChangeWatchedFiles', {changes:[{uri:l.uri(selected),type}]});
    require('node:fs').unlinkSync(require('node:path').join(l.root,selected));
    await watched(3);
    await where(code);
    l.write(selected,source);
    await watched(1);
    await where(code,selected);
    await l.stop();
  });
}
