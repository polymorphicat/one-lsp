// The runtime is installed per user, independently of the editor's lifetime.
// Only an explicit, confirmed command can replace an existing installation.
const fs = require('node:fs');
const os = require('node:os');
const { join } = require('node:path');
const { execFile } = require('node:child_process');
const { promisify } = require('node:util');
const { translator } = require('./i18n');
const run = promisify(execFile);

function activate(context, vscode = require('vscode')) {
  const t = translator(vscode.env.language);
  const home = os.homedir();
  const target = join(home, '.local', 'share', 'one-lsp', 'one-lsp');
  const bin = context.asAbsolutePath('bin');
  const install = async explicit => {
    if (!vscode.workspace.isTrusted) return;
    const present = fs.existsSync(target);
    if (!explicit && (present || vscode.workspace.getConfiguration('one-lsp').inspect('serverPath')?.globalValue)) return;
    if (present) {
      const consent = t('replace');
      const choice = await vscode.window.showWarningMessage(
        t('confirm', target, context.extension.packageJSON.version), {modal: true}, consent);
      if (choice !== consent) return;
    }
    const args = [join(bin, 'install-server.sh'), context.extensionPath];
    if (!present) args.push('--if-missing');
    await run('/bin/bash', args, {cwd: home, timeout: 60000});
    if (explicit) vscode.window.showInformationMessage(t('installed', target));
  };
  const showError = err => { vscode.window.showErrorMessage(t('failed', err.message)); };
  context.subscriptions.push(vscode.commands.registerCommand('one-lsp-server.install',
    () => install(true).catch(showError)));
  // Client activation waits for this promise when both extensions start together.
  return install(false).catch(showError);
}

module.exports = { activate };
