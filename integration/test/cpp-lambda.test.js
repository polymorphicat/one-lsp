const {test} = require('node:test');
const assert = require('node:assert/strict');
const {fixture} = require('./edit-fixture');

for (const indexMode of ['onDemand', 'preload']) {
  test('C++ checks a capturing lambda against its wrapper in ' + indexMode, async t => {
    const caller = 'void scan(Node* p) { int sum=0; auto cb=[&sum](Node* n, int i){sum+=i;}; visit(p, cb); }';
    const api = 'namespace image { void visit(Node* p, Handler<void(Node*, int)> cb); }';
    const body = 'namespace image { void visit(Node* p, Handler<void(Node*, int)> cb) { cb(p, 0); } }';
    const wrapper = [
      '#include <functional>',
      'namespace image {',
      'template<class T> class Handler;',
      'template<class R, class... A> class Handler<R(A...)> {',
      ' public:',
      '  template<class F> Handler(const F& f) : invoke(f) {}',
      '  R operator()(A... args) const { return invoke(args...); }',
      ' private:',
      '  std::function<R(A...)> invoke;',
      '};',
      '}',
      '',
    ].join('\n');
    const client = await fixture(t, {
      'use.cc': '#include "visit.hpp"\nnamespace image {\n' + caller + '\n}\n',
      'shape.hpp': 'namespace image { struct Node {}; }\n',
      'callback.hpp': wrapper,
      'visit.hpp': '#include "shape.hpp"\n#include "callback.hpp"\n' + api + '\n',
      'visit.cc': '#include "visit.hpp"\n' + body + '\n',
      'unrelated.hpp': wrapper.replace('public:', 'private:'),
    }, {indexMode, languages: ['cpp']});
    const decl = [client.uri('visit.hpp'), 2, api.indexOf('visit')];
    const impl = [client.uri('visit.cc'), 1, body.indexOf('visit')];
    const verify = async exact => {
      for (const [method, expected] of [
        ['definition', exact ? impl : decl],
        ['declaration', decl],
        ['implementation', exact ? impl : null],
      ]) {
        const hits = await client.query(method, 'use.cc', 2, caller.indexOf('visit'));
        assert.deepEqual((hits || []).map(h => [h.uri, h.range.start.line, h.range.start.character]),
          expected ? [expected] : [], method);
      }
    };
    await client.open('use.cc');
    await verify(true);
    await client.open('callback.hpp');
    await client.change('callback.hpp', 2, wrapper.replace('public:', 'private:'));
    await verify(false);
    await client.change('callback.hpp', 3, wrapper.replace(' Handler(', ' explicit Handler('));
    await verify(false);
    await client.close('callback.hpp');
    await verify(true);
    await client.open('visit.cc');
    await client.change('visit.cc', 2, '');
    await verify(false);
    await client.close('visit.cc');
    await verify(true);
    await client.stop();
  });
}
