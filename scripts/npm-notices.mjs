// Run from the staged extension after npm ci. Use only the locked production tree.
import { readFileSync, readdirSync } from 'node:fs';
import { join } from 'node:path';

const read = file => readFileSync(file, 'utf8');
const { packages } = JSON.parse(read('package-lock.json'));
console.log('\nVS Code client libraries');
for (const [path, pkg] of Object.entries(packages)) {
  if (!path || pkg.dev) continue;
  const { name, version, license } = JSON.parse(read(join(path, 'package.json')));
  if (version !== pkg.version) throw Error('Unexpected version for ' + name);
  console.log('\n' + name + ' ' + version + ' (' + license + ')');
  console.log('https://www.npmjs.com/package/' + name + '/v/' + version);
  const files = readdirSync(path, { withFileTypes: true })
    .filter(file => file.isFile() && /^(license|licence|copying|notice|copyright)\b/i.test(file.name));
  if (!files.some(file => /^(licen[sc]e|copying)/i.test(file.name))) throw Error('Missing license for ' + name);
  for (const file of files) {
    const text = read(join(path, file.name));
    if (!text.trim()) throw Error('Empty ' + file.name + ' for ' + name);
    console.log(text);
  }
}
