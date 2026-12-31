const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const {fixture, apply} = require('./edit-fixture');

test('Shell source visibility survives index restore, edits and target deletion', async t => {
  const cacheDir = fs.mkdtempSync(path.join(os.tmpdir(), 'shell-source-'));
  t.after(() => fs.rmSync(cacheDir, {force:true, recursive:true}));
  const main = 'main.sh', api = 'lib/api.bash', alt = 'other/api.bash';
  const caller = [
    'render',
    'private() { . ./other/api.bash; render; }',
    'render',
    'source ./bridge.sh',
    'render',
    'echo "render"',
  ].join('\n');
  const files = {
    [main]: caller,
    'bridge.sh': 'unused() { source ./other/api.bash; }\n# shellcheck source=lib/api.bash\nsource "$dir/api.bash"\n',
    [api]: 'render() { echo ok; }\n',
    [alt]: 'render() { echo other; }\n',
    'unrelated/api.bash': 'render() { echo unrelated; }\n',
  };
  for (const [indexMode, snapshot] of [['preload', false], ['onDemand', false], ['onDemand', true]]) {
    const l = await fixture(t, files, {indexMode, snapshot, cacheDir, languages:['shellscript'], onProgress() {}});
    const definition = (line, character = 0) => l.query('definition', main, line, character);
    const labels = async line => (await l.query('completion', main, line, 3) ?? []).map(i => i.label);
    assert.deepEqual(await definition(0), []);
    assert.deepEqual(await definition(2), []);
    const [hit] = await definition(4);
    assert.equal(hit.uri, l.uri(api));
    const privateCall = caller.split('\n')[1].indexOf('render');
    assert.deepEqual((await definition(1, privateCall)).map(d => d.uri), [l.uri(alt)]);
    assert.deepEqual(await definition(5, 6), []);
    if (indexMode === 'onDemand' && !snapshot) {
      assert((await l.send('oneLsp/status', {})).cache.files.hits >= 4);
    }
    const refs = await l.query('references', api, 0, 0, {context:{includeDeclaration:false}});
    assert.deepEqual(refs.map(r => [r.uri, r.range.start.line]), [[l.uri(main), 4]]);
    await l.open(main);
    if (snapshot) {
      await assert.rejects(labels(4), {code:-32601});
    } else {
      assert.deepEqual(await labels(0), []);
      assert.deepEqual(await labels(4), ['render']);
      assert.equal(await l.query('prepareRename', main, 0, 0), null);
      const {documentChanges} = await l.query('rename', main, 4, 0, {newName:'paint'});
      assert.deepEqual(documentChanges.map(d => d.textDocument.uri).sort(), [l.uri(api), l.uri(main)].sort());
      const use = documentChanges.find(d => d.textDocument.uri === l.uri(main));
      assert.equal(apply(caller, use.edits), caller.replace('bridge.sh\nrender', 'bridge.sh\npaint'));
    }
    await l.open(api);
    await l.change(api, 2, '');
    assert.deepEqual(await definition(4), []);
    if (!snapshot) assert.deepEqual(await labels(4), []);
    await l.change(api, 3, '\n' + files[api]);
    assert.equal((await definition(4))[0].range.start.line, 1);
    await l.close(api);
    assert.deepEqual(await definition(4), [hit]);
    await l.change(main, 2, caller.replace('./bridge.sh', './missing.sh'));
    assert.deepEqual(await definition(4), []);
    await l.change(main, 3, caller.replace('./bridge.sh', './other/api.bash'));
    assert.deepEqual((await definition(4)).map(d => d.uri), [l.uri(alt)]);
    await l.close(main);
    assert.deepEqual(await definition(4), [hit]);
    await l.stop();
  }
});

test('Shell rename separates an imported variable from local writes and reads', async t => {
  const file = 'run.sh';
  const lines = ['. ./env.sh', 'report() {', '  local color="$color"', '  color=blue', '  echo "$color"', '}', 'echo "$color"'];
  const source = lines.join('\n');
  const l = await fixture(t, {[file]: source, 'env.sh':'color=red\n'}, {languages:['shellscript'], indexMode:'onDemand'});
  const rename = async (line, name) =>
    (await l.query('rename', file, line, lines[line].lastIndexOf('color'), {newName:name})).documentChanges;
  const outer = await rename(2, 'base');
  assert.equal(outer.length, 2);
  assert.equal(apply(source, outer.find(d => d.textDocument.uri === l.uri(file)).edits),
    source.replace('local color="$color"', 'local color="$base"').replace('}\necho "$color"', '}\necho "$base"'));
  const inner = await rename(4, 'shade');
  assert.equal(inner.length, 1);
  assert.equal(apply(source, inner[0].edits),
    source.replace('local color=', 'local shade=').replace('color=blue', 'shade=blue').replace('echo "$color"', 'echo "$shade"'));
  await l.stop();
});
