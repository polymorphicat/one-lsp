const { execFile } = require('node:child_process');
const fs = require('node:fs');
const net = require('node:net');
const os = require('node:os');
const { isAbsolute, join } = require('node:path');
const { setTimeout: delay } = require('node:timers/promises');
const { promisify } = require('node:util');

const run = promisify(execFile);

// The daemon always owns the per-user sockets, independent of where its
// executable was installed. Never search a workspace or its PATH.
function serviceDirectory() {
  return join(os.homedir(), '.local', 'share', 'one-lsp');
}

function executable(file) {
  try {
    fs.accessSync(file, fs.constants.X_OK);
    return fs.statSync(file).isFile();
  } catch {
    return false;
  }
}

async function findServer({ workspace, extensions }) {
  if (!workspace.isTrusted) return;
  const custom = workspace.getConfiguration('one-lsp').inspect('serverPath')?.globalValue;
  if (custom) {
    return typeof custom === 'string' && isAbsolute(custom) && executable(custom) ? custom : undefined;
  }
  const file = join(serviceDirectory(), 'one-lsp');
  if (!executable(file)) {
    // An optional provider may still be copying its binary on first login.
    await extensions.getExtension('rivetcat.one-lsp-server')?.activate();
  }
  return executable(file) ? file : undefined;
}

function connect(socket) {
  return new Promise((resolve, reject) => {
    const stream = net.createConnection(socket);
    stream.once('error', reject);
    stream.once('connect', () => {
      stream.removeListener('error', reject);
      resolve({ reader: stream, writer: stream });
    });
  });
}

// Run the same short control command on initial activation and on reconnect.
// It serializes startup with an in-progress upgrade and validates the private
// directory. Only the daemon owns the workspace and snapshot sockets.
function workspaceTransport(executable, signal, t) {
  const socket = join(serviceDirectory(), 'run', 'workspace.sock');
  let last = 0;
  let backoff = 0;
  return async () => {
    let failures = 0;
    for (;;) {
      signal.throwIfAborted();
      backoff = Date.now() - last < 3000 ? Math.min(2000, backoff * 2 + 75) : 0;
      last = Date.now();
      if (backoff) await delay(backoff, undefined, { signal });
      try {
        await run(executable, ['service', 'ensure'], { cwd: os.homedir(), timeout: 20000, signal });
        return await connect(socket);
      } catch (err) {
        if (signal.aborted) throw err;
        if (err.code === 'ENOENT' && err.path === executable) throw new Error(t('activation.missingServer'));
        // A dying service may close the control socket mid-command.
        if (err.code === 1 && ++failures <= 3) continue;
        if (!['ENOENT', 'ECONNRESET', 'ECONNREFUSED', 'ETXTBSY'].includes(err.code) && !err.killed) {
          throw new Error(t('activation.serviceFailed', err.message));
        }
      }
    }
  };
}

module.exports = { findServer, workspaceTransport };
