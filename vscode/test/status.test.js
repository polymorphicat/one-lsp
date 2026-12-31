const { test } = require('node:test');
const assert = require('node:assert/strict');
const { setTimeout: delay } = require('node:timers/promises');
const { createStatus } = require('../status');

test('status bar rejects stale replies, handles restarts and explains Go coexistence', async t => {
  const events = {};
  const disposable = { dispose() {} };
  const listen = name => handler => { events[name] = handler; return disposable; };
  const document = { uri: { scheme: 'file', toString: () => 'file:///test.go' }, fileName: 'test.go', version: 1, languageId: 'go' };
  const item = { ...disposable, show() {} };
  let search;
  const window = {
    activeTextEditor: { document }, state: { focused: true },
    createStatusBarItem: () => item,
    onDidChangeActiveTextEditor: listen('change'),
    onDidChangeWindowState: listen('focus'),
    showInformationMessage: async (_title, _options, choice) => choice,
  };
  const vscode = {
    env: { language: 'zh-cn' },
    window, StatusBarAlignment: { Right: 2 },
    workspace: { onDidChangeTextDocument: listen('edit') },
    commands: {
      registerCommand: (id, cb) => listen(id)(cb),
      executeCommand: (...args) => { search = args; },
    },
    extensions: { getExtension: () => ({ isActive: true }) },
  };
  const stats = { serverVersion: '0.15.0', memoryKind: 'rss', memoryBytes: 25*1024*1024, pid: 42, files: 12, jars: 2,
    rustHeapBytes: 3145728, rustAnalysis: {engine:'rust-analyzer', borrowCheck:'rustc', files:2, sourceBytes:1024, limitation:'rustStdlibUnavailable'},
    startupMs: 231, sharedIndex: { residentFiles: 15, sessionFiles: 12, reuseHits: 5 },
    cache: { enabled: true, diskBytes: 45056, restoreMs: 57,
      files: { hits: 9, misses: 3 }, archives: { hits: 2, misses: 0 }, errors: 0 },
    indexMemory: {
      go: { files: 1, estimatedBytes: 512 }, java: { files: 3, estimatedBytes: 8192 },
      kotlin: { files: 6, estimatedBytes: 1048576 }, gradleKts: { files: 2, estimatedBytes: 2048 },
      typescript: { files: 2, estimatedBytes: 3072 },
      javascript: { files: 1, estimatedBytes: 2048 },
      python: { files: 3, estimatedBytes: 4096 },
      scala: { files: 1, estimatedBytes: 4096 }, c: { files: 1, estimatedBytes: 2048 },
      jvmSharedBytes: 4096,
    },
  };
  const requests = [];
  const client = {
    onDidChangeState: listen('state'),
    onNotification: (method, cb) => listen(method)(cb),
    sendRequest: () => new Promise(resolve => requests.push(resolve)),
  };
  const waitRequest = async () => {
    for (let i=0; !requests.length && i<100; i++) await delay(10);
    assert.equal(requests.length, 1);
    return requests.shift();
  };
  const status = createStatus(vscode, client, { Starting: 1, Running: 2, Stopped: 3 }, ['go', 'java', 'kotlin', 'typescript', 'javascript', 'python', 'rust', 'scala', 'cpp']);
  t.after(() => status.dispose());
  assert.match(item.text, /启动中/);
  events.state({ newState: 2 });
  const progress = events['oneLsp/indexProgress'];
  const negotiate = indexMode => {
    client.initializeResult = { capabilities: { experimental: { oneLspIndexStatus:true, indexStatusVersion:1, indexMode } } };
    events.state({ newState: 2 });
  };
  const lazy = { ...stats, indexMode:'onDemand', loaded:12, discovered:35, coverage:'partial', failed:0 };
  progress({ ...lazy, phase: 'ready' });
  assert.doesNotMatch(item.text, /按需加载/);
  negotiate('onDemand');
  progress({ ...lazy, phase: 'ready', seq: 1 });
  assert.match(item.text, /按需加载 12\/35/);
  assert.match(item.tooltip, /部分已加载/);
  assert.match(item.tooltip, /内置 rust-analyzer · 本会话 2 个文件/);
  assert.match(item.tooltip, /借用检查 · 已运行进程内 rustc/);
  assert.match(item.tooltip, /Rust 分析堆/);
  assert.match(item.tooltip, /rustStdlibUnavailable/);
  const stale = await waitRequest();
  progress({ ...lazy, phase: 'expanding', done:3, total:23, seq: 3 });
  stale({ ...lazy, seq: 2, loaded: 1 });
  await delay(0);
  progress({ ...lazy, phase: 'ready', loaded: 1, seq: 2 });
  assert.match(item.text, /按需加载.*补齐索引 3\/23/);
  progress({ ...lazy, seq: 4, phase:'ready', loaded:34, failed:1, coverage:'incomplete' });
  assert.match(item.tooltip,/查询结果可能不完整/);
  progress({ phase:'future', seq: 5, indexMode:'onDemand', loaded:3, discovered:4, coverage:'partial' });
  assert.match(item.text,/更新索引/);
  assert.doesNotMatch(item.text + item.tooltip,/NaN|undefined/);
  negotiate('preload');
  progress({ ...lazy, seq: 1, phase:'ready', indexMode:'preload', loaded:35, coverage:'complete' });
  assert.match(item.text,/预加载 35\/35/);
  assert.match(item.tooltip,/已全部处理/);
  client.initializeResult = undefined;
  events.state({ newState: 2 });
  progress({ ...stats, phase: 'download' });
  assert.match(item.text, /下载依赖源码/);
  progress({ ...stats, phase: 'jars', done: 3, total: 4 });
  assert.match(item.text, /JAR 3\/4/);
  progress({ ...stats, phase: 'sources', done: 20, total: 35 });
  assert.match(item.text, /索引 20\/35/);
  progress({ ...stats, phase: 'ready' });
  const reply = await waitRequest();
  document.version++;
  events.edit({ document, contentChanges: [{}] });
  reply({ ...stats, state: 'parsed', version: 1 });
  await delay(0);
  assert.match(item.text, /等待解析/);
  (await waitRequest())({ ...stats, state: 'parsed', version: 1 });
  await delay(0);
  assert.match(item.text, /等待解析/);
  events.focus({ focused: true });
  (await waitRequest())({ ...stats, state: 'parsed', version: 2 });
  await delay(0);
  assert.match(item.text, /已解析.*索引 12.*Go ≈512 B.*RSS 25.0 MiB/);
  assert.match(item.tooltip, /One LSP 服务版本 0\.15\.0/);
  assert.match(item.tooltip, /共享进程.*15 个文件.*本窗口 12 个.*内存复用 5 次/);
  assert.match(item.tooltip, /启动索引 231 ms/);
  assert.match(item.tooltip, /SQLite 共享缓存 44.0 KiB.*57 ms/);
  assert.match(item.tooltip, /源码命中 9\/12 .*75%.*重建 3/);
  assert.match(item.tooltip, /JAR命中 2\/2 .*100%/);
  assert.match(item.tooltip, /Kotlin.*1.0 MiB/);
  assert.match(item.tooltip, /Java.*8.0 KiB/);
  assert.match(item.tooltip, /Gradle KTS.*2.0 KiB/);
  assert.match(item.tooltip, /JVM 共享.*4.0 KiB/);
  assert.match(item.tooltip, /官方 Go 扩展也已激活/);
  await events[item.command]();
  assert.deepEqual(search, ['workbench.extensions.search', '@id:golang.go']);
  events.focus({ focused: true });
  const previous = await waitRequest();
  window.activeTextEditor = { document: { ...document, fileName: 'f.txt', languageId: 'plaintext' } };
  events.change();
  previous({ ...stats, state: 'parsed', version: 2 });
  await delay(0);
  assert.match(item.text, /未接入/);
  for (const [fileName, languageId, expected] of [
    ['Greeter.java', 'java', 'Java ≈8.0 KiB'],
    ['Model.mts', 'typescript', 'TypeScript ≈3.0 KiB'],
    ['view.jsx', 'javascriptreact', 'JavaScript ≈2.0 KiB'],
    ['api.py', 'python', 'Python ≈4.0 KiB'],
    ['Page.tsx', 'typescriptreact', 'TypeScript ≈3.0 KiB'],
    ['Person.kt', 'kotlin', 'Kotlin ≈1.0 MiB'],
    ['build.sbt', 'plaintext', 'Scala / sbt ≈4.0 KiB'],
    ['header.h', 'cpp', 'C ≈2.0 KiB'],
    ['Script.kts', 'plaintext', 'Kotlin ≈1.0 MiB'],
    ['build.gradle.kts', 'kotlin', 'Gradle KTS ≈2.0 KiB'],
    ['settings.gradle.kts', 'gradle-kotlin-dsl', 'Gradle KTS ≈2.0 KiB'],
    ['gradle/libs.versions.toml', 'toml', 'Gradle KTS ≈2.0 KiB'],
  ]) {
    const uri = { scheme: 'file', path: '/demo/' + fileName, toString: () => 'file:///demo/' + fileName };
    window.activeTextEditor = { document: { ...document, uri, fileName, languageId } };
    events.change();
    (await waitRequest())({ ...stats, state: 'parsed', version: 2 });
    await delay(0);
    assert.match(item.text, /已解析/);
    assert(item.text.includes(expected), item.text);
  }
  for (const fileName of ['Cargo.toml', 'Cargo.lock', 'tsconfig.json', 'jsconfig.json']) {
    const uri = { scheme: 'file', path: '/demo/' + fileName, toString: () => 'file:///demo/' + fileName };
    window.activeTextEditor = { document: { ...document, uri, fileName, languageId: 'plaintext' } };
    events.change();
    assert.match(item.text, /等待解析/);
    (await waitRequest())({ ...stats, state: 'parsed', version: 2 });
    await delay(0);
    assert.match(item.text, /配置已同步/);
    assert.doesNotMatch(item.text, /已解析/);
  }
  for (const [path, label] of [
    ['/sources/x/Lib.kt', /JAR 源码/],
    ['/x/Lib.kt', /JAR 签名/],
    ['/gradle-api/org/gradle/api/tasks/testing/Test.java', /Gradle 离线声明/],
  ]) {
    const uri = { scheme: 'one-lsp', path, toString: () => 'one-lsp:' + path };
    window.activeTextEditor = { document: { ...document, uri, fileName: path, languageId: 'kotlin' } };
    events.change();
    (await waitRequest())(stats);
    await delay(0);
    assert.match(item.text, label);
  }
  events.state({ newState: 3 });
  assert.match(item.text, /已停止/);
  assert(!item.text.includes('MiB'));
  events.state({ newState: 1 });
  assert.match(item.text, /启动中/);
});

