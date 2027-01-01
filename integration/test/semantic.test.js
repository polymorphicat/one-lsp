const {test} = require('node:test');
const assert = require('node:assert/strict');
const {execFileSync} = require('node:child_process');
const {setTimeout:delay} = require('node:timers/promises');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const {fileURLToPath} = require('node:url');
const {fixture, apply} = require('./edit-fixture');

const mod = 'module example.org/demo\n\ngo 1.24.0\n';
const build = cwd=>execFileSync('go',['build','-buildvcs=false','./...'],{
  cwd,env:{...process.env,GOWORK:'off',GOPROXY:'off',GOFLAGS:'',GOTOOLCHAIN:'local'},
});
for(const indexMode of ['onDemand','preload']) {
  for(const snapshot of [false,true]) {
    test('Kotlin literal overload stays stable '+indexMode+' snapshot='+snapshot, async t=>{
      const files={'Main.kt':'package demo\nfun pick(x:String)="wrong"\nfun main(){ println(pick(1)) }',
        'lib/Helpers.kt':'package demo\nfun pick(x:Int)="right"'};
      for(let i=0;i<80;i++) files['irrelevant/pkg'+i+'/Other.kt']='package other'+i+'\nclass Foo';
      const l=await fixture(t,files,{snapshot,indexMode,onProgress:()=>{}});
      if(!snapshot) await l.open('Main.kt');
      const defs=()=>l.query('definition','Main.kt',2,21);
      const first=await defs();
      assert.deepEqual(first.map(r=>r.uri),[l.uri('lib/Helpers.kt')]);
      if(indexMode==='onDemand')assert.equal((await l.send('oneLsp/status',{})).loaded,2);
      await l.query('references','Main.kt',2,21,{context:{includeDeclaration:false}});
      assert.deepEqual(await defs(),first);
      await l.stop();
    });
    test('Go dependency diagnostics '+indexMode+' snapshot='+snapshot,async t=>{
      const f='use.go', lib='lib/lib.go';
      const l=await fixture(t,{'go.mod':mod,[lib]:'package lib\nfunc Value()int{return 7}',
        [f]:'package demo\nimport "example.org/demo/lib"\nvar X = lib.Value()',
        'other/Cold.go':'package other\nvar X = broken',
      },{languages:['go'],indexMode,snapshot});
      assert.equal(l.capabilities.diagnosticProvider.interFileDependencies,true);
      await l.open(f,10);await l.open(lib);
      const clean=await l.diag(f);
      assert.equal(clean.oneLsp.state,'checked');
      assert.deepEqual(clean.items,[]);
      assert.equal((await l.diag(f,clean.resultId)).kind,'unchanged');
      await l.change(lib,2,'package lib\nfunc Value(n int)int{return n}');
      const invalid=await l.diag(f,clean.resultId);
      assert.equal(invalid.kind,'full');
      assert.equal(invalid.version,10);
      assert(invalid.items.some(d=>d.code==='go.type'&&d.message.includes('not enough arguments')));
      await l.change(lib,3,l.read(lib));
      await l.change(lib,2,'package lib');
      assert.deepEqual((await l.diag(f,invalid.resultId)).items,[]);
      await l.change(lib,4,'package lib');
      assert((await l.diag(f)).items.length>0);
      await l.close(lib);
      assert.deepEqual((await l.diag(f)).items,[]);
      if(!snapshot) {
        for(let i=0;i<30 && !l.refreshes();i++)await delay(25);
        assert(l.refreshes()>0);
        if(indexMode==='onDemand')assert.equal((await l.send('oneLsp/status',{})).loaded,2);
      }
      await l.stop();
    });
  }
  test('Versioned Go syntax, build inputs, UTF-16, edits '+indexMode,async t=>{
    const file='demo.go', text='package demo\nfunc Value() int {return 7}\nvar _ = "🔭"; var X = Value()';
    const l=await fixture(t,{'go.mod':'module demo\ngo 1.21\n',[file]:text,'tag.go':'//go:build pro\n\npackage demo'}, {indexMode});
    await l.open(file);
    const diag=async(version,text)=>{await l.change(file,version,text);return l.diag(file)};
    const bad=await diag(2,text.replace('X = Value()','X = Value(42)'));
    assert.equal(bad.version,2);
    const e=bad.items[0], c=text.split('\n')[2].length-1;
    assert.deepEqual(e.range,{start:{line:2,character:c},end:{line:2,character:c+2}});
    assert.equal(e.severity,1);
    assert.equal(e.source,'one-lsp');
    assert.equal((await l.query('definition',file,2,c-4))[0].range.start.line,1);
    assert.deepEqual((await diag(3,text)).items,[]);
    assert((await diag(4,'package demo\nfunc Broken( {')).items.some(d=>d.code==='go.syntax'));
    assert((await diag(5,'package ')).items.some(d=>d.code==='go.syntax'));
    const miss=await diag(6,'package demo\nimport "example.invalid/absent"\nvar _ = absent.V');
    assert.equal(miss.oneLsp.state,'incomplete');
    assert(miss.items.some(d=>d.code==='go.import'));
    const range=await diag(7,'package demo\nfunc F(){for i:=range 3{_=i}}');
    assert(range.items.some(d=>d.message.includes('go1.22')));
    l.write('go.mod','module demo\ngo 1.22\n');
    await l.notify('workspace/didChangeWatchedFiles',{changes:[{uri:l.uri('go.mod'),type:2}]});
    const fixed=await l.diag(file,range.resultId);
    assert.equal(fixed.oneLsp.goVersion,'1.22');
    assert.deepEqual(fixed.items,[]);
    assert.equal((await l.diag('tag.go')).oneLsp.state,'notChecked');
    assert.equal(l.read(file),text);
    await l.stop();
  });
}

