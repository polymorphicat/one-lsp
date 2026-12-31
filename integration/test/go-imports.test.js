const {test} = require('node:test');
const assert = require('node:assert/strict');
const {fixture,apply} = require('./edit-fixture');

const mod = 'module example.org/demo\n\ngo 1.24.0\n';
const call = 'package app\n\nfunc Run() int { return stamp.Tag() }\n';
const file = 'app/use.go', lib = 'internal/stamp/tag.go';
const imported = call.replace('package app', 'package app\n\nimport "example.org/demo/internal/stamp"');
const organize = l => l.send('textDocument/codeAction',{
  ...l.doc(file),context:{diagnostics:[],only:['source.organizeImports']}
});

for (const indexMode of ['onDemand', 'preload']) {
  test('Go missing package edits load just the matching package and imports '+indexMode, async t=>{
    const files = {
      'go.mod': mod, [file]: call,
      [lib]: 'package stamp\nimport "example.org/demo/util"\nfunc Tag() int { return util.Tag }',
      'util/value.go': 'package util\nconst Tag=1',
      'other/go.mod': 'module example.org/other\ngo 1.24',
      'other/stamp/api.go': 'package stamp\nfunc Tag() int { return 2 }',
    };
    for(let i=0;i<50;i++) files['cold/'+i+'/unused.go']='package cold';
    const l=await fixture(t,files,{languages:['go'],indexMode});
    await l.open(file,7);
    const [change]=(await organize(l))[0].edit.documentChanges;
    assert.deepEqual(change.textDocument,{uri:l.uri(file),version:7});
    assert.equal(apply(call,change.edits),imported);
    if(indexMode==='onDemand') assert.equal((await l.send('oneLsp/status',{})).loaded,3);
    await l.change(file,8,imported);
    assert.deepEqual(await organize(l),[]);
    assert.deepEqual((await l.diag(file)).items,[]);
    assert.equal((await l.query('definition',file,4,30))[0].uri,l.uri(lib));
    await l.stop();
  });

  test('Go auto-import completion respects overlays and local receivers '+indexMode, async t=>{
    const prefix='func Run() int { return stamp.Ta';
    const l=await fixture(t,{'go.mod':mod,[file]:call,[lib]:'package stamp\nfunc Tag() int { return 1 }'},{indexMode});
    await l.open(file);
    const complete=()=>l.query('completion',file,2,prefix.length);
    const [item]=await complete();
    assert.equal(item.label,'Tag');
    assert.equal(apply(call,item.additionalTextEdits),imported);
    await l.open(lib);
    await l.change(lib,2,'package stamp\nfunc Tap() int { return 2 }');
    assert.deepEqual((await complete()).map(x=>x.label),['Tap']);
    assert.deepEqual(await organize(l),[]);
    await l.close(lib);
    assert.deepEqual((await complete()).map(x=>x.label),['Tag']);
    await l.change(file,2,'package app\nvar stamp = struct{Tag func() int}{}\n'+call.split('\n')[2]);
    assert.equal((await complete())[0].additionalTextEdits,undefined);
    assert.deepEqual(await organize(l),[]);
    await l.stop();
  });

  test('Go imports refuse multiple local providers '+indexMode, async t=>{
    const src='package stamp\nfunc Tag() int { return 1 }';
    const l=await fixture(t,{'go.mod':mod,[file]:call,[lib]:src,'legacy/stamp/api.go':src},{indexMode});
    await l.open(file);
    assert.deepEqual(await organize(l),[]);
    await l.stop();
  });

  test('Go auto-import rejects competing workspace paths '+indexMode, async t=>{
    const src='package stamp\nfunc Tag() int { return 1 }';
    const l=await fixture(t,{
      'go.work':'go 1.24.0\nuse (\n ./root\n ./extra\n)\n',
      'root/go.mod': mod, 'root/app/use.go':call, 'root/pkg/stamp/api.go':src,
      'extra/go.mod':'module example.org/demo/pkg\ngo 1.24.0\n','extra/stamp/api.go':src,
    },{indexMode});
    await l.open('root/app/use.go');
    const actions=await l.send('textDocument/codeAction',{
      ...l.doc('root/app/use.go'),context:{diagnostics:[],only:['source.organizeImports']}
    });
    assert.deepEqual(actions,[]);
    await l.stop();
  });
}
