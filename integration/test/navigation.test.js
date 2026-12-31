const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { connect } = require('./rpc-client');

const {cases, languages, position, unmark} = require('./navigation-cases');

function directory(t) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'one-lsp-nav-'));
  t.after(() => fs.rmSync(dir, {recursive: true, force: true}));
  return dir;
}
async function fixture(t, options) {
  const root = directory(t);
  for (const [,from, use, to, target] of cases) {
    for (const [name, src] of [[from,use],[to,target]]) {
      const file = path.join(root, name);
      fs.mkdirSync(path.dirname(file), { recursive:true });
      fs.writeFileSync(file, unmark(src));
    }
  }
  fs.writeFileSync(path.join(root,'unrelated.py'), 'def greet(): pass');
  fs.writeFileSync(path.join(root,'unrelated.h'), 'int hello(void);');
  return connect(t,root,{languages, indexMode:'onDemand', onProgress: () => {}, ...options});
}

for (const snapshot of [false,true]) {
  test((snapshot ? 'snapshot' : 'workspace') + ' resolves eight language IDs with precise definitions and callers',async t => {
    const cacheDir = directory(t);
    for (const warm of snapshot ? [false] : [false,true]) {
      const {send,point,uri,stop} = await fixture(t,{snapshot,cacheDir});
      const status = () => send('oneLsp/status',{});
      assert.equal((await status()).loaded,0);
      for (const [id, from, use, to, target, name] of cases) {
        const query = point(uri(from),position(use));
        const start = position(target);
        const end = {...start,character:start.character+name.length};
        const defs = await send('textDocument/definition',query);
        assert.deepEqual(defs,[{uri:uri(to),range:{start,end}}],from);
        if (from==='view.jsx') assert.equal((await status()).loaded,2);
        const refs = await send('textDocument/references',{...point(uri(to),start),context:{includeDeclaration:false}});
        assert(refs.some(r=>r.uri===uri(from) && r.range.start.line===query.position.line &&
          r.range.start.character===query.position.character),from+' missing reference '+JSON.stringify(refs));
        assert(!refs.some(r=>r.uri.includes('unrelated')),from);
        if (!snapshot) {
          const mem = (await status()).indexMemory[id];
          assert(mem.files>0 && mem.estimatedBytes>0, id);
          const syms = await send('textDocument/documentSymbol',{textDocument:{uri:uri(to)}});
          assert(syms.length,to);
        }
      }
      const info = await status();
      assert.equal(info.loaded, cases.length*2+2);
      if (!snapshot) assert.equal(info.cache.files.hits,warm?info.loaded:0);
      await stop();
    }
  });
}

test('language opt-in, edits, watcher deletion and close restore the correct target',async t=>{
  const {root,send,point,uri,notify,stop}=await fixture(t,{languages:['python']});
  const [,from,use,to,target] = cases.find(c=>c[0]==='python');
  const jump = () => send('textDocument/definition',point(uri(from),position(use)));
  assert.equal((await jump())[0].uri,uri(to));
  const s = await send('oneLsp/status',{});
  assert.equal(s.discovered,5);
  assert.equal(s.loaded,2);
  const js = {uri:uri('lib.js'),text:'export function label(){}',version:1};
  await notify('textDocument/didOpen',{textDocument:js});
  assert.equal((await send('oneLsp/status',{textDocument:js})).state,'unsupported');
  const textDocument = {uri:uri(to),text:'\n'+unmark(target),version:1};
  await notify('textDocument/didOpen',{textDocument});
  assert.equal((await jump())[0].range.start.line,1);
  fs.unlinkSync(path.join(root,to));
  await notify('workspace/didChangeWatchedFiles',{changes:[{uri:uri(to),type:3}]});
  assert.equal((await jump())[0].range.start.line,1);
  await notify('textDocument/didClose',{textDocument});
  assert.deepEqual(await jump(),[]);
  await stop();
});

for (const snapshot of [false, true]) {
  test((snapshot ? 'snapshot' : 'workspace') + ' defers namespace expansion until a qualified name is needed', async t => {
    const root = directory(t);
    const cs = 'using Demo; class Program { int Run(int x) { return Tools.Add(x); } }';
    const php = "<?php require_once 'helpers.php'; use Lib\\Api; greet(); Api::run();";
    const files = {
      'Program.cs': cs,
      'Tools.cs': 'namespace Demo; class Tools { public static int Add(int n) => n+1; }',
      'app.php': php,
      'helpers.php': '<?php function greet() {}',
      'Api.php': '<?php namespace Lib; class Api {public static function run(){}}',
    };
    for (const [name, text] of Object.entries(files)) fs.writeFileSync(path.join(root,name),text);
    const { send, point, uri, stop } = await connect(t,root,{
      snapshot, indexMode:'onDemand', languages:['csharp','php'], onProgress:()=>{},
    });
    async function check(from, token, to, count) {
      const character = files[from].lastIndexOf(token);
      assert(character >= 0);
      const defs = await send('textDocument/definition',point(uri(from), {line:0,character}));
      assert.deepEqual(defs.map(d=>d.uri), [uri(to)], token);
      assert.equal((await send('oneLsp/status',{})).loaded, count, token);
    }
    await check('Program.cs','x','Program.cs',1);
    await check('Program.cs','Add','Tools.cs',2);
    await check('app.php','helpers.php','helpers.php',4);
    await check('app.php','greet','helpers.php',4);
    await check('app.php','run','Api.php',5);
    await stop();
  });
}