for(const indexMode of ['onDemand','preload']) {
  test('Go contracts, impact and rename preview '+indexMode,async t=>{
    const file='api.go';
    const code=[
      'package demo','type Writer interface { WriteItem() }','type Sink struct{}',
      'func (Sink) WriteItem() {}','func Via(w Writer) { w.WriteItem() }',
      'func Direct(s Sink) { _="🦀"; s.WriteItem() }','var _ Writer = Sink{}',
      'type Other struct{}','func (Other) WriteItem(n int) {}',
    ].join('\n');
    const l=await fixture(t,{'go.mod':mod,[file]:code},{indexMode});
    await l.open(file,9);
    const query=(op,line,extra)=>l.query(op,file,line,code.split('\n')[line].indexOf('WriteItem'),extra);
    assert.equal((await query('implementation',3))[0].range.start.line,1);
    assert.equal((await query('implementation',1))[0].range.start.line,3);
    const impact=await l.send('oneLsp/impact',l.point(l.uri(file),{line:3,character:13}));
    assert.deepEqual(impact.direct.map(d=>d.range.start.line),[5]);
    assert.deepEqual(impact.associatedCalls.map(d=>d.range.start.line),[4]);
    assert.equal(impact.incomplete,false);
    assert.equal((await query('prepareRename',3)).placeholder,'WriteItem');
    await assert.rejects(query('rename',3,{newName:'PushItem'}),/interface/);
    await assert.rejects(query('rename',1,{newName:'func'}),/identifier/);
    const edit=await query('rename',1,{newName:'PushItem'});
    const [change]=edit.documentChanges;
    assert.equal(change.textDocument.version,9);
    assert.equal(change.edits.length,4);
    assert.equal(l.read(file),code);
    const after=apply(code,change.edits);
    assert(after.includes('s.PushItem()'));
    assert(after.includes('func (Other) WriteItem'));
    await l.change(file,10,after);
    assert.deepEqual((await l.diag(file)).items,[]);
    assert.equal(l.read(file),code);
    l.write(file,after);
    build(l.root);
    await l.stop();
  });
  test('Go standard completion and idempotent import actions '+indexMode,async t=>{
    const file='demo.go', pre='package demo // 🎈\n';
    const l=await fixture(t,{'go.mod':mod,[file]:pre+'func F() { fmt.Prin }'},{indexMode});
    await l.open(file);
    const candidates=async (line,char)=>(await l.query('completion',file,line,char)).filter(i=>i.label==='Println');
    const found=await candidates(1,19);
    assert.equal(found.length,1);
    const withFmt=apply(l.read(file),found[0].additionalTextEdits);
    assert(withFmt.includes('import "fmt"'));
    await l.change(file,2,withFmt);
    assert.equal((await candidates(3,19))[0].additionalTextEdits,undefined);
    const shadow='func F() { fmt:=1; fmt.Prin }';
    await l.change(file,3,pre+shadow);
    assert.deepEqual(await candidates(1,shadow.indexOf('Prin')+4),[]);
    await l.change(file,4,pre+'import out "fmt"\nfunc F() { fmt.Prin }');
    assert.deepEqual(await candidates(2,19),[]);
    const act=()=>l.send('textDocument/codeAction',{...l.doc(file),context:{diagnostics:[],only:['source.organizeImports']}});
    const src=pre+'import (\n "bytes"\n _ "embed"\n s "strings" // retained\n)\nfunc F(){ fmt.Println(s.ToUpper("hi")) }\n';
    await l.change(file,5,src);
    const res=await act();
    const [change]=res[0].edit.documentChanges;
    assert.equal(change.textDocument.version,5);
    const after=apply(src,change.edits);
    assert(!after.includes('"bytes"'),after);
    assert(after.includes('// retained')&&after.includes('_ "embed"')&&after.includes('s "strings"'));
    assert(after.endsWith('func F(){ fmt.Println(s.ToUpper("hi")) }\n'));
    await l.change(file,6,after);
    assert.deepEqual(await act(),[]);
    l.write(file,after);
    build(l.root);
    await l.stop();
  });
}

test('Cross-package interface, pointer and embedding, safe local rename',async t=>{
  const file='api/api.go',sink='sink/sink.go';
  const f='package api\ntype Writer interface { WriteItem() }\ntype Empty interface{}\nfunc Via(w Writer) {w.WriteItem()}';
  const g='package sink\nimport "example.org/demo/api"\ntype Base struct{}\nfunc (*Base) WriteItem() {}\ntype Sink struct{Base}\nvar _ api.Writer=(*Sink)(nil)\nfunc Call(s *Sink){s.WriteItem()}';
  const l=await fixture(t,{'go.mod':mod,[file]:f,[sink]:g},{indexMode:'onDemand'});
  await l.open(sink,8);
  const impl=await l.query('implementation',sink,4,6);
  assert.deepEqual(impl.map(r=>r.uri),[l.uri(file)]);
  const {documentChanges}=await l.query('rename',file,1,25,{newName:'Send'});
  assert.equal(documentChanges.length,2);
  for(const {textDocument,edits} of documentChanges) {
    const to=fileURLToPath(textDocument.uri);
    assert.equal(textDocument.version,to.endsWith('sink.go')?8:null);
    fs.writeFileSync(to,apply(fs.readFileSync(to,'utf8'),edits));
  }
  build(l.root);
  await l.stop();
  const body='package demo\nvar value = 2\nfunc F() int { other:=1; return value + other }';
  const v=await fixture(t,{'go.mod':mod,'demo.go':body},{indexMode:'preload'});
  await assert.rejects(v.query('rename','demo.go',1,4,{newName:'other'}),/binding/);
  await v.stop();
});

