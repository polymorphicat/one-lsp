const {test} = require('node:test');
const assert = require('node:assert/strict');
const {fixture,apply} = require('./edit-fixture');

const model = [
  '__all__ = ["Worker"]',
  'def hidden(): pass',
  'class Worker:',
  '    def __init__(self, key: str): self.key = key',
  '    def send(self, count: int, label: str): pass',
  '    @staticmethod',
  '    def pick(count: int): pass',
  '    @classmethod',
  '    def open(cls, count: int): pass',
].join('\n');
const caller = [
  'from pkg import Worker as Client',
  'client = Client("🐍")',
  'client.send(3, "ok")',
  'Client.send(client, 3, "ok")',
  'client.pick(1)',
  'Client.open(3)',
].join('\n');

for (const indexMode of ['onDemand','preload']) {
  test('Python bound methods, annotations and reverted imports '+indexMode, async t => {
    const name = 'main.py', target = 'pkg/api.py';
    const files = {[name]:caller, [target]:model,'pkg/__init__.py':'from pkg.api import *\n'};
    // Exercise candidate selection in addition to the eagerly indexed case.
    for (let i=0; i<35; i++) files['other'+i+'.py']='class Other:\n    def send(self, count): pass\n';
    const l = await fixture(t,files,{indexMode,languages:['python']});
    await l.open(name);
    const definition = () => l.query('definition',name,2,8);
    const [def] = await definition();
    assert.equal(def.uri,l.uri(target));
    assert.deepEqual(def.range.start,{line:4,character:8});
    const refs = await l.query('references',name,2,8,{context:{includeDeclaration:false}});
    assert.deepEqual(refs.map(r=>[r.uri,r.range.start.line]),[[l.uri(name),2],[l.uri(name),3]]);
    // Dynamic dispatch cannot guarantee an exhaustive method rename.
    await assert.rejects(l.query('rename',name,2,8,{newName:'publish'}));
    const signature = async (line, col) => {
      const result = await l.query('signatureHelp',name,line,col);
      const sig=result.signatures[0];
      const labels=sig.parameters.map(p=>p.label);
      assert(sig.label.includes('('+labels.join(', ')+')'),sig.label);
      return [result.activeParameter,labels];
    };
    assert.deepEqual(await signature(2,15),[1,['count: int','label: str']]);
    assert.deepEqual(await signature(3,23),[2,['self','count: int','label: str']]);
    assert.deepEqual(await signature(4,12),[0,['count: int']]);
    assert.deepEqual(await signature(5,12),[0,['count: int']]);
    assert.deepEqual((await l.diag(name)).items,[]);
    const broken = caller.replace('"🐍"','4').replaceAll('3, "ok"', '"bad", "ok"')
      .replace('pick(1)', 'pick("bad")').replace('open(3)', 'open("bad")');
    await l.change(name,2,broken);
    const errors = (await l.diag(name)).items.map(({range,code})=>[range.start.line,code]);
    assert.deepEqual(errors,[1,2,3,4,5].map(n=>[n,'reportArgumentType']));
    await l.change(name,3,caller);
    assert.deepEqual((await l.diag(name)).items,[]);
    await l.open(target);
    const methods = await l.query('documentSymbol',target,0,0);
    const send = methods.find(m=>m.name==='send' && m.containerName==='Worker');
    assert.equal(send.kind,6);
    assert.deepEqual(send.location,def);
    const project = await l.send('workspace/symbol',{query:'send'});
    assert.deepEqual(project.filter(m=>m.containerName==='Worker'),[send]);
    await assert.rejects(l.query('rename',target,2,8,{newName:'Helper'}),/__all__/);
    await l.change(target,2,model.replace('["Worker"]','["hidden"]'));
    assert.deepEqual(await definition(),[]);
    await l.close(target);
    assert.deepEqual(await definition(),[def]);
    await l.change(name,4,caller.replace('client.send(', 'client.sen('));
    assert.deepEqual((await l.query('completion',name,2,10)).map(v=>v.label),['send']);
    const spaced=caller.replace('3, "ok"','  3 , "ok"  ');
    await l.change(name,5,spaced);
    const formatted=apply(spaced,await l.query('formatting',name,0,0,{options:{tabSize:4,insertSpaces:true}}));
    assert.equal(formatted.trim(),caller);
    await l.change(name,6,formatted);
    assert.deepEqual(await l.query('formatting',name,0,0,{options:{tabSize:4,insertSpaces:true}}),[]);
    for (const [i,missing] of [
      caller.replaceAll('.send(', '.absent('),
      caller.replace('from pkg import', 'from wrong_package import'),
      caller.replace('Worker as Client','Unknown as Client'),
    ].entries()) {
      await l.change(name,7+2*i,missing);
      assert.deepEqual(await definition(),[]);
      await l.change(name,8+2*i,caller);
      assert.deepEqual(await definition(),[def]);
    }
    assert.equal(l.read(name),caller);
    await l.stop();
  });
}

// Optional oracle for scalar compatibility at five distinct call shapes.
// This asks Pyright to read generated inputs, never to execute Python code.
test('Python scalar arguments agree with Pyright', {
  skip: process.env.ONE_LSP_TEST_PYRIGHT !== '1', timeout: 60000,
}, async t => {
  const {spawnSync} = require('node:child_process');
  const {basename} = require('node:path');
  const types=['bool','int','float','complex','str','bytes','None'];
  const values=['True','1','1.5','1j','"ok"','b"ok"','None'];
  const files={};
  const commands=[];
  for (const [i, type] of types.entries()) {
    const name='Box'+i;
    commands.push('class '+name+':',
      '    def __init__(self, x: '+type+'): pass',
      '    def put(self, x: '+type+'): pass',
      '    @classmethod','    def build(cls, x: '+type+'): pass',
      '    @staticmethod','    def check(x: '+type+'): pass');
    const lines=['from api import '+name+' as Item','item = Item('+values[i]+')'];
    for (const value of values) lines.push(
      'Item('+value+')','item.put('+value+')','Item.put(item, '+value+')',
      'Item.build('+value+')','item.check(x='+value+')');
    files['case'+i+'.py']=lines.join('\n');
  }
  const cases=Object.keys(files);
  files['api.py']=commands.join('\n');
  const l=await fixture(t,files,{languages:['python'],indexMode:'onDemand'});
  const result=spawnSync('pyright',['--outputjson',...cases],{
    cwd:l.root,timeout:40000,encoding:'utf8',
  });
  assert.ifError(result.error);
  assert.equal(result.status,1,result.stderr);
  const expected=JSON.parse(result.stdout).generalDiagnostics.filter(d=>d.severity==='error')
    .map(d=>[basename(d.file),d.range.start.line,d.rule]);
  assert.equal(expected.length,180);
  const actual=[];
  for (const file of cases) {
    await l.open(file);
    for (const d of (await l.diag(file)).items) actual.push([file,d.range.start.line,d.code]);
  }
  assert.deepEqual(actual.sort(),expected.sort());
  await l.stop();
});
