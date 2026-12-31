const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { connect } = require('./rpc-client');

async function setup(t, files, snapshot = false, indexMode = 'onDemand') {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'one-lsp-demand-'));
  if (snapshot) t.after(() => fs.rmSync(root, {recursive: true, force: true}));
  function write(name, text) {
    const file = path.join(root, name);
    fs.mkdirSync(path.dirname(file), {recursive:true});
    fs.writeFileSync(file, text);
  }
  for (const [name, text] of Object.entries(files)) write(name, text);
  const progress = [], work = [];
  const languages = Object.keys(files).some(f => /\.py$/.test(f)) ? ['python'] :
    Object.keys(files).some(f => /\.[jt]sx?$/.test(f))
    ? ['go', 'java', 'kotlin', 'typescript', 'javascript'] : undefined;
  const s = await connect(t, root, { snapshot, indexMode, languages,
    onProgress: p => progress.push(p), onWork: p => work.push(p) });
  const caps = s.capabilities.experimental;
  assert.equal(caps.indexStatusVersion, 1);
  assert.equal(caps.oneLspIndexStatus, true);
  assert.equal(caps.indexMode, indexMode);
  assert.equal(!!caps.oneLspSnapshotFiles, snapshot);
  assert.equal(!!caps.oneLspGitBlobs, snapshot);
  const status = async () => {
    const result = await s.send('oneLsp/status', {});
    assert(result.seq > progress.at(-1).seq);
    assert(progress.every((p,i) => p.seq > (progress[i-1]?.seq ?? 0)));
    assert(progress.every(p => p.phase !== 'discover' || p.coverage !== 'complete'));
    return result;
  };
  const point = (file, line, character) => s.point(s.uri(file), {line,character});
  const first = await status();
  assert.equal(first.indexMode, indexMode);
  assert.equal(progress.at(-1).phase,'ready');
  assert.equal(first.discovered, Object.keys(files).filter(n => /\.(?:go|kts?|java|[tj]sx?|py)$/.test(n)).length);
  if (indexMode==='onDemand') {
    assert.equal(first.loaded,0);
    assert.equal(first.files,0);
    assert.equal(first.coverage,'partial');
    assert.equal(first.cache.files.misses,0);
    assert(!progress.some(p => ['dependencies','jars','sources'].includes(p.phase)));
  }
  return {...s, progress, work, status, write, point};
}

const main = 'package app\nimport "demo/lib"\nfunc Run(){ lib.Value() }\n';
const go = {
  'go.mod': 'module demo\n\ngo 1.22\n',
  'app/main.go': main,
  'app/sibling.go': 'package app\nfunc Sibling(){}',
  'app/test_test.go': 'package app\nfunc TestSibling(){}',
  'lib/value.go': 'package lib\nfunc Value(){}',
  'other/caller.go': main.replace('package app','package other'),
  'unused/Unused.kt': 'class Unused',
};
for (const snapshot of [false, true]) {
  const kind = snapshot ? 'snapshot' : 'workspace';
  test(kind+' loads Go forward dependencies, then unopened callers with real progress', async t => {
    const files = {...go};
    for (let i=0;i<250;i++) files['unrelated/p'+i+'/q.go']='package q\n';
    const {send,notify,point,uri,status,work,progress,stop} = await setup(t,files,snapshot);
    await notify('textDocument/didOpen',{textDocument:{uri:uri('app/main.go'),version:1,text:main}});
    if (!snapshot) {
      await send('textDocument/codeLens',point('app/main.go',0,0));
      await send('textDocument/documentSymbol',point('app/main.go',0,0));
    }
    assert.equal((await status()).loaded,1);
    const query = point('app/main.go',2,18);
    const defs = await send('textDocument/definition',{...query,workDoneToken:0});
    assert.equal(defs[0]?.uri,uri('lib/value.go'));
    assert.equal((await status()).loaded,3);
    assert.equal(work[0].token,0);
    assert.equal(work[0].value.kind,'begin');
    assert.equal(work.at(-1).value.kind,'end');
    assert(progress.some(p => p.phase==='loading'));
    assert.equal(progress.at(-1).coverage,'partial');
    const refs = await send('textDocument/references',{...query,context:{includeDeclaration:false},workDoneToken:'refs'});
    assert.deepEqual(refs.map(r=>r.uri).sort(), ['app/main.go','other/caller.go'].map(uri));
    assert.equal(work.at(-1).token,'refs');
    assert.equal(work.at(-1).value.kind,'end');
    assert(progress.some(p=>p.phase==='expanding'));
    assert.equal((await status()).loaded,255);
    if (!snapshot) {
      assert((await send('workspace/symbol',{query:'Unused'})).some(s=>s.name==='Unused'));
      assert.equal((await status()).coverage,'complete');
    }
    await stop();
  });
  test(kind+' follows JVM package hints and falls back for nonstandard Kotlin files', async t => {
    const {send,point,uri,status,stop} = await setup(t,{
      'app/Main.kt': 'package app\nimport lib.Box\nfun f()=Box.get()\n',
      'lib/Box.java':'package lib;\npublic class Box { public static String get(){ return ""; } }',
      'extra/Other.kt': 'package extra\nimport odd.value as alias\nval x = alias()\n',
      'strange/Any.kt':'package odd\nfun value()=1\n',
      'unused/Unused.go':'package unused\n',
    },snapshot);
    const jump = (name,line,col) => send('textDocument/definition',point(name,line,col));
    assert.equal((await jump('app/Main.kt',2,13))[0]?.uri,uri('lib/Box.java'));
    assert.equal((await status()).loaded,2);
    assert.equal((await jump('extra/Other.kt',1,13))[0]?.uri,uri('strange/Any.kt'));
    assert.equal((await status()).loaded,4);
    await stop();
  });
  test(kind+' explicit preload remains available', async t => {
    const {status,stop}=await setup(t,go,snapshot,'preload');
    assert.equal((await status()).coverage,'complete');
    await stop();
  });
}

