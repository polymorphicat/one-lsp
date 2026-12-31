// One actual stdio server per repository. Do not execute checkout code or
// give rpc-client ownership of an existing directory (it cleans up its root).
const { test } = require('node:test');
const assert = require('node:assert/strict');
const { execFileSync } = require('node:child_process');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { connect } = require('./rpc-client');
const revisions = require('./build-projects.json');
const base = process.argv[2];
if (!base) throw Error('Pass a directory of pinned build projects');
const spark = 'examples/src/main/java/org/apache/spark/examples/mllib/JavaIsotonicRegressionExample.java';
const sparkCore = 'core/src/main/scala/org/apache/spark/';
const kafka = 'core/src/main/scala/kafka/';
const gtest = 'include/gtest/gtest.h';
const owner = 'org/springframework/samples/petclinic/owner/';
const gson = 'gson/src/main/java/com/google/gson/';

// Rows use one-based upstream line numbers. Match both ends of the UTF-16
// selection. A file link has an empty range. 'refs' also verifies the caller.
const projects = {
  kafka: [
    [kafka+'server/ReplicaManager.scala',55,'TopicPartition','clients/src/main/java/org/apache/kafka/common/TopicPartition.java',25],
    [kafka+'Kafka.scala',73,'KafkaServer',kafka+'server/KafkaServer.scala',112],
    ['tools/src/test/java/org/apache/kafka/tools/other/ReplicationQuotasTestRig.java',21,'KafkaServer',kafka+'server/KafkaServer.scala',112],
    [kafka+'Kafka.scala',71,'fromProps',kafka+'server/KafkaConfig.scala',100],
    ['build.gradle',25,'dependencies.gradle','gradle/dependencies.gradle'],
    ['build.gradle',207,'wrapper.gradle','wrapper.gradle'],
    ['build.gradle',845,':clients','build.gradle',1523,':clients','refs'],
    ['settings.gradle',50,'clients','build.gradle',1523,':clients','refs'],
    ['settings.gradle',70,'server-common','build.gradle',1802,':server-common','refs'],
  ],
  spark: [
    [spark,24,'JavaSparkContext',sparkCore+'api/java/JavaSparkContext.scala',47],
    [spark,35,'SparkConf',sparkCore+'SparkConf.scala',54],
    [spark,35,'setAppName',sparkCore+'SparkConf.scala',119],
    ['pom.xml',1115,'scala.version','pom.xml',175,'scala.version','refs'],
    ['pom.xml',86,'core','core/pom.xml'],
  ],
  scala: [
    ['src/library/scala/App.scala',18,'ListBuffer','src/library/scala/collection/mutable/ListBuffer.scala',40],
    ['build.sbt',608,'library','build.sbt',444,'library','refs'],
    ['build.sbt',619,'compiler','build.sbt',523,'compiler','refs'],
  ],
  okio: [
    ['okio/jvm/jmh/src/jmh/java/com/squareup/okio/benchmarks/IndexOfElementBenchmark.java',51,'Buffer','okio/src/jvmMain/kotlin/okio/Buffer.kt',79,'Buffer','refs'],
    ['settings.gradle.kts',9,':okio','okio/build.gradle.kts'],
    ['okio/build.gradle.kts',137,'jimfs','gradle/libs.versions.toml',27,'test-jimfs','refs'],
  ],
  gson: [
    ['pom.xml',30,'gson','gson/pom.xml'],
    [gson+'JsonParser.java',111,'peek',gson+'stream/JsonReader.java',555,'peek','refs'],
  ],
  'spring-petclinic': [
    ['pom.xml',99,'webjars-bootstrap.version','pom.xml',26,'webjars-bootstrap.version','refs'],
    ['src/main/java/'+owner+'OwnerController.java',67,'findById','src/main/java/'+owner+'OwnerRepository.java',60,'findById','refs'],
  ],
  'spring-petclinic-kotlin': [
    ['build.gradle.kts',39,'useJUnitPlatform','@gradle'],
    ['src/main/kotlin/'+owner+'OwnerController.kt',73,'findByLastName','src/main/kotlin/'+owner+'OwnerRepository.kt',44,'findByLastName','refs'],
  ],
  fmt: [
    ['CMakeLists.txt',128,'join','CMakeLists.txt',21,'join','refs'],
    ['CMakeLists.txt',644,'test','test/CMakeLists.txt'],
    ['test/format-test.cc',1407,'max_value','include/fmt/format.h',1503,'max_value','refs'],
    ['test/format-test.cc',2313,'FMT_STRING','include/fmt/format.h',p=>p.stringLine,'FMT_STRING','refs'],
    ['test/format-test.cc',2027,'FMT_BEGIN_NAMESPACE','include/fmt/core.h',294,'FMT_BEGIN_NAMESPACE','refs'],
  ],
  googletest: [
    ['test/googletest-param-test-test.cc',1030,'TestWithParam',gtest,1723,'TestWithParam','refs'],
    ['samples/sample3_unittest.cc',117,'TEST_F',gtest,p=>p.fixtureLine,'TEST_F','refs'],
    ['samples/sample3_unittest.cc',119,'EXPECT_EQ',gtest,1884,'EXPECT_EQ','refs'],
  ],
};

const contains = (r,p) => r.start.line === p.line && r.start.character <= p.character &&
  r.end.line === p.line && r.end.character > p.character;
