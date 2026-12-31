// The marker always names the exact token on both sides. String.length in
// JavaScript measures UTF-16 code units, including the surrogate pair below.
const cases = [
  ['javascript', 'view.jsx', 'import {label as text} from "./lib.js"\nconst el = <p>😀{|text()}</p>',
    'lib.js', 'export function |label() { return "one" }', 'label'],
  ['javascript', 'entry.cjs', 'const {sum: plus} = require("./math.cjs")\n|plus(1, 2)',
    'math.cjs', 'function |sum(a,b){return a+b}\nmodule.exports = {sum}', 'sum'],
  ['python', 'pkg/main.py', 'from .helpers import greet as hi\nprint("😀", |hi())',
    'pkg/helpers.py', 'def |greet():\n    return "one"\n', 'greet'],
  ['python', 'run.py', 'import client.api as api\napi.|serve()',
    'src/client/api.py', 'def |serve(): pass\n', 'serve'],
  ['c', 'main.c', '#include "hello.h"\nint main(void){ return |hello(); }',
    'hello.h', '#pragma once\nint |hello(void);', 'hello'],
  ['cpp', 'main.cpp', '#include <demo/math.hpp>\nint main(){ return calc::|add(1,2); }',
    'include/demo/math.hpp', 'namespace calc { inline int |add(int a,int b){return a+b;} }', 'add'],
  ['rust', 'src/main.rs', 'mod tools;\nuse crate::tools::ping as run;\nfn main(){ |run(); }',
    'src/tools.rs', 'pub fn |ping() {}', 'ping'],
  ['csharp', 'Entry.cs', 'using Demo.Core;\nnamespace Other; class Entry { int Run() => Tools.|Add(1); }',
    'Math/Tools.cs', 'namespace Demo.Core { public class Tools { public static int |Add(int x) => x+1; } }', 'Add'],
  ['php', 'app.php', '<?php use function Demo\\greet as hi;\necho |hi();',
    'lib/api.php', '<?php namespace Demo;\nfunction |greet() { return "hello"; }', 'greet'],
  ['shellscript', 'run.sh', '#!/bin/bash\nsource ./lib.sh\n|hello world',
    'lib.sh', '|hello() { echo "$1"; }\n', 'hello'],
];
const languages = [...new Set(cases.map(c => c[0]))];
const position = src => {
  const before = src.slice(0, src.indexOf('|')).split('\n');
  return { line: before.length - 1, character: before.at(-1).length };
};
const unmark = src => src.replace('|', '');

module.exports = {cases, languages, position, unmark};
