// Add declarative One Code assets to a client without installing additional VSIXs.
import assert from 'node:assert/strict';
import {createHash} from 'node:crypto';
import {appendFileSync, copyFileSync, existsSync, mkdirSync, readFileSync, readdirSync, writeFileSync} from 'node:fs';
import {dirname, join, resolve} from 'node:path';

const [stage, source] = process.argv.slice(2).map(dir => resolve(dir));
const read = path => readFileSync(path, 'utf8');
const json = path => JSON.parse(read(path));
const save = (file, data) => writeFileSync(join(stage, file), JSON.stringify(data, null, 2) + '\n');
const manifest = json(join(stage, 'package.json'));
const ids = readdirSync(join(source, 'extensions'), {withFileTypes:true})
  .filter(entry => entry.isDirectory()).map(entry => entry.name).sort();
assert.equal(ids.length, 13);
const {contributes} = manifest;
const props = contributes.configuration.properties;
delete props['one-lsp.navigationLanguages'];
delete props['one-lsp.typescriptNavigation'];
props['one-lsp.bundledLanguages'] = {
  type:'array', scope:'machine', items:{type:'string',enum:ids},
  uniqueItems:true, default:ids, description:'%config.bundledLanguages%'
};
manifest.categories.push('Snippets');
for (const file of readdirSync(stage).filter(name => /^package\.nls(\..+)?\.json$/.test(name))) {
  const catalog = json(join(stage,file));
  catalog['activation.enable'] = catalog['activation.bundled'];
  save(file,catalog);
}
for (const id of ids) {
  assert.match(id, /^[a-z]+$/);
  const dir = join(source, 'extensions', id);
  const pkg = json(join(dir, 'package.json'));
  assert.equal(pkg.name, 'one-code-' + id);
  assert.equal(pkg.license, 'MIT');
  assert(!pkg.main && !pkg.browser);
  assert.deepEqual(pkg.extensionDependencies, ['rivetcat.one-lsp']);
  const assets = id === 'kotlin' ? join(source, 'vscode') : dir;
  const sub = 'languages/' + id;
  const dest = join(stage, sub);
  mkdirSync(dest, {recursive:true});
  const license = existsSync(join(dir, 'LICENSE')) ? join(dir, 'LICENSE') : join(source, 'extensions/language-pack.LICENSE');
  copyFileSync(license, join(dest, 'LICENSE.txt'));
  for (const [key,entries] of Object.entries(pkg.contributes)) {
    assert(['languages','grammars','snippets'].includes(key));
    for (const entry of entries) {
      const prop = key === 'languages' ? 'configuration' : 'path';
      assert.match(entry[prop], /^\.\/(syntaxes\/)?[\w.-]+\.json$/);
      const file = entry[prop].slice(2);
      mkdirSync(dirname(join(dest,file)), {recursive:true});
      copyFileSync(join(assets,file), join(dest,file));
      entry[prop] = './' + sub + '/' + file;
      (contributes[key] ??= []).push(entry);
    }
  }
  if (id === 'kotlin') {
    const pin = json(join(dir,'kotlin-source.json'));
    for (const [asset,digest] of Object.entries(pin.sha256)) {
      assert.equal(createHash('sha256').update(readFileSync(join(dest,asset))).digest('hex'), digest);
    }
    copyFileSync(join(dir,'kotlin-source.json'), join(dest,'kotlin-source.json'));
  }
}
save('package.json', manifest);
appendFileSync(join(stage, 'THIRD_PARTY_NOTICES.txt'),
  '\nOne Code language assets\nhttps://github.com/polymorphicat/one-code\n' + read(join(source, 'extensions/language-pack.LICENSE')));