test('windows on the same backend localize status and progress independently', t => {
  function open(language) {
    const item = { show() {}, dispose() {} };
    const events = {};
    const listen = name => callback => { events[name] = callback; return item; };
    const vscode = {
      env: { language }, StatusBarAlignment: { Right: 2 },
      window: {
        state: { focused: false }, createStatusBarItem: () => item,
        onDidChangeActiveTextEditor: listen('editor'), onDidChangeWindowState: listen('focus'),
      },
      workspace: { onDidChangeTextDocument: listen('edit') },
      commands: { registerCommand: (id, callback) => listen(id)(callback) },
    };
    const client = {
      onDidChangeState: listen('state'), onNotification: (id, callback) => listen(id)(callback),
      initializeResult: { capabilities: { experimental: { oneLspIndexStatus: true, indexStatusVersion: 1, indexMode: 'onDemand' } } },
    };
    const status = createStatus(vscode, client, { Running: 1 }, ['go']);
    t.after(() => status.dispose());
    events.state({ newState: 1 });
    return { item, progress: events['oneLsp/indexProgress'] };
  }

  const english = open('en-US');
  const german = open('de-CH');
  const update = { seq: 1, indexMode: 'onDemand', phase: 'loading', loaded: 2, discovered: 5, done: 2, total: 5 };
  for (const view of [english, german]) view.progress(update);
  assert.match(english.item.text, /No file · On demand · Loading 2\/5/);
  assert.match(german.item.text, /Keine Datei · Bei Bedarf · Laden 2\/5/);
  assert.match(english.item.tooltip, /Updating workspace/);
  assert.match(german.item.accessibilityInformation.label, /Arbeitsbereich wird aktualisiert/);
});
