const { test } = require('node:test');
const assert = require('node:assert/strict');
const { fixture } = require('./edit-fixture');

const entry = 'App.php', types = 'Entities.php', bridge = 'Services.php';
const caller = `<?php declare(strict_types=1);
namespace App;
use Domain\\Repository as Store;
function handle(Store $store) {
    echo '📚'; $store->latest()?->save("bad");
    $store->latest()->save(3);
    $store->hidden()->save("private");
    Store::latest()->save("wrong receiver");
}`;
const source = `<?php namespace Domain;
class Repository extends Source {}
class Source {
    public function latest(): ?Record {}
    private function hidden(): Record {}
}`;
const entities = `<?php namespace Domain;
class Record { public function save(int $id) {} private function saveSecret() {} }
class EmptyRecord {}`;
const files = {
  [entry]: caller, [types]: entities, [bridge]: source,
  'Decoy.php': '<?php namespace Other; class Record { public function save(int $id) {} }',
};
for (let i = 0; i < 36; ++i) files['Noise'+i+'.php'] = '<?php class Noise'+i+' { function save() {} }';

function point(text, token) {
  const offset = text.indexOf(token);
  assert.notEqual(offset, -1, token);
  const lines = text.slice(0, offset).split('\n');
  return [lines.length - 1, lines.at(-1).length];
}

for (const snapshot of [false, true]) {
  test('PHP follows an inherited result through unsaved revisions, snapshot='+snapshot, async t => {
    const l = await fixture(t, files, {languages:['php'], indexMode:'onDemand', snapshot, onProgress:()=>{}});
    const definition = token => l.query('definition', entry, ...point(caller, token));
    const check = async found => {
      const hits = await definition('save("bad")');
      assert.deepEqual(hits.map(hit=>[hit.uri, hit.range.start.line, hit.range.start.character]),
        found ? [[l.uri(types), ...point(entities, 'save(')]] : []);
      const report = await l.diag(entry);
      assert.deepEqual(report.items.map(d=>[d.code, d.range.start.line, d.range.start.character]),
        found ? [['php.argument', ...point(caller, '"bad"')]] : []);
    };
    await l.open(entry);
    await check(true);
    assert.equal((await l.send('oneLsp/status', {})).loaded, 4, 'no files selected only by the method name');
    assert.deepEqual(await definition('save("private")'), []);
    assert.deepEqual(await definition('save("wrong receiver")'), []);
    await l.open(bridge);
    await l.change(bridge, 2, source.replace('?Record', '?EmptyRecord'));
    await check(false);
    await l.close(bridge);
    await check(true);
    await l.open(types);
    await l.change(types, 2, '<?php namespace Domain;');
    await check(false);
    await l.close(types);
    await check(true);
    const revised = caller.replace('save("bad")', 'sav');
    await l.change(entry, 2, revised);
    const [line, character] = point(revised, 'sav;');
    const completion = l.query('completion', entry, line, character+3);
    if (snapshot) {
      assert(!l.capabilities.completionProvider);
      await assert.rejects(completion, {code:-32601});
    } else {
      assert.deepEqual((await completion).map(x=>x.label), ['save']);
    }
    await l.stop();
  });

  test('PHP cold references load the intermediate type, snapshot='+snapshot, async t => {
    const l = await fixture(t, files, {languages:['php'], indexMode:'onDemand', snapshot});
    const refs = await l.query('references', types, ...point(entities, 'save('), {context:{includeDeclaration:false}});
    assert.deepEqual(refs.map(r=>[r.uri, r.range.start.line, r.range.start.character]), [
      [l.uri(entry), ...point(caller, 'save("bad")')],
      [l.uri(entry), ...point(caller, 'save(3)')],
    ]);
    await l.stop();
  });
}
