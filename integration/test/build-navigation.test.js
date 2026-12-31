const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const {connect} = require('./rpc-client');

const sources = {
  'src/Api.scala': 'package lib\nclass Api { def greet(): String = "ok" }\nobject Api { def make(): Api = new Api() }',
  'src/Use.java': 'package app;\nimport lib.Api;\nclass Use { String run(Api a) { return a.greet(); } }',
  'src/Use.kt': 'package app\nimport lib.Api\nfun call(a: Api) = a.greet()',
  'src/Other.scala': 'package app\nimport lib.{Api => Client}\nobject Other { def call = Client.make().greet() }',
  'src/Unused.scala': 'package wrong\nclass Api { def greet() = 0 }',
  'build.sbt': 'lazy val core = project\nlazy val main = project.dependsOn(core)',
  'pom.xml': '<project>\n<properties><lib.version>1</lib.version></properties>\n<name>🦊 ${lib.version}</name>\n<modules><module>child</module></modules>\n<!-- ${lib.version} -->\n</project>',
  'child/pom.xml': '<project/>',
  'settings.gradle': "include 'child'",
  'build.gradle': "apply from: 'deps.gradle'\ndependencies { api project(':child') }\ntasks.register('hello')\ntasks.named('hello')\n// project(':child')\napply from: \"$name.gradle\"",
  'child/build.gradle.kts': 'import lib.Api\nplugins {}',
  'deps.gradle': '// script',
  'CMakeLists.txt': 'add_subdirectory(native)\ninclude(util.cmake)\nmy_command(app)',
  'native/CMakeLists.txt': 'project(app)',
  'util.cmake': 'function(my_command target)\nendfunction()',
  'native/types.hpp': '#define INC(x) ((x)+1)\nnamespace calc {template<class T> T add(T a,T b){return a+b;}}',
  'native/use.cc': '#include "types.hpp"\nint n = calc::add<int>(1, INC(2));',
};
const dir = t => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(),'nav-mixed-'));
  t.after(()=>fs.rmSync(root,{recursive:true,force:true}));
  return root;
};
for (const snapshot of [false,true]) for (const indexMode of ['preload','onDemand']) {
  test((snapshot?'snapshot':'workspace')+' '+indexMode+' JVM interop, build files and templates', async t=>{
    const cacheDir = dir(t);
    for (const warm of snapshot ? [false] : [false,true]) {
      const root = dir(t);
      for (const [name,src] of Object.entries(sources)) {
        const file = path.join(root,name);
        fs.mkdirSync(path.dirname(file),{recursive:true});
        fs.writeFileSync(file,src);
      }
      const {send,notify,point,uri,stop} = await connect(t,root,{languages:['scala','kotlin','java','cpp'],indexMode,snapshot,cacheDir,onProgress:()=>{}});
      const at = (name,line,token) => {
        const character = sources[name].split('\n')[line].indexOf(token);
        assert(character>=0,token);
        return point(uri(name),{line,character});
      };
      const jump = async (name,line,token,to,target,decl=token)=>{
        const query = at(name,line,token);
        const hits = await send('textDocument/definition',query);
        if (!to) return assert.deepEqual(hits,[],name+' unexpected '+token);
        const start = target==null ? {line:0,character:0} : at(to,target,decl).position;
        const end = {...start,character:start.character+(target==null?0:decl.length)};
        assert.deepEqual(hits,[{uri:uri(to),range:{start,end}}],name+' '+token);
      };
      await jump('src/Use.java',1,'Api','src/Api.scala',1);
      if (indexMode==='onDemand') {
        assert.equal((await send('oneLsp/status',{})).loaded,2);
        await jump('src/Api.scala',1,'class');
        await jump('src/Api.scala',1,'greet','src/Api.scala',1);
        assert.equal((await send('oneLsp/status',{})).loaded,2);
      }
      await jump('build.gradle',0,'deps.gradle','deps.gradle');
      await jump('build.gradle',1,':child','child/build.gradle.kts');
      await jump('settings.gradle',0,'child','child/build.gradle.kts');
      await jump('child/build.gradle.kts',0,'Api','src/Api.scala',1);
      await jump('build.gradle',3,'hello','build.gradle',2);
      await jump('build.gradle',4,':child');
      await jump('build.gradle',5,'name');
      await jump('pom.xml',2,'lib.version','pom.xml',1);
      await jump('pom.xml',3,'child','child/pom.xml');
      await jump('pom.xml',4,'lib.version');
      await jump('build.sbt',1,'core','build.sbt',0);
      await jump('CMakeLists.txt',0,'native','native/CMakeLists.txt');
      await jump('CMakeLists.txt',2,'my_command','util.cmake',0);
      await jump('native/use.cc',1,'add','native/types.hpp',1);
      await jump('native/use.cc',1,'INC','native/types.hpp',0);
      for (const src of ['Use.java','Use.kt','Other.scala']) await jump('src/'+src,2,'greet','src/Api.scala',1);
      await jump('src/Other.scala',2,'make','src/Api.scala',2);
      const refs = await send('textDocument/references',{...at('src/Api.scala',1,'greet'),context:{includeDeclaration:false}});
      assert.deepEqual(refs.map(r=>r.uri).sort(),['Other.scala','Use.java','Use.kt'].map(n=>uri('src/'+n)).sort());
      if (!snapshot) {
        const s = await send('oneLsp/status',{});
        for (const id of ['scala','jvmBuild','cmake']) assert(s.indexMemory[id].estimatedBytes>0,id);
        assert.equal(s.cache.files.hits,warm?s.loaded:0);
        const doc = {uri:uri('src/Api.scala')};
        await notify('textDocument/didOpen',{textDocument:{...doc,version:1,text:'\n'+sources['src/Api.scala']}});
        const q = at('src/Use.java',2,'greet');
        assert.equal((await send('textDocument/definition',q))[0]?.range.start.line,2);
        await notify('textDocument/didClose',{textDocument:doc});
        assert.equal((await send('textDocument/definition',q))[0]?.range.start.line,1);
        fs.unlinkSync(path.join(root,'deps.gradle'));
        await notify('workspace/didChangeWatchedFiles',{changes:[{uri:uri('deps.gradle'),type:3}]});
        await jump('build.gradle',0,'deps.gradle');
      }
      await stop();
    }
  });
}
