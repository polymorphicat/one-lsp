"""Offline checks of reporting rules. No sources, external tools or previous measurements required."""
from pathlib import Path
from tempfile import TemporaryDirectory
import unittest

from analysis import center, check_jump, validate_memory
from charts import envelope, label
from contracts import CASES, distinct_edit
from supplement import supplemental


class Navigation(unittest.TestCase):
    def setUp(self):
        self.target = {"path": "src/decl.ts", "line": 8, "character": 15}
        self.caller = {"path": "src/use.ts", "line": 2, "character": 4, "definition": self.target}
        self.unavailable = dict(self.caller, line=5, path="src/other.ts")
        self.plan = {"queries": {"ts": [self.caller, self.unavailable]}}
        self.accuracy = {"ts": {"externalQueries": [self.unavailable]}}
        self.answer = ["src/decl.ts", 8, 15]

    def validate(self, *, index=0, status="valid", method="definition", side="one", **more):
        event = {"method": method, "project": "ts", "index": index, "status": status, **more}
        check_jump(event, self.plan, self.accuracy, side, "test")

    def test_wrong_answers_do_not_count_as_hits(self):
        self.validate(results=1, locations=[self.answer])
        for points in ([], [["src/decl.ts", 8, 16]], [self.answer, self.answer]):
            with self.assertRaises(ValueError):
                self.validate(results=len(points), locations=points)
        with self.assertRaises(ValueError):
            self.validate(results=1, locations=[self.answer], duplicates=1)
        with self.assertRaises(ValueError):
            self.validate(results=0, locations=[self.answer])

    def test_abstention_is_scoped_to_the_reviewed_call_site(self):
        self.validate(index=1, status="empty", results=0)
        self.validate(method="first", status="empty", results=0)
        with self.assertRaises(ValueError):
            self.validate(status="empty", results=0)
        with self.assertRaises(ValueError):
            self.validate(index=1, results=1, locations=[self.answer])
        for fields in ({"locations": [self.answer]}, {"external": 1}, {"malformed": 1},
                       {"duplicates": 1}, {"error": "timeout"}):
            with self.assertRaises(ValueError):
                self.validate(index=1, status="empty", results=0, **fields)

    def test_control_miss_stays_visible(self):
        self.validate(side="native", status="miss", results=1, locations=[["other", 8, 0]])
        with self.assertRaises(ValueError):
            self.validate(status="miss", results=1, locations=[["other", 8, 0]])
        with self.assertRaises(ValueError):
            self.validate(side="native", status="miss", results=1, locations=[self.answer])

    def test_partial_supplement_cannot_disappear(self):
        with TemporaryDirectory() as tmp:
            folder = Path(tmp) / "extra"
            self.assertEqual({}, supplemental(folder, "digest"))
            folder.mkdir()
            with self.assertRaises(FileNotFoundError):
                supplemental(folder, "digest")


class Memory(unittest.TestCase):
    def test_distinct_edits_keep_anchors_and_sizes(self):
        for language, case in CASES.items():
            with self.subTest(language=language):
                texts = {distinct_edit(case.code + "\n", language, i) for i in range(1, 121)}
                self.assertEqual(len(texts), 120)
                self.assertEqual(len({len(s.encode()) for s in texts}), 1)
                self.assertTrue(all(s.index(case.symbol) == case.code.index(case.symbol) for s in texts))

    def test_chart_preserves_peaks_and_time_order(self):
        points = [{"atMs": i, "rssMiB": (i * 7411) % 1753} for i in range(2200)]
        points[1777]["rssMiB"] = 8001
        trace = envelope(points, bins=24)
        self.assertIn((1777, 8001), trace)
        self.assertEqual(trace, sorted(trace))
        self.assertEqual(trace[0], (0, 0))
        self.assertEqual(trace[-1][0], len(points) - 1)

    def test_steady_window_requires_all_processes(self):
        samples = [{"atMs": i, "rssMiB": value, "roots": roots, "processes": roots+1}
                   for i, (value, roots) in enumerate([(150, 2), (81, 2), (12, 1), (85, 2), (94, 2)])]
        row = {"samples": 5, "peakRssMiB": 150, "peakProcesses": 3, "steadyWindowMs": [1, 4],
               "steadyRssMiB": 83, "steadySamples": 2}
        validate_memory(row, samples, 2, "test")
        with self.assertRaises(ValueError):
            validate_memory(dict(row, steadyRssMiB=81), samples, 2, "test")
        self.assertIsNone(center([100, None, 50]))

    def test_mixed_labels_are_readable(self):
        self.assertEqual(label("mixed-zig-lua-dart-gvy"), "Zig + Lua + Dart + Groovy")


if __name__ == "__main__":
    unittest.main()
