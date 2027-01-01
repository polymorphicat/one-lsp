// Optional live-service experiment. Only the daemon decides when to collect.
const {test} = require('node:test');
const assert = require('node:assert/strict');
const {execFileSync, spawn} = require('node:child_process');
const {once} = require('node:events');
const {createHash} = require('node:crypto');
const fs = require('node:fs');
const path = require('node:path');
const {setTimeout: delay} = require('node:timers/promises');
const {pathToFileURL} = require('node:url');
const {fixture, connect} = require('./service-fixture');

const revision = require('./build-projects.json')['apache/kafka'];
const caller = 'core/src/main/scala/kafka/server/ReplicaManager.scala';
const target = 'clients/src/main/java/org/apache/kafka/common/TopicPartition.java';
const uri = file => pathToFileURL(file).href;
const point = (file, position) => ({textDocument:{uri:uri(file)}, position});

function verifyKafka(root) {
  const git = (...args) => execFileSync('git', args, {cwd:root, timeout:30000, encoding:'utf8'}).trim();
  assert.equal(git('rev-parse', 'HEAD'), revision);
  assert.equal(git('status', '--porcelain'), '', 'use a clean Kafka checkout');
}

function smallProject(home, name) {
  const root = path.join(home, name);
  fs.mkdirSync(root);
  fs.writeFileSync(path.join(root, 'Probe.java'),
    'package ' + name + ';\nclass Probe {\n  int answer(){return 1;}\n  int use(){return answer();}\n}\n');
  return root;
}

async function workspace(t, host, roots, processId) {
  const client = await connect(t, host, 'workspace');
  const {serverInfo} = await client.send('initialize', {
    processId,
    workspaceFolders:roots.map(root => ({uri:uri(root), name:path.basename(root)})),
    initializationOptions:{languages:['java','scala'], indexMode:'onDemand'},
  });
  assert.equal(serverInfo.pid, host.pid);
  await client.notify('initialized');
  return client;
}

async function probe(client, root) {
  const file = path.join(root, 'Probe.java');
  const hits = await client.send('textDocument/definition', point(file,{line:3,character:20}));
  assert.deepEqual(hits.map(hit => [hit.uri,hit.range.start]), [[uri(file),{line:2,character:6}]]);
}

async function scan(client, kafka) {
  const from = path.join(kafka, caller), to = path.join(kafka, target);
  const line = 54;
  const character = fs.readFileSync(from, 'utf8').split('\n')[line].indexOf('TopicPartition');
  assert(character >= 0);
  const defs = await client.send('textDocument/definition', point(from,{line,character}));
  assert.deepEqual(defs.map(hit => [hit.uri,hit.range.start]), [[uri(to),{line:24,character:19}]]);
  const direct = await client.send('oneLsp/status');
  assert(direct.loaded <= 6);
  const refs = await client.send('textDocument/references',
    {...point(to,defs[0].range.start),context:{includeDeclaration:false}});
  assert(refs.some(hit => hit.uri === uri(from) && hit.range.start.line === line &&
    hit.range.start.character === character));
  const all = await client.send('oneLsp/status');
  assert.equal(all.loaded, all.discovered);
  assert.equal(all.failed, 0);
  assert(all.loaded > 5000);
  return {references:refs.length, directFiles:direct.loaded, fullFiles:all.loaded};
}

async function sample(host) {
  const state = await host.service('memory');
  assert.equal(state.pid, host.pid);
  const {workspaceScans, rssBytes, goLastGCLiveBytes, gcCycles} = state.memory.current;
  return {clients:state.workspaceSessions, files:workspaceScans.jvm.files, shared:workspaceScans.multiSession.files,
    rssBytes, goLastGCLiveBytes, gcCycles};
}

async function retire(client, owner, how) {
  if (how === 'shutdown') {
    await client.send('shutdown');
    await client.notify('exit');
  } else if (how === 'socket') {
    client.stream.destroy();
  } else {
    // The test intentionally holds the socket while the watched owner exits.
    owner.stdin.end();
  }
  await client.closed;
}

async function waitForCleanup(host, current, expectedClients, files) {
  const start = performance.now();
  let early;
  for (;;) {
    await delay(250);
    const next = await sample(host);
    const elapsed = Math.round(performance.now()-start);
    assert(elapsed < 15000, 'retained leases or no automatic GC: ' + JSON.stringify(next));
    // FreeOSMemory completes a GC before it finishes returning pages to the OS.
    // Keep the early observation, then take a second one on a fixed schedule.
    // Neither time depends on the amount of memory returned.
    if (!early) {
      if (elapsed >= 2000 && next.clients === expectedClients && next.files === files &&
          next.shared === 0 && next.gcCycles > current.gcCycles) early = {...next, sampleMs:elapsed};
      continue;
    }
    assert.equal(next.clients, expectedClients);
    assert.equal(next.files, files);
    assert.equal(next.shared, 0);
    assert(next.gcCycles >= early.gcCycles);
    if (elapsed - early.sampleMs >= 2000) return {...next, sampleMs:elapsed, early};
  }
}

