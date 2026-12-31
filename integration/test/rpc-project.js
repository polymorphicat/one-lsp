// Use the published grpc-go interop programs, with a test-only service map.
// Copy source bytes to a temporary workspace. Never edit or run upstream code.
const { test } = require('node:test');
const assert = require('node:assert/strict');
const { execFileSync } = require('node:child_process');
const fs = require('node:fs');
const path = require('node:path');
const { start } = require('./rpc-client');

test('grpc-go v1.71.0 interop via external rules only', {timeout:60000}, async t => {
  const cache = process.env.GOMODCACHE || execFileSync('go', ['env','GOMODCACHE'], {encoding:'utf8'}).trim();
  const source = path.join(cache, 'google.golang.org/grpc@v1.71.0');
  assert(fs.existsSync(source), 'Run go mod download google.golang.org/grpc@v1.71.0');
  const client = 'interop/http2/negative_http2_client.go';
  const server = 'interop/test_utils.go';
  const contract = fs.readFileSync(path.join(source,'interop/grpc_testing/test_grpc.pb.go'),'utf8');
  const method = contract.match(/TestService_UnaryCall_FullMethodName\s*=\s*"([^"]+)"/)[1];
  const operation = 'grpc ' + method;
  const functions = ['rstAfterHeader','rstDuringData','rstAfterData'];
  const calls = functions.map(fn => ({
    service:'default/client',caller:'main.'+fn,call:'tc.UnaryCall',operation,via:'service:default/interop',
  }));
  const rules = {version:1,calls,handlers:[{service:'default/interop',handler:'interop.testServer.UnaryCall',operation}]};
  const config = {version:1,services:[{name:'client',root:'interop/http2'},{name:'interop',root:'interop'}]};
  const file = '.one-lsp/rpc-bindings.json';
  let files = 0;
  function setup(root) {
    const copy = dir => {
      for (const e of fs.readdirSync(path.join(source,dir), {withFileTypes:true})) {
        const rel = path.join(dir,e.name);
        if (e.isDirectory()) copy(rel);
        if (e.isFile() && (/\.go$/.test(e.name) || e.name==='go.mod' || e.name==='go.sum')) {
          fs.mkdirSync(path.dirname(path.join(root,rel)),{recursive:true});
          fs.copyFileSync(path.join(source,rel),path.join(root,rel));
          if (e.name.endsWith('.go')) ++files;
        }
      }
    };
    copy('');
    fs.mkdirSync(path.join(root,'.one-lsp'));
    fs.writeFileSync(path.join(root,'.one-lsp/rpc.json'),JSON.stringify(config));
    fs.writeFileSync(path.join(root,file),JSON.stringify(rules));
  }
  const {root,uri,send,notify,report,point,stop,pid,initTime} = await start(t,setup);
  const peak = () => process.platform==='linux'
    ? Number(fs.readFileSync('/proc/'+pid+'/status','utf8').match(/VmHWM:\s+(\d+)/)[1])/1024 : null;
  const afterScan = peak();
  const before = Date.now();
  const result = await report();
  assert.deepEqual(result.issues,[]);
  assert.equal(result.links.length,3);
  for (const [i,l] of result.links.entries()) {
    assert.equal(l.source,'external');
    assert.equal(l.caller.name,functions[i]);
    assert.equal(l.uri,uri(client));
    assert.equal(l.site.start.line+1,[82,93,104][i]);
    assert.equal(l.handler.uri,uri(server));
    assert.equal(l.handler.selectionRange.start.line+1,727);
    const [impl] = await send('textDocument/implementation',point(l.uri,l.site.start));
    assert.deepEqual(impl,{uri:uri(server),range:l.handler.selectionRange});
  }
  const lenses = await send('textDocument/codeLens',{textDocument:{uri:uri(client)}});
  assert.equal(lenses.length,3);
  const rpcMs = Date.now()-before;
  const afterRPC = afterScan === null ? null : Math.max(afterScan,peak());
  calls.push({...calls[0],caller:'main.goaway',call:'interop.DoLargeUnaryCall'});
  fs.writeFileSync(path.join(root,file),JSON.stringify(rules));
  await notify('workspace/didChangeWatchedFiles',{changes:[{uri:uri(file),type:2}]});
  const more = await report();
  assert.equal(more.links.length,3);
  assert.match(more.issues.join(' '),/ambiguous call/);
  for (const name of [client,server]) {
    assert(fs.readFileSync(path.join(source,name)).equals(fs.readFileSync(path.join(root,name))));
  }
  console.log({files,initTime,rpcMs,scanPeakMiB:afterScan,rpcPeakMiB:afterRPC});
  await stop();
});
