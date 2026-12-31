const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const os = require('node:os');
const {fixture, apply} = require('./edit-fixture');
const {connect} = require('./rpc-client');

const model = 'lib/model.dart';
const main = 'bin/main.dart';
const config = '.dart_tool/package_config.json';
const project = 'pubspec.yaml';
const library = [
  'class Box {',
  '  final int size;',
  '  Box(this.size);',
  '  Box.size(this.size);',
  '  int scale(int n, {required int step}) => n * size * step;',
  '}',
  'int doubleIt(int n) => n * 2;',
].join('\n');
const code = [
  "import 'package:tools/api.dart' as api show Box, doubleIt;",
  'int answer() {',
  '  final box = api.Box.size(3);',
  '  return box.scale(api.doubleIt(7), step: 2);',
  '}',
].join('\n');
const files = {
  [main]:code, [model]:library, [project]:'name: tools\n',
  'lib/api.dart':"export 'model.dart' show Box, doubleIt;",
};
const packageInfo = name=>JSON.stringify({
  configVersion:2, packages:[{name,rootUri:'../',packageUri:'lib/'}],
});
const languages=['dart'];

for(const indexMode of ['onDemand','preload']) {
  test('Dart package, signature, diagnostics and rename '+indexMode, async t=>{
    const l=await fixture(t,files,{languages,indexMode});
    const [type]=await l.query('typeDefinition',main,3,10);
    assert.equal(type.uri,l.uri(model));
    assert.deepEqual(type.range.start,{line:0,character:6});
    const method=()=>l.query('definition',main,3,14);
    const [def]=await method();
    assert.equal(def.uri,l.uri(model));
    assert.deepEqual(def.range.start,{line:4,character:6});
    const [ctor]=await l.query('definition',main,2,23);
    assert.deepEqual(ctor.range.start,{line:3,character:6});
    const [label]=await l.query('definition',main,3,37);
    assert.deepEqual(label.range.start,{line:4,character:33});
    assert.match((await l.query('hover',main,3,14)).contents,/int scale\(int n/);
    const sig=await l.query('signatureHelp',main,3,42);
    assert.equal(sig.activeParameter,1);
    assert.equal(sig.signatures[0].parameters.length,2);
    const references=await l.query('references',model,6,5,{context:{includeDeclaration:false}});
    assert.deepEqual(references.map(loc=>[loc.uri,loc.range.start.line]),[
      [l.uri(main),0],[l.uri(main),3],[l.uri('lib/api.dart'),0]
    ]);
    const rename=await l.query('rename',main,3,25,{newName:'twice'});
    assert.equal(rename.documentChanges.length,3);
    const edits=rename.documentChanges.find(d=>d.textDocument.uri===l.uri(main)).edits;
    assert.equal(apply(code,edits),code.replaceAll('doubleIt','twice'));
    await assert.rejects(l.query('rename',main,3,25,{newName:'class'}));
    await l.open(main);
    const before=await l.diag(main);
    assert.equal(before.oneLsp.engine,'one-lsp-dart');
    assert.equal(before.oneLsp.state,'incomplete');
    assert.deepEqual(before.items,[]);
    await l.change(main,2,code.replace('step: 2',"step: 'x'"));
    const negative=await l.diag(main,before.resultId);
    assert.deepEqual(negative.items.map(item=>item.code),['dart.argument']);
    assert.equal(negative.version,2);
    await l.change(main,3,code.replace('step: 2','step: '));
    assert.ok((await l.diag(main)).items.some(item=>item.code==='syntax'));
    await l.change(main,4,code);
    assert.deepEqual((await l.diag(main)).items,[]);
    await l.open(model);
    await l.change(model,2,library.replace('int step','String step').replace(' * step',' * step.length'));
    assert.deepEqual((await l.diag(main)).items.map(item=>item.code),['dart.argument']);
    await l.close(model);
    assert.deepEqual((await l.diag(main)).items,[]);
    await l.change(main,5,code.replace('box.scale','box.sca'));
    assert.deepEqual((await l.query('completion',main,3,16)).map(item=>item.label),['scale']);
    await l.close(main);
    assert.deepEqual(await method(),[def]);
    await l.stop();
  });
}

test('Dart syncs package configuration, reloads on close and honors watcher deletion',async t=>{
  const l=await fixture(t,{...files,[config]:packageInfo('tools')},{languages,indexMode:'onDemand'});
  const call=()=>l.query('definition',main,3,25);
  const [def]=await call();
  assert.equal(def.uri,l.uri(model));
  await l.open(config);
  await l.change(config,2,packageInfo('other'));
  assert.deepEqual(await call(),[]);
  await l.close(config);
  assert.deepEqual(await call(),[def]);
  await l.open(project);
  await l.change(project,2,'name: other\n');
  assert.deepEqual(await call(),[def]); // A resolved mapping takes precedence.
  await l.notify('workspace/didChangeWatchedFiles',{changes:[{uri:l.uri(config),type:3}]});
  assert.deepEqual(await call(),[]);
  await l.close(project);
  assert.deepEqual(await call(),[def]);
  await l.stop();
});

test('Dart formatting preserves string content and is idempotent',async t=>{
  const text="String f( int a ,int b ) => '$a   $b';\nString label()=>f (  1,2 );\nint increment(int n)=>n+1;";
  const l=await fixture(t,{[main]:text},{languages});
  await l.open(main);
  const format=()=>l.send('textDocument/formatting',{...l.doc(main),options:{insertSpaces:true,tabSize:2}});
  const result=apply(text,await format());
  assert.equal(result,"String f(int a, int b) => '$a   $b';\nString label() => f(1, 2);\nint increment(int n) => n + 1;");
  await l.change(main,2,result);
  assert.deepEqual(await format(),[]);
  await l.stop();
});

test('Dart source and package configuration follow the snapshot overlay',async t=>{
  const root=fs.mkdtempSync(path.join(os.tmpdir(),'dart-view-'));
  t.after(()=>fs.rmSync(root,{recursive:true,force:true}));
  for(const [name,text] of Object.entries(files)){
    const dest=path.join(root,name);
    fs.mkdirSync(path.dirname(dest),{recursive:true});
    fs.writeFileSync(dest,text);
  }
  const l=await connect(t,root,{snapshot:true,indexMode:'onDemand',languages});
  const call=()=>l.send('textDocument/definition',l.point(l.uri(main),{line:3,character:25}));
  const [def]=await call();
  assert.equal(def.uri,l.uri(model));
  const overlay=(name,text)=>l.notify('textDocument/didOpen',{textDocument:{uri:l.uri(name),version:1,text}});
  const close=name=>l.notify('textDocument/didClose',{textDocument:{uri:l.uri(name)}});
  await overlay(project,'name: different\n');
  assert.deepEqual(await call(),[]);
  await close(project);
  assert.deepEqual(await call(),[def]);
  await overlay(model,library.replace('doubleIt','twice'));
  assert.deepEqual(await call(),[]);
  await close(model);
  assert.deepEqual(await call(),[def]);
  await l.stop();
});

test('Dart cold references load receiver providers but skip unrelated files',async t=>{
  const root={
    'lib/api.dart':"export 'factory.dart';",
    'lib/factory.dart':"import 'model.dart'; Meter create() => Meter();",
    [model]:'class Meter { int compute(int n) => n * 2; }',
    [main]:"import '../lib/api.dart'; int use() => create().compute(42);",
  };
  for(let i=0;i<40;i++) root['lib/unrelated'+i+'.dart']='int value'+i+' = 1;';
  const l=await fixture(t,root,{languages,indexMode:'onDemand'});
  const uses=()=>l.query('references',model,0,19,{context:{includeDeclaration:false}});
  const refs=await uses();
  assert.equal(refs.length,1);
  assert.equal(refs[0].uri,l.uri(main));
  const status=await l.send('oneLsp/status',{});
  assert.equal(status.loaded,4);
  assert.equal(status.discovered,44);
  await l.open('lib/factory.dart');
  await l.change('lib/factory.dart',2,'class Other {} Other create() => Other();');
  assert.deepEqual(await uses(),[]);
  await l.close('lib/factory.dart');
  assert.deepEqual(await uses(),refs);
  await l.stop();
});

for (const indexMode of ['onDemand','preload']) {
  test('Dart keeps same-name targets distinct and drops deleted bindings '+indexMode, async t=>{
    const left='lib/left.dart';
    const right='lib/right.dart';
    const original=[
      'int calculate(int n) => n * 2;',
      'class Box { int read() => 1; }',
    ].join('\n');
    const other=[
      'class Empty {}',
      'int calculate(int n) => n + 1;',
      'class Box { int read() => 2; }',
    ].join('\n');
    const calls=[
      "import '../lib/left.dart' as left;",
      "import '../lib/right.dart' as right;",
      'void test(left.Box a, right.Box b, right.Empty c, dynamic d) {',
      '  left.calculate(1);',
      '  right.calculate(2);',
      '  a.read();',
      '  b.read();',
      '  c.read();',
      '  d.read();',
      '  left.Box.read();',
      '  calculate(3);',
      '}',
    ];
    const l=await fixture(t,{[main]:calls.join('\n'),[left]:original,[right]:other},{languages,indexMode});
    const lookup=line=>{
      const token=calls[line].includes('calculate')?'calculate':'read';
      return l.query('definition',main,line,calls[line].indexOf(token));
    };
    const expect=async (line,file,sourceLine)=>{
      const hits=await lookup(line);
      if(!file) return assert.deepEqual(hits,[],calls[line]);
      const decl=(file===left?original:other).split('\n')[sourceLine];
      const name=calls[line].includes('calculate')?'calculate':'read';
      assert.equal(hits.length,1,calls[line]);
      assert.equal(hits[0].uri,l.uri(file));
      assert.deepEqual(hits[0].range.start,{line:sourceLine,character:decl.indexOf(name)});
    };
    await expect(3,left,0);
    await expect(4,right,1);
    await expect(5,left,1);
    await expect(6,right,2);
    for(const line of [7,8,9,10]) await expect(line);

    // A surviving homonym in the other library is never a fallback.
    await l.open(left);
    await l.change(left,2,original.replace('calculate','renamed').replace('read','other'));
    await expect(3);
    await expect(5);
    await expect(4,right,1);
    await expect(6,right,2);
    await l.change(left,3,'class Box {}');
    await expect(3);
    await expect(5);
    await expect(4,right,1);
    await expect(6,right,2);
    await l.close(left);
    await expect(3,left,0);
    await expect(5,left,1);

    const changed=type=>l.notify('workspace/didChangeWatchedFiles',{changes:[{uri:l.uri(left),type}]});
    fs.unlinkSync(path.join(l.root,left));
    await changed(3);
    await expect(3);
    await expect(5);
    await expect(4,right,1);
    await expect(6,right,2);
    l.write(left,original);
    await changed(1);
    await expect(3,left,0);
    await expect(5,left,1);
    await l.stop();
  });
}

for (const indexMode of ['onDemand','preload']) {
  test('Dart callback names and constructor calls have distinct reference sets '+indexMode, async t => {
    const source = [
      'class Item {',
      '  Item();',
      '  String path() => "here";',
      '  void use(int Function(String path) fn) { fn(path()); }',
      '}',
    ];
    const app = "import '../lib/model.dart';\nItem make() => Item();";
    const l = await fixture(t, {[model]:source.join('\n'), [main]:app}, {languages:['dart'], indexMode});
    await l.open(main);
    const refs = (line, column) => l.query('references',model,line,column,{context:{includeDeclaration:false}});
    const starts = items => items.map(item=>[item.uri, item.range.start.line, item.range.start.character]);
    const name = source[3].indexOf('path');
    assert.deepEqual(starts(await l.query('definition',model,3,name)), [[l.uri(model),3,name]]);
    assert.deepEqual(await refs(3,name), []);
    assert.deepEqual(starts(await refs(2,source[2].indexOf('path'))),
      [[l.uri(model),3,source[3].lastIndexOf('path')]]);
    assert.deepEqual(starts(await refs(1,2)), [[l.uri(main),1,15]]);
    const typeRefs = await refs(0,6);
    assert.equal(typeRefs.length,3);
    assert.deepEqual(await l.query('references',main,1,15,{context:{includeDeclaration:false}}),typeRefs);
    await l.change(main,2,app.replace('=> Item();','=> throw "missing";'));
    assert.deepEqual(await refs(1,2), []);
    assert.equal((await refs(0,6)).length,2);
    await l.stop();
  });
}
