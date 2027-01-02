"""Offline tests of the opt-in editor workload. No server executable is started."""
from contextlib import redirect_stderr, redirect_stdout
import gzip
import io
import json
from pathlib import Path
from tempfile import TemporaryDirectory
import unittest
from unittest.mock import Mock, patch

from contracts import CASES, CHECKS, Workload, distinct_edit, point
from preview_contracts import PREVIEWS, exact_rename, main, name_edits, summarize


class Fixtures(unittest.TestCase):
    def test_groups_are_separate(self):
        self.assertEqual(len(CASES), 17)
        self.assertEqual(len(CHECKS), 25)
        self.assertFalse(CASES.keys() & PREVIEWS.keys())
        self.assertEqual(set(PREVIEWS), set(
            "ruby r swift sql powershell perl elixir haskell julia clojure".split()))
        for language, case in CASES.items():
            workload = Workload.standard(language, case)
            self.assertEqual(workload.completion, case.symbol)
            self.assertEqual(workload.syntax_negative, language in ("lua", "shellscript"))
            self.assertEqual(workload.spacing, (" 7", "    7") if language == "shellscript" else ("(7)", "(  7  )"))
            self.assertIsNone(workload.prefix)

    def test_paired_sources_and_probes(self):
        for language, workload in PREVIEWS.items():
            with self.subTest(language):
                case = workload.case
                other, body = workload.other
                self.assertEqual(len({case.caller, case.target, other, *case.extra}), 3 + len(case.extra))
                for source in (case.declaration, body, case.code):
                    self.assertIn(case.symbol, source)
                    self.assertTrue(source.isascii())
                self.assertTrue(workload.syntax_negative)
                self.assertEqual(case.code.count("7"), 1)
                self.assertEqual(point("", case.code, case.symbol)["position"]["line"],
                                 point("", case.code, "7")["position"]["line"])
                self.assertEqual(case.broken().count(")"), case.code.count(")") + 1)
                self.assertEqual(case.code.count(workload.spacing[0]), 1)
                self.assertNotIn(workload.spacing[1], case.code)
                word = workload.completion
                self.assertGreater(len(word), 3)
                before, after = case.code.rsplit(word, 1)
                self.assertNotIn(word[:3], after)  # point() selects the last prefix.
                if word != case.symbol:
                    self.assertIn(word, before)

    def test_distinct_revisions(self):
        for language, workload in PREVIEWS.items():
            with self.subTest(language):
                source = workload.case.code + "\n"
                texts = {distinct_edit(source, language, i, prefix=workload.prefix) for i in range(1, 121)}
                self.assertEqual(len(texts), 120)
                self.assertEqual(len({len(t) for t in texts}), 1)
                prefix = {"swift": "//", "sql": "--", "haskell": "--", "clojure": ";"}.get(language, "#")
                self.assertEqual({t.rsplit("\n", 2)[0] for t in texts},
                                 {workload.case.code.replace("7", n) for n in "123"})
                self.assertTrue(all(t.rsplit("\n", 2)[1].startswith(prefix + " revision ") for t in texts))


