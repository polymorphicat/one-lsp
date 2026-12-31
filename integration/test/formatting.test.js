const {test} = require('node:test');
const assert = require('node:assert/strict');
const {fixture, apply} = require('./edit-fixture');

test('formatting takes indentation options from each request and reads only the overlay', async t => {
  const file = 'A.java';
  const disk = 'class A {}';
  const lsp = await fixture(t, {[file]: disk}, {languages:['java'], indexMode:'onDemand'});
  await lsp.open(file);
  const dirty = ['class A{',' void m(){','String s="😀  +"; use( s,2 );', '  }','}'].join('\r\n');
  await lsp.change(file,2,dirty);
  const format = options => lsp.send('textDocument/formatting', {...lsp.doc(file), options});
  let version = 2;
  for (const [opts, step] of [[{tabSize: 3, insertSpaces: true},'   '], [{tabSize: 4, insertSpaces: false},'\t']]) {
    const expected = ['class A {', step+'void m() {', step+step+'String s = "😀  +"; use(s, 2);',step+'}', '}'].join('\r\n');
    assert.equal(apply(dirty,await format(opts)),expected);
    await lsp.change(file,++version,expected);
    assert.deepEqual(await format(opts),[]);
    await lsp.change(file,++version,dirty);
    assert.equal(lsp.read(file),disk);
  }
  await lsp.change(file,++version,'class A { void m() { use( 1,2 ); ');
  assert.deepEqual(await format({tabSize: 4, insertSpaces: false}),[]);
  await lsp.stop();
});

test('JS and TS use the in-process formatter without altering string values or comments', async t => {
  for(const [language,file] of [['javascript','demo.js'],['typescript','demo.ts']]) {
    const source = 'function sum(a,b){\nreturn "😀  "+a+b; //  a+b\n}';
    const lsp = await fixture(t,{[file]:source},{languages:[language],indexMode:'onDemand'});
    await lsp.open(file);
    const format = () => lsp.send('textDocument/formatting',{
      ...lsp.doc(file), options:{tabSize:2,insertSpaces:true}
    });
    const fixed = apply(source,await format());
    assert.equal(fixed, 'function sum(a, b) {\n  return "😀  " + a + b; //  a+b\n}');
    await lsp.change(file,2,fixed);
    assert.deepEqual(await format(),[]);
    await lsp.stop();
  }
});

test('mixed-language trigger characters distinguish member access from comparison', async t => {
  const file = 'editor.c';
  const line = 'struct A { int example; }; int f(struct A *p) { return p->; }';
  const lsp = await fixture(t,{[file]:line,'other.ts':'type X = { p: number }'},
    {languages:['c','cpp','typescript'],indexMode:'onDemand'});
  await lsp.open(file);
  assert.deepEqual(lsp.capabilities.completionProvider.triggerCharacters,['.', '>', ':']);
  const after = async (text,trigger) => lsp.query('completion',file,0,text.indexOf(trigger)+1,
    {context:{triggerKind:2, triggerCharacter:trigger}});
  assert((await after(line,'>')).some(item=>item.label==='example'));
  const comparison = line.replace('p->','3 >');
  await lsp.change(file,2,comparison);
  assert.deepEqual(await after(comparison,'>'),[]);
  await lsp.open('other.ts');
  assert.deepEqual(await lsp.query('completion','other.ts',0,13,
    {context:{triggerKind:2, triggerCharacter:':'}}),[]);
  await lsp.stop();
});