const cycles = Number(process.env.ONE_LSP_TEST_KAFKA_CYCLES ?? 1);
assert(Number.isSafeInteger(cycles) && cycles >= 1 && cycles <= 100, 'expected 1 to 100 Kafka cycles');

function watchedOwner(t) {
  const child = spawn(process.execPath,['-e','process.stdin.resume()'],{stdio:['pipe','ignore','inherit']});
  const exited = once(child,'exit');
  t.after(() => { if (child.exitCode === null) child.kill(); });
  return {pid:child.pid, stdin:child.stdin, exited};
}

test('Kafka leases expire while a second workspace remains usable', {timeout:920000*cycles}, async t => {
  assert(process.env.ONE_LSP_TEST_KAFKA, 'set ONE_LSP_TEST_KAFKA to the pinned checkout');
  const kafka = fs.realpathSync(process.env.ONE_LSP_TEST_KAFKA);
  verifyKafka(kafka);
  const host = fixture(t);
  const y = smallProject(host.home,'shared'), z = smallProject(host.home,'other');
  const {pid,version} = await host.service('ensure');
  host.pid = pid;
  await host.service('memory','on');
  const b = await workspace(t,host,[y,z],process.pid);
  await probe(b,y);
  await probe(b,z);
  const before = await sample(host);
  assert.equal(before.files,2);
  assert.equal(before.clients,1);
  assert.equal(before.shared,0);
  const rounds = [];
  const scenarios = ['shutdown','socket','owner'];
  for (let i=0; i<cycles*scenarios.length; i++) {
    const how = scenarios[i%scenarios.length];
    const owner = how === 'owner' ? watchedOwner(t) : null;
    const a = await workspace(t,host,[kafka,y],owner?.pid ?? process.pid);
    await probe(a,y);
    const counts = await scan(a,kafka);
    const active = await sample(host);
    assert.equal(active.clients,2);
    assert.equal(active.shared,1);
    assert.equal(active.files,counts.fullFiles+1);
    await retire(a,owner,how);
    if (owner) assert.deepEqual(await owner.exited,[0,null]);
    const released = await waitForCleanup(host,active,1,2);
    const status = await b.send('oneLsp/status');
    assert.equal(status.pid,pid);
    assert.equal(status.sharedIndex.sessionFiles,2);
    assert.equal(status.sharedIndex.residentFiles,2);
    await probe(b,y);
    await probe(b,z);
    const evidence = JSON.stringify({how,active,released});
    assert(released.rssBytes > 0 && released.rssBytes < active.rssBytes, evidence);
    assert(released.goLastGCLiveBytes > 0 && released.goLastGCLiveBytes < active.goLastGCLiveBytes, evidence);
    rounds.push({round:i+1, how, ...counts, active, released});
    t.diagnostic(JSON.stringify(rounds.at(-1)));
  }
  const first = rounds[0].released;
  for (const {released} of rounds.slice(1)) {
    assert(released.goLastGCLiveBytes <= first.goLastGCLiveBytes + 8*1024*1024);
    assert(released.rssBytes <= first.rssBytes + 64*1024*1024);
  }
  const last = await sample(host);
  await retire(b,null,'shutdown');
  const empty = await waitForCleanup(host,last,0,0);
  const start = performance.now();
  while ((await host.service('status')).running) {
    assert(performance.now()-start < 45000, 'service did not expire after the last client left');
    await delay(500);
  }
  const idleMs = empty.sampleMs + Math.round(performance.now()-start);
  assert(idleMs >= 28000);
  verifyKafka(kafka);
  const summary = {version, revision, before, empty, idleMs};
  t.diagnostic(JSON.stringify(summary));
  const output = process.env.ONE_LSP_TEST_KAFKA_RESULT;
  if (output) {
    const hash = createHash('sha256');
    for await (const bytes of fs.createReadStream(host.server)) hash.update(bytes);
    const evidence = {...summary, sha256:hash.digest('hex'), rounds};
    fs.writeFileSync(output,JSON.stringify(evidence,null,2)+'\n',{flag:'wx'});
  }
});
