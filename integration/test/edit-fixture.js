const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const {connect} = require('./rpc-client');

async function fixture(t, files, options) {
  const root = fs.mkdtempSync(path.join(os.tmpdir(),'semantic-'));
  t.after(()=>fs.rmSync(root,{force:true,recursive:true}));
  const write = (name,text) => {
    const f = path.join(root,name);
    fs.mkdirSync(path.dirname(f),{recursive:true});
    fs.writeFileSync(f,text);
  };
  for(const [file,text] of Object.entries(files)) write(file,text);
  let refreshes=0;
  const l = await connect(t,root,{versionedEdits:true,...options,onDiagnosticRefresh:()=>refreshes++});
  const doc = f=>({textDocument:{uri:l.uri(f)}});
  const query = (op,f,line,character,extra={})=>l.send('textDocument/'+op,{...l.point(l.uri(f),{line,character}),...extra});
  const diag = (f,previousResultId)=>l.send('textDocument/diagnostic',{...doc(f),previousResultId});
  const open = (f,version=1)=>l.notify('textDocument/didOpen',{textDocument:{uri:l.uri(f),version,text:l.read(f)}});
  const change = (f,version,text)=>l.notify('textDocument/didChange',{textDocument:{uri:l.uri(f),version},contentChanges:[{text}]});
  const close = f=>l.notify('textDocument/didClose',doc(f));
  return {...l,write,doc,query,diag,open,change,close,refreshes:()=>refreshes};
}
function apply(text,edits) {
  const offset = pos=>text.split('\n').slice(0,pos.line).reduce((n,line)=>n+line.length+1,0)+pos.character;
  for(const {range,newText} of [...edits].sort((a,b)=>offset(b.range.start)-offset(a.range.start))) {
    text=text.slice(0,offset(range.start))+newText+text.slice(offset(range.end));
  }
  return text;
}

module.exports = {fixture, apply};
