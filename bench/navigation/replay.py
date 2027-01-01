#!/usr/bin/env python3
"""Run handwritten navigation contracts directly over stdio. Never run a project's code."""
import argparse
from contextlib import closing
from hashlib import sha256
import json
import os
from pathlib import Path
import signal
import sys
import tempfile
from unittest.mock import patch

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parent))
sys.path.insert(0, str(HERE.parent / "accuracy"))
from probes import Probe, point, save
from bench import Client
from large import changed, opened
from navigation.cases import CASES, Query
from navigation.scoring import compare, summary

class NavigationClient(Probe):
    # The general benchmark Probe injects server-specific options. Use only
    # the explicit options for this fixture instead.
    ask = Client.ask


COMMANDS = ("definition", "declaration", "typeDefinition", "implementation", "references")


def token(site):
    return dict(zip(("path", "line", "character"), site))


def prepare(root, fixture):
    (root/".git").mkdir()
    for name, source in fixture.files.items():
        path = root / name
        path.parent.mkdir(exist_ok=True,parents=True)
        path.write_text(source, encoding="utf-8")


def execute(client, fixture, providers, *, timeout=60):
    result = []
    def one(q, stage="source"):
        target = point(client.root,token(fixture.tokens[q.at]))
        reply = (client.request(q.method,target,timeout) if q.method in providers
                 else {"locations":[], "unsupported":True})
        result.append({"method":q.method, "at":q.at, "label":q.label, "stage":stage,
                       "site":fixture.tokens[q.at], "reply":reply, **compare(fixture.expected(q),reply)})
    # Only source documents containing a request are opened. Definitions are
    # allowed to come from unopened files, as they do in an ordinary project.
    for q in fixture.queries:
        source, _, _ = fixture.tokens[q.at]
        site = point(client.root,token(fixture.tokens[q.at]))
        uri=site["textDocument"]["uri"]
        if uri not in client.documents:
            language = "kotlin" if source.endswith(".kt") else fixture.languages[0]
            opened(client,site,language,fixture.files[source])
            client.documents.add(uri)
        one(q)
    # Change an already bound method to an unrelated member in the same
    # project. "Eraser" exists but the static receiver is a Painter.
    if "unused" in fixture.tokens:
        source,line,col = fixture.tokens["call"]
        text = fixture.files[source]
        lines = text.splitlines(keepends=True)
        prefix = lines[line].encode("utf-16-le")[:col*2].decode("utf-16-le")
        rest = lines[line][len(prefix):]
        assert rest.startswith(("draw(", "Draw("))
        lines[line] = prefix + ("Erase" if rest[0]=="D" else "erase") + rest[4:]
        at = point(client.root,token(fixture.tokens["call"]))
        changed(client,at,2,"".join(lines))
        one(Query("definition","call",(),"member only on an unrelated type"),"absent")
        changed(client,at,3,text)
        one(Query("definition","call",("prototype",),"restored interface member"),"restored")
    return result


def initialize(client, fixture, options):
    capabilities = {m:{"linkSupport":True} for m in COMMANDS if m!="references"}
    capabilities["references"] = {}
    init = client.ask("initialize",{
        "processId":os.getpid(),"rootUri":client.root.as_uri(),"workspaceFolders":[client.folder],
        "initializationOptions":options,
        "capabilities":{"general":{"positionEncodings":["utf-16"]},
                        "textDocument":capabilities, "workspace":{"workspaceFolders":True}},
    },120)
    if not init or client.last_error:
        raise RuntimeError(("initialize",client.last_error))
    client.send(method="initialized",params={})
    caps = init["capabilities"]
    if caps.get("positionEncoding","utf-16")!="utf-16":
        raise ValueError("expected UTF-16 positions")
    client.info = init.get("serverInfo",{})
    client.lang = fixture.languages[0]
    client.documents = set()
    return [m for m in COMMANDS if caps.get(m+"Provider") not in (False,None)]


def run_case(key, command, options, output, ready=None):
    fixture = CASES[key]
    with tempfile.TemporaryDirectory() as temp:
        root = Path(temp).resolve() / "project"
        root.mkdir()
        prepare(root,fixture)
        isolated = {"HOME":temp,"XDG_CACHE_HOME":temp+"/cache","XDG_DATA_HOME":temp+"/data",
                    "XDG_CONFIG_HOME":temp+"/config","ONE_LSP_INDEX_CACHE":temp+"/index",
                    "GOPROXY":"off","CARGO_NET_OFFLINE":"true","GOTELEMETRY":"off"}
        with patch.dict(os.environ, isolated), (Path(temp)/"stderr").open("wb") as log:
            with closing(NavigationClient(command,root,log,monitor=False)) as client:
                client.native_key = None
                advertised = initialize(client,fixture,options)
                if ready is not None:
                    ready(client,fixture)
                rows = execute(client,fixture,advertised)
                version = client.info.get("version")
        for name, source in fixture.files.items():
            if (root/name).read_text(encoding="utf-8") != source:
                raise ValueError(f"modified fixture: {name}")
    data = {"key":key,"version":version,"advertised":advertised,
            "caseSha256":sha256((HERE/"cases.py").read_bytes()).hexdigest(),
            "executableSha256":sha256(Path(command[0]).read_bytes()).hexdigest(),
            "summary":summary(rows), "rows":rows}
    save(output/(key+".json"),data)
    print(key, data["summary"],flush=True)
    return data


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--one-lsp",type=Path,required=True)
    parser.add_argument("--out",type=Path,required=True)
    parser.add_argument("--cases",nargs="+",choices=CASES,default=list(CASES))
    parser.add_argument("--mode",choices=("onDemand","preload"),default="onDemand")
    parser.add_argument("--require-all",action="store_true",help="also fail on unadvertised commands")
    args = parser.parse_args()
    failed = False
    for key in args.cases:
        options={"languages":list(CASES[key].languages),"indexMode":args.mode,"disableIndexCache":True}
        data=run_case(key,[str(args.one_lsp.resolve()),"--stdio"],options,args.out)
        for row in data["rows"]:
            if row["status"]!="exact" and (args.require_all or row["status"]!="unsupported"):
                failed = True
    return int(failed)


if __name__=="__main__":
    signal.signal(signal.SIGTERM,signal.default_int_handler)
    raise SystemExit(main())
