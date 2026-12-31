// Integration checks against pinned, downloaded Go modules. Only reads the
// checkout and asks One LSP for locations. No upstream tests are executed.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { spawn, execFileSync } = require('node:child_process');
const { once } = require('node:events');
const { pathToFileURL } = require('node:url');
const { createMessageConnection, StreamMessageReader, StreamMessageWriter } = require('vscode-jsonrpc/node');

const modules = {
  'github.com/go-chi/chi/v5@v5.2.1': [
    ['chi.go', 62, 'NewMux', 'mux.go', 52],
    ['mux.go', 55, 'NewRouteContext', 'context.go', 33],
    ['mux.go', 282, 'NewRouter', 'chi.go', 61],
  ],
  'golang.org/x/sync@v0.11.0': [
    ['errgroup/errgroup_test.go', 48, 'Go', 'errgroup/errgroup.go', 69],
    ['errgroup/errgroup_test.go', 58, 'Wait', 'errgroup/errgroup.go', 55],
    ['errgroup/errgroup_test.go', 69, 'WithContext', 'errgroup/errgroup.go', 48],
  ],
  'google.golang.org/grpc@v1.71.0': [
    ['clientconn.go', 248, 'NewClient', 'clientconn.go', 145],
    ['clientconn.go', 296, 'Connect', 'clientconn.go', 680],
    ['clientconn_test.go', 1044, 'NewClient', 'clientconn.go', 145],
  ],
};
const cache = process.env.GOMODCACHE || execFileSync('go', ['env', 'GOMODCACHE'], { encoding: 'utf8' }).trim();
const bin = process.env.LSP_BINARY || path.resolve(__dirname, '../bin/one-lsp' + (process.platform === 'win32' ? '.exe' : ''));
async function run(mod, cases) {
  const dir = path.join(cache, mod);
  assert(fs.existsSync(dir), 'Run go mod download ' + mod);
  const uri = name => pathToFileURL(path.join(dir, name)).href;
  const line = (name, n) => fs.readFileSync(path.join(dir, name), 'utf8').split('\n')[n-1];
  const child = spawn(bin, [], {stdio:['pipe','pipe','inherit']});
  const done = once(child, 'exit');
  const client = createMessageConnection(new StreamMessageReader(child.stdout),new StreamMessageWriter(child.stdin));
  const send = (method, params) => Promise.race([client.sendRequest(method,params),done.then(() => { throw Error('unexpected server exit'); })]);
  const memory = () => process.platform === 'linux' ? fs.readFileSync('/proc/' + child.pid + '/status','utf8').match(/VmHWM:\s+(\d+)/)[1] + ' KiB' : '';
  client.listen();
  try {
    let start = Date.now();
    await send('initialize',{rootUri:uri(''),capabilities:{},initializationOptions:{indexMode:process.env.ONE_LSP_TEST_INDEX_MODE}});
    await client.sendNotification('initialized', {});
    const scanned = [Date.now()-start, memory()];
    start = Date.now();
    for (const [file, n, name, dest, target] of cases) {
      const position = { line:n-1, character:line(file,n).indexOf(name+'(') };
      const point = { textDocument:{uri:uri(file)},position };
      assert(position.character >= 0);
      const defs = await send('textDocument/definition',point);
      const column = line(dest,target).indexOf(name+'(');
      assert(column >= 0);
      assert.deepEqual(defs, [{uri:uri(dest),range:{
        start:{line:target-1,character:column},end:{line:target-1,character:column+name.length}
      }}], file + ':' + n + ' ' + name);
      assert((await send('textDocument/hover',point))?.contents.includes(name));
      const refs = await send('textDocument/references',{textDocument:{uri:uri(dest)},position:defs[0].range.start,context:{includeDeclaration:false}});
      assert(refs.some(r=>r.uri===uri(file) && r.range.start.line===position.line && r.range.start.character===position.character));
    }
    console.log(mod, cases.length*3,'checks, scan', ...scanned,'queries', Date.now()-start, memory());
    await send('shutdown', {});
    await client.sendNotification('exit');
    assert.deepEqual(await done, [0,null]);
  } finally { client.dispose(); child.kill(); }
}
(async()=>{for(const [mod,cases] of Object.entries(modules))await run(mod,cases)})().catch(e=>{console.error(e);process.exitCode=1});