for(const indexMode of ['preload','onDemand']){
  test('Go replace, competing providers, module mode and workspace version '+indexMode,async t=>{
    const use='package demo\nimport "example.org/demo/lib"\nvar Result = lib.Plan()';
    const version='\nrequire example.org/demo/lib v1.0.0\n';
    const local={'local/go.mod':'module example.org/demo/lib\ngo 1.24\n','local/impl.go':'package lib\nfunc Plan() int {return 1}'};
    const base={'go.mod':mod+version+'replace example.org/demo/lib => ./local\n','use.go':use,...local};
    const where=async (l,f='use.go')=>(await l.query('definition',f,2,18)).map(d=>d.uri);
    const one=await fixture(t,base,{indexMode});
    assert.deepEqual(await where(one),[one.uri('local/impl.go')]);
    one.write('lib/conflict.go','package lib\nfunc Plan()int{return 3}');
    await one.notify('workspace/didChangeWatchedFiles',{changes:[{uri:one.uri('lib/conflict.go'),type:1}]});
    assert.deepEqual(await where(one),[]);
    await one.stop();
    const vendor=await fixture(t,{...base,'vendor/example.org/demo/lib/copy.go':local['local/impl.go']},{goBuild:{mod:'mod'},indexMode});
    assert.deepEqual(await where(vendor),[vendor.uri('local/impl.go')]);
    await vendor.stop();
    const work='go 1.24.0\nuse (\n ./app\n ./second\n)\nreplace example.org/demo/lib v1.0.0 => ./local\nreplace example.org/demo/lib v1.1.0 => ./other\n';
    const multi={...local,'other/go.mod':local['local/go.mod'],'other/other.go':local['local/impl.go'],
      'app/go.mod':mod+version,'app/use.go':use,'second/use.go':use,
      'second/go.mod':mod.replace('/demo','/second')+version.replace('v1.0','v1.1'),'go.work':work};
    const two=await fixture(t,multi,{indexMode});
    for (const f of ['app/use.go','second/use.go']) assert.deepEqual(await where(two,f),[two.uri('other/other.go')]);
    assert.equal((await two.query('references','second/use.go',2,18)).length,2);
    two.write('go.work',work.replace(' ./second\n',''));
    await two.notify('workspace/didChangeWatchedFiles',{changes:[{uri:two.uri('go.work'),type:2}]});
    assert.deepEqual(await where(two,'app/use.go'),[two.uri('local/impl.go')]);
    await two.stop();
    const off=await fixture(t,{...multi,'go.work':'go 1.24.0\nuse (\n ./app\n ./other\n)\n',
      'app/go.mod':mod+version+'replace example.org/demo/lib => ../local\n'},{indexMode,goBuild:{goWork:'off'}});
    assert.deepEqual(await where(off,'app/use.go'),[off.uri('local/impl.go')]);
    await off.stop();
  });
}

test('Go changing the active build preserves overlays and invalidates checks', async t=>{
  const file='use.go';
  const l=await fixture(t,{'go.mod':mod,[file]:'package demo\nvar _ = Plan()',
    'pro.go':'//go:build pro\n\npackage demo\nfunc Plan(n int) int {return n}',
    'free.go':'//go:build !pro\n\npackage demo\nfunc Plan() int {return 1}',
  },{indexMode:'onDemand'});
  await l.open(file);
  await l.change(file,2,'package demo\nvar _ = Plan(5)');
  assert.equal((await l.diag(file)).items.length,1);
  await l.send('oneLsp/setGoBuild',{goBuild:{tags:['pro']}});
  const active=await l.diag(file);
  assert.equal(active.version,2);
  assert.deepEqual(active.items,[]);
  await assert.rejects(l.send('oneLsp/setGoBuild',{goBuild:{tags:['-exec']}}),/tags/);
  assert.deepEqual((await l.diag(file)).items,[]);
  await l.send('oneLsp/setGoBuild',{goBuild:{}});
  assert.equal((await l.diag(file)).items.length,1);
  await l.stop();
});

for(const snapshot of [true,false]) test('Rust macro namespaces, Cargo path, literal diagnosis, snapshot='+snapshot,async t=>{
  const f='app/src/main.rs',mac='derive/src/lib.rs';
  const app=[
    'use sample_macros::{Generated, magic, keep};',
    '#[derive(Generated)]','struct Thing;','#[keep]','fn confirm() -> i32 { 2 }',
    'macro_rules! generate { ($id:ident) => { fn $id() -> i32 { 3 } } }',
    'generate!(new_item);','macro_rules! same { () => { 4 } }','fn same() -> i32 { 1 }',
    'fn main() {','    let x = magic!() + Thing::build() + confirm() + new_item() + same!() + same();',
    '    assert_eq!(x,42);','}',
  ].join('\n');
  const lib=[
    'use proc_macro::TokenStream;',
    '#[proc_macro]','pub fn magic(_ts:TokenStream)->TokenStream{ "30".parse().unwrap() }',
    '#[proc_macro_attribute]','pub fn keep(_args:TokenStream,item:TokenStream)->TokenStream { item }',
    '#[proc_macro_derive(Generated)]','pub fn derive_gen(_ts:TokenStream)->TokenStream{ "impl Thing {fn build()->i32 { 2 }}".parse().unwrap() }'
  ].join('\n');
  const manifest='version="0.1.0"\nedition="2021"\n';
  const l=await fixture(t,{[f]:app,[mac]:lib,'Cargo.toml':'[workspace]\nmembers=["app","derive"]\nresolver="2"\n',
    'app/Cargo.toml':'[package]\nname="consumer"\n'+manifest+'[dependencies]\nsample_macros={path="../derive"}\n',
    'derive/Cargo.toml':'[package]\nname="sample_macros"\n'+manifest+'[lib]\nproc-macro=true\n',
  },{snapshot,indexMode:'onDemand',languages:['rust']});
  if(!snapshot && process.env.ONE_LSP_TEST_COMPILE==='1') {
    execFileSync('cargo',['run','--offline','--quiet'],{cwd:l.root});
  }
  for(const [from,token,to,line,decl] of [
    [1,'Generated',mac,6,'derive_gen'],[3,'keep',mac,4,'keep'],[6,'generate',f,5,'generate'],
    [10,'magic!',mac,2,'magic'],[10,'build',mac,6,'build'],[10,'new_item',f,6,'new_item'],
    [10,'same!',f,7,'same'],[10,'same()',f,8,'same'],
  ]) {
    const pos=app.split('\n')[from].indexOf(token);
    if (process.env.ONE_LSP_TEST_RUST==='1' && (token==='Generated' || token==='build')) {
      const declarations=await l.query('declaration',f,from,pos);
      assert.deepEqual(declarations.map(d=>[d.uri,d.range.start]), [
        [l.uri(to),{line,character:l.read(to).split('\n')[line].indexOf(decl)}],
      ],token);
    }
    const [def]=await l.query('definition',f,from,pos);
    assert.equal(def?.uri,l.uri(to),token);
    assert.deepEqual(def.range.start,{line,character:l.read(to).split('\n')[line].indexOf(decl)},token);
    const refs=await l.query('references',to,line,def.range.start.character,{context:{includeDeclaration:false}});
    assert(refs.some(r=>r.uri===l.uri(f)&&r.range.start.line===from&&r.range.start.character===pos),token);
    if(token==='same()')assert.equal(refs.length,1);
  }
  await l.open(f);
  await l.change(f,2,'fn value(x:i32)->i32 {x}\nfn main(){let _ = value("oops");}');
  const bad=await l.diag(f);
  assert.equal(bad.oneLsp.state,'incomplete');
  if (!snapshot && process.env.ONE_LSP_TEST_RUST==='1') assert.equal(bad.oneLsp.engine,'rust-analyzer');
  if (snapshot) assert.equal(bad.oneLsp.engine,undefined);
  assert(bad.items.some(it=>it.code===(bad.oneLsp.engine?'E0308':'rust.literalType')),JSON.stringify(bad));
  await l.change(f,3,'fn value(x:i32)->i32 {x}\nfn main(){let _ = value(4);}');
  assert.deepEqual((await l.diag(f)).items,[]);
  await l.stop();
});