test('workspace watchers keep cold files cold, respect edits and invalidate moved definitions', async t => {
  const {send,notify,uri,root,status,write,point,stop} = await setup(t,go);
  const watch = (name,type) => notify('workspace/didChangeWatchedFiles',{ changes:[{uri:uri(name),type}] });
  const def=()=>send('textDocument/definition',point('app/main.go',2,19));
  await watch('other/caller.go',2);
  assert.equal((await status()).loaded,0);
  assert.equal((await def())[0]?.uri,uri('lib/value.go'));
  const name='lib/value.go';
  await notify('textDocument/didOpen',{textDocument:{uri:uri(name),version:1,text:'package lib\n\nfunc Value(){}'}});
  write(name,'package lib\n\n\nfunc Value(){}');
  await watch(name,2);
  assert.equal((await def())[0].range.start.line,2);
  await notify('textDocument/didClose',{textDocument:{uri:uri(name)}});
  assert.equal((await def())[0].range.start.line,3);
  fs.renameSync(path.join(root,name),path.join(root,'lib/moved.go'));
  await watch(name,3);
  assert.deepEqual(await def(),[]);
  await watch('lib/moved.go',1);
  assert.equal((await def())[0]?.uri,uri('lib/moved.go'));
  const result = await send('oneLsp/rescan',{});
  assert.equal(result.coverage,'complete');
  assert.equal((await def())[0]?.uri,uri('lib/moved.go'));
  await stop();
});

test('snapshot follows relative TypeScript re-exports and restricts references to that language', async t => {
  const {send,point,uri,status,stop}=await setup(t,{
    'use.tsx':"import {greet} from './barrel.js'\ngreet()",
    'barrel.ts':"export {greet} from './core'",
    'core/index.ts':"export function greet(){}",
    'other.ts':"import {greet} from './core'\ngreet()",
    'other.go':'package other',
  },true);
  const p=point('use.tsx',1,1);
  assert.equal((await send('textDocument/definition',p))[0]?.uri,uri('core/index.ts'));
  assert.equal((await status()).loaded,3);
  assert((await send('textDocument/references',p)).some(l=>l.uri===uri('other.ts')));
  assert.equal((await status()).loaded,4);
  await stop();
});

test('snapshot resolves local go.work, replace and vendor imports from the manifest', async t => {
  for (const mode of ['work','replace','vendor']) {
    const dir = mode === 'vendor' ? 'app/vendor/sample.org/lib' : 'library';
    const files = {
      'app/go.mod': 'module sample.org/app\n\ngo 1.22\n' +
        (mode === 'replace' ? '\nreplace sample.org/lib => ../library\n' : ''),
      'app/main.go':'package app\nimport "sample.org/lib"\nfunc Run(){ lib.Value() }',
      [dir + '/api.go']:'package lib\nfunc Value(){}',
      'elsewhere/unrelated.go':'package unrelated',
    };
    if (mode === 'work') {
      files['go.work']='go 1.22\nuse (\n ./app\n ./library\n)\n';
      files['library/go.mod']='module sample.org/lib\n\ngo 1.22\n';
    }
    const {send,point,uri,status,stop}=await setup(t,files,true);
    const got=await send('textDocument/definition',point('app/main.go',2,18));
    assert.equal(got[0]?.uri,uri(dir+'/api.go'),mode);
    assert.equal((await status()).loaded,2);
    await stop();
  }
});

