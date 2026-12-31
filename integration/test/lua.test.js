const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const {fixture, apply} = require('./edit-fixture');

const helper = 'local M = {}\nfunction M.scale(n) return n * 2 end\nreturn M';
const caller = "local helper = require('helper')\nlocal value = helper.scale(7)";
const files = {'helper.lua':helper, 'caller.lua':caller};
const options = {languages:['lua'], indexMode:'onDemand'};
const format = l => l.query('formatting', 'caller.lua', 0, 0, {options:{tabSize:2, insertSpaces:true}});

test('Lua resolves a closed module, follows unsaved changes and restores disk on close', async t => {
  const l = await fixture(t, files, options);
  await l.open('caller.lua');
  const query = (op, extra) => l.query(op, 'caller.lua', 1, 23, extra);
  const [def] = await query('definition');
  assert.equal(def.uri, l.uri('helper.lua'));
  assert.deepEqual(def.range.start, {line:1, character:11});
  assert.equal((await l.query('definition','caller.lua',0,26))[0].uri, def.uri);
  assert.match((await query('hover')).contents.value, /function M\.scale\(n\)/);
  const help = await l.query('signatureHelp','caller.lua',1,27);
  assert.equal(help.signatures[0].label, 'function M.scale(n)');
  assert.deepEqual(help.signatures[0].parameters, [{label:'n'}]);
  const refs = await query('references', {context:{includeDeclaration:true}});
  assert.equal(refs.length, 2);
  assert.deepEqual(refs.map(r=>r.uri).sort(), Object.keys(files).map(l.uri).sort());
  assert.equal((await query('prepareRename')).placeholder, 'scale');
  await assert.rejects(query('rename', {newName:'end'}));
  const {documentChanges} = await query('rename', {newName:'double'});
  assert.equal(documentChanges.length, 2);
  for (const {textDocument,edits} of documentChanges) {
    const isCaller = textDocument.uri === l.uri('caller.lua');
    const text = isCaller ? caller : helper;
    assert.equal(textDocument.version, isCaller ? 1 : null);
    assert.equal(apply(text, edits), text.replace('scale','double'));
  }
  await l.open('helper.lua');
  await l.change('helper.lua', 2, helper.replace('scale', 'scaled'));
  assert.deepEqual(await query('definition'), []);
  assert.deepEqual((await query('completion')).map(item=>item.label), ['scaled']);
  await l.close('helper.lua');
  assert.deepEqual(await query('definition'), [def]);
  await l.change('caller.lua', 2, caller.replace('scale(7)', 'scale(  7  )'));
  assert.equal(apply(caller.replace('scale(7)', 'scale(  7  )'), await format(l)), caller);
  await l.change('caller.lua', 3, caller.replace('scale(7)', 'scale(7 + )'));
  const diagnostics = await l.diag('caller.lua');
  assert(diagnostics.items.some(d=>d.code==='syntax' && d.range.start.line===1 && d.range.start.character>=27));
  assert.deepEqual(await format(l), []);
  await l.change('caller.lua', 4, caller);
  assert.deepEqual((await l.diag('caller.lua', diagnostics.resultId)).items, []);
  await l.stop();
});

test('Lua table functions, colon methods, UTF-16 and nested call parameters', async t => {
  const module = 'local M = {apply=function(n,s) return s end}\nfunction M:run(a,b) return self.apply(a,b) end\nreturn M';
  const call = 'local x = "🐬"; return m:run(m.apply(7, ","), x)';
  const l = await fixture(t, {'helper.lua':module, 'caller.lua':"local m = require 'helper'\n"+call}, options);
  await l.open('caller.lua');
  for (const [name, label, at] of [
    ['run','function M:run(a,b)',call.lastIndexOf('x')],
    ['apply','function apply(n,s)',call.indexOf('","')],
  ]) {
    const help = await l.query('signatureHelp','caller.lua',1,at);
    assert.equal(help.signatures[0].label, label);
    assert.equal(help.activeParameter, 1);
    const prepared = await l.query('prepareRename','caller.lua',1,call.indexOf(name));
    assert.equal(prepared.range.start.character, call.indexOf(name));
  }
  await l.stop();
});