for (const indexMode of ['preload','onDemand']) {
  test('Rust path navigation follows the unsaved manifest and close '+indexMode, async t=>{
    const f='app/src/lib.rs', manifest='app/Cargo.toml';
    const config=dir=>'[package]\nname="app"\nversion="0.1.0"\nedition="2021"\n[dependencies]\ntoolkit={path="../'+dir+'"}';
    const l=await fixture(t,{
      [f]:'pub fn run(){toolkit::take();}', [manifest]:config('left'),
      'left/src/lib.rs':'pub fn take() {}', 'right/src/lib.rs':'pub fn take() {}',
    },{languages:['rust'],indexMode});
    const target=async()=> (await l.query('definition',f,0,23)).map(loc=>loc.uri);
    await l.open(manifest);
    assert.deepEqual(await target(),[l.uri('left/src/lib.rs')]);
    await l.change(manifest,2,config('right'));
    assert.deepEqual(await target(),[l.uri('right/src/lib.rs')]);
    await l.change(manifest,1,config('left'));
    assert.deepEqual(await target(),[l.uri('right/src/lib.rs')]);
    await l.close(manifest);
    assert.deepEqual(await target(),[l.uri('left/src/lib.rs')]);
    await l.stop();
  });

  test('Kotlin completion can read a closed document '+indexMode, async t=>{
    const f='File.kt', text='fun hello() = 1\nfun test() { hel }';
    const l=await fixture(t,{[f]:text},{languages:['kotlin'],indexMode});
    const matches=async()=> (await l.query('completion',f,1,16)).map(item=>item.label);
    await l.open(f);
    assert.deepEqual(await matches(),['hello']);
    await l.change(f,2,text.replace('hello','help'));
    assert.deepEqual(await matches(),['help']);
    await l.close(f);
    assert.deepEqual(await matches(),['hello']);
    await l.stop();
  });
}

test('Parser warnings survive cached reads and clear on repair in each non-Go language', async t=>{
  const examples = [
    ['java','A.java','class A {','class A {}'],
    ['kotlin','B.kt','fun broken( {','fun ok() = 1'],
    ['scala','C.scala','object C {','object C {}'],
    ['typescript','a.ts','const n: = ;','const n: number = 1;'],
    ['javascript','b.js','function f( {','function f() {}'],
    ['rust','a.rs','fn bad( {','fn ok() {}'],
    ['python','a.py','def bad(:\n','def ok(): pass\n'],
    ['c','a.c','int f( {','int f(void) { return 1; }'],
    ['cpp','b.cpp','struct B {','struct B {};'],
    ['php','a.php','<?php function a( {','<?php function a() {}'],
    ['csharp','D.cs','class D {','class D {}'],
    ['shellscript','a.sh','if true; then\n','if true; then echo OK; fi\n'],
  ];
  const cacheDir=fs.mkdtempSync(path.join(os.tmpdir(),'semantic-cache-'));
  t.after(()=>fs.rmSync(cacheDir,{force:true,recursive:true}));
  const files = Object.fromEntries(examples.map(([,file,bad])=>[file,bad]));
  const languages = examples.map(([lang])=>lang);
  const ids = new Map();
  for(const indexMode of ['preload','onDemand']){
    const l = await fixture(t,files,{languages,indexMode,cacheDir});
    for(const [lang,file,,fixed] of examples){
      const bad=await l.diag(file);
      assert.equal(bad.oneLsp.state,lang==='rust'?'incomplete':'syntaxOnly',file);
      if (bad.oneLsp.engine==='rust-analyzer') {
        assert(bad.items.some(d=>d.code==='syntax-error'&&d.severity===1),JSON.stringify(bad));
      } else assert(bad.items.some(d=>d.code==='syntax'&&d.severity===2),file);
      if(ids.has(file)) assert.equal(bad.resultId,ids.get(file),file);
      ids.set(file,bad.resultId);
      await l.open(file);
      await l.change(file,2,fixed);
      const after = await l.diag(file,bad.resultId);
      assert.equal(after.version,2,file);
      assert.deepEqual(after.items,[],file);
    }
    await l.stop();
  }
});

