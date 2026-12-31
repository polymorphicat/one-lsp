const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { fixture } = require('./edit-fixture');

test('Shell diagnostics are versioned and isolated across cached and snapshot views', async t => {
  const cacheDir = fs.mkdtempSync(path.join(os.tmpdir(), 'shell-cache-'));
  t.after(() => fs.rmSync(cacheDir, { force: true, recursive: true }));
  const name = 'run.sh';
  const line = 'echo "🌙" $name';
  const text = 'source ./helper.sh\n' + line + '\n';
  const files = { [name]: text, 'helper.sh': 'name=$1\n', 'cold.sh': 'echo $other\n' };
  const start = line.indexOf('$name');
  for (const [indexMode, snapshot] of [['preload', false], ['onDemand', false], ['onDemand', true]]) {
    const lsp = await fixture(t, files, { languages: ['shellscript'], indexMode, cacheDir, snapshot, onProgress() {} });
    const first = await lsp.diag(name);
    assert.equal(first.oneLsp.state, 'incomplete');
    assert.equal(first.oneLsp.engine, 'one-lsp-shell');
    assert.deepEqual(first.items.map(d => d.code), ['SC2086']);
    assert.deepEqual(first.items[0].range, {
      start: { line: 1, character: start }, end: { line: 1, character: start + '$name'.length },
    });
    const status = await lsp.send('oneLsp/status', {});
    if (indexMode === 'onDemand') {
      assert.equal(status.loaded, 1);
      if (!snapshot) assert.equal(status.cache.files.hits, 1);
    }
    await lsp.open(name);
    const clean = text.replace('$name', '"$name"');
    await lsp.change(name, 3, clean);
    await lsp.change(name, 2, text);
    const fixed = await lsp.diag(name, first.resultId);
    assert.equal(fixed.version, 3);
    assert.deepEqual(fixed.items, []);
    assert.equal((await lsp.diag(name, fixed.resultId)).kind, 'unchanged');
    await lsp.close(name);
    assert.deepEqual((await lsp.diag(name)).items, first.items);
    await lsp.stop();
  }
});
