// Run with TypeScript 5.9.3. Check the locked VS Code sources independently
// of both LSP transports and the servers' response files.
'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const ts = require('typescript');
const { openProject } = require('../accuracy/typescript-project.cjs');
const cases = require('./receivers.json').ts;

assert.equal(process.argv.length, 3, 'Usage: node check-receivers.cjs <vscode-root>');
const root = fs.realpathSync(process.argv[2]);
const { service } = openProject(root);
const program = service.getProgram();
const checker = program.getTypeChecker();

function site(file, offset) {
  if (program.isSourceFileDefaultLibrary(file)) return undefined;
  const rel = path.relative(root, file.fileName).split(path.sep).join('/');
  assert(!path.isAbsolute(rel) && !rel.startsWith('../'), 'Unexpected dependency');
  const { line, character } = file.getLineAndCharacterOfPosition(offset);
  return [rel, line, character, ts.getTokenAtPosition(file, offset).getText(file)];
}

// A selected call signature alone can hide a different implementation.
// Inspect every non-null alternative and deduplicate inherited declarations.
function destinations(file, pos, token) {
  const parent = token.parent;
  if (ts.isPropertyAccessExpression(parent) && parent.name === token) {
    const type = checker.getNonNullableType(checker.getTypeAtLocation(parent.expression));
    if (type.isUnion()) {
      const sites = type.types.flatMap(t => {
        const declarations = checker.getPropertyOfType(t, token.text)?.declarations;
        assert(declarations?.length, 'Missing declaration in union');
        return declarations.map(d => site(d.getSourceFile(), d.name.getStart()));
      });
      return sites.filter(Boolean);
    }
  }
  const definitions = service.getDefinitionAtPosition(file.fileName, pos);
  assert(definitions?.length, 'Expected a source or library declaration');
  return definitions.map(d => {
    assert(!d.failedAliasResolution && !d.unverified);
    return site(program.getSourceFile(d.fileName), d.textSpan.start);
  }).filter(Boolean);
}

const counts = { zero: 0, one: 0, many: 0 };
for (const { token: [name, line, column, symbol], expected } of cases) {
  const source = program.getSourceFile(path.join(root, name));
  const pos = source.getPositionOfLineAndCharacter(line, column);
  const token = ts.getTokenAtPosition(source, pos);
  assert.equal(token.getText(source), symbol);
  const actual = new Set(destinations(source, pos, token).map(s => JSON.stringify(s)));
  assert.deepEqual(actual, new Set(expected.map(s => JSON.stringify(s))), name + ':' + line);
  counts[!actual.size ? 'zero' : actual.size === 1 ? 'one' : 'many']++;
}
service.dispose();
console.log('VS Code · TypeScript', ts.version, counts);