test('Embedded Rust resolves types, completions, edits and detached files in one process',
  {skip:process.env.ONE_LSP_TEST_RUST!=='1'},async t=>{
    const f='src/main.rs', h='src/helper.rs';
    const body='mod helper;\nstruct Point { row:i32 }\nfn main(){ let _="😀"; let p=Point{row:1}; let _=p.missing; helper::take(p.row, false); }';
    const line=body.split('\n')[2];
    const l=await fixture(t,{
      'Cargo.toml':'[package]\nname="demo"\nversion="0.1.0"\nedition="2021"\n',
      [f]:body, [h]:'pub fn take(x:i32,y:i32) {}', 'src/detached.rs':'fn separate() {}',
    },{languages:['rust'],indexMode:'onDemand'});
    const status=()=>l.send('oneLsp/status',{});
    await l.open(f);
    await l.open(h);
    assert.equal((await status()).rustAnalysis,undefined);
    const bad=await l.diag(f);
    assert.equal(bad.oneLsp.engine,'rust-analyzer');
    assert(bad.items.some(d=>d.code==='E0308'&&d.range.start.character===line.indexOf('false')),JSON.stringify(bad));
    assert(bad.items.some(d=>/no field/.test(d.message)));
    assert.equal((await l.diag(f,bad.resultId)).kind,'unchanged');
    const state=await status();
    assert.equal(state.pid,l.pid);
    assert.equal(state.rustAnalysis.files,3);
    const ask=(op,token,add=0,extra)=>l.query(op,f,2,line.indexOf(token)+add,extra);
    assert.match((await ask('hover','take')).contents.value,/take\(x: i32, y: i32\)/);
    assert.equal((await ask('typeDefinition','p.missing'))[0].range.start.line,1);
    assert.equal((await ask('signatureHelp','false')).activeParameter,1);
    assert.equal((await ask('definition','take'))[0].uri,l.uri(h));
    const refs=await l.query('references',h,0,8,{context:{includeDeclaration:false}});
    assert.deepEqual(refs.map(x=>x.uri),[l.uri(f)]);
    const suggestions=await ask('completion','p.missing',2);
    assert(suggestions.some(x=>x.label==='row'&&x.textEdit.newText==='row'));
    assert.equal((await l.diag('src/detached.rs')).oneLsp.state,'incomplete');
    await l.change(f,2,body.replace('missing','row'));
    const invalid=await l.diag(f);
    await l.change(h,2,'pub fn take(x:i32,y:bool) {}');
    const valid=await l.diag(f,invalid.resultId);
    assert.equal(valid.kind,'full');
    assert.equal(valid.version,2);
    assert.deepEqual(valid.items.filter(d=>d.severity===1),[]);
    await l.change(h,3,l.read(h));
    assert((await l.diag(f)).items.some(d=>d.code==='E0308'));
    if (bad.oneLsp.state==='checked') {
      await l.change(f,3,'fn main(){let _ = Some(3).map(|s| s + true);}');
      const trait=await l.diag(f);
      assert.equal(trait.items.filter(x=>x.code==='E0277').length,1,JSON.stringify(trait));
    }
    await l.close(f);
    await l.close(h);
    assert.equal((await status()).rustAnalysis,undefined);
    await l.stop();
});

test('Rust references respect an empty semantic result and unsaved build cfg',
  {skip:process.env.ONE_LSP_TEST_RUST!=='1'},async t=>{
    const f='src/lib.rs', script='build.rs', extra='src/extra.rs';
    const l=await fixture(t,{
      'Cargo.toml':'[package]\nname="example"\nversion="0.1.0"\nedition="2021"\n',
      [f]:'pub fn pick() {}\n#[cfg(active)]\nmod extra;',
      [extra]:'pub fn run(){ crate::pick(); }',
      [script]:'fn main(){ if false { println!("cargo:rustc-cfg=active"); } }',
    },{languages:['rust'],indexMode:'onDemand'});
    await l.open(f);
    await l.open(script);
    const calls=async()=> (await l.query('references',f,0,8,{context:{includeDeclaration:false}}))
      .map(x=>[x.uri,x.range.start.line]);
    // The source exists on disk, but is outside the active module tree.
    // Keep the IDE's empty set even with incomplete build information.
    const before=await l.diag(f);
    assert.equal(before.oneLsp.reason,'rustGeneratedCode');
    assert(before.items.some(d=>d.code==='inactive_code'));
    assert.deepEqual(await calls(),[]);
    await l.change(script,2,'fn main(){ println!("cargo::rustc-cfg=active"); }');
    assert(!(await l.diag(f)).items.some(d=>d.code==='inactive_code'));
    assert.deepEqual(await calls(),[[l.uri(extra),0]]);
    await l.change(script,3,'fn main(){}');
    assert((await l.diag(f)).items.some(d=>d.code==='inactive_code'));
    assert.deepEqual(await calls(),[]);
    await l.stop();
});

test('Go editor operations respect UTF-16 and overlays without writing the file',async t=>{
  const f='demo.go';
  const l=await fixture(t,{'go.mod':mod,[f]:'package demo\ntype Point struct{}\nfunc use(x string,p *Point){}\nfunc f(){p:=&Point{};use("😀",p)}'},
    {languages:['go'],indexMode:'onDemand'});
  await l.open(f);
  const pos=l.read(f).split('\n')[3].lastIndexOf('p');
  assert.equal((await l.query('typeDefinition',f,3,pos))[0].range.start.line,1);
  assert.equal((await l.query('signatureHelp',f,3,pos)).activeParameter,1);
  assert.equal((await l.query('documentHighlight',f,3,pos)).length,2);
  const original=l.read(f);
  const edits=await l.send('textDocument/formatting',l.doc(f));
  assert.match(apply(original,edits),/use\("😀", p\)/);
  assert.equal(l.read(f),original);
  await l.change(f,2,apply(original,edits));
  assert.deepEqual(await l.send('textDocument/formatting',l.doc(f)),[]);
  await l.stop();
});

test('Document ranges and local highlights in all source languages',async t=>{
  const inputs=[
    ['go','a.go','package demo\nfunc selected() {\n selected()\n}\n'],
    ['java','A.java','class A { void selected(){\n selected();\n}\n}'],
    ['kotlin','A.kt','fun selected(){\n selected()\n}'],
    ['scala','B.scala','object B { def selected():Unit = {\n selected()\n}\n}'],
    ['rust','a.rs','fn selected(){\n selected();\n}'],
    ['c','a.c','void selected(void){\n selected();\n}'],
    ['cpp','b.cpp','void selected(){\n selected();\n}'],
    ['csharp','A.cs','class C { void selected(){\n selected();\n}\n}'],
    ['typescript','a.ts','function selected(){\n selected()\n}'],
    ['javascript','b.js','function selected(){\n "😀"; selected()\n}'],
    ['python','a.py','def selected():\n    selected()\n'],
    ['php','a.php','<?php\nfunction selected(){\n selected();\n}'],
    ['shellscript','a.sh','selected(){\n selected\n}'],
  ];
  const l=await fixture(t,{'go.mod':mod,...Object.fromEntries(inputs.map(([,file,src])=>[file,src]))},
    {languages:inputs.map(([lang])=>lang),indexMode:'onDemand'});
  for(const key of ['foldingRangeProvider','documentHighlightProvider','selectionRangeProvider'])assert(l.capabilities[key]);
  for(const [,file,src] of inputs) {
    await l.open(file);
    const prefix=src.slice(0,src.lastIndexOf('selected')).split('\n');
    const line=prefix.length-1, character=prefix.at(-1).length;
    const folds=await l.send('textDocument/foldingRange',l.doc(file));
    assert(folds.some(f=>f.startLine<line&&f.endLine>=line),file);
    const [sel]=await l.send('textDocument/selectionRange',{...l.doc(file),positions:[{line,character:character+1}]});
    assert.deepEqual(sel.range,{start:{line,character},end:{line,character:character+8}},file);
    assert(sel.parent,file);
    const hits=await l.query('documentHighlight',file,line,character+1);
    assert(hits.some(h=>h.range.start.line===line && h.range.start.character===character),file+JSON.stringify(hits));
    assert(hits.some(h=>h.range.start.line<line),file+JSON.stringify(hits));
  }
  await l.stop();
});

