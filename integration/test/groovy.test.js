const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const {fixture, apply} = require('./edit-fixture');

const api = 'lib/src/main/groovy/demo/Greeter.groovy';
const caller = 'app/src/main/groovy/client/App.groovy';
const java = 'app/src/main/java/client/Use.java';
const build = 'app/build.gradle';
const settings = 'settings.gradle';
const src = 'package demo\nclass Greeter { static int scale(int n) { return n * 2 } }';
const code = [
  'package client',
  'import groovy.transform.CompileStatic',
  'import demo.Greeter',
  '@CompileStatic',
  'class App { static int run() { return Greeter.scale(7) } }',
].join('\n');
const files = {
  [api]: src,
  [caller]: code,
  [java]: 'package client; import demo.Greeter; class Use { int run(){ return Greeter.scale(1); } }',
  'wrong/Greeter.groovy': src.replace('package demo', 'package wrong'),
  [settings]: "include ':app', ':lib'",
  'lib/build.gradle.kts': 'plugins { java }',
  [build]: [
    "def taskLabel = 'hello'",
    "dependencies { implementation project(path: ':lib') }",
    "tasks.register('hello') { println taskLabel }",
    "tasks.named('hello')",
    "other.project(':lib')",
    "println \"project(':lib')\"",
    "dependencies { implementation libs.sample.api }",
  ].join('\n'),
};
const languages = ['groovy', 'java', 'kotlin'];

for (const snapshot of [false, true]) for (const indexMode of ['onDemand', 'preload']) {
  test('Groovy ' + (snapshot ? 'snapshot ' : 'workspace ') + indexMode, async t => {
    const cacheDir = fs.mkdtempSync(path.join(os.tmpdir(), 'groovy-cache-'));
    t.after(() => fs.rmSync(cacheDir, {recursive: true, force: true}));
    for (const warm of snapshot ? [false] : [false, true]) {
      const l = await fixture(t, files, {languages, indexMode, snapshot, cacheDir});
      const query = (op, file, line, token, extra) => {
        const col = files[file].split('\n')[line].indexOf(token);
        assert(col >= 0, token);
        return l.query(op, file, line, col, extra);
      };
      const jump = async (file, line, token, dest, row, name = token) => {
        const hits = await query('definition', file, line, token);
        if (!dest) return assert.deepEqual(hits, []);
        const start = row == null ? {line: 0, character: 0} :
          {line: row, character: files[dest].split('\n')[row].indexOf(name)};
        const end = {...start, character: start.character + (row == null ? 0 : name.length)};
        assert.deepEqual(hits, [{uri: l.uri(dest), range: {start, end}}]);
      };
      await jump(caller, 4, 'scale', api, 1);
      await jump(java, 0, 'scale', api, 1);
      await jump(settings, 0, ':lib', 'lib/build.gradle.kts');
      await jump(build, 1, ':lib', 'lib/build.gradle.kts');
      await jump(build, 2, 'taskLabel', build, 0);
      await jump(build, 3, 'hello', build, 2);
      await jump(build, 4, ':lib');
      await jump(build, 5, ':lib');
      const refs = await query('references', api, 1, 'scale', {context: {includeDeclaration: false}});
      assert.deepEqual(refs.map(r => r.uri).sort(), [l.uri(caller), l.uri(java)].sort());
      if (!snapshot) {
        const status = await l.send('oneLsp/status', {});
        assert.equal(status.indexMemory.groovy.files, 3);
        assert.equal(status.indexMemory.jvmBuild.files, 2);
        assert.equal(status.indexMemory.gradleKts.files, 1);
        assert(status.indexMemory.groovy.estimatedBytes > 0);
        assert.equal(status.cache.files.hits, warm ? status.loaded : 0);
        assert.match(JSON.stringify(await query('hover', caller, 4, 'scale')), /static int scale/);
        assert.equal((await query('prepareRename', caller, 4, 'scale')).placeholder, 'scale');
        const result = await query('rename', caller, 4, 'scale', {newName: 'multiply'});
        assert.equal(result.documentChanges.length, 3);
        for (const file of [caller, api, java]) {
          const changes = result.documentChanges.find(c => c.textDocument.uri === l.uri(file));
          assert.equal(apply(files[file], changes.edits), files[file].replace('scale', 'multiply'));
        }
        await assert.rejects(query('rename', caller, 4, 'scale', {newName: 'trait'}));
        const signatures = await query('signatureHelp', caller, 4, '7)');
        assert.match(signatures.signatures[0].label, /scale\(int n\)/);
      }
      await l.open(caller);
      const clean = await l.diag(caller);
      assert.deepEqual(clean.items, []);
      await l.change(caller, 2, code.replace('scale(7)', 'scale("bad")'));
      const wrong = await l.diag(caller, clean.resultId);
      assert.deepEqual(wrong.items.map(d => d.code), ['jvm.argument']);
      await jump(caller, 4, 'scale');
      await l.change(caller, 3, code + '\nclass Broken {');
      assert((await l.diag(caller)).items.some(d => d.code === 'syntax'));
      await l.close(caller);
      await jump(caller, 4, 'scale', api, 1);
      if (!snapshot) {
        const watch = type => l.notify('workspace/didChangeWatchedFiles', {changes: [{uri: l.uri(api), type}]});
        fs.unlinkSync(path.join(l.root, api));
        await watch(3);
        await jump(caller, 4, 'scale');
        l.write(api, src);
        await watch(1);
        await jump(caller, 4, 'scale', api, 1);
      }
      await l.stop();
    }
  });
}

