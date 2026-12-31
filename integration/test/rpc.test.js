const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { start } = require('./rpc-client');

test('Go → Spring → Go RPC via ConfigMap and Deployment, with live updates', { timeout: 30000 }, async t => {
  const {root,uri,read,send,notify,point,report,stop,refreshes} = await start(t, 'rpc');
  const {issues,links} = await report();
  assert.deepEqual(issues,[]);
  assert.equal(links.length,2);
  const http = links.find(l => l.from==='shop/checkout');
  const grpc = links.find(l => l.from==='shop/catalog');
  assert.equal(http.handler.name,'item');
  assert.equal(http.handler.uri,uri('catalog/Catalog.kt'));
  assert.equal(grpc.handler.name,'Quote');
  assert.equal(grpc.handler.uri,uri('pricing/server.go'));
  assert.match(http.evidence.join(' '),/ConfigMap endpoints.*Service shop\/catalog-api/);
  assert.match(grpc.evidence.join(' '),/workload env.*Service billing\/pricing/);
  for (const l of [http,grpc]) {
    const marker = point(l.uri,l.range.start);
    const site = point(l.uri,l.site.start);
    const remote = {uri:l.handler.uri,range:l.handler.selectionRange};
    assert.deepEqual(await send('textDocument/definition',marker), [remote]);
    assert.deepEqual(await send('textDocument/implementation',site), [remote]);
    const [lens] = await send('textDocument/codeLens',{textDocument:{uri:l.uri}});
    assert.equal(lens.command.command,'one-lsp.openRPC');
    assert.deepEqual(lens.command.arguments,[l.uri,l.range.start]);
    const hover = await send('textDocument/hover',site);
    assert(hover.contents.includes(l.to));
    const refs = await send('textDocument/references',{...point(remote.uri, remote.range.start),context:{includeDeclaration:false}});
    assert(refs.some(r => r.uri===l.uri && r.range.start.line===l.site.start.line));
    const incoming = await send('callHierarchy/incomingCalls',{item:l.handler});
    assert(incoming.some(c=>c.from.uri===l.caller.uri && c.from.name===l.caller.name && c.fromRanges[0].start.line===l.site.start.line));
    const outgoing = await send('callHierarchy/outgoingCalls',{item:l.caller});
    assert(outgoing.some(c=>c.to.uri===l.handler.uri && c.to.name===l.handler.name));
  }
  const [local] = await send('textDocument/definition',point(http.uri,http.site.start));
  assert.match(local.uri,/\/src\/net\/http\/client\.go$/);
  const source = read('checkout/client.go');
  const go = {uri:http.uri};
  await notify('textDocument/didOpen',{textDocument:{...go,version:1,languageId:'go',text:source}});
  const items = await send('textDocument/completion',point(http.uri,{...http.site.start,character:http.site.start.character+2}));
  assert(items.some(x=>x.label==='Get'));
  await notify('textDocument/didChange',{textDocument:{...go,version:2},contentChanges:[{text:source.replace('GET /items/{id}','GET /missing')}]});
  assert.match((await report()).links.find(l=>l.uri===http.uri).issue,/no handler/);
  await notify('textDocument/didClose',{textDocument:go});
  assert.equal((await report()).links.find(l=>l.uri===http.uri).handler.name,'item');
  const yaml = 'deployment.yaml';
  const original = read(yaml);
  async function manifest(text) {
    fs.writeFileSync(path.join(root,yaml),text);
    await notify('workspace/didChangeWatchedFiles',{changes:[{uri:uri(yaml),type:2}]});
    return (await report()).links.find(l=>l.uri===http.uri);
  }
  assert.match((await manifest(original.replace('catalog-api:8080','catalog-api:8090'))).issue,/port mismatch/);
  assert.deepEqual(await send('textDocument/definition',point(http.uri,http.range.start)),[]);
  const canary = original + `---
kind: Deployment
metadata: {namespace: shop, name: canary}
spec:
  template:
    metadata:
      labels: {app: catalog}
`;
  const ambiguous = await manifest(canary);
  assert.match(ambiguous.issue,/multiple matching/);
  assert(!ambiguous.handler);
  assert.equal((await manifest(original)).handler.name,'item');
  assert(refreshes() > 0);
  const java = 'checkout/Client.java';
  const controller = 'catalog/Admin.java';
  const openJava = (file, text) => notify('textDocument/didOpen', {
    textDocument:{uri:uri(file),languageId:'java',version:1,text},
  });
  await openJava(java, `package client;
class Client {
    String comment = "// one-lsp:rpc GET /ignore via env:ADMIN_URL";
    String fetch() {
        // one-lsp:rpc GET /admin via env:ADMIN_URL at get
        return client.get(buildPath());
    }
}`);
  await openJava(controller, `package shop;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.RestController;
@RestController
class Admin {
    @GetMapping("/admin")
    public String admin() { return "ok"; }
}`);
  const linksNow = (await report()).links;
  assert.equal(linksNow.length,3);
  const admin = linksNow.find(l=>l.uri===uri(java));
  assert.equal(admin.caller.name,'fetch');
  assert.equal(admin.handler?.name,'admin',JSON.stringify(admin));
  assert.match(admin.evidence.join(' '),/client override/);
  assert.equal(admin.site.start.character, '        return client.'.length);
  await notify('textDocument/didClose',{textDocument:{uri:uri(controller)}});
  assert.match((await report()).links.find(l=>l.uri===uri(java)).issue,/no handler/);
  await stop();
});
test('external RPC bindings use symbols, survive moves and never take over local F12', {timeout:30000}, async t => {
  const {root,uri,read,send,notify,point,report,stop,refreshes} = await start(t, 'rpc-external');
  const file = '.one-lsp/rpc-bindings.json';
  const config = JSON.parse(read(file));
  const source = read('checkout/client.go');
  assert(!source.includes('one-lsp:'));
  const watched = (name,type) => notify('workspace/didChangeWatchedFiles',{changes:[{uri:uri(name),type}]});
  const write = async (value, type=2) => {
    fs.writeFileSync(path.join(root,file), typeof value === 'string' ? value : JSON.stringify(value));
    await watched(file,type);
    return report();
  };
  const first = await report();
  assert.deepEqual(first.issues,[]);
  assert.equal(first.links.length,2);
  const http = first.links.find(l=>l.from==='shop/checkout');
  const grpc = first.links.find(l=>l.from==='shop/catalog');
  assert.equal(http.handler.name,'item');
  assert.equal(grpc.handler.name,'Quote');
  assert.deepEqual(grpc.bindings,['.one-lsp/rpc-bindings.json#calls[1]', '.one-lsp/rpc-bindings.json#handlers[0]']);
  for (const l of [http,grpc]) {
    assert.equal(l.source,'external');
    assert.deepEqual(l.range,l.site);
    const site = point(l.uri,l.site.start);
    const [lens] = await send('textDocument/codeLens',{textDocument:{uri:l.uri}});
    assert.equal(lens.command.command,'one-lsp.openRPC');
    assert.deepEqual(lens.command.arguments,[l.uri,l.site.start]);
    const remote = {uri:l.handler.uri,range:l.handler.selectionRange};
    assert.deepEqual(await send('oneLsp/rpcTarget',site),[remote]);
    assert.deepEqual(await send('textDocument/implementation',site),[remote]);
    const [local] = await send('textDocument/definition',site);
    assert(local && local.uri!==remote.uri);
    if (l === http) assert.match(local.uri,/\/src\/net\/http\/client\.go$/);
    const hover = await send('textDocument/hover',site);
    assert(hover.contents.includes(l.to) && hover.contents.includes('rpc-bindings.json'));
    const refs = await send('textDocument/references',{...point(remote.uri,remote.range.start),context:{includeDeclaration:false}});
    assert.equal(refs.filter(r=>r.uri===l.uri && r.range.start.line===l.site.start.line).length,1);
    const incoming = await send('callHierarchy/incomingCalls',{item:l.handler});
    assert(incoming.some(c=>c.from.name===l.caller.name));
    const outgoing = await send('callHierarchy/outgoingCalls',{item:l.caller});
    assert(outgoing.some(c=>c.to.name===l.handler.name));
  }
  const go = {uri:http.uri};
  const moved = '\n\n' + source;
  await notify('textDocument/didOpen',{textDocument:{...go,languageId:'go',text:moved,version:1}});
  const movedLink = (await report()).links.find(l=>l.uri===http.uri);
  assert.equal(movedLink.site.start.line,http.site.start.line+2);
  const update = (version,text) => notify('textDocument/didChange',{textDocument:{...go,version},contentChanges:[{text}]});
  await update(2, source.replace('return http.Get(endpoint)','http.Get(endpoint)\n\treturn http.Get(endpoint)'));
  assert.match((await report()).issues.join(' '),/ambiguous call/);
  assert.deepEqual(await send('textDocument/codeLens',{textDocument:go}),[]);
  await update(3, source.replace('Lookup','Renamed'));
  assert.match((await report()).issues.join(' '),/no matching declaration/);
  await notify('textDocument/didClose',{textDocument:go});
  const named = 'checkout/renamed.go';
  fs.renameSync(path.join(root,'checkout/client.go'),path.join(root,named));
  await watched('checkout/client.go',3);
  await watched(named,1);
  const renamed = (await report()).links.find(l=>l.from==='shop/checkout');
  assert.equal(renamed.uri,uri(named));
  assert.equal(renamed.handler.name,'item');
  const stale = point(renamed.uri,renamed.site.start);
  assert.match((await write('{')).issues.join(' '),/rpc-bindings.json/);
  assert.deepEqual(await send('oneLsp/rpcTarget',stale),[]);
  assert.equal((await write(config)).links.length,2);
  fs.unlinkSync(path.join(root,file));
  await watched(file,3);
  assert.deepEqual(await report(),{issues:[],links:[]});
  assert.equal((await write(config,1)).links.length,2);
  assert(refreshes()>0);
  await stop();
});
test('preview and coexistence of source comments and external rules', async t => {
  const {uri,root,read,report,notify,send,point,stop} = await start(t,'rpc');
  const file = '.one-lsp/rpc-bindings.json';
  const preview = () => send('oneLsp/previewRPCBindings',{uri:uri('')});
  const {bindings,issues} = await preview();
  assert.deepEqual(issues,[]);
  const expected = JSON.parse(fs.readFileSync(path.resolve(__dirname,'../../examples/rpc-external',file),'utf8'));
  const ordered = calls => [...calls].sort((a,b)=>a.caller.localeCompare(b.caller));
  assert.deepEqual(ordered(bindings.calls),ordered(expected.calls));
  assert.deepEqual(bindings.handlers,expected.handlers);
  assert(!fs.existsSync(path.join(root,file)));
  const install = async bindings => {
    fs.writeFileSync(path.join(root,file),JSON.stringify(bindings));
    await notify('workspace/didChangeWatchedFiles',{changes:[{uri:uri(file),type:2}]});
    return report();
  };
  const both = await install(bindings);
  assert.deepEqual(both.issues,[]);
  assert.equal(both.links.length,2);
  for (const l of both.links) {
    assert(l.handler && l.source==='both');
    assert.equal((await send('textDocument/codeLens',{textDocument:{uri:l.uri}})).length,1);
    const refs = await send('textDocument/references',{...point(l.handler.uri,l.handler.selectionRange.start),context:{includeDeclaration:false}});
    assert.equal(refs.filter(r=>r.uri===l.uri && r.range.start.line===l.site.start.line).length,1);
    const incoming = await send('callHierarchy/incomingCalls',{item:l.handler});
    const remotes = incoming.filter(c=>c.from.uri===l.uri);
    assert.equal(remotes.length,1);
    assert.equal(remotes[0].fromRanges.length,1);
  }
  const go = uri('checkout/client.go');
  const changed = structuredClone(bindings);
  changed.calls.find(c=>c.caller==='checkout.Lookup').via = 'service:shop/catalog';
  const conflicting = (await install(changed)).links.find(l=>l.uri===go);
  assert.match(conflicting.issue,/conflicting/);
  assert(!conflicting.handler);
  assert.deepEqual(await send('oneLsp/rpcTarget',point(go,conflicting.site.start)),[]);
  const duplicate = (await install({...bindings,calls:bindings.calls.concat(bindings.calls)})).links;
  assert.equal(duplicate.length,2);
  const bad = await install({...bindings, handlers:[{...bindings.handlers[0],file:'../outside.go'}]});
  assert.match(bad.issues.join(' '),/relative to the service root/);
  assert(bad.links.every(l=>l.handler)); // inline handlers still work
  const src = read('checkout/client.go').replace('endpoint :=','http.Get("unrelated")\n\tendpoint :=');
  await notify('textDocument/didOpen',{textDocument:{uri:go,languageId:'go',version:1,text:src}});
  const skipped = await preview();
  assert.match(skipped.issues.join(' '),/ambiguous call/);
  assert.equal(skipped.bindings.calls.length,1);
  assert((await report()).links.find(l=>l.uri===go).handler.name==='item');
  await stop();
});