test('Rust database release across repeated opens and edits',
  {skip:process.env.ONE_LSP_TEST_RUST!=='1'||process.env.ONE_LSP_TEST_MEMORY!=='1'},async t=>{
    const f='src/lib.rs';
    const l=await fixture(t,{'Cargo.toml':'[package]\nname="memory"\nversion="0.1.0"\nedition="2021"\n',
      [f]:'pub fn value()->i32 { 1 }'}, {languages:['rust'],indexMode:'onDemand'});
    const status=()=>l.send('oneLsp/status',{});
    const active=[],released=[],rss=[],afterEdit=[],firstEdit=[],releaseSamples=[];
    const cycles=Number(process.env.ONE_LSP_RUST_MEMORY_CYCLES??4);
    assert(Number.isSafeInteger(cycles)&&cycles>=2,'expected at least two Rust memory cycles');
    for(let cycle=0;cycle<cycles;cycle++){
      await l.open(f);
      for(let i=0;i<30;i++){
        const error=i%2===0;
        await l.change(f,i+2,'pub fn value_'+cycle+'_'+i+'()->i32 { '+(error?'false':'1')+' }');
        const d=await l.diag(f);
        assert.equal(d.oneLsp.engine,'rust-analyzer');
        assert.equal(d.items.some(it=>it.code==='E0308'),error);
        if(i===0) firstEdit.push((await status()).rustHeapBytes);
      }
      // Keep the immediate samples too. The embedded database reclaims
      // replaced queries asynchronously, including while a file stays open.
      afterEdit.push((await status()).rustHeapBytes);
      await delay(850);
      const before=await status();
      assert.equal(before.rustAnalysis.files,1);
      active.push(before.rustHeapBytes);
      await l.close(f);
      // The engine releases its handle synchronously, but rust-analyzer's
      // ParseNodeDropper drains queued trees on a separate worker. Keep the
      // original 850 ms sample, then bound the time to reclaim live bytes.
      const start=performance.now();
      const samples=[];
      releaseSamples.push(samples);
      await delay(850);
      for (;;) {
        const after=await status();
        assert.equal(after.rustAnalysis,undefined);
        const bytes=after.rustHeapBytes||0;
        const ms=Math.round(performance.now()-start);
        samples.push({ms,bytes});
        if (bytes < 16*1024*1024) {
          released.push(bytes);
          rss.push(after.memoryBytes);
          break;
        }
        assert(ms<3500,'Rust heap did not settle: '+JSON.stringify(releaseSamples));
        await delay(150);
      }
      assert(released.at(-1)<active.at(-1),JSON.stringify({active,released}));
    }
    // Use live Rust bytes for the assertion. RSS includes code pages and
    // allocator arenas, which can move independently of the retained heap.
    t.diagnostic(JSON.stringify({active,released,rss,firstEdit,afterEdit,releaseSamples}));
    // Compare both in-use samples as well as the quiescent database.
    // Depending on background cleanup the first edit can be the larger one.
    const editHigh=firstEdit.map((bytes,i)=>Math.max(bytes,afterEdit[i]));
    for(const samples of [editHigh,active]){
      const baseline=Math.max(samples[0],samples[1]);
      assert(samples.every(bytes=>bytes-baseline<48*1024*1024),JSON.stringify(samples));
    }
    assert.equal(released.length,cycles);
    await l.stop();
});

test('JVM type definition follows a variable to the type declaration',async t=>{
  const name='Use.java',lib='Entity.java';
  const l=await fixture(t,{[name]:'package demo; class Use { Entity get(Entity e) { return e; } }',
    [lib]:'package demo; public class Entity {}'}, {languages:['java'],indexMode:'onDemand'});
  await l.open(name);
  const type=await l.query('typeDefinition',name,0,l.read(name).indexOf('return e')+7);
  assert.equal(type?.[0]?.uri,l.uri(lib));
  await l.stop();
});

for (const indexMode of ['preload','onDemand']) {
  test('Source signature follows aliases, nested calls, comments and unsaved versions '+indexMode,async t=>{
    const use='call.ts',lib='sum.ts';
    const first='export function sum(name: string, n: number): number { return n; }';
    const call='const result="😀"+compute("a,b", Math.max(1, 2) /*,*/);';
    const l=await fixture(t,{[lib]:first,[use]:'import {sum as compute} from "./sum"\n'+call},
      {languages:['typescript'],indexMode});
    await l.open(use);
    const ask=()=>l.query('signatureHelp',use,1,call.indexOf(' /*'));
    const initial=await ask();
    assert.equal(initial.activeParameter,1);
    assert.deepEqual(initial.signatures[0].parameters.map(p=>p.label),['name: string','n: number']);
    assert.doesNotMatch(initial.signatures[0].label,/return/);
    const hover=()=>l.query('hover',use,1,call.indexOf('compute'));
    const before = await hover();
    assert.match(before.contents,/\(alias\) function sum\(name: string, n: number\): number/);
    assert.deepEqual(before.range,{start:{line:1,character:call.indexOf('compute')},
      end:{line:1,character:call.indexOf('compute')+'compute'.length}});
    await l.open(lib);
    await l.change(lib,2,first.replace('n: number','n: bigint'));
    assert.equal((await ask()).signatures[0].parameters[1].label,'n: bigint');
    assert.match((await hover()).contents,/sum\(name: string, n: bigint\): number/);
    const param = await l.query('hover',lib,0,first.indexOf('name:'));
    assert.equal(param.contents,'(parameter) name: string');
    assert.equal(param.range.start.character,first.indexOf('name:'));
    assert.equal(await l.query('hover',use,1,call.indexOf('/*')+2),null);
    await l.close(lib);
    assert.deepEqual(await ask(),initial);
    assert.deepEqual(await hover(),before);
    await l.stop();
  });
}

