"""Offline navigation checks. No checkout or language server is needed."""
import json
from pathlib import Path
import sys
from types import SimpleNamespace
import unittest
from unittest.mock import AsyncMock, Mock, patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from navigation.native_probe import NativeServer, PROJECTS, SITES, documents, exercise, providers, run, score, summary
from performance.transport import Reply


ROOT = Path("/fixture tree")
TARGET = ["lib/A B.pm", 2, 4]
CASE = {"site": ["call.pm", 5, 9], "definition": [TARGET]}
URI = (ROOT / TARGET[0]).as_uri()


def span(start, end):
    return {"start": {"line": 2, "character": start}, "end": {"line": 2, "character": end}}


LOCATION = {"uri": URI, "range": span(4, 5)}
LINK = {"targetUri": URI, "targetRange": span(0, 9), "targetSelectionRange": span(4, 5)}


def checked(result=None, *, error=None, ms=1):
    return score(ROOT, CASE, "definition", Reply(0, ms / 1000, result, error))


class Scoring(unittest.TestCase):
    def test_location_start_and_link_selection(self):
        for response in (LOCATION, [LOCATION], [LINK], [{**LINK, "targetUri": URI.replace("///", "//localhost/")}]):
            self.assertEqual(checked(response)["status"], "exact")
        for response in (None, []):
            self.assertEqual(checked(response)["status"], "missing")
        wrong_col = {**LOCATION, "range": span(0, 5)}
        for response in (wrong_col, [wrong_col, LOCATION], {**LOCATION, "uri": ROOT.as_uri() + "/../other.pm"}):
            self.assertEqual(checked(response)["status"], "wrong")

    def test_invalid_and_external_cannot_match(self):
        for bad in (None, {}, {"uri": URI}, {**LINK, "targetRange": span(0, 4)},
                    {**LOCATION, "range": span(4, 2)}, {**LOCATION, "range": span(4, True)}):
            self.assertEqual(checked([LOCATION, bad])["status"], "invalid")
        self.assertEqual(checked([LINK, LOCATION])["reply"]["duplicates"], 1)
        outside = {**LOCATION, "uri": "file:///private/external.pm"}
        row = checked([LINK, outside])
        self.assertEqual(row["status"], "wrong")
        self.assertEqual(row["reply"]["external"], 1)
        self.assertNotIn("private", json.dumps(row))

    def test_capability_objects_and_unavailable_methods(self):
        self.assertEqual(providers({"definitionProvider": {}, "declarationProvider": False,
                                    "implementationProvider": True}), ["definition", "implementation"])
        self.assertEqual(providers({"definitionProvider": None, "declarationProvider": 1}), [])
        with self.assertRaises(ValueError):
            providers({"positionEncoding": "utf-8"})
        absent = score(ROOT, CASE, "definition", None)
        self.assertEqual(absent["status"], "unsupported")
        self.assertIsNone(absent["ms"])
        self.assertEqual(summary([absent])["definition"]["firstStatus"], "unsupported")
        self.assertIsNone(summary([absent])["definition"]["medianReplyMs"])
        self.assertEqual(checked(error=-32601)["status"], "unsupported")
        self.assertEqual(checked(error=-32603)["status"], "error")
        self.assertEqual(checked(error="timeout")["status"], "timeout")

    def test_median_includes_empty_and_wrong_replies_and_keeps_timeouts_visible(self):
        rows = [checked(LOCATION, ms=7), checked(ms=9), checked({**LOCATION, "range": span(2, 4)}, ms=3),
                checked(error="timeout", ms=5000), checked(error=-32603, ms=22)]
        stats = summary(rows)["definition"]
        self.assertEqual((stats["firstQueryMs"], stats["medianReplyMs"], stats["replies"]), (7, 7, 3))
        self.assertEqual(stats["counts"], dict(exact=1, missing=1, wrong=1, timeout=1, error=1))

    def test_configuration_uses_sections_and_rejects_workspace_edits(self):
        server = object.__new__(NativeServer)
        server.send = Mock()
        server.settings = {"perlnavigator": {"perlcriticEnabled": False}}
        server.respond({"id": 1, "method": "workspace/configuration", "params": {"items": [
            {}, {"section": "perlnavigator"}, {"section": "perlnavigator.perlcriticEnabled"}, {"section": "other"}]}})
        expected = [server.settings, server.settings["perlnavigator"], False, None]
        server.send.assert_called_once_with(id=1, result=expected)
        server.respond({"id": 2, "method": "workspace/applyEdit", "params": {}})
        server.send.assert_called_with(id=2, result={"applied": False})

    def test_spelling_checks_use_utf16_on_both_ends(self):
        site = {"site": ["a", 0, 2], "symbol": "x", "definition": [["b", 1, 0]]}
        with patch.dict(SITES, {"fixture": [site]}):
            for source, target in (("🍏x", "\nx"), ("🍏z", "\nx"), ("🍏x", "\nz")):
                files = {"a": source, "b": target}
                with patch.object(Path, "read_bytes", autospec=True,
                                  side_effect=lambda path: files[path.name].encode()):
                    if "z" in source + target:
                        with self.assertRaises(ValueError):
                            documents(ROOT, "fixture")
                    else:
                        self.assertEqual(documents(ROOT, "fixture"), files)


