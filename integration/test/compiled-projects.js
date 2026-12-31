// Explicit local compiler checks, independent of the downloaded repositories.
// Compile a known-good project, then query the same tree through LSP.
const {test} = require('node:test');
const assert = require('node:assert/strict');
const {execFileSync} = require('node:child_process');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const {connect} = require('./rpc-client');

async function compileAndCheck(t, languages, sources, commands, artifact, cases) {
  const root = fs.mkdtempSync(path.join(os.tmpdir(),'one-lsp-compiled-'));
  t.after(()=>fs.rmSync(root,{recursive:true,force:true}));
  for (const [name,text] of Object.entries(sources)) {
    const file = path.join(root,name);
    fs.mkdirSync(path.dirname(file),{recursive:true});
    fs.writeFileSync(file,text);
  }
  for (const [command,...args] of commands) {
    execFileSync(command,args,{cwd:root,timeout:180000,stdio:['ignore','inherit','inherit']});
  }
  assert(fs.statSync(path.join(root,artifact)).size>0,artifact);
  const {send,point,uri,stop} = await connect(t,root,{languages,indexMode:'onDemand'});
  function pos(file,needle,token) {
    const index = sources[file].indexOf(needle);
    assert(index>=0 && needle.includes(token),needle);
    const lines = sources[file].slice(0,index+needle.indexOf(token)).split('\n');
    return {line:lines.length-1,character:lines.at(-1).length};
  }
  for (const [file,text,token,target,declaration] of cases) {
    const cursor = pos(file,text,token);
    const start = pos(target,declaration,token);
    const end = {...start,character:start.character+token.length};
    const hits = await send('textDocument/definition',point(uri(file),cursor));
    assert.deepEqual(hits,[{uri:uri(target),range:{start,end}}],text);
    const refs = await send('textDocument/references',{...point(uri(target),start),context:{includeDeclaration:false}});
    assert(refs.some(ref=>ref.uri===uri(file)&&ref.range.start.line===cursor.line&&ref.range.start.character===cursor.character),text);
  }
  await stop();
}

test('sbt two-module build, Scala to Java and Java to Scala',{timeout:200000},async t=>{
  const core = 'core/src/main/scala/demo/Greeter.scala';
  const java = 'core/src/main/java/demo/Words.java';
  const app = 'app/src/main/java/app/Main.java';
  const build = 'build.sbt';
  await compileAndCheck(t,['scala','java'],{
    'project/build.properties':'sbt.version=1.10.7\n',
    [build]:'ThisBuild / scalaVersion := "2.13.16"\nlazy val core = project\nlazy val app = project.dependsOn(core)\n',
    [core]:'package demo\nclass Greeter { def greet(): String = Words.text() }\n',
    [java]:'package demo; public class Words { public static String text() { return "ok"; } }',
    [app]:'package app; import demo.Greeter; public class Main { public String run() { return new Greeter().greet(); } }',
  },[['sbt','app/compile']],'app/target/scala-2.13/classes/app/Main.class',[
    [build,'dependsOn(core)','core',build,'val core'],
    [core,'Words.text','text',java,'String text'],
    [app,'new Greeter','Greeter',core,'class Greeter'],
    [app,'.greet()','greet',core,'def greet'],
  ]);
});

test('CMake C++ template and macro after compile',{timeout:60000},async t=>{
  const build = 'CMakeLists.txt', helper = 'helpers.cmake', src = 'main.cpp', lib = 'include/api.hpp';
  await compileAndCheck(t,['cpp'],{
    [build]:'cmake_minimum_required(VERSION 3.16)\nproject(demo LANGUAGES CXX)\ninclude(helpers.cmake)\nmake_app(demo)\n',
    [helper]:'function(make_app target)\n add_executable(${target} main.cpp)\n target_include_directories(${target} PRIVATE include)\nendfunction()\n',
    [src]:'#include <api.hpp>\nint main() {return calc::twice<int>(INC(1));}\n',
    [lib]:'#pragma once\n#define INC(x) ((x)+1)\nnamespace calc {template<typename T> T twice(T v) {return v+v;}}\n',
  },[['cmake','-S','.','-B','build'],['cmake','--build','build','--parallel','2']],process.platform==='win32'?'build/demo.exe':'build/demo',[
    [build,'make_app(demo)','make_app',helper,'function(make_app'],
    [src,'calc::twice','twice',lib,'T twice'],
    [src,'INC(1)','INC',lib,'define INC'],
  ]);
});
