const { execFile } = require('node:child_process');
const fs = require('node:fs');
const net = require('node:net');
const os = require('node:os');
const { dirname, join } = require('node:path');
const { setTimeout: delay } = require('node:timers/promises');
const { promisify } = require('node:util');

const run = promisify(execFile);

// A manual VSIX installation may have no standalone server yet. Publish one
// complete executable, without clobbering an update or a racing window.
function installedServer(bundled) {
  const dir = join(os.homedir(), '.local', 'share', 'one-lsp');
  const target = join(dir, 'one-lsp');
  if (fs.existsSync(target)) return target;
  fs.mkdirSync(dir, { recursive: true, mode: 0o700 });
  const tmp = fs.mkdtempSync(join(dir, 'bootstrap-'));
  const candidate = join(tmp, 'one-lsp');
  try {
    fs.copyFileSync(bundled, candidate);
    fs.chmodSync(candidate, 0o755);
    try { fs.linkSync(candidate, target); }
    catch (err) { if (err.code !== 'EEXIST') throw err; }
  } finally {
    fs.rmSync(tmp, { recursive: true, force: true });
  }
  return target;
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
  const socket = join(dirname(executable), 'run', 'workspace.sock');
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
        // A dying service may close the control socket mid-command.
        if (err.code === 1 && ++failures <= 3) continue;
        if (!['ENOENT', 'ECONNRESET', 'ECONNREFUSED', 'ETXTBSY'].includes(err.code) && !err.killed) {
          throw new Error(t('activation.serviceFailed', err.message));
        }
      }
    }
  };
}

module.exports = { installedServer, workspaceTransport };
