const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { start } = require('./rpc-client');

for (const mode of ['onDemand', 'preload']) test('Gradle modules, tasks and version catalogs in ' + mode, async t => {
  const catalog = 'gradle/libs.versions.toml';
  const settings = 'settings.gradle.kts';
  const build = 'build.gradle.kts';
  const mod = 'app/core/build.gradle.kts';
  const files = {
    [catalog]: '[versions]\nkotlin = "2"\n[libraries]\nhttp-core = "a:b:1"\n[plugins]\napp = { id = "a", version.ref = "kotlin" }\n',
    [settings]: 'rootProject.name = "test"\ninclude(":app:core")\nincludeBuild("tools")',
    [build]: `plugins { alias(libs.plugins.app) }
val label = "hi"
dependencies {
    implementation(libs.http.core)
    implementation(project(":app:core"))
}
val v = libs.versions.kotlin.get()
apply(from = "common.gradle.kts")
tasks.register("hello") { println(label) }
tasks.named("hello")
// libs.http.core
val s = "libs.http.core"`,
    'local.gradle.kts': 'fun use(libs: Any) { println(libs.http.core) }',
    'shadow.gradle.kts': 'val libs = "mine"\nprintln(libs.http.core)',
    [mod]: 'val label = "other"\ndependencies { api(libs.http.core) }\nprintln(label)',
    'common.gradle.kts': 'val common = 42',
    'tools/build.gradle.kts': 'dependencies { api(libs.http.core) }',
    'tools/settings.gradle.kts': 'rootProject.name = "tools"',
    'tools/gradle/libs.versions.toml': '[libraries]\nhttp-core = "other:value:2"',
  };
  const {root, send, notify, point, uri, stop} = await start(t, root => {
    for (const [name, src] of Object.entries(files)) {
      const p = path.join(root, name);
      fs.mkdirSync(path.dirname(p), {recursive:true});
      fs.writeFileSync(p, src);
    }
  }, null, undefined, undefined, undefined, mode);
  const query = (name, needle) => {
    const i = files[name].indexOf(needle);
    assert(i >= 0, needle);
    const lines = files[name].slice(0,i).split('\n');
    return point(uri(name), {line:lines.length-1,character:lines.at(-1).length});
  };
  const defs = (name, needle) => send('textDocument/definition',query(name,needle));
  const refs = (name, needle, includeDeclaration) =>
    send('textDocument/references',{...query(name,needle),context:{includeDeclaration}});
  const check = async (file, needle, expected, line) => {
    const loc = await defs(file,needle);
    assert.equal(loc.length,1, needle + JSON.stringify(loc));
    assert.equal(loc[0].uri,uri(expected),needle);
    assert.equal(loc[0].range.start.line,line,needle);
  };
  await check(build,'http.core',catalog,3);
  await check(build,'plugins.app',catalog,5);
  await check(build,'versions.kotlin',catalog,1);
  await check(build,':app:core',mod,0);
  await check(settings,':app:core',mod,0);
  await check(settings,'tools','tools/build.gradle.kts',0);
  await check('tools/build.gradle.kts','http.core','tools/gradle/libs.versions.toml',1);
  await check(build,'common.gradle','common.gradle.kts',0);
  await check(build,'label)',build,1);
  await check(mod,'label)',mod,0);
  for (const name of ['local.gradle.kts','shadow.gradle.kts']) {
    assert.deepEqual(await defs(name,'http.core'),[]);
  }
  const lastTask = point(uri(build),{line:9,character:14});
  const tasks = await send('textDocument/definition',lastTask);
  assert.equal(tasks[0]?.range.start.line,8);
  assert.equal((await refs(catalog,'http-core',false)).length,2);
  assert.equal((await refs(build,'http.core',true)).length,3);
  const hover = await send('textDocument/hover',query(build,'http.core'));
  assert.match(hover.contents,/a:b:1/);
  const open = (name,text) => notify('textDocument/didOpen',{textDocument:{uri:uri(name),text,version:1}});
  const close = name => notify('textDocument/didClose',{textDocument:{uri:uri(name)}});
  await open(build,files[build]);
  const entries = await send('textDocument/completion',query(build,'core)'));
  assert(entries.some(x => x.label==='core'));
  const completions = async text => {
    await notify('textDocument/didChange',{textDocument:{uri:uri(build),version:++version},contentChanges:[{text}]});
    return send('textDocument/completion',point(uri(build),{line:0,character:text.length}));
  };
  let version = 1;
  assert((await completions('val x = libs.')).some(x => x.label === 'plugins'));
  assert((await completions('val x = libs.http.co')).some(x => x.label === 'core'));
  for (const src of ['// libs.http.', 'val s = "libs.http.', 'otherlibs.http.', 'val libs = 1; libs.http.']) {
    assert(!(await completions(src)).some(x => x.label === 'core'),src);
  }
  await close(build);
  await open(catalog,'\n'+files[catalog]);
  await check(mod,'http.core',catalog,4);
  await close(catalog);
  await check(mod,'http.core',catalog,3);
  fs.writeFileSync(path.join(root,catalog),'[libraries]\nnew-key = "a:b:1"');
  await notify('workspace/didChangeWatchedFiles',{changes:[{uri:uri(catalog),type:2}]});
  assert.deepEqual(await defs(mod,'http.core'),[]);
  await stop();
});

