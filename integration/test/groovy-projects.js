// Read only source files in the pinned checkouts. No Gradle build or Groovy
// script is run. rpc-client owns (and removes) the temporary copy.
const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const {connect} = require('./rpc-client');

const [, , codeNarc, kafka] = process.argv;
if (!codeNarc || !kafka) throw Error('Pass paths to CodeNarc and Kafka');

async function probe(t, source, select) {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'groovy-project-'));
  fs.cpSync(source, root, {recursive: true, filter: p => {
    const info = fs.lstatSync(p);
    return !info.isSymbolicLink() && select(path.relative(source, p), info.isDirectory());
  }});
  const client = await connect(t, root, {languages: ['groovy'], indexMode: 'onDemand'});
  const {send, point, uri, read} = client;
  const status = () => send('oneLsp/status', {});
  const at = (file, line, name) => {
    const character = read(file).split('\n')[line - 1].indexOf(name);
    assert(character >= 0, file + ' line ' + line);
    return point(uri(file), {line: line - 1, character});
  };
  const loc = (file, line, name) => {
    const start = line ? at(file, line, name).position : {line: 0, character: 0};
    return {uri: uri(file), range: {start, end: {...start, character: start.character + (name?.length || 0)}}};
  };
  const jump = async (from, to) => {
    assert.deepEqual(await send('textDocument/definition', at(...from)), [loc(...to)]);
  };
  assert.equal((await status()).loaded, 0);
  return {...client, at, loc, jump, status};
}

test('CodeNarc resolves an explicit constructor inside a closure on the first request', {timeout: 60000}, async t => {
  const {jump, status, stop} = await probe(t, path.join(codeNarc, 'src/main/groovy'),
    (file, dir) => dir || file.endsWith('.groovy'));
  await jump(['org/codenarc/CodeNarc.groovy', 162, 'CodeNarcRunner'],
    ['org/codenarc/CodeNarcRunner.groovy', 44, 'CodeNarcRunner']);
  assert.equal((await status()).loaded, 2);
  await stop();
});

test('CodeNarc/CodeNarc 3334d9410884e1504bf287feb9ce406cfa1aae2b', {timeout: 60000}, async t => {
  const {send, jump, at, loc, stop, status} = await probe(t, path.join(codeNarc, 'src/main/groovy'),
    (file, dir) => dir || file.endsWith('.groovy'));
  const name = 'setPropertyFromString';
  const target = ['org/codenarc/util/PropertyUtil.groovy', 34, name];
  const callers = [
    ['ruleset/PropertiesFileRuleSetConfigurer', 109], ['ruleset/XmlReaderRuleSet', 93],
    ['ruleset/XmlReaderRuleSet', 124], ['ruleset/JsonReaderRuleSet', 76], ['report/ReportWriterFactory', 56],
  ].map(([file, line]) => ['org/codenarc/' + file + '.groovy', line, name]);
  for (const caller of callers) await jump(caller, target);
  const loaded = await status();
  assert(loaded.loaded < loaded.discovered);
  const refs = await send('textDocument/references', {...at(...target), context: {includeDeclaration: false}});
  assert.equal(refs.length, callers.length);
  for (const caller of callers) assert(refs.some(r => r.uri === loc(...caller).uri &&
    r.range.start.line === loc(...caller).range.start.line && r.range.start.character === loc(...caller).range.start.character));
  t.diagnostic('Loaded ' + loaded.loaded + '/' + loaded.discovered + ' sources for five definitions, found ' + refs.length + ' callers');
  await stop();
});

test('CodeNarc static methods inside collection predicates', {timeout: 60000}, async t => {
  const {send, jump, at, loc, stop} = await probe(t, path.join(codeNarc, 'src/main/groovy'),
    (file, dir) => dir || file.endsWith('.groovy'));
  const check = async (name, file, declaration, predicate, otherUses) => {
    const site = (source, line) => ['org/codenarc/rule/' + source + '.groovy', line, name];
    const target = site(file, declaration);
    const use = site(file, predicate);
    await jump(use, target);
    const refs = await send('textDocument/references', {...at(...target), context: {includeDeclaration: false}});
    const expected = [loc(...use)];
    for (const [source, lines] of Object.entries(otherUses)) {
      for (const line of lines) expected.push(loc(...site(source, line)));
    }
    assert.equal(refs.length, expected.length);
    assert.deepEqual(new Set(refs), new Set(expected));
  };
  await check('isBooleanExpression', 'junit/SpockUtil', 73, 149, {
    'junit/SpockMissingAssertRule': [154],
  });
  await check('isSerializableOrDynamicType', 'serialization/SerializationUtil', 28, 44, {
    'jenkins/ExpressionInCpsMethodNotSerializableRule': [59, 68, 81, 84],
    'jenkins/ParameterOrReturnTypeNotSerializableRule': [43, 48],
    'serialization/NonSerializableFieldInSerializableClass': [42],
  });
  await stop();
});

test('CodeNarc keeps a same-named external interface out of type references', {timeout: 60000}, async t => {
  const {send, at, loc, uri, stop} = await probe(t, path.join(codeNarc, 'src/main/groovy'),
    (file, dir) => dir || file.endsWith('.groovy'));
  const adapter = 'org/codenarc/rule/size/GMetricsSourceCodeAdapter.groovy';
  const type = ['org/codenarc/source/SourceCode.groovy', 29, 'SourceCode'];
  const positions = [];
  for (const [line, prefix] of [[19, '.'], [26, 'implements '], [28, '.'], [30, '.']]) {
    // The adapter and one of its fields also contain the substring SourceCode.
    const point = at(adapter, line, prefix + 'SourceCode');
    point.position.character += prefix.length;
    const local = line === 28 || line === 30;
    assert.deepEqual(await send('textDocument/definition', point), local ? [loc(...type)] : []);
    if (local) positions.push(point.position);
  }
  const refs = await send('textDocument/references', {...at(...type), context: {includeDeclaration: false}});
  assert.deepEqual(refs.filter(r => r.uri === uri(adapter)).map(r => r.range.start), positions);
  await stop();
});

test('apache/kafka ' + require('./build-projects.json')['apache/kafka'], {timeout: 60000}, async t => {
  const {jump, stop} = await probe(t, kafka, (file, dir) => dir ? !file || file === 'gradle' : file.endsWith('.gradle'));
  await jump(['build.gradle', 25, 'dependencies.gradle'], ['gradle/dependencies.gradle']);
  await jump(['build.gradle', 207, 'wrapper.gradle'], ['wrapper.gradle']);
  await jump(['build.gradle', 845, ':clients'], ['build.gradle', 1523, ':clients']);
  await jump(['settings.gradle', 50, 'clients'], ['build.gradle', 1523, ':clients']);
  await jump(['settings.gradle', 70, 'server-common'], ['build.gradle', 1802, ':server-common']);
  await stop();
});
