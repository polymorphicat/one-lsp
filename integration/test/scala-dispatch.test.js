const {test} = require('node:test');
const assert = require('node:assert/strict');
const {fixture, apply} = require('./edit-fixture');

const api = 'app/Board.scala';
const caller = 'app/Use.scala';
const decoy = 'other/Board.scala';
const board = [
  'package app',
  'class Board {',
  '  def item(code: Int): String = "title"',
  '  def read: Int = 4',
  '}',
  'object Board {',
  '  def item(text: String): String = text',
  '  def create(width: Int = 5, label: String): Board = new Board',
  '}',
].join('\n');
const use = [
  'package app',
  'object Use {',
  '  val b: Board = Board.create(label = "🌕", width = 2)',
  '  val i = b.item(1)',
  '  val t = Board.item("x")',
  '  val r = b.read',
  '}',
].join('\n');
const files = {[api]:board, [caller]:use, [decoy]:board.replace('package app','package other')};

for (const indexMode of ['onDemand','preload']) {
  test('Scala resolves one companion side through transient edits ' + indexMode, async t => {
    const l = await fixture(t, files, {languages:['scala'], indexMode});
    await l.open(caller);
    await l.open(api);
    const query = (method,line,token,extra) => {
      const col = use.split('\n')[line].indexOf(token);
      assert(col >= 0);
      return l.query(method, caller, line, col, extra);
    };
    const check = async (line,token,wantLine,wantToken=token) => {
      const hits = await query('definition',line,token);
      if (wantLine === null) {
        assert.equal(hits?.length ?? 0, 0);
        return;
      }
      assert.deepEqual(hits.map(h => [h.uri,h.range.start]), [
        [l.uri(api),{line:wantLine,character:board.split('\n')[wantLine].indexOf(wantToken)}],
      ]);
    };

    await check(2,'create',7);
    await check(2,'width',7);
    await check(3,'item',2);
    await check(4,'item',6);
    assert.match(JSON.stringify(await query('hover',3,'item')), /code: Int/);
    const completions = await query('completion',3,'em');
    assert(completions.some(item => item.label === 'item' && item.detail.includes('code: Int')));
    assert(!completions.some(item => item.detail.includes('text: String')));
    const refs = await query('references',3,'item',{context:{includeDeclaration:true}});
    assert.deepEqual(refs.map(r => [r.uri,r.range.start.line]).sort(), [[l.uri(api),2],[l.uri(caller),3]].sort());
    const {documentChanges} = await query('rename',5,'read',{newName:'count'});
    assert.equal(documentChanges.length, 2);
    for (const file of [api,caller]) {
      const change = documentChanges.find(c => c.textDocument.uri === l.uri(file));
      assert.equal(apply(files[file],change.edits),files[file].replace('read','count'));
    }

    const clean = await l.diag(caller);
    assert.deepEqual(clean.items, []);
    await l.change(api,2,board.replace('width: Int = 5','width: String = "5"'));
    const wrong = await l.diag(caller,clean.resultId);
    const offset = use.split('\n')[2].indexOf('2)');
    assert.deepEqual(wrong.items.map(d => [d.code,d.range]), [
      ['jvm.argument',{start:{line:2,character:offset},end:{line:2,character:offset+1}}],
    ]);
    await check(2,'create',null);
    await l.change(api,3,board.replace('def item(code','def gone(code'));
    await check(3,'item',null);
    await check(4,'item',6);
    await l.change(api,4,'');
    await check(3,'item',null);
    await check(4,'item',null);
    await l.close(api);
    await check(3,'item',2);
    await check(4,'item',6);
    assert.deepEqual((await l.diag(caller,wrong.resultId)).items,[]);
    await l.stop();
  });
}