test('Groovy scripts, Gradle catalogs, local renames and stable formatting', async t => {
  const script = 'def data = 7\nprintln "😸 $data"';
  const scripts = ['go.gvy', 's.gy', 'main.gsh', 'Jenkinsfile'];
  const catalog = 'gradle/libs.versions.toml';
  const l = await fixture(t, {
    ...Object.fromEntries(scripts.map(file => [file, script])),
    [catalog]: '[libraries]\nsample-api = "example:api:1"',
    [build]: files[build],
    [settings]: files[settings],
  }, {languages: ['groovy'], indexMode: 'onDemand'});
  for (const file of scripts) {
    const refs = await l.query('references', file, 0, 4, {context: {includeDeclaration: false}});
    assert.deepEqual(refs.map(r => [r.uri, r.range.start]), [[l.uri(file), {line: 1, character: 13}]]);
  }
  const col = files[build].split('\n')[6].indexOf('api');
  assert.equal((await l.query('definition', build, 6, col))[0].uri, l.uri(catalog));
  await l.open(build);
  const dirty = 'tasks.register("build") {\nprintln( "a  b" ) // a+b\n}';
  await l.change(build, 2, dirty);
  const format = () => l.send('textDocument/formatting', {...l.doc(build), options: {tabSize: 2, insertSpaces: true}});
  const formatted = apply(dirty, await format());
  assert.equal(formatted, 'tasks.register("build") {\n  println("a  b") // a+b\n}');
  await l.change(build, 3, formatted);
  assert.deepEqual(await format(), []);
  await l.change(build, 4, 'def bad = {');
  assert((await l.diag(build)).items.some(d => d.code === 'syntax'));
  await l.close(build);
  const result = await l.query('rename', build, 0, 5, {newName: 'labelText'});
  assert.equal(apply(files[build], result.documentChanges[0].edits), files[build].replaceAll('taskLabel', 'labelText'));
  await l.stop();
});

for (const snapshot of [false, true]) {
  test('Groovy cold lookup in a closure distinguishes new from an unresolved delegate, snapshot=' + snapshot, async t => {
    const file = 'demo/Caller.groovy';
    const decl = 'demo/Runner.groovy';
    const body = 'class Caller { protected Closure factory = { def r = new Runner() } }';
    const original = 'package demo\n' + body;
    const l = await fixture(t, {
      [file]: original,
      [decl]: 'package demo\nclass Runner {}',
      'demo/Unrelated.groovy': 'package demo\nclass Unrelated {}',
    }, {languages: ['groovy'], indexMode: 'onDemand', snapshot, onProgress: () => {}});
    const find = (text = body) => l.query('definition', file, 1, text.indexOf('Runner'));
    const expected = [{uri: l.uri(decl), range: {
      start: {line: 1, character: 6}, end: {line: 1, character: 12},
    }}];
    assert.deepEqual(await find(), expected);
    assert.equal((await l.send('oneLsp/status', {})).loaded, 2);
    await l.open(file);
    await l.change(file, 2, original.replace('new ', ''));
    assert.deepEqual(await find(body.replace('new ', '')), []);
    await l.change(file, 3, original);
    assert.deepEqual(await find(), expected);
    await l.open(decl);
    await l.change(decl, 2, '');
    assert.deepEqual(await find(), []);
    await l.close(decl);
    assert.deepEqual(await find(), expected);
    await l.stop();
  });
}

for (const indexMode of ['onDemand', 'preload']) {
  test('Groovy static predicate references and delegate changes ' + indexMode, async t => {
    const lib = 'demo/Check.groovy';
    const app = 'client/User.groovy';
    const library = [
      'package demo',
      'class Check {',
      '    static boolean scan(List rows) {',
      '        rows.any { row -> accepts(row) }',
      '    }',
      '    static boolean accepts(Object item) { item != null }',
      '}',
      'class Other { boolean accepts(Object item) { false } }',
    ];
    const client = [
      'package client',
      'import demo.Check',
      'class User { boolean use() { Check.accepts(1) } }',
    ];
    const text = library.join('\n');
    const l = await fixture(t, {[lib]: text, [app]: client.join('\n')}, {languages: ['groovy'], indexMode});
    const site = (file, line, name, source = file === lib ? library : client) => {
      const character = source[line].indexOf(name);
      assert(character >= 0);
      return {uri: l.uri(file), range: {
        start: {line, character}, end: {line, character: character + name.length},
      }};
    };
    const call = site(app, 2, 'accepts');
    const predicate = site(lib, 3, 'accepts');
    const decl = site(lib, 5, 'accepts');
    const references = includeDeclaration => l.query('references', app, 2, call.range.start.character,
      {context: {includeDeclaration}});
    const definition = use => l.query('definition', lib, 3, use.range.start.character);
    await l.open(app);
    assert.deepEqual(await references(false), [call, predicate]);
    assert.deepEqual(await references(true), [call, predicate, decl]);
    assert.deepEqual(await definition(predicate), [decl]);
    // An import references the type at its own name, excluding the keyword.
    assert.deepEqual(await l.query('references', app, 1, client[1].indexOf('Check'),
      {context: {includeDeclaration: false}}), [site(app, 1, 'Check'), site(app, 2, 'Check')]);
    await l.open(lib);
    const redirected = text.replace('row -> ', 'row -> delegate = new Other(); resolveStrategy = Closure.DELEGATE_FIRST; ');
    await l.change(lib, 2, redirected);
    assert.deepEqual(await references(false), [call]);
    assert.deepEqual(await definition(site(lib, 3, 'accepts', redirected.split('\n'))), []);
    await l.change(lib, 3, text);
    assert.deepEqual(await references(false), [call, predicate]);
    assert.deepEqual(await definition(predicate), [decl]);
    await l.stop();
  });
}