test('Gradle Test navigation survives a warm cache and follows unsaved task edits', async t => {
  const cache = fs.mkdtempSync(path.join(os.tmpdir(), 'one-lsp-gradle-'));
  t.after(() => fs.rmSync(cache, {recursive: true, force: true}));
  for (const mode of ['preload', 'onDemand']) {
    const {send, notify, point, uri, read, stop} = await start(t, 'kotlin', null, cache, ['kotlin'], undefined, mode);
    const name = 'build.gradle.kts';
    const file = uri(name);
    let text = read(name);
    const query = token => {
      const i = text.indexOf(token);
      assert.notEqual(i, -1);
      const before = text.slice(0, i).split('\n');
      return point(file, {line: before.length - 1, character: before.at(-1).length + 3});
    };
    const target = async (token, type) => {
      const defs = await send('textDocument/definition', query(token));
      assert.equal(defs.length, 1, JSON.stringify(defs));
      const {uri, range: {start, end}} = defs[0];
      assert(uri.startsWith('one-lsp:/') && uri.endsWith('/' + type + '.java'), uri);
      const doc = await send('oneLsp/readClass', {uri});
      const line = doc.split('\n')[start.line];
      assert.equal(line.slice(start.character, end.character), token);
      return line;
    };
    // Query the saved index before didOpen can reparse the script.
    const method = 'useJUnitPlatform';
    assert.match(await target(method, 'Test'), /void useJUnitPlatform\(\)/);
    if (mode === 'onDemand') {
      const {cache} = await send('oneLsp/status', {});
      assert(cache.files.hits > 0 && cache.files.misses === 0, JSON.stringify(cache.files));
    }
    await notify('textDocument/didOpen', {textDocument: {uri: file, text, version: 1}});
    assert.match((await send('textDocument/hover', query(method))).contents, /org\.gradle\.api\.tasks\.testing\.Test/);
    assert((await send('textDocument/completion', query(method))).some(c => c.label === method));
    const change = async (version, next) => {
      text = next;
      await notify('textDocument/didChange', {textDocument: {uri: file, version}, contentChanges: [{text}]});
    };
    await change(2, 'tasks.withType<Test>().configureEach { useJUnitPlatform { includeTags("smoke") } }');
    assert.match(await target(method, 'Test'), /useJUnitPlatform\(.*Action/);
    assert.match(await target('includeTags', 'JUnitPlatformOptions'), /includeTags\(/);
    await change(3, 'tasks.withType<Copy>().configureEach { useJUnitPlatform() }');
    assert.deepEqual(await send('textDocument/definition', query(method)), []);
    await stop();
  }
});
