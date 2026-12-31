const vscode = require('vscode');
const assert = require('node:assert/strict');
const { setTimeout: delay } = require('node:timers/promises');
const { cases, position, languages } = require('../../integration/test/navigation-cases');

exports.run = async function () {
  const root = vscode.workspace.workspaceFolders[0].uri;
  const enabled = process.env.ONE_LSP_TEST_ENABLED === 'true';
  const execute = vscode.commands.executeCommand;
  const extension = vscode.extensions.getExtension('rivetcat.one-lsp');
  for (const [, from, use, to, target] of cases) {
    const doc = await vscode.workspace.openTextDocument(vscode.Uri.joinPath(root, from));
    await vscode.window.showTextDocument(doc);
    await extension.activate();
    const pt = position(use);
    const pos = new vscode.Position(pt.line, pt.character);
    const results = async () => (await execute('vscode.executeDefinitionProvider', doc.uri, pos)).map(d => {
      const where = (d.range || d.targetRange).start;
      return [(d.uri || d.targetUri).fsPath, where.line, where.character];
    });
    if (!enabled) {
      assert.deepEqual(await results(), [], from);
      continue;
    }
    const expected = vscode.Uri.joinPath(root, to);
    for (let i = 0; i < 50 && !(await results()).length; i++) await delay(100);
    assert.deepEqual(await results(), [[expected.fsPath, position(target).line, position(target).character]], from);
    const refs = await execute('vscode.executeReferenceProvider', doc.uri, pos);
    assert(refs.find(r => r.uri.fsPath === expected.fsPath), from + ' no declaration');
    assert(refs.find(r => r.uri.fsPath === doc.uri.fsPath && r.range.start.line === pt.line), from + ' no caller');
    console.log('PASS ' + from + ' ' + doc.languageId);
  }
  if (enabled) {
    const stats = await execute('one-lsp.rescan');
    for (const id of languages) assert(stats.indexMemory[id].files && stats.indexMemory[id].estimatedBytes, id);
    assert.equal(stats.files, cases.length * 2);
  }
  console.log('PASS VS Code ' + vscode.version + ' enabled ' + enabled);
};
