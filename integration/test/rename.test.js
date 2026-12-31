const {test} = require('node:test');
const assert = require('node:assert/strict');
const {fixture, apply} = require('./edit-fixture');

// Use real requests on a fresh session, with the declaration closed and the
// caller changed in memory. No preceding navigation warms up the index.
const projects = {
  go: ['helper.go', 'package demo\nfunc Scale() int {return 1}', 'use.go', 'package demo\nfunc Use() int {return Scale()}', {'go.mod': 'module example.org/demo\n\ngo 1.24\n'}],
  java: ['Helper.java', 'package demo; public class Helper { public static int scale(){return 1;} }', 'Use.java', 'package demo; class Use {int run(){return Helper.scale();}}'],
  kotlin: ['Helper.kt', 'package demo\nfun scale(): Int = 1', 'Use.kt', 'package demo\nfun use(): Int = scale()'],
  scala: ['Helper.scala', 'package demo\nobject Helper { def scale(): Int = 1 }', 'Use.scala', 'package demo\nobject Use { def run(): Int = Helper.scale() }'],
  javascript: ['helper.js', 'export function scale(){ return 1; }', 'use.jsx', "import { scale } from './helper';\nexport const use = <p>{scale()}</p>;"],
  typescript: ['helper.ts', 'export function scale(): number {return 1;}', 'use.tsx', "import { scale } from './helper';\nexport const use = <p>{scale()}</p>;"],
  python: ['helper.py', 'def scale(): return 1', 'use.py', 'from helper import scale\nresult = scale()'],
  c: ['helper.h', 'static inline int scale(void){return 1;}', 'use.c', '#include "helper.h"\nint use(void){return scale();}'],
  cpp: ['helper.hpp', 'template<class T> T scale(T n) {return n;}', 'use.cpp', '#include "helper.hpp"\nint use(){return scale<int>(3);}'],
  csharp: ['Helper.cs', 'namespace Demo {public class Helper {public static int Scale(){return 1;}}}', 'Use.cs', 'namespace Demo {class Use {int Run(){return Helper.Scale();}}}'],
  php: ['Helper.php', '<?php namespace Demo; class Helper {public static function scale(){return 1;}}', 'use.php', '<?php namespace Demo; require_once "Helper.php";\n$x=Helper::scale();'],
  rust: ['src/helper.rs', 'pub fn scale() -> i32 { 1 }', 'src/lib.rs', 'mod helper;\npub fn run() -> i32 { helper::scale() }', {'Cargo.toml':'[package]\nname="demo"\nversion="0.1.0"\nedition="2021"'}],
  shellscript: ['helper.sh', 'scale() { echo 1; }', 'use.sh', '#!/bin/bash\nsource ./helper.sh\nscale'],
};

for (const [language, [target, source, file, caller, extra]] of Object.entries(projects)) {
  test('F2 from unsaved ' + language + ' caller to closed definition', async t => {
    const docs = {[target]:source, [file]:caller};
    const l = await fixture(t, {...docs,...extra}, {indexMode:'onDemand', languages:[language]});
    assert(l.capabilities.renameProvider.prepareProvider);
    await l.open(file,1);
    docs[file]='\n'+caller+'\n';
    await l.change(file,8,docs[file]);
    const name = source.includes('Scale') ? 'Scale' : 'scale';
    const newName = name+'ByTwo';
    const lines = docs[file].split('\n');
    const line = lines.findLastIndex(s=>s.includes(name));
    const character = lines[line].lastIndexOf(name);
    const request = (method,args)=>l.query(method,file,line,character+1,args);
    const start = {line,character};
    assert.deepEqual(await request('prepareRename'), {
      placeholder:name,range:{start,end:{line,character:character+name.length}},
    });
    await assert.rejects(request('rename',{newName:'2a b'}));
    assert.deepEqual((await request('rename',{newName:name})).documentChanges,[]);
    const {documentChanges} = await request('rename',{newName});
    assert.deepEqual(documentChanges.map(x=>x.textDocument.uri).sort(),Object.keys(docs).map(l.uri).sort());
    for (const {textDocument,edits} of documentChanges) {
      const path = textDocument.uri===l.uri(file)?file:target;
      assert.equal(textDocument.version,path===file?8:null);
      assert.equal(apply(docs[path],edits),docs[path].replaceAll(name,newName));
    }
    assert.equal(l.read(file),caller);
    assert.equal(l.read(target),source);
    await l.stop();
  });
}

