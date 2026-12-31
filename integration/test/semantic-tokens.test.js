const {test} = require('node:test');
const assert = require('node:assert/strict');
const {fixture} = require('./edit-fixture');

test('semantic declaration tokens are file-local, UTF-16 and session-versioned', async t => {
  const file = 'lib.ts';
  const text = '/*中文😀*/ export function scale() {} const result = 0;\r\nexport class Item {}';
  const l = await fixture(t, {[file]: text, 'other.ts': 'export function hidden() {}', 'off.py': 'def run(): pass'},
    {languages:['typescript'], indexMode:'onDemand'});
  const {full, legend} = l.capabilities.semanticTokensProvider;
  assert.equal(full,true);
  const read = async (path, source) => {
    const {data} = await l.send('textDocument/semanticTokens/full', l.doc(path));
    const out = [];
    const lines = source.split('\n');
    let line = 0, column = 0;
    for (let i=0; i<data.length; i+=5) {
      const [dl, dc, length, kind, mask] = data.slice(i, i+5);
      line += dl;
      column = dl ? dc : column + dc;
      assert(mask & (1 << legend.tokenModifiers.indexOf('declaration')));
      out.push([lines[line].slice(column, column + length), legend.tokenTypes[kind]]);
    }
    return out;
  };
  assert.deepEqual(await read('off.py',''),[]);
  const original = await read(file,text);
  assert.deepEqual(original,[['scale','function'],['result','variable'],['Item','class']]);
  await l.open(file);
  const next = '\nexport class Changed {}';
  await l.change(file,2,next);
  assert.deepEqual(await read(file,next),[['Changed','class']]);
  await l.close(file);
  assert.deepEqual(await read(file,text),original);
  await l.stop();
});