for (const snapshot of [false,true]) {
  test((snapshot ? 'snapshot' : 'workspace')+' selects named callers without losing aliases, includes or ambiguity', async t=>{
    const root = directory(t);
    const files = {
      'base.py': 'def greet(): pass',
      'bridge.py': 'from .base import greet as welcome',
      'app.py': 'from bridge import welcome as run\nrun()',
      'later.py': 'from bridge import another\nanother()',
      'A.cs': 'namespace Lib; class Box { public static int Value() => 1; }',
      'B.cs': 'using Other = Lib.Box; class B { int Test() => Other.Value(); }',
      'C.cs': 'namespace Lib; class Alt {}',
      'D.cs': 'namespace Lib; class Alt {}',
      'Test.cs': 'using Lib; class Test { Alt item; }',
      'tools.php': '<?php namespace P; class Box {}',
      'run.php': '<?php use P\\Box as Alias; new Alias();',
      'tools.sh': 'exported() { echo yes; }',
      'pass.sh': '. ./tools.sh',
      'app.sh': '. ./pass.sh\nexported',
      'cmd.cmake': 'function(RunTask)\nendfunction()',
      'CMakeLists.txt': 'include(cmd)\nrUntASk()',
    };
    for (const [name, text] of Object.entries(files)) fs.writeFileSync(path.join(root,name),text);
    for (const ext of ['cs','py','php','sh','cmake']) {
      for (let i=0;i<35;i++) fs.writeFileSync(path.join(root,'other'+i+'.'+ext),'');
    }
    const {send,point,uri,stop,notify} = await connect(t,root,{
      snapshot,indexMode:'onDemand',languages:['python','csharp','php','shellscript','cpp'],onProgress:()=>{},
    });
    const at = (name,token) => {
      const lines=files[name].split('\n');
      const line=lines.findLastIndex(l=>l.includes(token));
      return point(uri(name),{line,character:lines[line].lastIndexOf(token)});
    };
    const refs = (name,token) => send('textDocument/references',{...at(name,token),context:{includeDeclaration:false}});
    const jump = (name,token) => send('textDocument/definition',at(name,token));
    for (const [to,name,from,token] of [
      ['base.py','greet','app.py','run'], ['A.cs','Value','B.cs','Value'],
      ['tools.php','Box','run.php','Alias'], ['tools.sh','exported','app.sh','exported'],
      ['cmd.cmake','RunTask','CMakeLists.txt','rUntASk'],
    ]) {
      const expected = await refs(to,name);
      const use = at(from,token);
      assert(expected.some(r=>r.uri===uri(from) && r.range.start.line===use.position.line &&
        r.range.start.character===use.position.character),from+' '+JSON.stringify(expected));
      assert.deepEqual(await jump(from,token),[{uri:uri(to), range:{
        start:at(to,name).position,end:{line:0,character:at(to,name).position.character+name.length},
      }}],name);
      assert.deepEqual(await refs(from,token),expected);
    }
    assert.deepEqual(await jump('Test.cs','Alt'),[]);
    if (!snapshot) {
      await notify('textDocument/didOpen',{textDocument:{uri:uri('bridge.py'),version:1,
        text:'from .base import greet as another'}});
      const changed = await refs('base.py','greet');
      assert(changed.some(r=>r.uri===uri('later.py')) && !changed.some(r=>r.uri===uri('app.py')));
      await notify('textDocument/didClose',{textDocument:{uri:uri('bridge.py')}});
      const restored = await refs('base.py','greet');
      assert(restored.some(r=>r.uri===uri('app.py')) && !restored.some(r=>r.uri===uri('later.py')));
      fs.writeFileSync(path.join(root,'other0.cs'),files['A.cs']);
      await notify('workspace/didChangeWatchedFiles',{changes:[{uri:uri('other0.cs'),type:2}]});
      assert.deepEqual(await jump('B.cs','Value'),[]);
    }
    assert((await send('oneLsp/status',{})).loaded <= Object.keys(files).length+1);
    await stop();
  });
}
