// Opt-in corpus checks. Only read upstream sources, never run their builds.
const assert = require('node:assert/strict');
const { execFileSync, spawn } = require('node:child_process');
const { once } = require('node:events');
const fs = require('node:fs');
const path = require('node:path');
const { pathToFileURL, fileURLToPath } = require('node:url');
const { createMessageConnection, StreamMessageReader, StreamMessageWriter } = require('vscode-jsonrpc/node');

const binary =
  process.env.LSP_BINARY ||
  path.resolve(__dirname, '../bin/one-lsp' + (process.platform === 'win32' ? '.exe' : ''));
const cache = process.argv[2];
if (!cache) throw Error('Pass an external cache directory for source checkouts');
const projects = [
  ['square/okio', 'a695cf0b0b0a5ce9b7b7addfd42fd786380f6e15', 'okio/src', okio],
  [
    'Kotlin/kotlinx.serialization',
    '99172ab9ff063e16466226bbeb9a5d00703bbf41',
    'formats/json/commonMain/src/kotlinx/serialization/json',
    serialization,
  ],
  ['google/gson', 'e44a74aa314719656369f5f6773fe0d358f8a8cd', 'gson/src/main/java/com/google/gson', gson],
  [
    'spring-petclinic/spring-petclinic-kotlin',
    'c8a715b8d1f4cf03b4fee687ea61eed0f3dd26ae',
    'src/main/kotlin/org/springframework/samples/petclinic',
    kotlinSpring,
  ],
  [
    'spring-projects/spring-petclinic',
    '3be767b4d6ebde5e331302c546d31a3e6884737c',
    'src/main/java/org/springframework/samples/petclinic',
    javaSpring,
  ],
  [
    'spring-petclinic/spring-petclinic-rest',
    '476026ae8bc519b197bc70d55f936b3c6449972d',
    'src/main/java/org/springframework/samples/petclinic',
    rest,
  ],
];

const hocon = 'formats/hocon/src/test/kotlin/kotlinx/serialization/hocon/HoconTesting.kt';
const javaTest = 'gson/src/test/java/com/google/gson/';
const owner = 'org/springframework/samples/petclinic/owner/OwnerController.';
const restController = 'src/main/java/org/springframework/samples/petclinic/rest/controller/v1/OwnerRestControllerV1.java';
const jimfs = 'okio/src/jvmTest/kotlin/okio/JimfsOkioRoundTripTest.kt';
function mvc(file, mapping, validation) {
  return [
    [file, mapping, 'GetMapping', 'org.springframework.web.bind.annotation.GetMapping', 'spring-web-7.1.0'],
    [file, validation, 'hasErrors', 'org.springframework.validation.Errors', 'spring-context-7.1.0', true],
  ];
}
// Each case requires one precise declaration, a readable virtual document
// with a matching selection, and a hover identifying the expected archive.
const jarCases = {
  okio: [
    ['okio-assetfilesystem/src/androidTest/kotlin/okio/assetfilesystem/AssetFileSystemTest.kt', 40,
      'getInstrumentation', 'androidx.test.platform.app.InstrumentationRegistry', 'monitor-1.8.0.aar', true],
    [jimfs, 29, 'Jimfs', 'com.google.common.jimfs.Jimfs', 'jimfs-1.3.2'],
    [jimfs, 31, 'windows', 'com.google.common.jimfs.Configuration', 'jimfs-1.3.2', true],
  ],
  serialization: [
    [hocon, 13, 'ConfigFactory', 'com.typesafe.config.ConfigFactory', 'config-1.4.1'],
    [hocon, 13, 'parseString', 'com.typesafe.config.ConfigFactory', 'config-1.4.1', true],
  ],
  gson: [
    ['gson/src/main/java/com/google/gson/GsonBuilder.java', 204, 'CanIgnoreReturnValue',
      'com.google.errorprone.annotations.CanIgnoreReturnValue', 'error_prone_annotations-2.52.0'],
    [javaTest + 'GsonTest.java', 63, 'Test', 'org.junit.Test', 'junit-4.13.2'],
    [javaTest + 'common/MoreAsserts.java', 47, 'fail', 'org.junit.Assert', 'junit-4.13.2', true],
  ],
  kotlinSpring: mvc('src/main/kotlin/' + owner + 'kt', 49, 57),
  javaSpring: mvc('src/main/java/' + owner + 'java', 72, 79),
  rest: [
    [restController, 73, 'PreAuthorize', 'org.springframework.security.access.prepost.PreAuthorize', 'spring-security-core-7.2.0'],
    [restController, 83, 'NOT_FOUND', 'org.springframework.http.HttpStatus', 'spring-web-7.1.0', true],
  ],
};