test('adding a formerly unresolved vendor package invalidates its checked caller', async t => {
  const {send,notify,write,point,uri,stop}=await setup(t,{
    'go.mod':'module app\n\ngo 1.22\n',
    'main.go':'package app\nimport "sample.org/lib"\nfunc Run(){ lib.Value() }',
  });
  const query=()=>send('textDocument/definition',point('main.go',2,18));
  assert.deepEqual(await query(),[]);
  const name='vendor/sample.org/lib/lib.go';
  write(name,'package lib\nfunc Value(){}');
  await notify('workspace/didChangeWatchedFiles',{changes:[{uri:uri(name),type:1}]});
  assert.equal((await query())[0]?.uri,uri(name));
  await stop();
});

test('legacy Core keeps its original phases and full workspace statistics', async t => {
  for (const indexMode of [undefined, 'onDemand']) {
    const root = fs.mkdtempSync(path.join(os.tmpdir(), 'one-lsp-legacy-'));
    fs.writeFileSync(path.join(root,'a.go'), 'package x\nfunc A(){ B() }');
    fs.writeFileSync(path.join(root,'b.go'), 'package x\nfunc B(){}');
    const events = [];
    const s = await connect(t, root, { indexMode, indexStatusVersion: 0, onProgress: p => events.push(p) });
    const caps = s.capabilities.experimental;
    assert.equal(caps.oneLspIndexStatus, false);
    assert.equal(caps.indexMode, indexMode || 'preload');
    const hits = await s.send('textDocument/definition', s.point(s.uri('a.go'), {line:1, character:10}));
    assert.equal(hits[0]?.uri, s.uri('b.go'));
    assert(events.some(p => p.phase === 'sources'));
    assert.equal(events.at(-1).phase, 'ready');
    for (const p of events) {
      assert(['discover','dependencies','jars','sources','ready'].includes(p.phase), p.phase);
      assert(p.memoryBytes > 0 && Number.isInteger(p.files) && Number.isInteger(p.jars));
    }
    await s.stop();
  }
});

test('snapshot reads are independent of progress negotiation', async t => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'one-lsp-legacy-'));
  t.after(() => fs.rmSync(root, {recursive: true, force: true}));
  fs.writeFileSync(path.join(root,'a.ts'), 'export const A = 1;');
  const events = [];
  const s = await connect(t, root, { snapshot:true, indexMode:'onDemand', indexStatusVersion:2, onProgress:p => events.push(p) });
  const caps = s.capabilities.experimental;
  assert.equal(caps.oneLspIndexStatus, false);
  assert.equal(caps.oneLspSnapshotFiles, true);
  assert.equal(caps.oneLspGitBlobs, true);
  const hits = await s.send('textDocument/definition', s.point(s.uri('a.ts'), {line:0,character:13}));
  assert.equal(hits[0]?.uri, s.uri('a.ts'));
  await assert.rejects(s.send('oneLsp/status', {}), {code:-32601});
  assert.deepEqual(events, []);
  await s.stop();
});

for (const snapshot of [false, true]) {
  test((snapshot ? 'snapshot' : 'workspace') + ' navigates Go imports and JVM wildcard imports', async t => {
    const {send, point, uri, status, stop} = await setup(t, {
      'go.mod': 'module example.com/demo\n',
      'app/main.go': 'package main\nimport lib "example.com/demo/storage"\nvar x=lib.Read\n',
      'storage/doc.go': '// docs\npackage store\n',
      'storage/store.go': 'package store\nfunc Read(){}\n',
      'client/Use.java': 'package client;\nimport api.*;\nclass Use { Bean bean; }',
      'api/Bean.kt': 'package api\nclass Bean\nclass Other',
      'client/Use.kt': 'package client\nimport api.*\nfun make() = api.Other()\n',
    },snapshot);
    const targets = async (name, col) => (await send('textDocument/definition',point(name,1,col)))
      .map(d=>[d.uri,d.range.start.line,d.range.start.character]);
    assert.deepEqual(await targets('app/main.go',26), [[uri('storage/doc.go'),1,8]]);
    assert.equal((await status()).loaded,3);
    assert.deepEqual(await targets('client/Use.java',11), [[uri('api/Bean.kt'),1,6]]);
    assert.deepEqual(await targets('client/Use.kt',11), []);
    await stop();
  });
}

