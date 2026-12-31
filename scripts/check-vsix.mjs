// Check the archive that is about to be installed, including the files vsce
// actually kept. macOS and Linux both have Info-ZIP's unzip.
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';

const file = resolve(process.argv[2]);
const source = path => readFileSync(new URL('../' + path, import.meta.url));
const read = path => execFileSync('unzip', ['-p', file, 'extension/' + path]);
const entries = execFileSync('unzip', ['-Z1', file], { encoding: 'utf8' }).trim().split('\n');
const manifest = JSON.parse(read('package.json'));
assert.deepEqual(manifest, JSON.parse(source('vscode/package.json')), 'VSIX manifest differs from this checkout');
assert.equal(manifest.publisher + '.' + manifest.name, 'rivetcat.one-lsp');
for (const name of ['activation.js', 'shared.js', 'extension.js', 'status.js', 'i18n.js', 'package.nls.json']) {
  assert(read(name).equals(source('vscode/' + name)), 'Unexpected ' + name);
}
for (const locale of ['zh-cn', 'zh', 'es', 'pt-br', 'pt', 'ja', 'de']) {
  const sourceLocale = { zh: 'zh-cn', pt: 'pt-br' }[locale] || locale;
  const expected = source('vscode/package.nls.' + sourceLocale + '.json');
  assert(read('package.nls.' + locale + '.json').equals(expected), 'Missing or stale locale ' + locale);
}
assert(read('LICENSE.txt').equals(source('vscode/LICENSE')), 'Missing or stale host license');
assert(entries.includes('extension/bin/one-lsp'), 'Missing language server');
const revision = read('bin/one-lsp.commit').toString().trim();
assert.match(revision, /^(?:[a-f0-9]{40}|[a-f0-9]{64})$/);
if (process.argv[3]) assert.equal(revision, process.argv[3]);
assert(entries.includes('extension/THIRD_PARTY_NOTICES.txt'), 'Missing third-party notices');
const notices = read('THIRD_PARTY_NOTICES.txt').toString();
for (const [path, pkg] of Object.entries(JSON.parse(source('vscode/package-lock.json')).packages)) {
  if (!path || pkg.dev) continue;
  const name = path.split('node_modules/').at(-1);
  assert(notices.includes('https://www.npmjs.com/package/' + name + '/v/' + pkg.version + '\n'), 'Missing ' + name);
}
assert.match(notices, /Go standard library\s+Copyright (?:\(c\) )?\d+ The Go Authors/i,
  'Missing Go license in third-party notices');
assert(!entries.some(p => /\/node_modules\/(?:@shikijs|@rivetcat\/one-code)\//.test(p)), 'Unexpected Web dependencies');
assert(!entries.some(p => /^extension\/(snippets|one-code|syntaxes)\//.test(p)));
for (const key of ['languages', 'grammars', 'snippets']) assert(!manifest.contributes[key], key);
console.log('PASS core VSIX', manifest.version, revision);
