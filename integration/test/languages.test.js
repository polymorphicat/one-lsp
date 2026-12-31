const { test } = require('node:test');
const assert = require('node:assert/strict');
const { writeFileSync } = require('node:fs');
const { join } = require('node:path');
const { start } = require('./rpc-client');

const files = {
  'Example.scala': ['scala', 'class Example'],
  'build.sbt': ['scala', 'lazy val core = project'],
  'main.go': ['go', 'package main\nfunc main() {}'],
  'Greeter.java': ['java', 'class Greeter {}'],
  'Main.kt': ['kotlin', 'class Person'],
  'Script.kts': ['kotlin', 'val number = 1'],
  'build.gradle.kts': ['kotlin', 'plugins {}'],
};
for (const languages of [['go'], ['java'], ['scala'], ['kotlin'], ['java', 'kotlin'], [], undefined]) {
  test('workspace language selection ' + JSON.stringify(languages), async t => {
    const { uri, send, notify, stop } = await start(t, root => {
      for (const [file, [, text]] of Object.entries(files)) writeFileSync(join(root, file), text);
    }, undefined, undefined, languages);
    const has = id => languages ? languages.includes(id) : id !== 'scala';
    const expected = Object.values(files).filter(([id]) => has(id)).length;
    const status = name => send('oneLsp/status', { textDocument: { uri: uri(name) } });
    const before = await status('main.go');
    assert.equal(before.files, expected);
    assert.equal(before.indexMemory.gradleKts.files, Number(has('kotlin')));
    assert.equal(before.indexMemory.kotlin.files, has('kotlin') ? 2 : 0);
    assert.equal(before.indexMemory.go.files, Number(has('go')));
    assert.equal(before.indexMemory.scala.files, has('scala') ? 2 : 0);
    assert.equal(before.indexMemory.java.files, Number(has('java')));
    const classpath = await send('oneLsp/classpath', {});
    assert.equal(Object.keys(classpath || {}).length, Number(has('java') || has('kotlin') || has('scala')));
    for (const [file, [language, text]] of Object.entries(files)) {
      const textDocument = { uri: uri(file), text, version: 10 };
      await notify('workspace/didChangeWatchedFiles', { changes: [{ uri: textDocument.uri, type: 2 }] });
      await notify('textDocument/didOpen', { textDocument });
      const s = await status(file);
      assert.equal(s.state, has(language) ? 'parsed' : 'unsupported', file);
      assert.equal(s.version, has(language) ? 10 : undefined);
      await notify('textDocument/didClose', { textDocument });
    }
    assert.equal((await status('gradle/libs.versions.toml')).state, has('kotlin') ? 'pending' : 'unsupported');
    assert.equal((await send('oneLsp/rescan', {})).files, expected);
    await stop();
  });
}
