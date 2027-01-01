// Run with TypeScript 5.9.3 and the pinned VS Code checkout as the sole argument.
// All positions are zero-based UTF-16. Edits stay in memory.
'use strict';

const assert = require('node:assert/strict');
const { createHash } = require('node:crypto');
const fs = require('node:fs');
const path = require('node:path');
const ts = require('typescript');
const { openProject } = require('./typescript-project.cjs');

assert.equal(process.argv.length, 3, 'Usage: node check-typescript-edits.cjs <vscode-root>');
const root = fs.realpathSync(process.argv[2]);
const sha256 = data => createHash('sha256').update(data).digest('hex');
const raw = fs.readFileSync(path.join(__dirname, 'second/ts.json'));
const plan = JSON.parse(raw);
const rules = JSON.parse(fs.readFileSync(path.join(__dirname, 'edit-targets.json')));
const matches = rules.filter(r => r.repo === plan.repo && r.seed === plan.seed);
assert.deepEqual(matches.map(r => r.index).sort((a, b) => a - b), [57, 93]);
const cases = matches.map(rule => {
  assert.equal(rule.revision, plan.revision);
  assert.equal(rule.planSha256, sha256(raw));
  assert.deepEqual(rule.query, plan.queries[rule.index]);
  return { group: 'second', ...rule };
});
// Check the generic constraint separately from the reviewed second-plan edits.
const first = fs.readFileSync(path.join(__dirname, 'plans/ts.json'));
assert.equal(sha256(first), 'f9c73a472310504041cf5f5be3bf82e154b4eb3fbe2d432f55227fd1ad9f4009');
const removed = { path: 'src/vs/editor/common/editorCommon.ts', line: 586, character: 1 };
cases.push({ group: 'plans', index: 98, query: JSON.parse(first).queries[98], after: { removed } });

const { service, edit } = openProject(root);

for (const { group, index, query, after } of cases) {
  const caller = path.join(root, query.path);
  const target = path.join(root, query.definition.path);
  const original = fs.readFileSync(caller, 'utf8');
  const replacement = 'oneLspAbsent' + sha256(index + '/' + query.symbol).slice(0, 18);
  const lines = original.split('\n');
  const line = lines[query.line];
  const end = query.character + query.symbol.length;
  assert.equal(line.slice(query.character, end), query.symbol);
  assert(!original.includes(replacement));
  lines[query.line] = line.slice(0, query.character) + replacement + line.slice(end);

  function check(stage, expected) {
    const program = service.getProgram();
    const source = program.getSourceFile(caller);
    const pos = source.getPositionOfLineAndCharacter(query.line, query.character);
    const token = ts.getTokenAtPosition(source, pos);
    assert.equal(token.getText(), stage === 'absent' ? replacement : query.symbol);
    assert.equal(program.getSourceFile(target).text.length === 0, stage === 'removed');
    const locations = (service.getDefinitionAtPosition(caller, pos) ?? []).map(info => {
      assert(!info.failedAliasResolution && !info.unverified);
      const file = program.getSourceFile(info.fileName);
      return { path: path.relative(root, info.fileName).split(path.sep).join('/'),
        ...file.getLineAndCharacterOfPosition(info.textSpan.start) };
    });
    const checker = program.getTypeChecker();
    const receiver = ts.isPropertyAccessExpression(token.parent)
      ? checker.typeToString(checker.getTypeAtLocation(token.parent.expression)) : undefined;
    console.log(JSON.stringify({ group, index, stage, token: token.getText(), receiver, locations }));
    assert.deepEqual(locations, expected ? [expected] : [], stage);
  }

  check('initial', query.definition);
  edit(caller, lines.join('\n'));
  check('absent', after.absent);
  edit(caller, undefined);
  check('restored', query.definition);
  edit(target, '');
  check('removed', after.removed);
  edit(target, undefined);
  check('reopened', query.definition);
}
service.dispose();