// Check exact library signatures, including the expected overload.
const expectedSignatures = {
  Jimfs: 'public class Jimfs',
  getInstrumentation: 'public static android.app.Instrumentation getInstrumentation()',
  windows: 'public static com.google.common.jimfs.Configuration windows()',
  ConfigFactory: 'public class ConfigFactory',
  parseString: 'public static com.typesafe.config.Config parseString(java.lang.String arg0)',
  CanIgnoreReturnValue: 'public @interface CanIgnoreReturnValue',
  Test: 'public @interface Test',
  fail: 'public static void fail(java.lang.String arg0)',
  GetMapping: 'public @interface GetMapping',
  hasErrors: 'public boolean hasErrors()',
  PreAuthorize: 'public @interface PreAuthorize',
  NOT_FOUND: 'public static org.springframework.http.HttpStatus NOT_FOUND',
};

function checkout(repo, sha) {
  const root = path.resolve(cache, repo.split('/')[1]);
  const git = (...args) => execFileSync('git', ['-C', root, ...args], { encoding: 'utf8' }).trim();
  if (!fs.existsSync(root)) {
    fs.mkdirSync(root, { recursive: true });
    git('init', '-q');
    git('fetch', '-q', '--depth=1', 'https://github.com/' + repo + '.git', sha);
    git('checkout', '-q', '--detach', 'FETCH_HEAD');
  }
  assert.equal(git('rev-parse', 'HEAD'), sha, root + ' is at a different revision');
  const changes = git('status', '--porcelain');
  if (process.env.ALLOW_BUILD_OVERRIDES === '1') {
    // Permit a test mirror or a disabled build-only subproject, never modified source fixtures.
    for (const line of changes.split('\n').filter(Boolean)) assert.match(line.trim(), /^M +[^ ]+\.gradle(\.kts)?$/);
  } else {
    assert.equal(changes, '', root + ' is dirty');
  }
  return root;
}

