import json
import tempfile
import time
import unittest
from pathlib import Path
from types import SimpleNamespace

from large import CASES, errors_at, inputs, type_errors
from large_audit import candidates
from large_native_sessions import Group, measure
from large_check import BASE, check_audit, check_cold, load
from single_memory import fingerprint, locations, navigate, verify_references


class LargeProjectsTest(unittest.TestCase):
    def test_single_memory_requires_the_original_caller(self):
        pos = {"line": 1, "character": 0}
        use = {"textDocument": {"uri": "file:///use.go"}, "position": pos}
        decl = {"textDocument": {"uri": "file:///lib.go"}, "position": pos}
        target = {"uri": decl["textDocument"]["uri"], "range": {"start": pos, "end": pos}}
        # A nonempty list that just repeats the declaration must fail the probe.
        client = SimpleNamespace(send=lambda **kwargs: None, ask=lambda *args: [target])
        server = SimpleNamespace(start=time.monotonic(), sample=SimpleNamespace(peak=1))
        row = {"side": "one", "language": "go"}
        with self.assertRaisesRegex(AssertionError, "missing caller"):
            navigate(client, server, row, ("", "", "", use, decl), 1)
        self.assertNotIn("peakBytes", row)

    def test_navigation_rejects_a_shift_even_with_the_same_count(self):
        root = Path("/repo")
        pos = {"line": 1, "character": 3}
        uri = "file:///repo/a%20b.ts"
        use = {"textDocument": {"uri": uri}, "position": pos}
        good = {"uri": uri, "range": {"start": pos, "end": {**pos, "character": 7}}}
        shifted = {"uri": uri, "range": {"start": pos, "end": {**pos, "character": 8}}}
        expected = {"revision": "a", **fingerprint([["a b.ts", 2, 4, 2, 8]])}
        self.assertEqual(locations(root, [good]), [["a b.ts", 2, 4, 2, 8]])
        client = SimpleNamespace(root=root, ask=lambda *args: [good])
        with self.assertRaisesRegex(AssertionError, "changed baseline spans"):
            verify_references(client, {"side": "one", "revision": "a"}, [shifted], use, use, expected)

    def test_navigation_samples_match_pinned_references(self):
        cases = json.loads(Path(__file__).with_name("navigation_cases.json").read_text())
        rows = load(BASE.parent / "navigation-linux-x64.jsonl")
        expected = {(key, side, mode, run) for key in cases for mode in ("new", "reuse")
                    for side, n in (("before", 1), ("native", 2), ("one", 3)) for run in range(1, n + 1)}
        stress = set()
        for row in rows:
            key = row["project"]
            expected.remove((key, row["side"], row["cacheMode"], row["run"]))
            self.assertEqual(row["revision"], CASES[key]["revision"])
            self.assertEqual(row["spans"], row["repeatSpans"])
            if row["side"] != "native":
                self.assertEqual(row["maxProcesses"], 1)
                self.assertEqual({"revision": row["revision"], **row["spans"]}, cases[key])
            if row["side"] == "one":
                self.assertLessEqual(row["jumpLoaded"], row["loaded"])
                self.assertLess(row["loaded"], row["discovered"])
                if row.get("edits", {}).get("changes") == 500:
                    stress.add(key)
        self.assertFalse(expected)
        self.assertEqual(stress, cases.keys())

    def test_single_memory_measurements_are_paired(self):
        rows = load(BASE.parent / "single-memory-linux-x64.jsonl")
        pairs = {(name, side, mode) for name in CASES
                 for side in ("one", "native") for mode in ("new", "reuse")}
        for r in rows:
            key = r["project"], r["side"], r["cacheMode"]
            self.assertIn(key, pairs)
            pairs.remove(key)
            self.assertEqual(r["revision"], CASES[r["project"]]["revision"])
            self.assertEqual(r["language"], CASES[r["project"]]["language"])
            self.assertEqual(r["waitSeconds"], 5)
            self.assertEqual(r["openedDeclaration"], r["project"] not in ("go", "java"))
            self.assertGreater(r["references"], 0)
            for field in ("replyBytes", "idleBytes", "definitionPeakBytes"):
                self.assertGreater(r[field], 0)
                self.assertLessEqual(r[field], r["peakBytes"])
            if r["side"] == "one":
                self.assertEqual(r["maxProcesses"], 1)
                self.assertGreater(r["processMemory"]["rssBytes"], 0)
        self.assertFalse(pairs)

    def test_single_rust_diagnostics_measure_the_engine(self):
        rows = load(BASE.parent / "single-rust-diagnostics-linux-x64.jsonl")
        self.assertCountEqual([r["side"] for r in rows], ["one", "native"])
        for r in rows:
            self.assertEqual(r["revision"], CASES["rs"]["revision"])
            self.assertTrue(r["firstHit"] and r["referencesHit"])
            self.assertTrue(r["errorHit"] and r["clearHit"])
            self.assertIn("E0308", r["broken"]["types"])
            if r["side"] == "one":
                self.assertEqual(r["maxProcesses"], 1)
                self.assertEqual(r["diagnostics"]["rustAnalysis"]["engine"], "rust-analyzer")
                self.assertGreater(r["diagnostics"]["rustHeapBytes"], 0)

    def test_concurrent_rss_deduplicates_pids_and_keeps_one_sample(self):
        def process(pid, rss, children=()):
            return SimpleNamespace(pid=pid, children=lambda recursive: list(children),
                                   memory_info=lambda: SimpleNamespace(rss=rss))

        shared = process(3, 30)
        first = measure([("a", process(1, 100, [shared])), ("b", process(2, 10, [shared]))])
        self.assertEqual(first, {"rssBytes": 140, "byRoot": {"a": 130, "b": 10}, "processes": 3})
        group = Group()
        group.record("first", first)
        group.record("second", measure([("a", process(1, 1)), ("b", process(2, 135))]))
        self.assertEqual(group.peak["byRoot"], first["byRoot"])
        self.assertEqual(group.peak["rssBytes"], 140)
        self.assertEqual(group.count, 3)

    def test_call_not_binding_with_same_name_and_utf16(self):
        case = dict(CASES["rs"], caller="list.rs", target="block.rs", callLine=2, defLine=1)
        prefix = "/*🚲*/ let start_index = block::"
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory).resolve()
            original = "fn test() {\n" + prefix + "start_index(slot_index);\n}\n"
            (root / "list.rs").write_text(original)
            (root / "block.rs").write_text("fn start_index(n: usize) {}")
            good, bad, _, use, decl = inputs(root, case)
            self.assertEqual(good, original)
            self.assertEqual(bad, original.replace("slot_index", '"wrong"'))
            self.assertEqual(use["position"], {"line": 1, "character": len(prefix) + 1})
            self.assertEqual(decl["position"], {"line": 0, "character": 3})

    def test_c_implementation_is_not_a_call(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "a.c").write_text('#include "warnless.h"\nint curlx_uztosi(size_t uznum) {}\n'
                                      '// curlx_uztosi(count)\nint k = curlx_uztosi(count);\n')
            self.assertEqual(list(candidates("c", root)), [(True, "a.c", 3, 8)])

    def test_diagnostic_must_be_error_on_call_line(self):
        mock = {"range": {"start": {"line": 3}}, "message": "expected number", "code": "TS2345"}
        ds = [mock, dict(mock, severity=2), dict(mock, code="TS2307")]
        self.assertEqual(type_errors(errors_at(ds, 3)), [mock])
        self.assertEqual(errors_at(ds, 1), [])

    def test_measurements_and_live_regression_checks(self):
        rows = load(BASE / "cold.jsonl")
        self.assertEqual(len(rows), 18)
        self.assertEqual({(r["side"], r["project"]) for r in rows},
                         {(s, n) for s in ("one", "native") for n in [*CASES, "sync"]})
        check_cold(rows)
        next(r for r in rows if r["side"] == "one")["maxProcesses"] = 2
        with self.assertRaisesRegex(ValueError, "process count"):
            check_cold(rows)
        audit = load(BASE / "audit.jsonl")
        self.assertEqual(check_audit(audit), {"positive": [220, 215, 213], "negative": [94, 0, 0]})
        java = next(r for r in audit if r["project"] == "java")
        next(p for p in java["points"] if not p["expected"])["reverse"] = True
        java["negative"][2] += 1
        with self.assertRaisesRegex(ValueError, "regressed on reverse"):
            check_audit(audit)

    def test_strict_call_and_diagnostic_checks(self):
        folder = BASE.parent / "parity-batch-1"
        rows = load(folder / "cold.jsonl")
        check_cold(rows, strict=True)
        audit = load(folder / "audit.jsonl")
        self.assertEqual(check_audit(audit, strict=True),
                         {"positive": [220, 220, 220], "negative": [94, 0, 0]})
        # The old baseline itself must never satisfy this stronger policy.
        with self.assertRaises(ValueError):
            check_cold(load(BASE / "cold.jsonl"), strict=True)
        with self.assertRaises(ValueError):
            check_audit(load(BASE / "audit.jsonl"), strict=True)
        next(r for r in rows if r["project"] == "rs")["original"]["fileErrors"] = 1
        with self.assertRaisesRegex(ValueError, "unexpected Tokio diagnostics"):
            check_cold(rows, strict=True)
        tokio = next(r for r in audit if r["project"] == "sync")
        tokio["returnedLocations"].append(["tokio/src/sync/mpsc/block.rs", 290, 14])
        with self.assertRaisesRegex(ValueError, "unexpected Tokio reference"):
            check_audit(audit, strict=True)

    def test_rust_session_release(self):
        folder = BASE.parent / "parity-batch-1"
        stats = json.loads((folder / "rust-service.json").read_text())
        self.assertTrue(stats["completed"])
        self.assertEqual(stats["maxProcesses"], 1)
        rows = load(folder / "rust-life.jsonl")
        self.assertEqual([r["trial"] for r in rows], list(range(1, 9)))
        self.assertEqual(sum(r["edits"] for r in rows), 48)
        self.assertEqual(sum(r["abrupt"] for r in rows), 4)
        for r in rows:
            self.assertEqual(r["project"], "rs")
            self.assertGreater(r["survivor"]["sharedIndex"]["sessionFiles"], 0)
            self.assertEqual(r["released"]["sharedIndex"]["residentFiles"], 0)
            self.assertEqual(r["released"]["sharedIndex"]["sessionFiles"], 0)

    def test_service_release(self):
        rows = load(BASE / "life.jsonl")
        self.assertEqual(len(rows), 9)
        self.assertEqual(sum(r["edits"] for r in rows), 54)
        self.assertEqual(sum(r["abrupt"] for r in rows), 3)
        for name in ("life", "overlap"):
            stats = json.loads((BASE / (name + "-service.json")).read_text())
            self.assertTrue(stats["completed"])
            self.assertEqual(stats["maxProcesses"], 1)
            for r in load(BASE / (name + ".jsonl")):
                self.assertGreater(r["survivor"]["sharedIndex"]["sessionFiles"], 0)
                self.assertEqual(r["released"]["sharedIndex"]["residentFiles"], 0)
        overlap, = load(BASE / "overlap.jsonl")
        self.assertGreater(overlap["common"], 0)
        self.assertEqual(overlap["survivor"]["sharedIndex"]["residentFiles"],
                         overlap["both"]["sharedIndex"]["sessionFiles"])
        self.assertEqual(overlap["survivor"]["cache"], overlap["afterQueries"]["cache"])


if __name__ == "__main__":
    unittest.main()
