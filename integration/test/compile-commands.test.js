const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const {fixture} = require('./edit-fixture');

const config = 'compile_commands.json';
const caller = 'src/use.c';
const source = '#include <api.h>\nint use(void) { return score("name"); }\n';
const header = '#ifdef INTEGER\nint score(int value);\n#else\nint score(const char *value);\n#endif\n';
const point = source.split('\n')[1].indexOf('score');
const flags = (folder, flag, file = caller) => JSON.stringify([{
  directory: '.', file, arguments: ['cc', '-I', folder, flag, '-c', file],
}]);
const headers = {'include/api.h': 'int score(char);\n', 'first/api.h': header, 'new dir/api.h': header};

for (const indexMode of ['onDemand', 'preload']) {
  for (const snapshot of [false, true]) {
    test('Compilation database follows unsaved configuration and header changes in ' + indexMode +
      (snapshot ? ' snapshot' : ' session'), async t => {
      const client = await fixture(t, {...headers, [caller]: source, [config]: flags('first', '-DINTEGER')},
        {indexMode, snapshot, languages: ['c'], fallbackFlags: ['-UINTEGER', '-Iinclude']});
      const check = async (file, line, errors = 0) => {
        const hits = await client.query('definition', caller, 1, point);
        assert.deepEqual(hits.map(hit => [hit.uri, hit.range.start.line, hit.range.start.character]),
          file ? [[client.uri(file), line, 4]] : []);
        if (!snapshot) {
          const problems = (await client.diag(caller)).items.filter(x => x.code === 'native.argument');
          assert.equal(problems.length, errors);
        }
      };
      await client.open(caller);
      await check('first/api.h', 1, 1);
      await client.open(config);
      await client.change(config, 2, flags('new dir', '-DINTEGER'));
      await check('new dir/api.h', 1, 1);
      await client.open('new dir/api.h');
      await client.change('new dir/api.h', 2, '\n' + header);
      await client.change(config, 3, flags('new dir', '-UINTEGER'));
      await check('new dir/api.h', 4);
      await client.change(config, 4, '[');
      await check(null);
      await client.change(config, 5, JSON.stringify([{file: caller, directory: '.', command: 'cc -I"new dir" -UINTEGER -c ' + caller}]));
      await check('new dir/api.h', 4);
      await client.change(config, 6, flags('new dir', '-UINTEGER').replace('"-c"', '"@extra", "-c"'));
      await check(null);
      await client.close(config);
      await check('first/api.h', 1, 1);
      await client.close('new dir/api.h');
      await client.stop();
    });
  }

  test('CMake build database and file watchers respect priority in ' + indexMode, async t => {
    const build = 'build/' + config;
    const commands = JSON.stringify([
      {directory: '..', file: caller, command: 'cc -I first -DINTEGER -c ' + caller},
      {directory: '..', file: 'src/b.cpp', command: 'c++ -I"new dir" -DINTEGER -c src/b.cpp'},
    ]);
    const client = await fixture(t, {
      ...headers, [caller]: source, [build]: commands, 'src/b.cpp': source,
      'build/generated.c': 'int score(int n){return n;}',
    }, {indexMode, languages: ['c', 'cpp']});
    const watched = (name, type) => client.notify('workspace/didChangeWatchedFiles', {changes: [{uri: client.uri(name), type}]});
    const check = async (file, target, line) => {
      const hits = await client.query('definition', file, 1, point);
      assert.deepEqual(hits.map(x => [x.uri, x.range.start.line]), target ? [[client.uri(target), line]] : []);
    };
    await client.open(caller);
    await client.open('src/b.cpp');
    await check(caller, 'first/api.h', 1);
    await check('src/b.cpp', 'new dir/api.h', 1);
    client.write(config, flags('new dir', '-UINTEGER'));
    await watched(config, 1);
    await check(caller, 'new dir/api.h', 3);
    client.write(config, '');
    await watched(config, 2);
    await check(caller, null);
    fs.unlinkSync(path.join(client.root, config));
    await watched(config, 3);
    await check(caller, 'first/api.h', 1);
    client.write(build, commands.replaceAll('-DINTEGER', '-UINTEGER'));
    await watched(build, 2);
    await check('src/b.cpp', 'new dir/api.h', 3);
    await check(caller, 'first/api.h', 3);
    await client.stop();
  });
}

for (const indexMode of ['onDemand', 'preload']) {
  for (const snapshot of [false, true]) {
    test('C++ standard changes invalidate a shared header in ' + indexMode +
      (snapshot ? ' snapshot' : ' session'), async t => {
      const file = 'app.cpp';
      const use = '#include "api.hpp"\nint f() { return score(1); }\n';
      const body = '#if __cplusplus >= 201703L\nint score(int);\n#else\nint score(double);\n#endif\n';
      const standard = (...args) => JSON.stringify([{
        directory: '.', file, arguments: ['c++', ...args, '-c', file],
      }]);
      const client = await fixture(t, {[file]: use, 'api.hpp': body, [config]: standard('-std=c++17')},
        {indexMode, snapshot, languages: ['cpp']});
      const check = async line => {
        const hits = await client.query('definition', file, 1, use.split('\n')[1].indexOf('score'));
        assert.deepEqual(hits.map(hit => [hit.uri, hit.range.start.line, hit.range.start.character]),
          line == null ? [] : [[client.uri('api.hpp'), line, 4]]);
      };
      await client.open(file);
      await check(1);
      await client.open(config);
      await client.change(config, 2, standard('-std=gnu++14'));
      await check(3);
      await client.change(config, 3, standard('-std=c++2b'));
      await check(null);
      await client.change(config, 4, standard('-D__cplusplus=201703L', '-std=c++14'));
      await check(1);
      await client.change(config, 5, standard('-std=c++20', '-U__cplusplus'));
      await check(3);
      await client.close(config);
      await check(1);
      await client.stop();
    });
  }
}