test('external Java selectors distinguish overloads, receivers and nested calls', async t => {
  const {uri,root,notify,report,stop,send} = await start(t,'rpc');
  const file = '.one-lsp/rpc-bindings.json';
  const open = (name,text) => notify('textDocument/didOpen',{textDocument:{uri:uri(name),languageId:'java',version:1,text}});
  await open('checkout/Client.java',`package web;
class Client {
    void load() { search.get(); }
    String load(int id) {
        String text = "catalog.get(id)";
        search.get(id);
        return catalog.get(request(id));
    }
}`);
  await open('catalog/Orders.java',`package shop;
class Orders {
    String fetch(int id) { return ""; }
    String fetch(int id, String name) { return ""; }
}`);
  const call = {service:'shop/checkout',caller:'web.Client.load',call:'catalog.get',operation:'GET /admin',via:'env:ADMIN_URL'};
  const handler = {service:'shop/catalog',handler:'shop.Orders.fetch',operation:call.operation,arity:1};
  const install = async () => {
    fs.writeFileSync(path.join(root,file),JSON.stringify({version:1,calls:[call],handlers:[handler]}));
    await notify('workspace/didChangeWatchedFiles',{changes:[{uri:uri(file),type:2}]});
    return report();
  };
  assert.match((await install()).issues.join(' '),/ambiguous declaration/);
  call.arity=1;
  call.call='get';
  assert.match((await install()).issues.join(' '),/ambiguous call/);
  call.call='catalog.get';
  const result = await install();
  assert.deepEqual(result.issues,[]);
  const external = result.links.find(l=>l.uri===uri('checkout/Client.java'));
  assert.equal(external.handler.name,'fetch');
  assert.equal(external.handler.selectionRange.start.line,2);
  assert.equal(external.site.start.line,6);
  assert.equal(external.site.start.character,'        return catalog.'.length);
  const template = await send('oneLsp/previewRPCBindings',{uri:uri('')});
  assert.equal(template.bindings.calls.length,2);
  await stop();
});