test('Lua cold and warm indexes rebind relative modules and preserve static diagnostics', async t => {
  const cacheDir = fs.mkdtempSync(path.join(os.tmpdir(),'lua-index-'));
  t.after(()=>fs.rmSync(cacheDir,{recursive:true,force:true}));
  const source = 'local n <const> = 0\nn = 1';
  for (const hits of [0,3]) {
    const l = await fixture(t, {...files,'error.lua':source}, {...options,indexMode:'preload',cacheDir});
    const status = await l.send('oneLsp/status',{});
    assert.deepEqual(status.cache.files, {hits,misses:3-hits});
    const [def] = await l.query('definition', 'caller.lua', 1, 23);
    assert.equal(def.uri, l.uri('helper.lua'));
    assert.deepEqual((await l.diag('error.lua')).items.map(d=>d.code), ['lua.const']);
    await l.stop();
  }
});

test('Lua formatting preserves strings, comments and line endings and is idempotent', async t => {
  const input = [
    'local t={a=1,b=[[a   +  b]]}', 'function t:pick(a,b)', 'if a~=b then', 'return self:pick(  1,  2  ) -- a+b',
    '  else', 'return a..b', '  end', ' end',
  ].join('\r\n');
  const expected = [
    'local t = {a = 1, b = [[a   +  b]]}', 'function t:pick(a, b)', '  if a ~= b then', '    return self:pick(1, 2) -- a+b',
    '  else', '    return a .. b', '  end', 'end',
  ].join('\r\n');
  const l = await fixture(t, {'caller.lua':input}, options);
  await l.open('caller.lua');
  assert.equal(apply(input, await format(l)), expected);
  await l.change('caller.lua', 2, expected);
  assert.deepEqual(await format(l), []);
  await l.stop();
});

test('Lua signature help survives typing the opening parenthesis or a comma', async t => {
  const l = await fixture(t, {...files,'helper.lua':helper.replace('(n)', '(n, factor)')}, options);
  await l.open('caller.lua');
  for (const [i,call] of ['helper.scale(', 'helper.scale(1, '].entries()) {
    await l.change('caller.lua', 2+i, "local helper = require('helper')\n"+call);
    const help = await l.query('signatureHelp','caller.lua',1,call.length);
    assert.equal(help.signatures[0].label, 'function M.scale(n, factor)');
    assert.equal(help.activeParameter, i);
  }
  await l.change('caller.lua', 4, '-- helper.scale(');
  assert.equal(await l.query('signatureHelp','caller.lua',0,16), null);
  await l.stop();
});

for (const indexMode of ['onDemand','preload']) {
  test('Lua requires the requested module path, even when a wrapper has the same filename '+indexMode, async t=>{
    const wrapper='app/tools/codec.lua', main='app/plugins/log.lua';
    const code = 'local api = require "codec"\nreturn api.scale(7)';
    const l = await fixture(t,{[wrapper]:helper,[main]:code},{...options,indexMode});
    await l.open(main);
    const def = ()=>l.query('definition',main,1,12);
    assert.deepEqual(await def(),[]);
    await l.change(main,2,code.replace('"codec"', '"app.tools.codec"'));
    const [qualified] = await def();
    assert.equal(qualified.uri,l.uri(wrapper));
    assert.deepEqual(qualified.range.start,{line:1,character:11});
    await l.change(main,3,code);
    assert.deepEqual(await def(),[]);
    l.write('codec.lua',helper);
    await l.notify('workspace/didChangeWatchedFiles',{changes:[{uri:l.uri('codec.lua'),type:1}]});
    const [direct] = await def();
    assert.equal(direct.uri,l.uri('codec.lua'));
    await l.open('codec.lua');
    await l.change('codec.lua',2,'return {}');
    assert.deepEqual(await def(),[]);
    await l.close('codec.lua');
    assert.deepEqual(await def(),[direct]);
    await l.stop();
  });
}