test('Go reference navigation checks the exporter without retaining every caller', async t => {
  const files = {
    'go.mod': 'module demo\n\ngo 1.22\n',
    'data/v2/lib.go': 'package data\nfunc Load() {}',
    'other/lib.go': 'package data\nfunc Load() {}',
  };
  const callers = [];
  for (let i = 0; i < 80; i++) {
    const path = 'p' + i + '/use.go';
    const target = i % 2 ? 'data/v2' : 'other';
    files[path] = 'package caller\nimport "demo/' + target + '"\nfunc run() { data.Load() }';
    if (i % 2) callers.push(path);
  }
  const { send, uri, point, stop } = await setup(t, files);
  const query = { ...point(callers[0], 2, 19), context: { includeDeclaration: false } };
  const expected = callers.map(uri).sort();
  for (let round = 0; round < 3; round++) {
    const refs = await send('textDocument/references', query);
    assert.deepEqual(refs.map(ref => ref.uri).sort(), expected);
    const state = await send('oneLsp/status', { includeMemory: true });
    assert.equal(state.loaded, 82);
    assert.equal(state.goCheckMemory.packages, 1);
  }
  await stop();
});

// Compare exact spans with the exhaustive resolver. Keep enough unrelated
// files to exercise selection in both an editor workspace and a snapshot.
function withNoise(files, extension) {
  for (let i = 0; i < 40; i++) files['cold/Unused' + i + extension] = 'class Unused' + i + ' {}';
  return files;
}

async function references(s, point) {
  const result = await s.send('textDocument/references', { ...point, context: { includeDeclaration: false } });
  return result.map(({uri, range}) => [uri.slice(s.uri('').length + 1), range]);
}

for (const snapshot of [false, true]) {
  const kind = snapshot ? 'snapshot' : 'workspace';
  test(kind + ' follows only the selected TS binding, then resolves reverse aliases and cycles', async t => {
    const files = withNoise({
      'base.ts': 'export function pick() {}',
      'first.ts': 'export {pick as get} from "./base.js";',
      'second/index.ts': 'import {get as read} from "../first"; export {read as next};',
      'view.tsx': 'import {next} from "./second";\nimport {other} from "./other";\nnext(); other();',
      'more.ts': 'import * as mod from "./second"; mod.next();',
      'require.js': 'const {next: call} = require("./second"); call();',
      'other.ts': 'export function other() {}',
      'ring.ts': 'export {pick} from "./base"; export {loop} from "./loop";',
      'loop.ts': 'export {pick, loop} from "./ring";',
    }, '.ts');
    const full = await setup(t, files, snapshot, 'preload');
    const expected = await references(full, full.point('base.ts', 0, 17));
    assert(expected.some(([name]) => name === 'more.ts'));
    assert(expected.some(([name]) => name === 'require.js'));
    assert(expected.some(([name]) => name === 'loop.ts'));
    await full.stop();

    const s = await setup(t, files, snapshot);
    const use = s.point('view.tsx', 2, 1);
    const jump = p => s.send('textDocument/definition', p);
    assert.equal((await jump(use))[0]?.uri, s.uri('base.ts'));
    assert.equal((await s.status()).loaded, 4);
    assert.equal((await jump(s.point('view.tsx', 2, 9)))[0]?.uri, s.uri('other.ts'));
    assert.deepEqual(await references(s, use), expected);
    assert.deepEqual(await references(s, s.point('base.ts', 0, 17)), expected);
    assert.equal((await s.status()).loaded, 9);
    await s.stop();
  });

  test(kind + ' matches JVM preload for static imports, inferred receivers, aliases and unrelated names', async t => {
    const files = withNoise({
      'lib/Tasks.java': 'package lib; public final class Tasks { public static void run() {} }',
      'lib/App.java': 'package lib; class App { void f() { Tasks.run(); } }',
      'lib/Helpers.java': 'package lib; class Factory { static Tasks make() { return null; } }',
      'lib/Chain.java': 'package lib; class Chain { void f() { Factory.make().run(); } }',
      'elsewhere/Call.java': 'package elsewhere; import static lib.Tasks.run; class Call { void f() { run(); } }',
      'elsewhere/Use.kt': 'package elsewhere\nimport lib.Tasks.run as alias\nfun f() = alias()',
      'other/Tasks.java': 'package other; public final class Tasks { public static void run() {} }',
      'other/Use.java': 'package other; class Use { void f() { Tasks.run(); } }',
    }, '.java');
    const full = await setup(t, files, snapshot, 'preload');
    const expected = await references(full, full.point('lib/Tasks.java', 0, files['lib/Tasks.java'].indexOf('run(')));
    for (const file of ['lib/App.java', 'lib/Chain.java', 'elsewhere/Call.java', 'elsewhere/Use.kt']) {
      assert(expected.some(([name]) => name === file), file);
    }
    assert(!expected.some(([name]) => name.startsWith('other/')));
    await full.stop();
    const s = await setup(t, files, snapshot);
    const call = s.point('lib/App.java', 0, files['lib/App.java'].indexOf('run('));
    assert.equal((await s.send('textDocument/definition', call))[0]?.uri, s.uri('lib/Tasks.java'));
    assert.equal((await s.status()).loaded, 3);
    assert.deepEqual(await references(s, call), expected);
    assert.deepEqual(await references(s, call), expected);
    assert.equal((await s.status()).loaded, 8);
    await s.stop();
  });
}

