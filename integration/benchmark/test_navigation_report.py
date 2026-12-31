import json
import unittest
from pathlib import Path

from navigation_report import compare, report
from single_memory import CASES


class NavigationComparisonTest(unittest.TestCase):
    def test_spans_cover_the_full_language_matrix(self):
        root = Path(__file__).parent
        pinned = {}
        for name in ("navigation_cases", "additional_spans"):
            pinned.update(json.loads((root / (name + ".json")).read_text()))
        self.assertEqual(set(pinned), (set(CASES) - {"rs"}) | {"sync"})
        for name, case in CASES.items():
            expected = pinned["sync" if name == "rs" else name]
            self.assertEqual(case["revision"], expected["revision"])
            self.assertGreater(expected["count"], 0)
            self.assertRegex(expected["sha256"], "^[a-f0-9]{64}$")
        native = json.loads((root / "native.json").read_text())
        self.assertEqual(set(native), {c["language"] for c in CASES.values()})

    def test_equal_counts_do_not_imply_equivalent_results(self):
        spans = dict(count=1, sha256="a")
        row = dict(project="go", revision=CASES["go"]["revision"], language="go",
                   side="one", cacheMode="new", waitSeconds=3, openedDeclaration=False,
                   peakBytes=2**20, definitionMs=40, referencesMs=2, repeatMs=1, references=1,
                   maxProcesses=1, spans=spans, repeatSpans=spans)
        native = dict(row, side="native", maxProcesses=2)
        self.assertTrue(next(compare([row, native]))[2])
        self.assertFalse(next(compare([row, dict(native, repeatSpans=dict(count=1, sha256="b"))]))[2])
        self.assertIn("缺对照", list(report([row]))[-1])
        for pair in ([row, row], [dict(row, maxProcesses=2)], [row, dict(native, waitSeconds=4)],
                     [row, dict(native, openPair=True)]):
            with self.assertRaises(ValueError):
                list(compare(pair))


class SavedNavigationEvidenceTest(unittest.TestCase):
    """Keep committed evidence reproducible without installing the native SDKs."""

    root = Path(__file__).parent

    def rows(self, name):
        path = self.root / "results" / "languages-linux-x64" / (name + ".jsonl")
        return [json.loads(line) for line in path.read_text().splitlines()]

    def test_all_workspace_samples_are_accounted_for(self):
        pins = {}
        for name in ("navigation_cases", "additional_spans"):
            pins.update(json.loads((self.root / (name + ".json")).read_text()))
        pairs = list(compare(self.rows("navigation")))
        self.assertEqual({(key, mode) for key in pins for mode in ("new", "reuse")},
                         {(key, mode) for key, mode, *_ in pairs})
        for key, mode, matched, one, native in pairs:
            self.assertIsNotNone(one)
            self.assertEqual(pins[key], {**one["spans"], "revision": one["revision"]})
            self.assertEqual(native is None, key == "scala")
            self.assertGreater(one["fromUseMs"], 0)
            if mode == "reuse" and key != "scala":
                edits = one["edits"]
                self.assertEqual(edits["changes"], 100)
                self.assertEqual(edits["samples"][-1]["changes"], edits["changes"])
                self.assertGreaterEqual(edits["peakBytes"], max(s["rssBytes"] for s in edits["samples"]))
            else:
                self.assertNotIn("edits", one)

    def test_small_samples_cover_both_sides_and_all_three_trials(self):
        from report import check_one, names, summarize
        rows = self.rows("small")
        check_one(rows)
        self.assertTrue(list(summarize(rows)))
        self.assertCountEqual(((lang, side, trial) for lang in names for side in ("one", "native")
                               for trial in range(1, 4)),
                              [(r["language"], r["side"], r["trial"]) for r in rows])
