// Optional local checkouts. No package installation, builds or code execution
// in the sampled projects. See docs/navigation.md for the revisions.
const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const {connect} = require('./rpc-client');
const base = process.argv[2] || process.env.ONE_LSP_TEST_PROJECTS;
if (!base) throw new Error('Pass a directory containing the sample checkouts');
const cases = [
  ['javascript','preact','src/render.js',31,'createVNode','src/create-element.js',81],
  ['python','flask','src/flask/app.py',723,'get_debug_flag','src/flask/helpers.py',28],
  ['c','cJSON','test.c',53,'cJSON_Print','cJSON.h',162],
  ['cpp','fmt','test/format-test.cc',2027,'FMT_BEGIN_NAMESPACE','include/fmt/core.h',294],
  ['rust','ripgrep','crates/core/main.rs',62,'eprintln_locked','crates/core/messages.rs',40],
  ['rust','ripgrep','crates/core/main.rs',131,'err_message','crates/core/messages.rs',89],
  ['rust','ripgrep','crates/ignore/benches/workloads.rs',177,'walk_bench','crates/ignore/benches/workloads.rs',160],
  ['rust','ripgrep','crates/globset/src/pathutil.rs',131,'normalize','crates/globset/src/pathutil.rs',120],
  ['rust','ripgrep','crates/core/main.rs',295,'Haystack','crates/core/haystack.rs',98],
  ['rust','ripgrep','crates/core/main.rs',44,'parse','crates/core/flags/parse.rs',49],
  ['csharp','Dapper','Dapper/DbString.cs',89,'SanitizeParameterValue','Dapper/SqlMapper.cs',2440],
  ['php','monolog','src/Monolog/Logger.php',215,'HandlerInterface','src/Monolog/Handler/HandlerInterface.php',21],
  ['shellscript','bats-core','lib/bats-core/tracing.bash',75,'bats_format_file_line_reference','lib/bats-core/common.bash',242],
  ['shellscript','bats-core','lib/bats-core/warnings.bash',31,'bats_version_lt','lib/bats-core/common.bash',34],
  ['shellscript','bats-core','lib/bats-core/test_functions.bash',150,'bats_load_safe','lib/bats-core/test_functions.bash',91],
];
for (const [lang,dir,from,line,token,to,target] of cases) {
  test(dir+' '+token,{timeout:45000},async t=>{
    const checkout = path.resolve(base,dir);
    const root = fs.mkdtempSync(path.join(os.tmpdir(),'one-lsp-project-'));
    t.after(()=>fs.rmSync(root,{force:true,recursive:true}));
    fs.cpSync(checkout,root,{recursive:true,filter:p=>path.basename(p)!=='.git'&&!fs.lstatSync(p).isSymbolicLink()});
    const {send,uri,read,point,stop} = await connect(t,root,{languages:[lang],indexMode:'onDemand'});
    const location = (name,n)=>{
      const character = read(name).split('\n')[n-1]?.indexOf(token);
      assert(character>=0,dir+' revision mismatch '+name+' line '+n);
      return {line:n-1,character};
    };
    const query = point(uri(from),location(from,line));
    const defs = await send('textDocument/definition',query);
    const s = await send('oneLsp/status',{});
    t.diagnostic([dir,s.loaded+'/'+s.discovered,'RSS',s.memoryBytes,'index',s.indexMemory[lang].estimatedBytes].join(' '));
    const start = location(to,target);
    const end = {...start,character:start.character+token.length};
    assert.deepEqual(defs,[{uri:uri(to),range:{start,end}}]);
    const refs = await send('textDocument/references',{...point(uri(to),start),context:{includeDeclaration:false}});
    assert(refs.some(r=>r.uri===uri(from)&&r.range.start.line===line-1&&r.range.start.character===query.position.character), 'missing caller');
    await stop();
  });
}