async function run(repo, sha, base, suite) {
  if (process.env.PROJECT && !repo.endsWith('/' + process.env.PROJECT)) return;
  const root = checkout(repo, sha);
  const child = spawn(binary, [], { stdio: ['pipe', 'pipe', 'inherit'] });
  const done = once(child, 'exit');
  const client = createMessageConnection(
    new StreamMessageReader(child.stdout),
    new StreamMessageWriter(child.stdin),
  );
  const timer = setTimeout(() => {
    client.dispose();
    child.kill();
  }, 90000);
  client.listen();
  const send = (method, params) => client.sendRequest(method, params);
  const uri = (f) => pathToFileURL(path.join(root, base, f)).href;
  const location = (l) => l.uri.startsWith('one-lsp:') ? l.uri :
    path.relative(path.join(root, base), fileURLToPath(l.uri)).split(path.sep).join('/') +
    ':' +
    (l.range.start.line + 1);
  let passed = 0,
    total = 0;
  const labels = new Set();
  function check(label, ok, actual) {
    assert(!labels.has(label), 'Duplicate check: ' + label);
    labels.add(label);
    total++;
    if (ok) passed++;
    else console.error(' FAIL', label, actual);
  }
  async function external(file, line, name, type, archive, completion) {
    const src = path.join(root, file);
    const text = fs.readFileSync(src, 'utf8');
    const character = text.split('\n')[line - 1].indexOf(name);
    assert(character >= 0, file + ':' + line + ' missing ' + name);
    const textDocument = { uri: pathToFileURL(src).href };
    const position = { line: line - 1, character };
    const point = { textDocument, position };
    const hits = await send('textDocument/definition', point);
    const label = file + ':' + line + ' ' + name + ' in ' + archive;
    let exact = false;
    let reverse = false;
    let signature;
    if (!archive.endsWith('.aar')) archive += '.jar';
    if (hits.length === 1 && hits[0].uri.startsWith('one-lsp:/')) {
      const { uri, range } = hits[0];
      const doc = await send('oneLsp/readClass', { uri });
      const declaration = doc.split('\n')[range.start.line];
      const selected = declaration.slice(range.start.character, range.end.character);
      let signatureURI = uri;
      let signatureDoc = doc;
      let signatureLine = declaration;
      if (uri.startsWith('one-lsp:/sources/')) {
        signatureURI = uri.slice(0, uri.lastIndexOf('/')).replace('/sources/', '/');
        signatureDoc = await send('oneLsp/readClass', { uri: signatureURI });
        const sourceHover = await send('textDocument/hover', { textDocument: { uri }, position: range.start });
        signatureLine = signatureDoc.split('\n').find(line => line.trim().replace(/(?: \{|;)$/, '') === expectedSignatures[name]) || '';
        assert(sourceHover?.contents.includes(expectedSignatures[name]), label);
      }
      signature = signatureLine.trim().replace(/(?: \{|;)$/, '');
      const hover = await send('textDocument/hover', point);
      exact = signatureURI.endsWith('/' + type.split('.').join('/') + '.java') &&
        selected === name && range.start.line === range.end.line &&
        signature === expectedSignatures[name] &&
        signatureDoc.split('\n')[0].includes('from ' + archive + ' ') &&
        hover?.contents.includes(archive) && hover.contents.includes(signature);
      const refs = await send('textDocument/references', {
        textDocument: { uri }, position: range.start, context: { includeDeclaration: false },
      });
      reverse = refs.some((ref) => ref.uri === textDocument.uri &&
        ref.range.start.line === position.line && ref.range.start.character === character);
    }
    check(label, exact, { hits, signature });
    check(label + ' reverse reference', reverse, hits);
    if (completion) {
      await client.sendNotification('textDocument/didOpen', {
        textDocument: { ...textDocument, text, version: 1, languageId: file.endsWith('.kt') ? 'kotlin' : 'java' },
      });
      const items = await send('textDocument/completion', { textDocument, position: { ...position, character: character + 2 } });
      check(label + ' completion', items.some((item) => item.label === name && item.detail.includes(name)), items.slice(0, 3));
      await client.sendNotification('textDocument/didClose', { textDocument });
    }
  }
  async function def(src, line, name, dst, target, options = {}) {
    const text = fs.readFileSync(fileURLToPath(uri(src)), 'utf8').split('\n')[line - 1];
    const col = text.indexOf(name);
    assert(col >= 0, src + ':' + line + ' missing ' + name);
    const params = { textDocument: { uri: uri(src) }, position: { line: line - 1, character: col } };
    const result = await send('textDocument/' + (options.method || 'definition'), params);
    const want = dst + ':' + target;
    const label = (options.method || 'definition') + ' ' + src + ':' + line + ' ' + name + ' -> ' + want;
    const targetText = fs.readFileSync(fileURLToPath(uri(dst)), 'utf8').split('\n')[target - 1];
    const selection = options.selection || name;
    const exact =
      result.length === 1 &&
      location(result[0]) === want &&
      result[0].range.end.line === target - 1 &&
      targetText.slice(result[0].range.start.character, result[0].range.end.character) === selection;
    check(label, exact, result.map(location).slice(0, 8));
    if (options.caller) {
      const point = {
        textDocument: { uri: uri(dst) },
        position: { line: target - 1, character: targetText.indexOf(selection) },
      };
      assert(point.position.character >= 0);
      const refs = await send('textDocument/references', {
        ...point,
        context: { includeDeclaration: false },
      });
      check(
        label + ' reverse reference',
        refs.some(
          (l) => l.uri === uri(src) && l.range.start.line === line - 1 && l.range.start.character === col,
        ),
        refs.length,
      );
      const [item] = await send('textDocument/prepareCallHierarchy', point);
      const calls = item ? await send('callHierarchy/incomingCalls', { item }) : [];
      check(
        label + ' caller ' + options.caller,
        calls.some(
          (c) =>
            c.from.uri === uri(src) &&
            c.from.name === options.caller &&
            c.fromRanges.some((r) => r.start.line === line - 1),
        ),
        calls.map((c) => c.from.name).slice(0, 6),
      );
    }
  }
  async function symbol(name, dst, line) {
    const hits = (await send('workspace/symbol', { query: name })).filter((s) => s.name === name);
    check(
      name,
      hits.length === 1 && location(hits[0].location) === dst + ':' + line,
      hits.map((s) => location(s.location)),
    );
  }
  try {
    const start = Date.now();
    await send('initialize', { rootUri: pathToFileURL(root).href, processId: process.pid, capabilities: {}, initializationOptions: {indexMode:process.env.ONE_LSP_TEST_INDEX_MODE} });
    await client.sendNotification('initialized', {});
    const elapsed = Date.now() - start;
    const status = '/proc/' + child.pid + '/status';
    const rss = fs.existsSync(status)
      ? fs.readFileSync(status, 'utf8').match(/VmRSS:\s+(\d+)/)[1] + ' KiB'
      : '';
    await suite(def, symbol);
    let summary = '';
    if (process.env.CHECK_JARS === '1' || process.env.CHECK_IMPORT === '1') {
      const report = Object.values(await send('oneLsp/classpath', {}))[0];
      if (process.env.CHECK_IMPORT === '1') {
        assert(['maven', 'gradle'].includes(report.tool) && report.modules > 0, repo + ' has no imported build');
        console.log(repo, report.tool, report.modules, 'modules');
      }
      assert.deepEqual(report.missing || [], [], repo + ' has missing artifacts');
      assert.deepEqual(report.issues || [], [], repo + ' classpath issues');
      assert(report.jars > 0 && report.classes > 0, repo + ' has empty classpath');
      const sourceChecks = passed;
      for (const example of jarCases[suite.name]) await external(...example);
      summary = [passed - sourceChecks + ' JAR checks passed', report.jars + ' jars', report.classes + ' classes',
        (report.missing || []).length + ' missing', (report.issues || []).length + ' issues'].join(', ');
    }
    const peak = fs.existsSync(status) ? fs.readFileSync(status, 'utf8').match(/VmHWM:\s+(\d+)/)[1] + ' KiB peak' : '';
    await client.sendRequest('shutdown');
    await client.sendNotification('exit');
    assert.deepEqual(await done, [0, null]);
    console.log(repo, passed + '/' + total, elapsed + ' ms init', rss, peak, summary);
    if (passed !== total) process.exitCode = 1;
  } finally {
    clearTimeout(timer);
    client.dispose();
    child.kill();
  }
}

async function okio(def) {
  const sink = 'jvmMain/kotlin/okio/RealBufferedSink.kt';
  const buffer = 'jvmMain/kotlin/okio/Buffer.kt';
  const common = 'commonMain/kotlin/okio/';
  const shared = common + 'internal/RealBufferedSink.kt';
  await def(buffer, 322, 'commonReadByte', common + 'internal/Buffer.kt', 288);
  await def(common + 'internal/Buffer.kt', 417, 'skip', common + 'Buffer.kt', 69);
  await def(common + 'internal/Buffer.kt', 417, 'size', common + 'Buffer.kt', 34);
  await def(sink, 95, 'commonWriteByte', shared, 115, { caller: 'writeByte' });
  await def(buffer, 512, 'commonWriteByte', common + 'internal/Buffer.kt', 1105);
  await def(sink, 56, 'commonWrite', shared, 39);
  await def(sink, 82, 'commonWrite', shared, 77);
  await def(sink, 111, 'writeByte', buffer, 512);
  await def(shared, 117, 'writeByte', common + 'Buffer.kt', 164);
  await def(shared, 118, 'emitCompleteSegments', common + 'RealBufferedSink.kt', 28);
  await def(shared, 57, 'writeUtf8', common + 'Buffer.kt', 173);
}
async function serialization(def) {
  const json = 'Json.kt',
    decoder = 'internal/StreamingJsonDecoder.kt';
  const tests = '../../../../../../json-tests/commonTest/src/kotlinx/serialization/';
  await def(tests + 'SerializerForNullableTypeTest.kt', 42, 'encodeToString', json, 204);
  await def(tests + 'features/GenericCustomSerializerTest.kt', 124, 'encodeToString', json, 122);
  await def(json, 123, 'StringJsonWriter', 'internal/StringJsonWriter.kt', 3);
  await def(json, 125, 'encodeByWriter', 'internal/JsonStreams.kt', 41);
  await def(json, 148, 'StreamingJsonDecoder', decoder, 21);
  await def(json, 149, 'decodeSerializableValue', decoder, 54, { caller: 'decodeFromString' });
  await def(decoder, 52, 'read', 'internal/JsonTreeReader.kt', 89);
  await def(decoder, 77, 'getPath', 'internal/JsonPath.kt', 108);
  await def(decoder, 102, 'modeFor', 'internal/LexerMode.kt', 22, { caller: 'beginStructure' });
  await def(decoder, 221, 'consumeString', 'internal/lexer/AbstractJsonLexer.kt', 367);
}
async function gson(def) {
  const parser = 'JsonParser.java';
  await def('JsonArray.java', 73, 'deepCopy', 'JsonElement.java', 113);
  await def('JsonArray.java', 266, 'getAsString', 'JsonElement.java', 251);
  await def(parser, 110, 'parseReader', parser, 136);
  await def(parser, 111, 'peek', 'stream/JsonReader.java', 555);
  await def(parser, 111, 'isJsonNull', 'JsonElement.java', 148);
  await def(parser, 144, 'parse', 'internal/Streams.java', 43, { caller: 'parseReader' });
  await def('Gson.java', 643, 'toJson', 'Gson.java', 670);
  await def('Gson.java', 851, 'fromJson', 'Gson.java', 909);
  await def('internal/bind/CollectionTypeAdapterFactory.java', 52, 'getAdapter', 'Gson.java', 340);
}
async function kotlinSpring(def, symbol) {
  const src = 'owner/OwnerController.kt';
  await def(src, 123, 'pets', 'owner/Owner.kt', 55);
  await def(src, 124, 'id', 'model/BaseEntity.kt', 37);
  await def(src, 124, 'addVisit', 'owner/Pet.kt', 59);
  await def('owner/VisitController.kt', 65, 'addVisit', 'owner/Pet.kt', 59);
  await def(src, 73, 'findByLastName', 'owner/OwnerRepository.kt', 44, { caller: 'processFindForm' });
  await def(src, 42, 'owners', 'owner/OwnerRepository.kt', 33, {
    method: 'implementation',
    selection: 'OwnerRepository',
  });
  await symbol('Bean ownerRepository', 'owner/OwnerRepository.kt', 33);
  await def(src, 73, 'lastName', 'model/Person.kt', 37);
  await def(src, 124, 'findByPetId', 'visit/VisitRepository.kt', 41);
  await def('owner/PetController.kt', 74, 'getPet', 'owner/Owner.kt', 72);
  await symbol('GET /owners/{ownerId}/pets/new', 'owner/PetController.kt', 64);
  await symbol('POST /owners/new', src, 57);
  await symbol('Bean cacheManagerCustomizer', 'system/CacheConfig.kt', 38);
}
async function javaSpring(def, symbol) {
  const src = 'owner/OwnerController.java';
  await def(src, 53, 'owners', 'owner/OwnerRepository.java', 36, {
    method: 'implementation',
    selection: 'OwnerRepository',
  });
  await symbol('Bean ownerRepository', 'owner/OwnerRepository.java', 36);
  await def(src, 67, 'findById', 'owner/OwnerRepository.java', 60);
  await def(src, 98, 'getLastName', 'model/Person.java', 49);
  await def(src, 146, 'findByLastNameStartingWith', 'owner/OwnerRepository.java', 45, {
    caller: 'findPaginatedForOwnersLastName',
  });
  await def('owner/PetController.java', 86, 'getPet', 'owner/Owner.java', 129);
  await symbol('POST /owners/{ownerId}/pets/{petId}/edit', 'owner/PetController.java', 145);
  await symbol('GET /owners/new', src, 73);
  await symbol('Bean localeResolver', 'system/WebConfiguration.java', 48);
}
async function rest(def, symbol) {
  const src = 'rest/controller/v1/OwnerRestControllerV1.java';
  await def(src, 91, 'findOwnerById', 'service/ClinicService.java', 56);
  await def(src, 91, 'findOwnerById', 'service/ClinicServiceImpl.java', 202, { method: 'implementation' });
  await def('service/ClinicServiceImpl.java', 203, 'findById', 'repository/OwnerRepository.java', 57);
  await def(src, 55, 'clinicService', 'service/ClinicServiceImpl.java', 41, {
    method: 'implementation',
    selection: 'ClinicServiceImpl',
  });
  await symbol('Bean clinicServiceImpl', 'service/ClinicServiceImpl.java', 41);
  await symbol('ANY /', 'rest/controller/v1/RootRestControllerV1.java', 42);
}
(async () => {
  if (process.env.PROJECT) {
    assert(projects.some(([repo]) => repo.endsWith('/' + process.env.PROJECT)), 'Unknown PROJECT filter');
  }
  for (const entry of projects) await run(...entry);
})().catch((err) => {
  console.error(err);
  process.exitCode = 1;
});
