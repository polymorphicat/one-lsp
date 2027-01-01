const { test } = require('node:test');
const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const { fixture } = require('./edit-fixture');

const root = join(__dirname, '../../bench/navigation/testdata');
const projects = [
  'c', 'cpp', 'csharp', 'dart', 'go', 'groovy', 'java', 'javascript', 'kotlin',
  'kts', 'lua', 'php', 'python', 'rust', 'scala', 'shellscript', 'typescript', 'zig',
];

function loadProject(project) {
  const read = file => readFileSync(join(root, project, file), 'utf8');
  const { files, tokens, languages, mutation } = JSON.parse(read('case.json'));
  const content = Object.fromEntries(files.map(file => [file, read(file)]));
  // Only noise.c calls its decoy. That file also has a never-called function.
  const unused = project === 'c' ? 'unrelated' : mutation.replace;
  const candidates = [];
  for (const [file, source] of Object.entries(content)) {
    const lines = source.split('\n');
    for (const [line, text] of lines.entries()) {
      const at = text.indexOf(unused + '(');
      if (at >= 0) candidates.push([file, line, at, unused]);
    }
  }
  assert.equal(candidates.length, 1, 'one distinct unused declaration in the fixture');
  return { content, languages, ...tokens, unused: candidates[0] };
}

function duplicatedUse(text, [file, line, column, name], shell) {
  const lines = text.split('\n');
  const at = lines[line];
  assert.equal(at.slice(column, column + name.length), name);
  const prefix = shell ? name + ' $' : name + ' + ';
  lines[line] = at.slice(0, column) + prefix + at.slice(column);
  return { text: lines.join('\n'), second: [file, line, column + prefix.length, name] };
}

function expectReferences(lsp) {
  const toSite = ([file, line, column, name]) =>
    [lsp.uri(file), line, column, line, column + name.length];
  const key = ({uri, range: {start, end}}) =>
    [uri, start.line, start.character, end.line, end.character];
  return async ([file, line, column], includeDeclaration, expected) => {
    const rows = await lsp.query('references', file, line, column, {context:{includeDeclaration}});
    assert.deepEqual((rows ?? []).map(key).sort(), expected.map(toSite).sort(),
      file + ' at ' + line + ':' + column + ' includeDeclaration=' + includeDeclaration);
  };
}

for (const project of projects) {
  for (const indexMode of ['onDemand','preload']) {
    test(project + ' exact reference ranges after an unsaved edit and undo in ' + indexMode, async t => {
      const {content, languages, local, localUse, unused} = loadProject(project);
      const f = await fixture(t, content, {languages,indexMode});
      const refs = expectReferences(f);
      const [caller] = local;
      const edited = duplicatedUse(content[caller], localUse, project === 'shellscript');
      await f.open(caller);
      await refs(local, false, [localUse]);
      await refs(localUse, true, [local, localUse]);
      await f.change(caller, 2, edited.text);
      await refs(local, false, [localUse, edited.second]);
      await refs(edited.second, true, [local, localUse, edited.second]);
      await f.change(caller, 3, content[caller]);
      await refs(local, false, [localUse]);
      // Discarding the second edit must also restore the saved reference set.
      await f.change(caller, 4, edited.text);
      await refs(local, false, [localUse, edited.second]);
      await f.close(caller);
      await f.open(caller, 5);
      await refs(localUse, true, [local, localUse]);
      await f.open(unused[0]);
      await refs(unused, true, [unused]);
      await refs(unused, false, []);
      assert.equal(f.read(caller), content[caller]);
      await f.stop();
    });
  }
}
