import unittest

from features import edited, rename_result, workspace_edits


def change(start, end, new):
    return {"range": {"start": {"line": 0, "character": start},
                      "end": {"line": 0, "character": end}}, "newText": new}


class EditValidation(unittest.TestCase):
    sources = {"helper": "function scale() {}", "main": "import { scale } from './helper'; scale()"}

    def test_both_forms_and_local_alias(self):
        edits = {"helper": [change(9, 14, "scaled")],
                 "main": [change(34, 39, "scaled"), change(9, 14, "scaled")]}
        docs = [{"textDocument": {"uri": uri, "version": 1}, "edits": changes}
                for uri, changes in edits.items()]
        for response in ({"changes": edits}, {"documentChanges": docs}):
            self.assertEqual(rename_result(response, self.sources, "scale", "main"), "hit")
        edits.pop("helper")
        self.assertEqual(rename_result({"changes": edits}, self.sources, "scale", "main"), "unexpected")
        edits["main"][1]["newText"] = "scale as scaled"
        self.assertEqual(rename_result({"changes": edits}, self.sources, "scale", "main"), "localAlias")
        self.assertEqual(rename_result({"changes": edits}, self.sources, "scale"), "unexpected")

    def test_invalid_or_stale(self):
        doc = {"textDocument": {"uri": "helper", "version": 3}, "edits": []}
        for docs in ([doc], [{"kind": "delete"}], [dict(doc, textDocument={"uri": "a"})] * 2):
            with self.assertRaises(ValueError):
                workspace_edits({"documentChanges": docs})
        with self.assertRaises(ValueError):
            edited("scale", [change(0, 4, "x"), change(1, 5, "y")])
        with self.assertRaises(ValueError):
            edited("scale", [change(1, 6, "y")])


class PublishedFeatures(unittest.TestCase):
    """All published cases have a paired run and pass the readiness check."""

    def test_records(self):
        import importlib
        import json
        from pathlib import Path

        from fixtures import CASES

        root = Path(__file__).parent / "results" / "features-linux-x64"
        for lang, base in CASES.items():
            case = importlib.import_module("cases." + lang).project(base)
            self.assertIn(case.symbol, case.code)
            self.assertIn(case.symbol, case.declaration)
        for report, trials in [("features", 3), ("languages", 1)]:
            with (root / (report + ".jsonl")).open() as records:
                rows = list(map(json.loads, records))
            expected = [(lang, side, n + 1) for lang in CASES
                        for side in ("one", "native") for n in range(trials)]
            self.assertCountEqual([(r["language"], r["side"], r.get("trial", 1)) for r in rows], expected)
            for row in rows:
                self.assertFalse({"failure", "unstable", "definitionMiss"} & row.keys(), row)
                if report == "languages":
                    self.assertTrue(row["results"])
                elif row["side"] == "one":
                    for key in ("prepare", "renameUse", "renameDeclaration"):
                        self.assertEqual(row[key], "hit", row)

    def test_semantic_reports(self):
        from pathlib import Path
        from verify_features import verify
        verify(Path(__file__).parent / "results" / "semantic-linux-x64")

    def test_retained_index_on_long_runs(self):
        from pathlib import Path
        from semantic_memory import stable_index
        from verify_features import results, rows
        folder = Path(__file__).parent / "results" / "semantic-linux-x64"
        for lang, record in results(folder, "semantic-memory-240", sides=("one",)):
            self.assertEqual(record["maxProcesses"], 1, lang)
            samples = record["samples"]
            self.assertEqual([s["iteration"] for s in samples], [1, *range(4, 241, 4)], lang)
            self.assertTrue(stable_index(samples), lang)
        previews = list(rows(folder, "rename-memory"))
        self.assertCountEqual([r["language"] for r in previews], ["typescript", "kotlin"])
        for record in previews:
            self.assertEqual(record["samples"][-1]["preview"], 40)
            self.assertEqual(len({s["index"] for s in record["samples"]}), 1)
            self.assertEqual(record["maxProcesses"], 1)

    def test_size_growth_at_same_revision_is_rejected(self):
        from semantic_memory import stable_index
        samples = [dict(iteration=i, files=2, index=100+i%3) for i in (1, 4, 8, 12, 16)]
        self.assertTrue(stable_index(samples))
        samples[-1]["index"] += 1
        self.assertFalse(stable_index(samples))
        samples[-1].update(index=101, files=3)
        self.assertFalse(stable_index(samples))