// A conditional macro has one active declaration. Exercise each branch
// and require an empty result when the build omits or disables the macro.
const fmtFlags = ['-Iinclude', '-Itest/gtest', '-DFMT_USE_STRING_VIEW=', '-UFMT_HEADER_ONLY'];
const gtestFlags = ['-Iinclude', '-I.', '-std=c++17', '-DGTEST_HAS_EXCEPTIONS=1'];
const profiles = {
  fmt: [
    {name: 'C++17', stringLine: 4667, flags: [...fmtFlags, '-std=c++17', '-DFMT_USE_CONSTEVAL=0']},
    {name: 'C++20', stringLine: 4665, flags: [...fmtFlags, '-std=c++20', '-DFMT_USE_CONSTEVAL=1']},
    {name: 'unknown consteval', stringLine: null, flags: fmtFlags},
  ],
  googletest: [
    {name: 'fixture enabled', fixtureLine: 2224, flags: [...gtestFlags, '-UGTEST_DONT_DEFINE_TEST_F']},
    {name: 'fixture disabled', fixtureLine: null, flags: [...gtestFlags, '-DGTEST_DONT_DEFINE_TEST_F=1']},
  ],
};
const builds = Object.entries(revisions).flatMap(([repo, rev]) =>
  (profiles[path.basename(repo)] ?? [{}]).map(profile => ({repo, rev, profile})));
for (const {repo, rev, profile} of builds) {
  const name = path.basename(repo);
  test([repo,rev.slice(0,8),profile.name].filter(Boolean).join(' '), {timeout:180000}, async t => {
    const checkout = fs.realpathSync(path.join(base,name));
    const git = (...args) => execFileSync('git',['-C',checkout,...args],{encoding:'utf8',timeout:30000}).trim();
    assert.equal(git('rev-parse','HEAD'),rev);
    assert.equal(git('status','--porcelain'),'','Use a clean sample checkout');
    const root = fs.mkdtempSync(path.join(os.tmpdir(),'one-lsp-matrix-'));
    t.after(()=>fs.rmSync(root,{recursive:true,force:true}));
    const module = name==='googletest' ? path.join(checkout,'googletest') : checkout;
    fs.cpSync(module,root,{recursive:true,filter:p=>!['.git','.gradle','.go','target','build','node_modules'].includes(path.basename(p))&&!fs.lstatSync(p).isSymbolicLink()});
    const languages = ['fmt','googletest'].includes(name) ? ['cpp'] : ['java','scala','kotlin'];
    const {send,uri,read,point,stop,pid} = await connect(t,root,{languages,indexMode:'onDemand',fallbackFlags:profile.flags});
    const status = () => send('oneLsp/status',{});
    const position = (file,n,token) => {
      const line = read(file).split('\n')[n-1];
      const character = line?.indexOf(token);
      assert(character>=0,file+':'+n+' missing '+token);
      return {line:n-1,character};
    };
    const first = await status();
    assert.equal(first.loaded,0);
    let reverse = 0;
    for (const [from,n,token,to,m,target=token,refs] of projects[name]) {
      const p = position(from,n,token);
      const before = performance.now();
      const hits = await send('textDocument/definition',point(uri(from),p));
      const ms = Math.round(performance.now()-before);
      const s = await status();
      if (['kafka','spark','scala'].includes(name)) {
        assert(s.loaded<100,'Unexpected transitive expansion on '+token+': '+s.loaded);
      }
      t.diagnostic([from+':'+n,token,ms+'ms',s.loaded+'/'+s.discovered,s.memoryKind,s.memoryBytes].join(' '));
      if (to==='@gradle') {
        assert.equal(hits.length,1);
        const {uri:dest,range} = hits[0];
        assert.match(dest,/^one-lsp:.*\/org\/gradle\/api\/tasks\/testing\/Test\.java$/);
        const text = await send('oneLsp/readClass',{uri:dest});
        const decl = text.split('\n')[range.start.line];
        assert.equal(decl.slice(range.start.character,range.end.character),token);
        assert.match(decl,/void useJUnitPlatform\(\)/);
        if (process.env.ONE_LSP_TEST_GRADLE_SDK==='1') assert.match(text.split('\n')[0],/gradle-testing-jvm-9\.9\.4\.jar/);
        t.diagnostic(text.split('\n')[0]);
        continue;
      }
      const selected = typeof m === 'function' ? m(profile) : m;
      const expected=(selected === null ? [] : [selected].flat()).map(line=>{
        const start=line?position(to,line,target):{line:0,character:0};
        const end={...start,character:start.character+(line?target.length:0)};
        return {uri:uri(to),range:{start,end}};
      });
      assert.deepEqual(hits,expected,from+':'+n+' '+token);
      if (refs) for (const hit of expected) {
        const callers = await send('textDocument/references',{...point(uri(to),hit.range.start),context:{includeDeclaration:false}});
        assert(callers.some(r=>r.uri===uri(from)&&contains(r.range,p)),from+':'+n+' missing caller '+token);
        ++reverse;
      }
    }
    const last = await status();
    assert.equal(last.failed,0);
    const proc = '/proc/'+pid+'/status';
    const peak = fs.existsSync(proc) ? fs.readFileSync(proc,'utf8').match(/VmHWM:\s+(\d+)/)?.[1] : null;
    t.diagnostic(name+' '+projects[name].length+' definitions, '+reverse+' callers, peak KiB '+(peak||'unavailable'));
    await stop();
  });
}