class Replay(unittest.IsolatedAsyncioTestCase):
    async def test_all_original_controls_one_open_caller_no_unadvertised_queries(self):
        for key in PROJECTS:
            args = SimpleNamespace(project=key, timeout=3, startup_timeout=10, settle=0, sourcekit_poll_index=False)
            init = Reply(0, 1, {"capabilities": {"definitionProvider": True}})
            server = SimpleNamespace(folders=[], send=Mock(), request=AsyncMock(
                side_effect=[init] + [Reply(1, 2, None) for site in SITES[key]]))
            config = {"initializationOptions": {"source-paths": ["src"]}, "settings": {"section": {}}}
            report = {"rows": []}
            sources = {site["site"][0]: "caller" for site in SITES[key]}
            await exercise(server, args, ROOT, sources, config, 0, report)
            first, *calls = server.request.await_args_list
            self.assertEqual(first.args[1]["initializationOptions"], config["initializationOptions"])
            for call, site in zip(calls, SITES[key], strict=True):
                name, line, col = site["site"]
                params = {"textDocument": {"uri": (ROOT / name).as_uri()},
                          "position": {"line": line, "character": col}}
                self.assertEqual(call.args, ("textDocument/definition", params, 3))
            sent = [call.kwargs["method"] for call in server.send.call_args_list]
            self.assertEqual(sent, ["initialized", "workspace/didChangeConfiguration"] +
                             ["textDocument/didOpen", "textDocument/didClose"] * len(SITES[key]))
            original = [(site["site"], method, site[method]) for site in SITES[key]
                        for method in ("definition", "declaration", "implementation") if method in site]
            for row, (cursor, method, expected) in zip(report["rows"], original, strict=True):
                self.assertEqual((row["site"], row["method"]), (cursor, method))
                self.assertEqual(row["expected"], list(map(tuple, expected)))
                self.assertEqual(row["status"], "missing" if method == "definition" else "unsupported")

    async def test_optional_sourcekit_index_barrier(self):
        args = SimpleNamespace(project="swift", timeout=3, startup_timeout=10, settle=0, sourcekit_poll_index=True)
        init = Reply(0, 1, {"capabilities": {"definitionProvider": True}})
        sources = {site["site"][0]: "caller" for site in SITES["swift"]}
        for failure in (None, "timeout", -32601):
            replies = [init, Reply(1, 3, error=failure)] + [Reply(3, 4, None) for _ in SITES["swift"]]
            server = SimpleNamespace(folders=[], send=Mock(), request=AsyncMock(side_effect=replies))
            report = {"rows": []}
            await exercise(server, args, ROOT, sources, {}, 0, report)
            calls = server.request.await_args_list
            self.assertEqual(calls[1].args, ("workspace/_pollIndex", {}, 10))
            self.assertEqual(report["indexBarrier"]["ms"], 2000)
            if failure is None:
                self.assertEqual(len(calls), 2 + len(SITES["swift"]))
                self.assertEqual(report["launchToFirstQueryEndMs"], 4000)
                self.assertEqual(report["rows"][0]["ms"], 1000)
            else:
                self.assertEqual(len(calls), 2)
                self.assertEqual(report["failure"], {"stage": "indexBarrier", "error": failure})
                self.assertEqual(report["rows"], [])

    async def test_initialize_timeout_closes_server_and_preserves_original(self):
        args = SimpleNamespace(project="perl", root=ROOT, command=["test", "--stdio"], startup_timeout=1)
        server = SimpleNamespace(folders=[], request=AsyncMock(return_value=Reply(0, 1, error="timeout")),
                                 close=AsyncMock())
        report = {"rows": []}
        prefix = "navigation.native_probe."
        with (patch(prefix + "verify") as verify, patch(prefix + "TemporaryDirectory") as temp,
              patch(prefix + "shutil.copytree", return_value=Path("/copy")) as copytree,
              patch(prefix + "documents", return_value={}), patch(prefix + "Memory", None),
              patch.object(NativeServer, "launch", return_value=server) as launch):
            temp.return_value.__enter__.return_value = "/temporary"
            await run(args, {}, report)
        self.assertEqual(report["failure"], {"stage": "initialize", "error": "timeout"})
        self.assertEqual(report["rows"], [])
        copytree.assert_called_once_with(ROOT, Path("/temporary/perl"), symlinks=True)
        launch.assert_awaited_once_with(args.command, {"perl": Path("/copy")}, Path("/temporary/state"))
        self.assertEqual([call.args[1] for call in verify.call_args_list], [ROOT, Path("/copy"), ROOT])
        server.close.assert_awaited_once()
