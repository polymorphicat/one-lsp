import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {readFileSync} from 'node:fs';
import {resolve} from 'node:path';

const [file, expected, kind, target] = process.argv.slice(2);
const server = kind === 'server';
const root = server ? 'vscode-server' : 'vscode';
const read = path => execFileSync('unzip', ['-p', resolve(file), 'extension/' + path]);
const source = path => readFileSync(new URL('../' + path, import.meta.url));
const names = execFileSync('unzip', ['-Z1', resolve(file)], {encoding:'utf8'}).trim().split('\n');
const pkg = JSON.parse(read('package.json'));
const manifest = JSON.parse(source(root + '/package.json'));
assert.equal(pkg.publisher + '.' + pkg.name, server ? 'rivetcat.one-lsp-server' : 'rivetcat.one-lsp');
assert(!pkg.extensionDependencies && !pkg.extensionPack);
assert.equal(pkg.version, manifest.version);
const revision = read('bin/one-lsp.commit').toString().trim();
assert.match(revision, /^(?:[a-f0-9]{40}|[a-f0-9]{64})$/);
if (expected) assert.equal(revision, expected);
assert(read('LICENSE.txt').equals(source('vscode/LICENSE')));
assert(read('i18n.js').equals(source('vscode/i18n.js')));
assert(read('extension.js').equals(source(root+'/extension.js')));
const allLanguages = pkg.contributes.configuration?.properties['one-lsp.bundledLanguages']?.default;
if (!allLanguages) assert.deepEqual(pkg,manifest);
for (const locale of ['', 'zh-cn', 'zh', 'es', 'pt-br', 'pt', 'ja', 'de']) {
  const catalog = tag => 'package.nls' + (tag ? '.' + tag : '') + '.json';
  const tag = {'zh':'zh-cn',pt:'pt-br'}[locale] || locale;
  const messages = JSON.parse(source(root+'/'+catalog(tag)));
  if (allLanguages) messages['activation.enable'] = messages['activation.bundled'];
  assert.deepEqual(JSON.parse(read(catalog(locale))), messages);
}
const notices = read('THIRD_PARTY_NOTICES.txt').toString();
const binaries = names.filter(p => p.startsWith('extension/bin/')).sort();
if (server) {
  assert.deepEqual(binaries,['extension/bin/install-server.sh','extension/bin/one-lsp','extension/bin/one-lsp.commit']);
  assert(!names.some(p => /^extension\/(node_modules|languages|schemas)\//.test(p)));
  assert(read('bin/install-server.sh').equals(source('scripts/install-server.sh')));
  const xml = execFileSync('unzip', ['-p',file,'extension.vsixmanifest'],{encoding:'utf8'});
  assert(xml.includes('TargetPlatform="' + target + '"'));
  assert.match(notices, /Go standard library\s+Copyright (?:\(c\) )?\d+ The Go Authors/i);
} else {
  assert.deepEqual(binaries,['extension/bin/one-lsp.commit']);
  // vscode-languageclient uses its bundled process-tree helper in private stdio mode.
  const helper = 'extension/node_modules/vscode-languageclient/lib/node/terminateProcess.sh';
  assert(!names.some(p => p !== helper && /\.(?:exe|node|sh|dylib|so|vsix)$/.test(p)));
  for (const path of ['activation.js','shared.js','status.js']) assert(read(path).equals(source('vscode/'+path)));
  for (const [path, dep] of Object.entries(JSON.parse(source('vscode/package-lock.json')).packages)) {
    if (!path || dep.dev) continue;
    const name = path.split('node_modules/').at(-1);
    assert(notices.includes('https://www.npmjs.com/package/' + name + '/v/' + dep.version + '\n'), name);
  }
  assert(!names.some(p => /\/node_modules\/(?:@shikijs|@rivetcat\/one-code)\//.test(p)));
  if (allLanguages) {
    assert.equal(allLanguages.length,13);
    for (const id of allLanguages) assert(pkg.contributes.snippets.some(s=>s.language===id));
    for (const key of ['languages','grammars','snippets']) {
      for (const row of pkg.contributes[key]) {
        const path = row.path || row.configuration;
        assert(path.startsWith('./languages/'));
        JSON.parse(read(path.slice(2)));
      }
    }
  }
}
console.log('PASS', kind, 'VSIX', pkg.version, revision);