test('JVM rename traverses KTS, import aliases and Java method references', async t=>{
  const marked = {
    'Helper.java': 'package demo; public class Helper {public static int @scale(int n){return n;}}',
    'Use.java': 'package demo; class Use {java.util.function.IntUnaryOperator f=Helper::@scale;}',
    'Use.kt': 'package client\nimport demo.Helper.@scale as twice\nfun run() = twice(2)',
    'Use.scala': 'package client\nimport demo.Helper.{@scale => twice}\nobject Use2 { def run(): Int = twice(2) }',
    'build.gradle.kts': 'import demo.Helper.@scale\nval size = @scale(3) // scale',
  };
  const files=Object.fromEntries(Object.entries(marked).map(([name,text])=>[name,text.replaceAll('@','')]));
  const l=await fixture(t,files,{languages:['java','scala','kotlin'],indexMode:'onDemand',versionedEdits:false});
  const rename=newName=>l.query('rename','Helper.java',0,files['Helper.java'].indexOf('scale'),{newName});
  await assert.rejects(rename('fun')); // legal in Java, reserved in Kotlin
  const {changes}=await rename('twiceAsBig');
  assert.deepEqual(Object.keys(changes).sort(),Object.keys(files).map(l.uri).sort());
  for (const [name,text] of Object.entries(marked)) {
    assert.equal(apply(files[name],changes[l.uri(name)]),text.replaceAll('@scale','twiceAsBig'));
  }
  await l.stop();
});

test('rename requires fresh inputs, uses open text and rejects conflicts',async t=>{
  const files={'a.py':'def scale(): return 1\ndef clash(): return 2', 'b.py':'from a import scale\nscale()', 'c.py':'x=1'};
  const l=await fixture(t,files,{languages:['python'],indexMode:'preload'});
  const rename=newName=>l.query('rename','b.py',1,0,{newName});
  for(const name of ['clash','class','', 'a.b', 'x\npass']) await assert.rejects(rename(name));
  l.write('c.py','from a import scale\nscale()');
  await assert.rejects(rename('scaled'),/changed since indexing/);
  await l.open('c.py',5);
  assert.equal((await rename('scaled')).documentChanges.length,3);
  await l.change('c.py',6,'# 😀 scale()');
  assert.equal((await rename('scaled')).documentChanges.length,2);
  l.write('a.py','def other(): return 2');
  await assert.rejects(rename('scaled'),/changed since indexing/);
  await l.stop();
});

test('disabled language, virtual file, comment, configuration and snapshot are not editable',async t=>{
  const files={'x.kt':'// dummy\nfun sample() {}','y.py':'def sample(): return 1', 'pom.xml':'<project/>'};
  for (const snapshot of [false,true]) {
    const l=await fixture(t,files,{languages:['kotlin'],indexMode:'onDemand',snapshot});
    for (const uri of [l.uri('y.py'),l.uri('x.kt'),l.uri('pom.xml'),'one-lsp:/sources/library/Lib.kt']) {
      const args=l.point(uri,{line:0,character:4});
      if(!snapshot) assert.equal(await l.send('textDocument/prepareRename',args),null);
      await assert.rejects(l.send('textDocument/rename',{...args,newName:'changed'}),{code:snapshot?-32601:-32803});
    }
    await l.stop();
  }
});

test('project inputs acknowledge editor versions without counting as Kotlin',async t=>{
  const files={'tsconfig.json':'{}','jsconfig.json':'{}','Cargo.toml':'[workspace]','Cargo.lock':'version = 4'};
  const l=await fixture(t,files,{languages:['typescript','rust'],indexMode:'onDemand'});
  for (const name of Object.keys(files)) {
    await l.open(name,9);
    const stats=await l.send('oneLsp/status',l.doc(name));
    assert.equal(stats.version,9);
    assert.equal(stats.indexMemory.kotlin.estimatedBytes,0);
    assert(stats.indexMemory.buildInputs.estimatedBytes>0);
  }
  await l.stop();
});
