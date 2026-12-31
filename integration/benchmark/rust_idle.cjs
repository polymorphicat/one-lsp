// Run with LSP_BINARY set to a local build with embedded Rust and rust-src.
// The working tree is never a test project. All inputs live in a temporary root.
const {test} = require('node:test');
const {setTimeout: delay} = require('node:timers/promises');
const assert = require('node:assert/strict');
const {fixture} = require('../test/edit-fixture');

test('Rust close and idle', {timeout: 120000}, async t => {
  const file = 'src/lib.rs';
  const client = await fixture(t, {
    'Cargo.toml': '[package]\nname="memory"\nversion="0.1.0"\nedition="2021"\n',
    [file]: 'pub fn value()->i32 { 1 }',
  }, {languages:['rust'], indexMode:'onDemand'});
  const cycles = [];
  for (let cycle = 0; cycle < 6; cycle++) {
    await client.open(file);
    for (let i = 0; i < 30; i++) {
      await client.change(file, i + 2, `pub fn value_${cycle}_${i}()->i32 { ${i%2?'1':'false'} }`);
      assert.equal((await client.diag(file)).oneLsp.engine, 'rust-analyzer');
    }
    await delay(850);
    await client.close(file);
    const start = performance.now();
    const samples = [];
    for (const ms of [0, 250, 600, 850, 1250, 2000, 3500]) {
      await delay(Math.max(0, ms - (performance.now() - start)));
      const info = await client.send('oneLsp/status', {includeMemory:true});
      assert.equal(info.rustAnalysis, undefined);
      samples.push([Math.round(performance.now() - start), info.rustHeapBytes, info.memoryBytes]);
    }
    cycles.push(samples);
  }
  await client.stop();
  t.diagnostic(JSON.stringify({units:['elapsedMs', 'rustHeapBytes', 'rssBytes'], cycles}));
});