class Outcomes(unittest.TestCase):
    def test_utf16_ranges(self):
        edits = name_edits("🎨 scale.value(7) scaleXvalue()", "scale.value", "next")
        self.assertEqual(edits, [{"range": {"start": {"line": 0, "character": 3},
                                            "end": {"line": 0, "character": 14}}, "newText": "next"}])

    def test_exact_rename_including_explicit_imports(self):
        sites = {
            "ruby": ([(1, 11)], (1, 11)), "r": ([(1, 11)], (0, 0)),
            "swift": ([(3, 24)], (0, 12)), "sql": ([(0, 54)], (0, 18)),
            "powershell": ([(1, 0)], (0, 9)), "perl": ([(3, 28)], (2, 4)),
            "elixir": ([(1, 16)], (1, 6)), "haskell": ([(1, 14), (3, 14)], (2, 0)),
            "julia": ([(1, 16)], (1, 9)), "clojure": ([(0, 48), (1, 14)], (1, 6)),
        }
        for language, probe in PREVIEWS.items():
            with self.subTest(language):
                case, symbol = probe.case, probe.case.symbol
                calls, declaration = sites[language]
                sources = {"caller": case.code, "target": case.declaration}
                caller, target = (point(uri, text, symbol) for uri, text in sources.items())

                def span(line, column):
                    return {"start": {"line": line, "character": column},
                            "end": {"line": line, "character": column + len(symbol)}}

                docs = [{"textDocument": {"uri": uri, "version": 3},
                         "edits": [{"newText": symbol + "d", "range": span(*site)} for site in reversed(positions)]}
                        for uri, positions in (("target", [declaration]), ("caller", calls))]
                prepare = Mock(side_effect=[{"placeholder": symbol, "range": span(*pos)}
                                            for pos in (calls[-1], declaration)])
                client = Mock()

                def ask(method, params, timeout):
                    self.assertEqual(method, "textDocument/rename")
                    client.last_error = None
                    if params["newName"] == "2xx invalid":
                        client.last_error = {"code": -32803, "message": "expected a non-reserved identifier"}
                        return None
                    return {"documentChanges": docs}

                client.ask.side_effect = ask
                checks = probe.rename(client, prepare, caller, target, sources, 3)
                self.assertEqual(checks, dict.fromkeys(("prepareRename", "renameCaller",
                                                        "renameDeclaration", "rejectInvalidName"), True))
                self.assertEqual([item.args[1] for item in prepare.call_args_list], [caller, target])
                self.assertEqual([item.args[1] for item in client.ask.call_args_list], [
                    {**caller, "newName": symbol + "d"}, {**target, "newName": symbol + "d"},
                    {**caller, "newName": "2xx invalid"}])

    def test_missing_duplicated_stale_and_decoy_edits_fail(self):
        case = PREVIEWS["haskell"].case
        expected = {"caller": name_edits(case.code, "scale", "scaled"),
                    "target": name_edits(case.declaration, "scale", "scaled")}
        caller, target = ({"textDocument": {"uri": uri, "version": 3}, "edits": edits}
                          for uri, edits in expected.items())
        first, last = caller["edits"]
        for edits in ([last], [first, first], [last, last], [first, {**last, "newText": "other"}],
                      [first, {**last, "range": target["edits"][0]["range"]}]):
            self.assertFalse(exact_rename({"documentChanges": [dict(caller, edits=edits), target]}, expected, 3))
        for uri, version in (("target", 2), ("target", None), ("decoy", 3), ("caller", 3)):
            other = dict(target, textDocument={"uri": uri, "version": version})
            self.assertFalse(exact_rename({"documentChanges": [caller, other]}, expected, 3))
        for result in ({"changes": expected}, {"changes": {"decoy": []}, "documentChanges": [caller, target]},
                       {"documentChanges": [caller, target, {"kind": "delete", "uri": "decoy"}]}):
            self.assertFalse(exact_rename(result, expected, 3))

    def test_rename_refusals_earn_no_credit(self):
        client = Mock(last_error={"code": -32803, "message": "rename requires a workspace source"})
        client.ask.return_value = None
        prepare = Mock(return_value=None)
        probe = PREVIEWS["ruby"]
        sources = {"caller": probe.case.code, "target": probe.case.declaration}
        caller, target = (point(uri, text, probe.case.symbol) for uri, text in sources.items())

        def rename():
            return probe.rename(client, prepare, caller, target, sources, 3)

        checks = rename()
        self.assertEqual(checks, dict.fromkeys(("prepareRename", "renameCaller",
                                                "renameDeclaration", "rejectInvalidName")))
        self.assertEqual([c.args[1] for c in prepare.call_args_list], [caller, target])
        self.assertEqual([c.args[1] for c in client.ask.call_args_list], [
            {**caller, "newName": "scaled"}, {**target, "newName": "scaled"},
            {**caller, "newName": "2xx invalid"}])
        self.assertEqual(summarize({**dict.fromkeys(CHECKS, True), **checks})["passed"], 21)
        client.last_error = {"code": -32603, "message": "internal error"}
        with self.assertRaisesRegex(ValueError, "-32603"):
            rename()
        client.last_error = None
        client.ask.return_value = {"changes": {}}
        prepare.return_value = {"placeholder": "scale"}
        self.assertTrue(all(v is False for v in rename().values()))

    def test_no_credit_for_a_noop_or_unsound_format(self):
        for language, probe in PREVIEWS.items():
            with self.subTest(language):
                caller = probe.case.code + "\n"
                spaced = caller.replace(*probe.spacing)
                self.assertEqual(probe.formatting([], spaced, []), {"format": False, "idempotent": False})
                self.assertEqual(probe.formatting([{}], caller, []), {"format": True, "idempotent": True})
                self.assertFalse(probe.formatting([{}], caller, [{}])["idempotent"])
                self.assertFalse(probe.formatting([{}], "bad " + caller, [])["format"])

    def test_missing_or_invalid_results_are_not_an_unavailable_operation(self):
        checks = dict.fromkeys(CHECKS, True)
        for result in ({}, {**checks, "diagnostic": False}, {**checks, "references": None},
                       {**checks, "format": 1}):
            with self.assertRaises(ValueError):
                summarize(result)

    def test_cli_keeps_failures_unavailable_checks_and_errors_separate(self):
        checks = dict.fromkeys(CHECKS, True)
        checks.update(prepareRename=None, references=False)
        with TemporaryDirectory() as directory, patch("preview_contracts.run") as run:
            args = ["--one-lsp", __file__, "--out", directory, "--languages", "ruby"]
            path = Path(directory) / "ruby.json"
            for distinct in (False, True):
                run.return_value = {"checks": checks}
                with redirect_stdout(io.StringIO()):
                    self.assertEqual(main(args + (["--distinct-edits"] if distinct else [])), 1)
                run.assert_called_with("ruby", Path(__file__).resolve(), 120,
                                       distinct=distinct, workload=PREVIEWS["ruby"])
                payload = gzip.decompress(path.with_suffix(".json.gz").read_bytes()) if distinct else path.read_bytes()
                row = json.loads(payload)
                self.assertEqual(row["checks"], checks)
                self.assertEqual(row["passed"], 23)
                self.assertEqual(row["failed"], ["references"])
                self.assertEqual(list(row["unavailable"]), ["prepareRename"])
                self.assertEqual(row["distinctEdits"], distinct)
            run.side_effect = TimeoutError("response timeout")
            with redirect_stderr(io.StringIO()) as err:
                self.assertEqual(main(args), 2)
            self.assertIn("response timeout", err.getvalue())
            self.assertEqual(json.loads(path.read_bytes())["error"], "TimeoutError")


if __name__ == "__main__":
    unittest.main()