test('reverse searches respect edits, close, deletion and changes to previously skipped callers', async t => {
  const name = 'cold/Unused1.ts';
  const s = await setup(t, withNoise({ 'api.ts': 'export function pick() {}' }, '.ts'));
  const point = s.point('api.ts', 0, 17);
  const refs = () => references(s, point);
  const watch = type => s.notify('workspace/didChangeWatchedFiles', { changes: [{ uri: s.uri(name), type }] });
  assert.deepEqual(await refs(), []);
  s.write(name, 'import {pick as get} from "../api"; get()');
  await watch(2);
  assert.equal((await s.status()).loaded, 1);
  const disk = await refs();
  assert(disk.length >= 2);
  const textDocument = { uri: s.uri(name) };
  await s.notify('textDocument/didOpen', { textDocument: { ...textDocument, version: 1, text: s.read(name) } });
  await s.notify('textDocument/didChange', { textDocument: { ...textDocument, version: 2 }, contentChanges: [{ text: 'const get = 1;' }] });
  assert.deepEqual(await refs(), []);
  await s.notify('textDocument/didClose', { textDocument });
  assert.deepEqual(await refs(), disk);
  fs.unlinkSync(path.join(s.root, name));
  await watch(3);
  assert.deepEqual(await refs(), []);
  await s.stop();
});

test('Kotlin top-level references cross Java facades and do not reuse stale JVM results', async t => {
  const files = withNoise({
    'api/Tools.kt': 'package api\nfun readValue() = 42',
    'consumer/Use.java': 'package consumer; import api.ToolsKt; class Use { int x = ToolsKt.readValue(); }',
    'consumer/Caller.kt': 'package consumer\nimport api.readValue as fetch\nval value = fetch()',
  }, '.java');
  const s = await setup(t, files);
  const refs = () => references(s, s.point('api/Tools.kt', 1, 6));
  const callers = await refs();
  assert(callers.some(([name]) => name === 'consumer/Use.java'));
  assert(callers.some(([name, span]) => name === 'consumer/Caller.kt' && span.start.line === 2));
  assert.equal((await s.status()).loaded, 3);
  const name = 'cold/Unused1.java';
  s.write(name, 'package cold; import api.ToolsKt; class Unused1 { int x = ToolsKt.readValue(); }');
  await s.notify('workspace/didChangeWatchedFiles', { changes: [{ uri: s.uri(name), type: 2 }] });
  assert.equal((await refs()).length, callers.length + 1);
  assert.equal((await s.status()).loaded, 4);
  await s.stop();
});

