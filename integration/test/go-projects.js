// Navigation and unsaved edits against pinned Go modules. The checkout is
// read-only and no upstream tests are executed.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { spawn, execFileSync } = require('node:child_process');
const { once } = require('node:events');
const { pathToFileURL } = require('node:url');
const { createMessageConnection, StreamMessageReader, StreamMessageWriter } = require('vscode-jsonrpc/node');

const { apply } = require('./edit-fixture');

const modules = {
  'github.com/go-chi/chi/v5@v5.2.1': {
    file: 'mux.go', receiver: 'Mux', method: 'Get', args: '"/probe",nil', invalid: '123,nil',
    navigation: [
      ['chi.go', 62, 'NewMux', 'mux.go', 52],
      ['mux.go', 55, 'NewRouteContext', 'context.go', 33],
      ['mux.go', 282, 'NewRouter', 'chi.go', 61],
    ],
  },
  'golang.org/x/sync@v0.11.0': {
    file: 'errgroup/errgroup.go', receiver: 'Group', method: 'SetLimit', args: '3', invalid: '"bad"',
    navigation: [
      ['errgroup/errgroup_test.go', 48, 'Go', 'errgroup/errgroup.go', 69],
      ['errgroup/errgroup_test.go', 58, 'Wait', 'errgroup/errgroup.go', 55],
      ['errgroup/errgroup_test.go', 69, 'WithContext', 'errgroup/errgroup.go', 48],
    ],
  },
  'google.golang.org/grpc@v1.71.0': {
    file: 'clientconn.go', receiver: 'ClientConn', method: 'GetMethodConfig', args: '"/probe"', invalid: '123',
    navigation: [
      ['clientconn.go', 248, 'NewClient', 'clientconn.go', 145],
      ['clientconn.go', 296, 'Connect', 'clientconn.go', 680],
      ['clientconn_test.go', 1044, 'NewClient', 'clientconn.go', 145],
    ],
  },
};

async function checkEdits({file, receiver, method, args, invalid}, dir, uri, client, send) {
  const original = fs.readFileSync(path.join(dir, file), 'utf8');
  const start = original + '\n';
  const line = start.split('\n').length - 1;
  const prefix = `func probe(r *${receiver}){(*${receiver}).${method}(r /* , */,`;
  const call = values => start + prefix + values + ')}\n';
  const good = call(args);
  const textDocument = {uri:uri(file)};
  const query = (op, character) => send('textDocument/'+op, {textDocument,position:{line,character}});
  const change = (version, text) => client.sendNotification('textDocument/didChange', {
    textDocument:{...textDocument,version}, contentChanges:[{text}],
  });
  // Missing optional dependencies can affect upstream diagnostics. Inspect
  // just the appended call and require the precise new argument error.
  const problems = async () => (await send('textDocument/diagnostic', {textDocument})).items
    .filter(d => d.range.start.line >= line);
  const format = () => send('textDocument/formatting', {textDocument,options:{tabSize:8,insertSpaces:false}});

  await client.sendNotification('textDocument/didOpen', {textDocument:{...textDocument,languageId:'go',version:1,text:good}});
  assert.deepEqual(await problems(), []);
  assert.equal((await query('signatureHelp', prefix.length-1)).activeParameter, 0);
  const signature = await query('signatureHelp', prefix.length);
  assert.equal(signature.activeParameter, 1);
  assert(signature.signatures[0].parameters[0].label.endsWith('*' + receiver));
  const items = await query('completion', prefix.indexOf(method)+2);
  assert(items.some(item => item.label === method));
  assert.equal(apply(good, await format()), execFileSync('gofmt', [], {input:good, encoding:'utf8', timeout:5000}));

  await change(2, call(invalid));
  const errors = await problems();
  assert.equal(errors.length, 1);
  assert.equal(errors[0].code, 'go.type');
  assert.equal(errors[0].range.start.character, prefix.length);
  await change(3, good);
  assert.deepEqual(await problems(), []);
  const comment = '// ' + receiver.slice(0,2);
  await change(4, start + comment);
  assert.deepEqual(await query('completion', comment.length), []);
  await change(5, start + 'func probe(');
  assert.deepEqual(await format(), []);
  await client.sendNotification('textDocument/didClose', {textDocument});
  assert.deepEqual(await problems(), []);
  assert.equal(fs.readFileSync(path.join(dir, file), 'utf8'), original);
}

const cache = process.env.GOMODCACHE || execFileSync('go', ['env', 'GOMODCACHE'], { encoding: 'utf8' }).trim();
const bin = process.env.LSP_BINARY || path.resolve(__dirname, '../bin/one-lsp' + (process.platform === 'win32' ? '.exe' : ''));
async function run(mod, project) {
  const cases = project.navigation;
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
    await send('initialize',{rootUri:uri(''),capabilities:{textDocument:{diagnostic:{}}},initializationOptions:{indexMode:process.env.ONE_LSP_TEST_INDEX_MODE}});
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
    start = Date.now();
    await checkEdits(project, dir, uri, client, send);
    console.log(mod, 'edit checks', Date.now()-start, memory());
    await send('shutdown', {});
    await client.sendNotification('exit');
    assert.deepEqual(await done, [0,null]);
  } finally { client.dispose(); child.kill(); }
}
(async()=>{for(const [mod,project] of Object.entries(modules))await run(mod,project)})().catch(e=>{console.error(e);process.exitCode=1});
