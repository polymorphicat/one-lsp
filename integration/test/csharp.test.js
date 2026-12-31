const {test} = require('node:test');
const assert = require('node:assert/strict');
const {fixture} = require('./edit-fixture');

for (const indexMode of ['onDemand', 'preload']) {
  test('C# checks the receiver before the member across edits in ' + indexMode, async t => {
    const api = 'namespace Api; public class Worker { ' +
      'public static void Start(int n){} public void Read(){} private void Reset(){} ' +
      'public void Fit(int n){} public void Fit(string text){} }';
    const code = 'using Api; using W = Api.Worker; class Run { void Go(W w){ ' +
      'w.Read(); w.Fit(1); w.Fit("ok"); w.Fit(false); W.Start("bad"); ' +
      'w.Reset(); W.Read(); w.Start(3); w.Stop(); } }';
    const clash = 'using Api; using Other; class Ambiguous { void Go(){ Worker.Start(1); } }';
    const files = {
      'Worker.cs': api, 'Use.cs': code, 'Ambiguous.cs': clash,
      'Competitor.cs': 'namespace Other; public class Worker { public static void Stop(){} }',
    };
    // Force the cold name-based candidate search. Competitor has no Start.
    for (let i = 0; i < 40; ++i) files['Extra' + i + '.cs'] = 'class Extra' + i + ' {}';
    const l = await fixture(t, files, {languages:['csharp'], indexMode});
    const jump = (file, token) => {
      const pos = files[file].indexOf(token);
      assert.notEqual(pos, -1);
      return l.query('definition', file, 0, pos);
    };
    const check = async (token, decl, text = api) => {
      const found = await jump('Use.cs', token);
      assert.deepEqual(found.map(d => [d.uri, d.range.start]), decl
        ? [[l.uri('Worker.cs'), {line:0, character:text.indexOf(decl)}]] : [], token);
    };
    assert.deepEqual(await jump('Ambiguous.cs', 'Start'), []);
    await l.open('Use.cs');
    await check('Read()', 'Read()');
    await check('Fit(1)', 'Fit(int');
    await check('Fit("ok")', 'Fit(string');
    for (const token of ['Fit(false)', 'Reset()', 'Start(3)', 'Stop()']) await check(token, null);
    assert.deepEqual(await l.query('definition', 'Use.cs', 0, code.indexOf('W.Read')+2), []);
    const refs = await l.query('references', 'Worker.cs', 0, api.indexOf('Fit(int'),
      {context:{includeDeclaration:false}});
    assert.deepEqual(refs.map(r => [r.uri, r.range.start.character]), [[l.uri('Use.cs'),code.indexOf('Fit(1)')]]);
    const completions = async () => (await l.query('completion', 'Use.cs', 0,
      code.indexOf('Read()')+1)).map(c => c.label);
    assert.deepEqual(await completions(), ['Read']);
    const diagnostics = async () => (await l.diag('Use.cs')).items.map(d => d.code);
    assert.deepEqual(await diagnostics(), ['CS1503']);

    await l.open('Worker.cs');
    const changed = api.replace('Read()', 'Refresh()').replace('Start(int', 'Start(string');
    await l.change('Worker.cs', 2, changed);
    await check('Read()', null);
    await check('Fit(1)', 'Fit(int', changed);
    assert.deepEqual(await completions(), ['Refresh']);
    assert.deepEqual(await diagnostics(), []);
    await l.change('Worker.cs', 3, 'namespace Api;');
    await check('Fit(1)', null);
    await check('Read()', null);
    assert.deepEqual(await diagnostics(), []);
    await l.close('Worker.cs');
    await check('Read()', 'Read()');
    await check('Fit("ok")', 'Fit(string');
    assert.deepEqual(await completions(), ['Read']);
    assert.deepEqual(await diagnostics(), ['CS1503']);
    await l.stop();
  });
}