for (const snapshot of [false,true]) for (const lang of ['typescript','javascript','java','kotlin','php','csharp','python']) {
  test('Session type checking follows unsaved dependencies in '+lang+' snapshot='+snapshot,async t=>{
    const [f,lib,caller,callee,correct,code] = {
      php:['Use.php','Helper.php','<?php declare(strict_types=1); namespace Demo;\necho "😀"; Helper::scale(n: "wrong");',
        '<?php namespace Demo; class Helper {public static function scale(?int $n) {}}',
        '<?php namespace Demo; class Helper {public static function scale(?string $n) {}}','php.argument'],
      csharp:['Use.cs','Helper.cs','namespace Demo.Tests;\nclass Use { void Run(){ string s="😀"; Helper.Scale(n: "wrong"); } }',
        'namespace Demo; public class Helper {public static void Scale(int n=1) {}}',
        'namespace Demo; public class Helper {public static void Scale(string n="") {}}','CS1503'],
      python:['use.py','helper.py','from helper import scale\n"😀"; scale(n="wrong")',
        'def scale(n: int | None): pass','def scale(n: str | None): pass','reportArgumentType'],
      typescript:['use.ts','helper.ts','import {scale} from "./helper";\n"😀"; scale("wrong");',
        'export function scale(x:number){}','export function scale(x:string){}','TS2345'],
      javascript:['use.js','helper.js','// @ts-check\nimport {scale} from "./helper";\n"😀"; scale("wrong");',
        '/** @param {number} x */\nexport function scale(x){}','/** @param {string} x */\nexport function scale(x){}','TS2345'],
      java:['Use.java','Helper.java','package demo;\nclass Use { void run(){ String s="😀"; Helper.scale("wrong"); } }',
        'package demo; class Helper { static void scale(int x){} }','package demo; class Helper { static void scale(String x){} }','jvm.argument'],
      kotlin:['Use.kt','Helper.kt','package demo\nfun run(){ val s="😀"; scale("wrong") }',
        'package demo\nfun scale(x:Int) {}','package demo\nfun scale(x:String) {}','jvm.argument'],
    }[lang];
    const l=await fixture(t,{[lib]:callee,[f]:caller},{languages:[lang],indexMode:'onDemand',snapshot});
    await l.open(f);
    const report=await l.diag(f);
    const d=report.items.find(x=>x.code===code);
    assert(d,JSON.stringify(report));
    assert.equal(d.severity,1);
    assert.equal(d.range.start.character,caller.split('\n').at(-1).indexOf('"wrong"'));
    assert.equal(report.oneLsp.state,'incomplete');
    assert.equal((await l.diag(f,report.resultId)).kind,'unchanged');
    await l.open(lib);
    await l.change(lib,2,correct);
    const clean=await l.diag(f,report.resultId);
    assert.equal(clean.kind,'full');
    assert.deepEqual(clean.items,[]);
    await l.close(lib);
    assert.equal((await l.diag(f)).resultId,report.resultId);
    await l.stop();
  });
}
test('TS reads only the selected workspace, honors paths, null checking and JS suppression',async t=>{
  const files={'tsconfig.json':'{"compilerOptions":{"paths":{"@lib/*":["./lib/*"]},"strictNullChecks":true}}',
      'lib/types.ts':'export type Box<T> = {value:T};',
      'use.ts':'import {Box} from "@lib/types";\nconst b: Box<number> = {value:null};',
      'skip.js':'// @ts-nocheck\n/** @type {number} */ let x="wrong";'};
  const l=await fixture(t,files,{languages:['typescript','javascript'],indexMode:'onDemand'});
  const report=await l.diag('use.ts');
  assert(report.items.some(d=>d.code==='TS2322'),JSON.stringify(report));
  assert.deepEqual((await l.diag('skip.js')).items,[]);
  await l.open('tsconfig.json');
  await l.change('tsconfig.json',2,files['tsconfig.json'].replace('true','false'));
  assert.deepEqual((await l.diag('use.ts')).items,[]);
  await l.stop();
});
test('Embedded rustc checks moves through crate metadata and respects unsaved fixes',
  {skip:process.env.ONE_LSP_TEST_BORROW!=='1'}, async t=>{
    const f='app/src/main.rs',lib='lib/src/lib.rs';
    const code='fn main(){let s=String::from("😀"); helper::take(s);drop(s);}';
    const l=await fixture(t,{
      'app/Cargo.toml':'[package]\nname="app"\nversion="0.1.0"\nedition="2021"\n[dependencies]\nhelper={path="../lib"}',
      'lib/Cargo.toml':'[package]\nname="helper"\nversion="0.1.0"\nedition="2021"',
      [f]:code,[lib]:'pub fn take(x:String){}'
    },{languages:['rust'],indexMode:'onDemand'});
    await l.open(f);
    const report=await l.diag(f);
    assert.equal(report.oneLsp.borrowCheck,'rustc',JSON.stringify(report));
    assert(report.items.some(d=>d.code==='E0382' && d.range.start.character===code.lastIndexOf('s')),JSON.stringify(report));
    await l.change(f,2,code.replace('take(s)','take(s.clone())'));
    assert(!(await l.diag(f)).items.some(d=>d.code==='E0382'));
    await l.change(f,3,'fn main(){let mut x=0;let a=&mut x;let b=&mut x;*a=1;*b=2;}');
    assert((await l.diag(f)).items.some(d=>d.code==='E0499'));
    assert.equal((await l.send('oneLsp/status',{})).pid,l.pid);
    await l.stop();
});
test('Rust resolves a pinned crates.io dependency offline and rechecks lock overlays',
  {skip:process.env.ONE_LSP_TEST_CARGO_CACHE!=='1'},async t=>{
    const f='src/main.rs';
    const lock='version=4\n[[package]]\nname="demo"\nversion="0.1.0"\ndependencies=["itoa"]\n[[package]]\nname="itoa"\nversion="1.0.19"\nsource="registry+https://github.com/rust-lang/crates.io-index"\nchecksum="3bd1574e617a9a6c1f8f8181bd7e841e1f20e4277607ef28945765188d6284d4"\n';
    const code='fn main(){let _=digits::Buffer::new();}';
    const l=await fixture(t,{'Cargo.lock':lock,'Cargo.toml':'[workspace.package]\nversion="0.1.0"\nedition="2021"\n[workspace.dependencies]\ndigits={package="itoa",version="1"}\n[package]\nname="demo"\nversion.workspace=true\nedition.workspace=true\n[dependencies]\ndigits.workspace=true',[f]:code},{languages:['rust'],indexMode:'onDemand'});
    const diag=await l.diag(f);
    assert.notEqual(diag.oneLsp.reason,'rustDependenciesUnavailable',JSON.stringify(diag));
    const def=await l.query('definition',f,0,code.indexOf('Buffer'));
    assert.match(def[0]?.uri||'',/itoa-1\.0\.19\/src\/lib.rs$/);
    if (process.env.ONE_LSP_TEST_BORROW==='1') {
      await l.open(f);
      await l.change(f,2,'fn main(){let mut b=digits::Buffer::new(); let s=String::from(b.format(5));drop(s);drop(s);}');
      const moved=await l.diag(f);
      assert.equal(moved.oneLsp.borrowCheck,'rustc',JSON.stringify(moved));
      assert(moved.items.some(d=>d.code==='E0382'),JSON.stringify(moved));
    }
    await l.open('Cargo.lock');
    await l.change('Cargo.lock',2,lock.replace('3bd15','9bd15'));
    assert.equal((await l.diag(f)).oneLsp.reason,'rustDependenciesUnavailable');
    await l.stop();
});
test('In-process Rust macro expansion uses the submitted proc-macro source only',
  {skip:process.env.ONE_LSP_TEST_RUST!=='1'},async t=>{
    const f='app/src/main.rs',lib='generate/src/lib.rs';
    const code='use generate::{Hello,answer,keep};\n#[derive(Hello)]\nstruct World;\n#[keep]\nfn run() -> i32 { answer!() }\nfn main(){let n:i32=World::hello();}';
    const source=`use proc_macro::TokenStream;
#[proc_macro_derive(Hello)]
pub fn hello(input:TokenStream)->TokenStream{
  let ast = parse_macro_input!(input as DeriveInput);
  let name = ast.ident;
  quote! { impl #name { pub fn hello() -> i32 { 42 } } }.into()
}
#[proc_macro]
pub fn answer(_:TokenStream)->TokenStream { "42".parse().unwrap() }
#[proc_macro_attribute]
pub fn keep(_:TokenStream,item:TokenStream)->TokenStream { item }
`;
    const l=await fixture(t,{
      'app/Cargo.toml':'[package]\nname="app"\nversion="0.1.0"\nedition="2021"\n[dependencies]\ngenerate={path="../generate"}',
      'generate/Cargo.toml':'[package]\nname="generate"\nversion="0.1.0"\nedition="2021"\n[lib]\nproc-macro=true',
      [f]:code,[lib]:source,
    },{languages:['rust'],indexMode:'onDemand'});
    const expand=(line,name)=>l.send('oneLsp/expandMacro',l.point(l.uri(f),{line,character:code.split('\n')[line].indexOf(name)+1}));
    const derive=await expand(1,'Hello');
    assert.match(derive?.expansion||'',/impl World[\s\S]*fn hello/,JSON.stringify(derive));
    assert.match((await expand(4,'answer'))?.expansion||'',/42/);
    assert.match((await expand(3,'keep'))?.expansion||'',/fn run/);
    const diag=await l.diag(f);
    assert(!diag.items.some(d=>/unresolved.*hello|no.*hello.*found/i.test(d.message)),JSON.stringify(diag));
    await l.open(lib);
    await l.change(lib,2,source.replace('"42"','"57"'));
    assert.match((await expand(4,'answer'))?.expansion||'',/57/);
    await l.change(lib,3,source.replace('"42".parse()', 'do_something(); "33".parse()'));
    assert.doesNotMatch((await expand(4,'answer'))?.expansion||'',/33|57/);
    await l.stop();
});

