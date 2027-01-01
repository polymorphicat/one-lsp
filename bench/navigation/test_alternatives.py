"""Offline tests for the pinned multi-location review."""
from copy import deepcopy
import json
from pathlib import Path
import sys
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from navigation.alternatives import CASES, EXCLUDED, RECEIVERS, inputs, scored, summary, verify_record


class AlternativeBindings(unittest.TestCase):
    def test_plan_pins_every_token_and_keeps_same_file_cases(self):
        self.assertEqual({k: len(v) for k, v in CASES.items()}, {"ts": 23, "py": 1, "rs": 1, "lua": 467})
        for items in CASES.values():
            self.assertEqual(len({i["rank"] for i in items}), len(items))
            self.assertEqual(len({tuple(i["token"][:3]) for i in items}), len(items))
            for case in items:
                self.assertTrue(case["expected"])
                self.assertEqual(len({tuple(t[:3]) for t in case["expected"]}), len(case["expected"]))
                for path, line, col, name in [case["token"], *case["expected"]]:
                    self.assertFalse(Path(path).is_absolute() or ".." in Path(path).parts)
                    self.assertGreaterEqual(min(line, col), 0)
                    self.assertTrue(name)
        self.assertEqual([len(c["expected"]) for c in CASES["ts"]], [2] * 23)
        self.assertEqual(CASES["py"][0]["expected"], [["django/db/models/sql/query.py", 2118, 12, "lookup_class"]])

    def test_typescript_receivers_have_independent_workspace_targets(self):
        cases = RECEIVERS["ts"]
        self.assertEqual(len({tuple(c["token"][:3]) for c in cases}), 745)
        self.assertEqual([c["rank"] for c in cases], list(range(745)))
        for case in cases:
            self.assertEqual(len({tuple(t[:3]) for t in case["expected"]}), len(case["expected"]))
            self.assertEqual(not case["expected"], case["rule"] == "bundledLibrary")
            for path, line, col, name in [case["token"], *case["expected"]]:
                self.assertTrue(path.startswith("src/") and ".." not in Path(path).parts)
                self.assertGreaterEqual(min(line, col), 0)
                self.assertTrue(name)
        rows = [scored(c, {"locations": [t[:3] for t in c["expected"]]}) for c in cases]
        record = {**inputs("ts", "onDemand", {}, RECEIVERS), "rows": rows, "summary": summary(rows)}
        got = verify_record(record, "ts", "onDemand", {}, RECEIVERS)
        self.assertEqual([got[k] for k in ("zero", "one", "many", "exact")], [59, 678, 8, 745])
        with self.assertRaises(ValueError):
            verify_record(record, "ts", "onDemand", {})
        rejected = next(r for r in rows if not r["expected"])
        rejected["reply"]["locations"] = [rejected["site"]]
        with self.assertRaises(ValueError):
            verify_record(record, "ts", "onDemand", {}, RECEIVERS)

    def test_all_original_kong_sites_are_accounted_for(self):
        reviewed, ungraded = CASES["lua"], EXCLUDED["lua"]
        self.assertEqual(sum(len(c["expected"]) > 1 for c in reviewed), 4)
        self.assertEqual(sum(c["reason"] == "declarationSyntax" for c in ungraded), 7)
        self.assertEqual(len({c["rank"] for c in reviewed + ungraded}), 515)
        self.assertEqual(len({tuple(c["token"][:3]) for c in reviewed + ungraded}), 515)
        self.assertTrue(all("expected" not in c for c in ungraded))

        server = {"version": "test"}
        fake = {"locations": []}
        rows = [scored(case, fake) for case in reviewed]
        record = {**inputs("lua", "native", server), "rows": rows, "summary": summary(rows),
                  "ungraded": [{**case, "reply": fake} for case in ungraded]}
        self.assertEqual(verify_record(record, "lua", "native", server)["requests"], 467)
        record["ungraded"][0]["reason"] = "changed"
        with self.assertRaises(ValueError):
            verify_record(record, "lua", "native", server)

    def test_review_is_independent_of_native_and_candidate_results(self):
        server = {"version": "test"}
        case, = CASES["rs"]
        a, b = [loc[:3] for loc in case["expected"]]

        def sample(locations, **extra):
            row = scored(case, {"locations": locations, **extra})
            return json.loads(json.dumps({"rows": [row], "summary": summary([row])}))

        def check(data, profile="onDemand"):
            return verify_record({**inputs("rs", profile, server), **data}, "rs", profile, server)

        record = sample([b, a])
        self.assertEqual(check(record)["exact"], 1)
        self.assertEqual(check(sample([a]), "native")["partial"], 1)
        for bad in [sample([]), sample([a]), sample([a, b, b]), sample([a, b], external=1),
                    sample([a, b], duplicates=1), {**record, "rows": []}, {**record, "summary": {}},
                    {**record, "treeSha256": "changed"}, {**record, "casesSha256": "changed"}]:
            with self.assertRaises(ValueError):
                check(bad)
        changed = deepcopy(record)
        changed["rows"][0]["rank"] += 1
        with self.assertRaises(ValueError):
            check(changed)
        for side in ("onDemand", "preload", "native"):
            with self.assertRaises(ValueError):
                check(sample([], error="rpc"), side)
