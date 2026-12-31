const assert = require('node:assert/strict');
const { spawn } = require('node:child_process');
const { once } = require('node:events');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { pathToFileURL } = require('node:url');
const { createMessageConnection, StreamMessageReader, StreamMessageWriter } = require('vscode-jsonrpc/node');

async function start(t, example, onProgress, cacheDir, languages, sourceDownloadGroups, indexMode) {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'one-lsp rpc-'));
  if (typeof example === 'function') example(root);
  else fs.cpSync(path.resolve(__dirname, '../../examples', example), root, {
    recursive: true, filter: p => !['.gradle', '.kotlin', 'build', 'out', '.idea'].includes(path.basename(p)),
  });
  return connect(t, root, { indexMode, onProgress, cacheDir, languages, sourceDownloadGroups });
}

async function connect(t, root, { onWork, indexMode, indexStatusVersion = 1, goBuild, fallbackFlags, cargo, cfg, onDiagnosticRefresh, versionedEdits=false, onProgress, cacheDir, snapshot, languages, sourceDownloadGroups }) {
  const uri = name => pathToFileURL(path.join(root,name)).href;
  const read = name => fs.readFileSync(path.join(root,name),'utf8');
  const command = process.env.LSP_BINARY || path.resolve(__dirname,'../bin/one-lsp' + (process.platform === 'win32' ? '.exe' : ''));
  const child = spawn(command, snapshot ? ['--stdio', '--snapshot'] : [], {
    stdio: ['pipe','pipe','inherit'],
    env: { ...process.env, ONE_LSP_INDEX_CACHE: cacheDir || path.join(root, '.go', 'index') },
  });
  const done = once(child,'exit');
  const client = createMessageConnection(new StreamMessageReader(child.stdout), new StreamMessageWriter(child.stdin));
  t.after(() => {
    client.dispose();
    child.kill();
    // Snapshot callers own their immutable root across server restarts.
    if (!snapshot) fs.rmSync(root, { recursive:true, force:true });
  });
  let refreshes = 0;
  client.onRequest('workspace/codeLens/refresh', () => { ++refreshes; return null; });
  if (onDiagnosticRefresh) client.onRequest('workspace/diagnostic/refresh', () => { onDiagnosticRefresh(); return null; });
  if (onWork) client.onNotification('$/progress', onWork);
  if (onProgress) client.onNotification('oneLsp/indexProgress', onProgress);
  client.listen();
  const send = (method, params) => client.sendRequest(method,params);
  const notify = (method, params) => client.sendNotification(method,params);
  const point = (uri,position) => ({ textDocument:{uri},position });
  const before = Date.now();
  const init = await send('initialize', {
    rootUri:uri(''),
    capabilities:{textDocument:{diagnostic:{}},window:{workDoneProgress:!!onWork},workspace:{diagnostics:{refreshSupport:!!onDiagnosticRefresh},workspaceEdit:{documentChanges:versionedEdits},codeLens:{refreshSupport:true}}},
    initializationOptions:{goBuild,fallbackFlags,cargo,cfg,indexStatusVersion:onProgress ? indexStatusVersion : undefined,indexMode,languages,sourceDownloadGroups,status:!!onProgress,rpcEnvironment:{'shop/checkout':{ADMIN_URL:'catalog-api:8080'}}},
  });
  if (snapshot) {
    assert.equal(init.capabilities.positionEncoding, 'utf-16');
    assert(init.capabilities.definitionProvider && init.capabilities.referencesProvider);
    assert(!init.capabilities.codeLensProvider);
  } else {
    assert(init.capabilities.codeLensProvider);
  }
  const initTime = Date.now() - before;
  await notify('initialized',{});
  const report = () => send('oneLsp/rpc',{});
  const stop = async () => {
    await send('shutdown',{});
    await notify('exit');
    assert.deepEqual(await done,[0,null]);
  };
  return {capabilities:init.capabilities,root,uri,read,pid:child.pid,initTime,send,notify,point,report,stop,refreshes:()=>refreshes};
}

const openSnapshot = (t, root, cacheDir) => connect(t, root, { snapshot: true, cacheDir });
module.exports = { start, openSnapshot, connect };