test('Type checkers release per-request state across edits and close',
  {skip:process.env.ONE_LSP_TEST_MEMORY!=='1'},async t=>{
    const files={
      'use.ts':'function f(n:number){} f(7);',
      'use.js':'/** @param {number} n */\nfunction f(n){} f(7);',
      'Use.java':'class Use { void f(int n){} void use(){f(7);} }',
      'Use.kt':'fun f(n:Int){}\nfun use(){f(7)}',
    };
    const l=await fixture(t,files,{languages:['typescript','javascript','java','kotlin'],indexMode:'onDemand'});
    const samples=[];
    for(let cycle=0;cycle<4;cycle++){
      for(const [name,text] of Object.entries(files)){
        await l.open(name);
        for(let i=0;i<10;i++){
          const wrong=i%2===0;
          await l.change(name,i+2,text.replace('7',wrong?'"wrong"':'7')+' // '+cycle+'-'+i);
          const d=await l.diag(name);
          assert.equal(d.items.some(x=>x.severity===1),wrong,JSON.stringify({name,d}));
        }
        await l.close(name);
      }
      const status=await l.send('oneLsp/status',{});
      assert.equal(status.pid,l.pid);
      samples.push(status.memoryBytes);
    }
    t.diagnostic('160 edits, memory bytes '+JSON.stringify(samples));
    // RSS includes reclaimable Go arenas. Catch sustained large growth,
    // without requiring the allocator to return pages at every didClose.
    assert(Math.max(...samples.slice(2))-Math.max(...samples.slice(0,2))<64*1024*1024);
    await l.stop();
});
for(const [lang,f,header] of [['cpp','use.cpp','api.hpp'],['c','use.c','api.h']]){
  test('Header argument types follow unsaved edits '+lang,async t=>{
    const decl='int scale(int x);\nint valid(const char *s);\n';
    const template=lang==='cpp'?'template<class T> T identity(T x){return x;}\n':'';
    const more=lang==='cpp'?' + identity<int>("bad")':'';
    const l=await fixture(t,{[header]:decl+template,[f]:`#include "${header}"\nint f(){return scale("bad") + valid("ok")${more};}`},{languages:[lang],indexMode:'onDemand'});
    const report=await l.diag(f);
    assert.equal(report.items.filter(d=>d.code==='native.argument').length,lang==='cpp'?2:1,JSON.stringify(report));
    await l.open(header);
    await l.change(header,2,decl.replace('int x','const char *x')+template);
    assert.equal((await l.diag(f,report.resultId)).items.length,lang==='cpp'?1:0);
    await l.stop();
  });
}
