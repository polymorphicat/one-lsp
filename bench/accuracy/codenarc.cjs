// LSP-only replay of unsaved caller and declaration changes. Run from the
// repository root with LSP_BINARY set to the executable under test.
const assert = require('node:assert/strict');
const { test } = require('node:test');
const { createHash } = require('node:crypto');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { connect } = require('../../integration/test/rpc-client');

const planFile = path.join(__dirname, 'extras/codenarc.json');
const plan = JSON.parse(fs.readFileSync(planFile, 'utf8'));
const [source, out] = process.argv.slice(2);
assert(source && out && process.env.LSP_BINARY, 'Supply LSP_BINARY, the Groovy source root and an output directory');

function digest(file) {
  return createHash('sha256').update(fs.readFileSync(file)).digest('hex');
}

function verify() {
  for (const [name, sha] of Object.entries(plan.sha)) {
    assert.equal(digest(path.join(source, name)), sha, name);
  }
  for (const q of plan.queries) {
    assert(q.path !== q.expected[0] && plan.sha[q.path] && plan.sha[q.expected[0]]);
  }
}

function patch(text, line, col, word, replacement) {
  const lines = text.split('\n');
  const old = lines[line];
  assert.equal(old.slice(col, col + word.length), word);
  lines[line] = old.slice(0, col) + replacement + old.slice(col + word.length);
  return lines.join('\n');
}

function overlay({ notify, read, uri }) {
  const versions = new Map();
  const originals = new Map();
  return {
    async open(name) {
      if (!versions.has(name)) {
        const text = read(name);
        await notify('textDocument/didOpen', {
          textDocument: { uri: uri(name), version: 1, languageId: 'groovy', text }
        });
        originals.set(name, text);
        versions.set(name, 1);
      }
      return originals.get(name);
    },
    async change(name, text) {
      const version = versions.get(name) + 1;
      versions.set(name, version);
      await notify('textDocument/didChange', {
        textDocument: { uri: uri(name), version }, contentChanges: [{ text }]
      });
    },
    checkDisk() {
      for (const [name, text] of originals) assert.equal(read(name), text);
    }
  };
}

async function exercise(q, buffers, check) {
  const { path: src, expected, line, character: col, symbol } = q;
  const [dest, row, start] = expected;
  const caller = await buffers.open(src);
  const decl = await buffers.open(dest);
  await check('baseline', expected);
  await buffers.change(src, patch(caller, line, col, symbol, symbol + 'Missing'));
  await check('missingSymbol');
  if (q.kind === 'static' || q.kind === 'import') {
    const receiver = caller.split('\n')[line].slice(0, col - 1).match(/\w+$/)[0];
    await buffers.change(src, patch(caller, line, col - 1 - receiver.length, receiver, 'Z'.repeat(receiver.length)));
    await check('unbound');
  } else {
    await buffers.change(src, patch(caller, line, col, symbol, 'absent.' + symbol));
    await check('unbound', null, 'absent.'.length);
  }
  await buffers.change(src, caller);
  await check('callerRestored', expected);
  await buffers.change(dest, '\n' + decl);
  await check('moved', [dest, row + 1, start]);
  await buffers.change(dest, patch(decl, row, start, symbol, symbol + 'Missing'));
  await check('renamedTarget');
  await buffers.change(dest, '');
  await check('deletedTarget');
  await buffers.change(dest, decl);
  await check('restored', expected);
}

async function replay(t, indexMode, snapshot) {
  verify();
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'codenarc-'));
  t.after(() => fs.rmSync(root, { force: true, recursive: true }));
  fs.cpSync(path.resolve(source), root, { recursive: true, filter(file) {
    const st = fs.lstatSync(file);
    return st.isDirectory() || st.isFile() && file.endsWith('.groovy');
  } });
  const client = await connect(t, root, { languages: ['groovy'], indexMode, snapshot });
  const { send, point, uri } = client;
  const buffers = overlay(client);
  const counts = {}, failures = [], replies = [];
  for (const [index, query] of plan.queries.entries()) {
    const replyByStage = {};
    replies.push(replyByStage);
    await exercise(query, buffers, async (stage, expected, shift = 0) => {
      const at = point(uri(query.path), { line: query.line, character: query.character + shift });
      const reply = await send('textDocument/definition', at) ?? [];
      const actual = reply.map(item => {
        assert(item.uri.startsWith(uri('') + '/'), 'Unexpected external target');
        return [item.uri.slice(uri('').length + 1), item.range.start.line, item.range.start.character];
      });
      replyByStage[stage] = actual;
      const wanted = expected ? [expected] : [];
      if (JSON.stringify(actual) !== JSON.stringify(wanted)) failures.push({ index, stage, actual, wanted });
      else counts[stage] = (counts[stage] || 0) + 1;
    });
  }
  await client.stop();
  buffers.checkDisk();
  verify();
  const kind = snapshot ? 'snapshot' : 'workspace';
  const result = { indexMode, kind, revision: plan.revision, planSha256: digest(planFile),
    binary: digest(process.env.LSP_BINARY), counts, failures, replies };
  fs.mkdirSync(out, { recursive: true });
  fs.writeFileSync(path.join(out, indexMode + '-' + kind + '.json'), JSON.stringify(result, null, 2) + '\n');
  assert.deepEqual(failures, []);
  assert.equal(Object.keys(counts).length, 8);
  for (const count of Object.values(counts)) assert.equal(count, plan.queries.length);
}

for (const mode of ['onDemand', 'preload']) {
  for (const snapshot of [false, true]) {
    test('CodeNarc ' + mode + (snapshot ? ' snapshot' : ' workspace'), { timeout: 150000 },
      t => replay(t, mode, snapshot));
  }
}
