const { test } = require('node:test');
const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const { fixture } = require('./edit-fixture');

const root = join(__dirname, '../../bench/navigation/testdata');
const projects = [
  'c', 'clojure', 'cpp', 'csharp', 'dart', 'elixir', 'go', 'groovy', 'haskell',
  'java', 'javascript', 'julia', 'kotlin', 'kts', 'lua', 'perl', 'php', 'powershell',
  'python', 'r', 'ruby', 'rust', 'scala', 'shellscript', 'sql', 'swift', 'typescript', 'zig',
];

// Duplicate a single expression, list item, interpolation or projected column.
// Pin unused declarations where a name followed by '(' would miss or confuse them.
const edits = {
  clojure: { separator: ' ', unused: ['src/paint/noise.clj', 3, 6, 'wipe'] },
  elixir: { separator: ', ' },
  haskell: { unused: ['Noise.hs', 3, 0, 'wipe'] },
  perl: { separator: ' / ', otherUses: ['write'], unused: ['lib/Ink/Noise.pm', 5, 4, 'wipe'] },
  powershell: { separator: ' / ', unused: ['noise.ps1', 4, 9, 'Erase-Ink'] },
  ruby: { separator: '} / #{' },
  shellscript: { separator: ' $' },
  sql: {
    declaration: 'label', use: 'labelUse', separator: ', products.',
    unused: ['archive.sql', 3, 4, 'retired'],
  },
};

function unusedFunction(content, unused) {
  const candidates = [];
  for (const [file, source] of Object.entries(content)) {
    const lines = source.split('\n');
    for (const [line, text] of lines.entries()) {
      const at = text.indexOf(unused + '(');
      if (at >= 0) candidates.push([file, line, at, unused]);
    }
  }
  assert.equal(candidates.length, 1, 'one distinct unused declaration in the fixture');
  return candidates[0];
}

function loadProject(project) {
  const read = file => readFileSync(join(root, project, file), 'utf8');
  const { files, tokens, languages, mutation } = JSON.parse(read('case.json'));
  const content = Object.fromEntries(files.map(file => [file, read(file)]));
  const {
    declaration = 'local', use = 'localUse', otherUses = [], separator = ' + ', unused: pinned,
  } = edits[project] ?? {};
  const local = tokens[declaration];
  const localUse = tokens[use];
  const uses = [...otherUses.map(name => tokens[name]), localUse];
  // Only noise.c calls its decoy. That file also has a never-called function.
  const unused = pinned ?? tokens.decoy ??
    unusedFunction(content, project === 'c' ? 'unrelated' : mutation.replace);
  for (const [file, line, column, name] of [local, ...uses, unused]) {
    assert.equal(content[file].split('\n')[line].slice(column, column + name.length), name,
      project + ' fixture ' + file + ' at ' + line + ':' + column);
  }
  return { content, languages, local, localUse, uses, separator, unused };
}

function duplicatedUse(text, [file, line, column, name], separator) {
  const lines = text.split('\n');
  const at = lines[line];
  const prefix = name + separator;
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
      const {content, languages, local, localUse, uses, separator, unused} = loadProject(project);
      const f = await fixture(t, content, {languages,indexMode});
      const refs = expectReferences(f);
      const [caller] = local;
      const edited = duplicatedUse(content[caller], localUse, separator);
      const editedUses = [...uses, edited.second];
      await f.open(caller);
      await refs(local, false, uses);
      await refs(localUse, true, [local, ...uses]);
      await f.change(caller, 2, edited.text);
      await refs(local, false, editedUses);
      await refs(edited.second, true, [local, ...editedUses]);
      await f.change(caller, 3, content[caller]);
      await refs(local, false, uses);
      // Discarding the second edit must also restore the saved reference set.
      await f.change(caller, 4, edited.text);
      await refs(local, false, editedUses);
      await f.close(caller);
      await f.open(caller, 5);
      await refs(localUse, true, [local, ...uses]);
      await f.open(unused[0]);
      await refs(unused, true, [unused]);
      await refs(unused, false, []);
      assert.equal(f.read(caller), content[caller]);
      await f.stop();
    });
  }
}
