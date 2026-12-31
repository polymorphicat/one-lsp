// Each measurement starts a new server. Only the "warm" process reuses an
// index DB. All three use the same project and dependency/build caches.
const assert = require('node:assert/strict');
const { spawn } = require('node:child_process');
const { once } = require('node:events');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { pathToFileURL } = require('node:url');
const { createMessageConnection, StreamMessageReader, StreamMessageWriter } = require('vscode-jsonrpc/node');

const binary = process.env.LSP_BINARY || path.resolve(__dirname, '../bin/one-lsp');
const baseline = process.env.LSP_BASELINE || binary;
const rounds = Number(process.env.BENCH_ROUNDS || 3);
const roots = process.argv.slice(2).map(root => fs.realpathSync(root));
const mib = bytes => (bytes / 1048576).toFixed(2);

async function measure(root, mode, cache, round) {
  const before = performance.now();
  const child = spawn(mode === 'base' ? baseline : binary, ['--stdio'], {
    stdio: ['pipe', 'pipe', 'inherit'],
    env: { ...process.env, ONE_LSP_INDEX_CACHE: mode === 'base' ? 'off' : cache },
  });
  const done = once(child, 'exit');
  const client = createMessageConnection(new StreamMessageReader(child.stdout), new StreamMessageWriter(child.stdin));
  const timer = setTimeout(() => child.kill(), 180000);
  try {
    client.listen();
    // No progress option, so initialize waits for all workspace indexes.
    await client.sendRequest('initialize', { rootUri: pathToFileURL(root).href, capabilities: {} });
    const elapsed = performance.now() - before;
    await client.sendNotification('initialized', {});
    const s = await client.sendRequest('oneLsp/status', {});
    const peak = process.platform === 'linux'
      ? mib(1024 * Number(fs.readFileSync('/proc/' + child.pid + '/status', 'utf8').match(/VmHWM:\s+(\d+)/)[1])) : '';
    const c = s.cache;
    if (mode !== 'base') assert(c?.enabled && !c.errors, JSON.stringify(c));
    await client.sendRequest('shutdown');
    await client.sendNotification('exit');
    assert.deepEqual(await done, [0, null]);
    const disk = mode === 'base' ? 0 : fs.readdirSync(cache).reduce((sum, name) =>
      sum + fs.statSync(path.join(cache, name)).size, 0);
    const project = '"' + path.basename(root).replaceAll('"', '""') + '"';
    console.log([project, round, mode, elapsed.toFixed(1), s.memoryKind, mib(s.memoryBytes), peak, s.files, s.jars,
      c?.files.hits, c?.files.misses, c?.archives.hits, c?.archives.misses, c?.writes, mib(disk)].join(','));
    return [s.files, s.jars];
  } finally {
    clearTimeout(timer);
    client.dispose();
    child.kill();
  }
}

async function main() {
  assert(roots.length && Number.isInteger(rounds) && rounds > 0, 'Pass one or more project directories');
  console.log('project,round,mode,startupMs,memoryKind,memoryMiB,peakMiB,files,jars,fileHits,fileMisses,jarHits,jarMisses,writes,dbMiB');
  for (let round = 1; round <= rounds; ++round) {
    for (const root of roots) {
      const cache = fs.mkdtempSync(path.join(os.tmpdir(), 'one-lsp-bench-'));
      try {
        const modes = round % 2 ? ['base', 'fill', 'warm'] : ['fill', 'warm', 'base'];
        let counts;
        for (const mode of modes) {
          const current = await measure(root, mode, cache, round);
          if (counts) assert.deepEqual(current, counts, 'different project sizes');
          counts = current;
        }
      } finally {
        fs.rmSync(cache, {recursive: true, force: true});
      }
    }
  }
}

main().catch(err => { console.error(err); process.exitCode = 1; });
