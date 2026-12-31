const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const { join } = require('node:path');
const { tmpdir } = require('node:os');
const { findServer } = require('../shared');

function fixture(t) {
  const home = fs.mkdtempSync(join(tmpdir(), 'one-lsp-client-'));
  const previous = process.env.HOME;
  process.env.HOME = home;
  t.after(() => {
    if (previous === undefined) delete process.env.HOME;
    else process.env.HOME = previous;
    fs.rmSync(home, { recursive: true, force: true });
  });
  const config = { workspaceValue: process.execPath };
  const workspace = { isTrusted: true, getConfiguration: () => ({
    inspect: key => key === 'serverPath' ? config : undefined,
  }) };
  const extensions = { getExtension: () => undefined };
  const file = join(home, '.local/share/one-lsp/one-lsp');
  return { home, file, config, workspace, extensions };
}

test('the client alone never installs a server or runs a workspace-specified executable', async t => {
  const app = fixture(t);
  assert.equal(await findServer(app), undefined);
  assert.deepEqual(fs.readdirSync(app.home), []);
  app.extensions.getExtension = assert.fail;
  app.config.globalValue = process.execPath;
  assert.equal(await findServer(app), process.execPath);
  app.workspace.isTrusted = false;
  assert.equal(await findServer(app), undefined);
});

test('await the optional installer only for a missing default installation', async t => {
  const app = fixture(t);
  app.extensions.getExtension = id => {
    assert.equal(id, 'rivetcat.one-lsp-server');
    return { async activate() {
      await fs.promises.mkdir(join(app.file, '..'), { recursive: true });
      await fs.promises.writeFile(app.file, '', { mode: 0o755 });
    } };
  };
  assert.equal(await findServer(app), app.file);
  app.extensions.getExtension = assert.fail;
  assert.equal(await findServer(app), app.file);
  for (const bad of ['one-lsp', './one-lsp', '~/.local/bin/one-lsp', app.home, join(app.home, 'absent')]) {
    app.config.globalValue = bad;
    assert.equal(await findServer(app), undefined);
  }
  app.config.globalValue = process.execPath;
  assert.equal(await findServer(app), process.execPath);
});
