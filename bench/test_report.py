"""Offline checks of reporting rules. No sources, external tools or previous measurements required."""
from pathlib import Path
from tempfile import TemporaryDirectory
import unittest

from analysis import center, check_jump, validate_memory
from charts import envelope, label
from contracts import CASES, distinct_edit
from supplement import supplemental



class TwoSamples(unittest.TestCase):
    def test_each_sample_gets_its_own_controls_and_edits(self):
        from suite import navigation
        calls = []
        out = Path("output")
        navigation(lambda name, *args, **kwargs: calls.append((name, list(args))),
                   {"one", "strict", "reverse", "native"}, Path("server"), Path("sources"), out)
        groups = {}
        for name, args in calls:
            dest = args[args.index("--out") + 1]
            sample = args[args.index("--plans") + 1].name
            self.assertEqual(sample == "second", dest.is_relative_to(out / "second"))
            self.assertEqual("--rss" in args, sample == "plans" and name == "accuracy/run.py"
                             and args[args.index("--side") + 1] in ("one", "native")
                             and "--lua-path" not in args)
            groups.setdefault(sample, []).append((name, "--retain" in args, "--lua-path" in args))
        self.assertEqual(groups["plans"], groups["second"])
        checks = groups["second"]
        for mode in (True, False):
            self.assertIn(("accuracy/strict.py", mode, False), checks)
        self.assertIn(("accuracy/run.py", False, True), checks)
        self.assertIn(("accuracy/search.py", False, False), checks)
        self.assertIn(("accuracy/outline.py", False, False), checks)

    def test_overlap_is_counted_by_location(self):
        from analysis import distinct_sites
        a = {"path": "a.rs", "line": 1, "character": 2}
        first = dict(a, definition=dict(a, path="b.rs"))
        other = dict(first, character=3)
        self.assertEqual(distinct_sites([first], [other, first]),
                         {"queries": 3, "callers": 2, "targets": 1})

    def test_pinned_samples_are_distinct(self):
        from analysis import ALL, HERE, read, distinct_sites
        for key in ALL:
            first, next_sample = (read(HERE / "accuracy" / folder / f"{key}.json")
                                  for folder in ("plans", "second"))
            self.assertEqual(first["seed"], 20261231)
            self.assertEqual(next_sample["seed"], 20270101)
            self.assertEqual(first["revision"], next_sample["revision"])
            totals = distinct_sites(first["queries"], next_sample["queries"])
            self.assertEqual(totals["queries"], 200)
            self.assertGreater(totals["callers"], 100)
            self.assertGreater(totals["targets"], 100)


class WorkspaceSearch(unittest.TestCase):
    def test_repeated_searches_must_each_include_the_exact_declaration_once(self):
        from analysis import checked_search_rows
        query = {"symbol": "open", "definition": {"path": "file.ts", "line": 1, "character": 5}}
        row = {"target": query["definition"], "name": "open", "results": 10, "matches": 1, "rank": 2, "exactNames": 3}
        queries, rows = [query] * 100, [row] * 100
        self.assertEqual(checked_search_rows(rows, queries, "test"), 1)
        for change in [{"matches": 0}, {"matches": 2}, {"results": 0}, {"name": "close"},
                       {"rank": 0}, {"rank": 4}, {"exactNames": 11},
                       {"target": {**query["definition"], "line": 0}}]:
            with self.subTest(change), self.assertRaises(ValueError):
                checked_search_rows([*rows[:-1], dict(row, **change)], queries, "test")
        with self.assertRaises(ValueError):
            checked_search_rows(rows[1:], queries, "test")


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


class LiveService(unittest.TestCase):
    def test_retains_only_shared_and_other_files(self):
        from copy import deepcopy
        import json
        from supplement import service_lifetime

        def sample(clients, files, cycles, mib):
            return dict(clients=clients, files=files, gcCycles=cycles, sampleMs=2100, shared=int(clients == 2),
                        rssBytes=mib * 2**20, goLastGCLiveBytes=mib * 2**19)

        def released(clients, files, cycles, mib):
            # A collection can finish before the OS reclaims the resident pages.
            early = sample(clients, files, cycles, 851)
            return dict(sample(clients, files, cycles, mib), early=early, sampleMs=4200)

        server = dict(version="v", sha256="digest")
        pins = Path(__file__).parents[1] / "integration/test/build-projects.json"
        run = dict(server, revision=json.loads(pins.read_bytes())["apache/kafka"],
                   before=sample(1, 2, 0, 8), empty=released(0, 0, 9, 6), idleMs=30100, rounds=[])
        for i, how in enumerate(("shutdown", "socket", "owner"), start=1):
            run["rounds"].append(dict(round=i, how=how, fullFiles=5501, directFiles=3, references=11000,
                                      active=sample(2, 5502, i * 2, 850), released=released(1, 2, i * 2 + 1, 82)))
        with TemporaryDirectory() as d:
            path = Path(d) / "kafka.json"
            self.assertIsNone(service_lifetime(path, server))
            path.write_text(json.dumps(run))
            self.assertEqual(service_lifetime(path, server), run)
            mutations = [
                lambda r: r.update(sha256="wrong"),
                lambda r: r.update(revision="wrong"),
                lambda r: r.update(idleMs=100),
                lambda r: r["empty"].update(files=1),
                lambda r: r["rounds"].pop(),
                lambda r: r["rounds"][1].update(how="owner"),
                lambda r: r["rounds"][1].update(references=5),
                lambda r: r["rounds"][1]["active"].update(shared=0),
                lambda r: r["rounds"][0]["released"].pop("early"),
                lambda r: r["rounds"][0]["released"]["early"].update(files=3),
                lambda r: r["rounds"][1]["released"]["early"].update(gcCycles=4),
                lambda r: r["rounds"][2]["released"]["early"].update(sampleMs=1900),
                lambda r: r["rounds"][2]["released"].update(sampleMs=4000),
                lambda r: r["rounds"][2]["released"].update(sampleMs=15000),
                lambda r: r["rounds"][2]["released"].update(files=3),
                lambda r: r["rounds"][2]["released"].update(rssBytes=147 * 2**20),
                lambda r: r["rounds"][2]["released"].update(goLastGCLiveBytes=50 * 2**20),
                lambda r: r["rounds"][2]["released"].update(gcCycles=6),
            ]
            for i, change in enumerate(mutations):
                with self.subTest(i=i):
                    bad = deepcopy(run)
                    change(bad)
                    path.write_text(json.dumps(bad))
                    with self.assertRaises(ValueError):
                        service_lifetime(path, server)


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
