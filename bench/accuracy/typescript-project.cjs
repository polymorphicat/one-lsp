// In-memory VS Code sources. Disable project plugins in both verification runs.
'use strict';
const assert = require('node:assert/strict');
const path = require('node:path');
const ts = require('typescript');

function openProject(root) {
  assert.equal(ts.version, '5.9.3');
  const config = ts.getParsedCommandLineOfConfigFile(path.join(root, 'src/tsconfig.json'), { noEmit: true }, {
    ...ts.sys,
    onUnRecoverableConfigFileDiagnostic: d => { throw new Error(ts.flattenDiagnosticMessageText(d.messageText, '\n')); }
  });
  assert.deepEqual(config.errors, []);
  delete config.options.plugins;

  const overlay = new Map();
  const read = file => overlay.get(file)?.text ?? ts.sys.readFile(file);
  function edit(file, text) {
    overlay.set(file, { text, version: (overlay.get(file)?.version ?? 0) + 1 });
  }
  const service = ts.createLanguageService({
    ...ts.sys,
    readFile: read,
    getCurrentDirectory: () => root,
    getCompilationSettings: () => config.options,
    getScriptFileNames: () => config.fileNames,
    getDefaultLibFileName: ts.getDefaultLibFilePath,
    useCaseSensitiveFileNames: () => ts.sys.useCaseSensitiveFileNames,
    getScriptVersion: file => String(overlay.get(file)?.version ?? 0),
    getScriptSnapshot(file) {
      const text = read(file);
      return text === undefined ? undefined : ts.ScriptSnapshot.fromString(text);
    }
  });
  return { service, edit };
}

module.exports = { openProject };
