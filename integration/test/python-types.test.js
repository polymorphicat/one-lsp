const {test} = require('node:test');
const assert = require('node:assert/strict');
const {fixture} = require('./edit-fixture');

const target = 'model.py';
const src = 'main.py';
const model = [
  'from dataclasses import dataclass as record',
  '@record',
  'class Order:',
  '    quantity: int',
  '    region: str',
  'def charge(value: float) -> float: return value',
].join('\n');
const caller = [
  'from model import Order as Purchase, charge',
  'from typing import Optional',
  'def count(value: Optional[Purchase]) -> int:',
  '    if value is None:',
  '        return 0',
  '    return value.quantity',
  'order = Purchase(7, "🐍")',
  'price = charge(order.quantity)',
].join('\n');

for (const indexMode of ['onDemand','preload']) {
  test('Python typed fields, null guard and overlay repair '+indexMode, async t => {
    const l=await fixture(t,{[src]:caller,[target]:model}, {languages:['python'],indexMode});
    const field = () => l.query('definition',src,5,19);
    // No previous query loaded model.py. The definition must follow the
    // parameter's annotation through the import alias.
    const [def] = await field();
    assert.equal(def.uri,l.uri(target));
    assert.deepEqual(def.range.start,{line:3,character:4});
    assert.equal((await l.query('hover',src,3,8)).contents,'Order | None');
    assert.equal((await l.query('hover',src,5,12)).contents,'Order');
    const signature=await l.query('signatureHelp',src,6,20);
    assert.equal(signature.activeParameter,1);
    assert.equal(signature.signatures[0].label,'(quantity: int, region: str) -> Order');
    const refs=await l.query('references',target,3,5,{context:{includeDeclaration:false}});
    assert.deepEqual(refs.map(r=>[r.uri,r.range.start.line]),[[l.uri(src),5],[l.uri(src),7]]);
    // A dynamic Python caller may use keyword expansion. Do not return
    // a partial field edit until those sites can also be accounted for.
    await assert.rejects(l.query('rename',target,3,5,{newName:'qty'}));
    await l.open(src);
    const clean=await l.diag(src);
    assert.deepEqual(clean.items,[]);
    assert.equal(clean.oneLsp.engine,'one-lsp-python');
    const broken=caller.replace('if value is None:', 'if False:').replace('7, "🐍"', '"🐍", 42')
                       .replace('charge(order.quantity)','charge("bad") + order.missing');
    await l.change(src,2,broken);
    const result=await l.diag(src,clean.resultId);
    assert.equal(result.version,2);
    const errors=result.items.map(({range,code})=>{
      const token=broken.split('\n')[range.start.line].slice(range.start.character,range.end.character);
      return [token,code];
    });
    assert.deepEqual(errors,[
      ['quantity','reportOptionalMemberAccess'],['"🐍"','reportArgumentType'],
      ['42','reportArgumentType'],['"bad"','reportArgumentType'],['missing','reportAttributeAccessIssue'],
    ]);
    await l.change(src,3,caller);
    assert.deepEqual((await l.diag(src,result.resultId)).items,[]);
    await l.open(target);
    await l.change(target,2,model.replace('quantity: int','total: str'));
    assert.deepEqual(await field(),[]);
    assert.equal((await l.diag(src)).items.length,3);
    await l.close(target);
    assert.deepEqual(await field(),[def]);
    assert.deepEqual((await l.diag(src)).items,[]);
    await l.change(src,4,caller.replace('value.quantity','value.qu'));
    assert.deepEqual((await l.query('completion',src,5,19)).map(c=>c.label),['quantity']);
    await l.stop();
  });
}