test('a newly added re-export reaches previously skipped importers without reopening the project', async t => {
  const files = withNoise({
    'base.ts': 'export function pick() {}',
    'bridge.ts': 'import {pick} from "./base"; pick();',
    'consumer.ts': 'import {get} from "./bridge"; get();',
  }, '.ts');
  const s = await setup(t, files);
  const refs = () => references(s, s.point('base.ts', 0, 17));
  const original = await refs();
  assert.equal((await s.status()).loaded, 2);
  const textDocument = { uri: s.uri('bridge.ts') };
  await s.notify('textDocument/didOpen', { textDocument: {
    ...textDocument, version: 1, text: files['bridge.ts'] + ' export {pick as get};',
  } });
  assert((await refs()).some(([name]) => name === 'consumer.ts'));
  assert.equal((await s.status()).loaded, 3);
  await s.notify('textDocument/didClose', { textDocument });
  assert.deepEqual(await refs(), original);
  await s.stop();
});

test('workspace searches keep pending hints separate from disk changes and unsaved versions', async t => {
  const files = { 'lib/main.go':'package lib\nfunc SearchNeedle() {}\n' };
  for (let i = 0; i < 72; i++) files['src/file'+i+'.ts'] = 'export const item'+i+' = 1;\n';
  const {send,notify,uri,write,status,stop} = await setup(t, files);
  const find = async query => (await send('workspace/symbol',{query})).map(x => x.location.uri).sort();
  const name = 'src/file1.ts';
  const old = uri('lib/main.go'), added = uri(name);
  const watch = type => notify('workspace/didChangeWatchedFiles',{changes:[{uri:added,type}]});
  const text = 'export function SearchNeedle() {}\n';
  assert.deepEqual(await find('searchneedle'),[old]);
  const partial = await status();
  assert.equal(partial.coverage,'partial');
  assert.equal(partial.loaded,1);
  assert(partial.indexMemory.symbolHintBytes > 0);
  write(name,text);
  await watch(2);
  assert.deepEqual(await find('SearchNeedle'),[old,added].sort());
  await notify('textDocument/didOpen',{textDocument:{uri:added,version:1,text:'export function OtherName() {}\n'}});
  await watch(2);
  assert.deepEqual(await find('SEARCHNEEDLE'),[old]);
  assert.deepEqual(await find('othername'),[added]);
  await notify('textDocument/didClose',{textDocument:{uri:added}});
  assert.deepEqual(await find('searchneedle'),[old,added].sort());
  assert.deepEqual(await find('othername'),[]);
  assert.deepEqual(await find('lib.SearchNeedle'),[old]);
  const all = await status();
  assert.equal(all.coverage,'complete');
  assert.equal(all.indexMemory.symbolHintBytes ?? 0,0);
  await stop();
});

test('Python caller filtering preserves aliases, wildcard imports and live overlays', async t => {
  const files = {
    'engine.py': 'def process(): pass\n',
    'api.py': 'from engine import process as submit\n',
    'facade.py': 'from api import submit as send\n',
    'client.py': 'from facade import send\nsend()\n',
    'plain.py': 'from engine import *\nprocess()\n',
    'unrelated.py': 'def process(): pass\nprocess()\n',
    'change.py': 'before_process = "idle"\n',
  };
  for (let i = 0; i < 40; i++) files['idle' + i + '.py'] = 'preprocess = 1\n';
  const full = await setup(t, files, false, 'preload');
  const expected = await references(full, full.point('engine.py', 0, 6));
  assert(expected.some(([file, range]) => file === 'client.py' && range.start.line === 1));
  assert(expected.some(([file, range]) => file === 'plain.py' && range.start.line === 1));
  assert(!expected.some(([file]) => file === 'unrelated.py'));
  await full.stop();

  const s = await setup(t, files);
  const refs = () => references(s, s.point('engine.py', 0, 6));
  assert.deepEqual(await refs(), expected);
  assert((await s.status()).loaded <= 6);
  const name = 'change.py';
  const textDocument = {uri: s.uri(name)};
  s.write(name, 'from api import submit\nsubmit()\n');
  await s.notify('workspace/didChangeWatchedFiles', {changes: [{...textDocument, type: 2}]});
  const changed = await refs();
  assert(changed.some(([file, range]) => file === name && range.start.line === 1));
  await s.notify('textDocument/didOpen', {textDocument: {...textDocument, languageId: 'python', version: 1, text: s.read(name)}});
  await s.notify('textDocument/didChange', {textDocument: {...textDocument, version: 2}, contentChanges: [{text: 'def submit(): pass\nsubmit()\n'}]});
  assert.deepEqual(await refs(), expected);
  await s.notify('textDocument/didClose', {textDocument});
  assert.deepEqual(await refs(), changed);
  await s.stop();
});
