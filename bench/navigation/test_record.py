"""Check the report plumbing using in-memory oracle replies, independent of any LSP."""
from copy import deepcopy
import json
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from navigation.contracts import (CASES, METHODS, MODES, PROJECTS, edits, fingerprint, first_request,
                                  options_for, totals, verified, verify_records)
from navigation.record import examples, publish, recheck
from navigation.scoring import compare


def example_reply(fixture, query, stage):
    expected = fixture.expected(query)
    reply = {"locations": sorted(expected, reverse=True)}
    return {"stage": stage, "site": fixture.tokens[query.at], "method": query.method,
            "at": query.at, "label": query.label, "advertised": True, "reply": reply,
            **compare(expected, reply)}


def example_runs(server):
    runs = {}
    for mode in MODES:
        rows, first = [], []
        for key, fixture in CASES.items():
            common = {"key": key, "caseSha256": fingerprint(key), "version": server["version"],
                      "executableSha256": server["sha256"], "advertised": list(METHODS),
                      "options": options_for(key, mode)}
            queries = [("source", q) for q in fixture.queries] + list(edits(fixture))
            answers = [example_reply(fixture, q, stage) for stage, q in queries]
            runs[f"{mode}/{key}.json"] = dict(common, rows=answers, first=None, **totals(answers))
            rows.extend(answers)
            if key in PROJECTS:
                for method in METHODS:
                    single = [example_reply(fixture, first_request(fixture, method), "source")]
                    runs[f"{mode}/first/{method}/{key}.json"] = dict(common, rows=single, first=method,
                                                                     **totals(single))
                    first.extend(single)
        runs[f"{mode}/summary.json"] = totals(rows)
        runs[f"{mode}/first/summary.json"] = totals(first)
    return runs


class ReportTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.server = {"version": "fixture", "sha256": "example", "revision": "test"}
        cls.runs = example_runs(cls.server)

    def test_round_trip_ignores_logs_and_verifies_markdown(self):
        with tempfile.TemporaryDirectory() as path:
            out = Path(path)
            (out / "environment.json").write_text(json.dumps({"one": self.server}))
            folder = out / "jumps"
            for name, value in self.runs.items():
                target = folder / name
                target.parent.mkdir(parents=True, exist_ok=True)
                target.write_text(json.dumps(value))
            (folder / "unrelated.json").write_text("ignored")
            expected = publish(out, self.server)
            for mode in MODES:
                self.assertEqual(expected[mode]["summary"]["exact"], 429)
                self.assertEqual(expected[mode]["first"]["summary"]["exact"], 90)
            folder.rename(out / "original")
            self.assertEqual(verified(folder, self.server), expected)
            items = examples(out)["examples"]
            self.assertEqual(len(items), 429)
            probe = [x for x in items if x["fixture"] == "source-go" and x["method"] == "definition"
                     and x["source"][:3] == ["caller.go", 3, 12]]
            self.assertEqual([x["stage"] for x in probe], ["source", "absent", "restored"])
            self.assertIn("brush.Wipe", probe[1]["source"][3])
            self.assertEqual(probe[1]["targets"], [])
            self.assertEqual(probe[0]["targets"], probe[2]["targets"])
            with patch("builtins.print"):
                recheck(out)
            report = out / "NAVIGATION.md"
            self.assertIn("testdata/kts/case.json", report.read_text())
            report.write_text("wrong")
            with self.assertRaises(ValueError):
                recheck(out)

    def test_missing_extra_and_mislabeled_records_are_rejected(self):
        key = "preload/first/implementation/source-java.json"
        broken = dict(self.runs)
        del broken[key]
        with self.assertRaises(ValueError):
            verify_records(broken, self.server)
        with self.assertRaises(ValueError):
            verify_records({**self.runs, "../other": {}}, self.server)
        record = self.runs[key]
        for altered in ({"first": None}, {"advertised": []}, {"rows": []}, {"summary": {}}):
            with self.assertRaises(ValueError):
                verify_records({**self.runs, key: {**record, **altered}}, self.server)
        partial = deepcopy(record)
        partial["rows"][0]["reply"]["locations"].pop()
        with self.assertRaises(ValueError):
            verify_records({**self.runs, key: partial}, self.server)
