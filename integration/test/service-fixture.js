const { execFile } = require('node:child_process');
const { promisify } = require('node:util');
const { once } = require('node:events');
const fs = require('node:fs');
const path = require('node:path');
const net = require('node:net');
const { createMessageConnection, StreamMessageReader, StreamMessageWriter } = require('vscode-jsonrpc/node');

const windows = process.platform === 'win32';
const exec = promisify(execFile);
const binary = process.env.LSP_BINARY || path.resolve(__dirname, '../bin', windows ? 'one-lsp.exe' : 'one-lsp');

function fixture(t) {
  // Keep AF_UNIX paths short even with the macOS per-user TMPDIR.
  const home = fs.mkdtempSync(path.join(windows ? require('node:os').tmpdir() : '/tmp','one lsp-'));
  const dir = path.join(home, windows ? 'one-lsp' : '.local/share/one-lsp');
  const run = path.join(dir, 'run');
  const server = path.join(dir, windows ? 'one-lsp.exe' : 'one-lsp');
  const db = path.join(home, 'index');
  const env = {
    ...process.env, HOME: home, LOCALAPPDATA: home, ONE_LSP_INDEX_CACHE: db,
    ONE_LSP_CACHE: path.join(home, 'cache'), GRADLE_USER_HOME: path.join(home, 'gradle'),
    MAVEN_REPO_LOCAL: path.join(home, 'm2'),
  };
  const service = async (...args) => JSON.parse((await exec(server, ['service', ...args], {env, timeout: 15000})).stdout);
  fs.mkdirSync(dir, { recursive: true });
  fs.copyFileSync(binary, server);
  t.after(async () => {
    await service('stop').catch(() => {});
    fs.rmSync(home, { recursive: true, force: true, maxRetries: 8 });
  });
  return {home, dir, run, server, db, env, service};
}

async function connect(t, {run, service}, type) {
  const endpoint = windows ? (await service('ensure'))[type+'Pipe'] : path.join(run, type+'.sock');
  const stream = net.createConnection(endpoint);
  await once(stream,'connect');
  const closed = once(stream,'close');
  const rpc = createMessageConnection(new StreamMessageReader(stream),new StreamMessageWriter(stream));
  t.after(() => { rpc.dispose(); stream.destroy(); });
  rpc.listen();
  const send = (method,params={}) => rpc.sendRequest(method,params);
  const notify = (method,params={}) => rpc.sendNotification(method,params);
  return {stream, closed, send, notify};
}

module.exports = {fixture, connect, binary};
