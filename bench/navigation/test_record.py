"""Check the report plumbing using in-memory oracle replies, independent of any LSP."""
from copy import deepcopy
import json
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from navigation.contracts import (CASES, METHODS, MODES, edits, fingerprint, isolated,
                                  SESSIONS, manifest, options_for, revision, session_identity, stages, totals,
                                  verified, verify_records)
from navigation.record import examples, publish, recheck
from navigation.scoring import compare


def example_reply(fixture, query, stage):
    expected = fixture.expected(query)
    reply = {"locations": sorted(expected, reverse=True)}
    return {"stage": stage, "site": fixture.tokens[query.at], "method": query.method,
            "at": query.at, "label": query.label, "advertised": True, "reply": reply,
            **compare(expected, reply)}


def example_runs(server, kind="workspace"):
    runs = {}
    for mode in MODES:
        rows, first = [], []
        for key, fixture in CASES.items():
            common = {"key": key, "session": kind, "negotiated": session_identity(kind, mode),
                      "caseSha256": fingerprint(key), "version": server["version"],
                      "executableSha256": server["sha256"], "advertised": list(METHODS),
                      "options": options_for(key, mode)}
            queries = [("source", q) for q in fixture.queries] + list(edits(fixture))
            if kind == "pinned":
                common["blobs"] = {k: manifest(revision(fixture, k)) for k in stages(fixture, None)}
            answers = [example_reply(fixture, q, stage) for stage, q in queries]
            runs[f"{mode}/{key}.json"] = dict(common, rows=answers, first=None, **totals(answers))
            rows.extend(answers)
            if kind == "pinned":
                common["blobs"] = {"source": manifest(fixture.files)}
            for attempt, query in isolated(fixture).items():
                single = [example_reply(fixture, query, "source")]
                runs[f"{mode}/first/{attempt}/{key}.json"] = dict(common, rows=single, first=attempt,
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
            for kind, stem in SESSIONS.items():
                for name, value in example_runs(self.server, kind).items():
                    target = out / stem / name
                    target.parent.mkdir(parents=True, exist_ok=True)
                    target.write_text(json.dumps(value))
            (folder / "unrelated.json").write_text("ignored")
            expected = publish(out, self.server)
            for mode in MODES:
                self.assertEqual(expected[mode]["summary"]["exact"], 480)
                self.assertEqual(expected[mode]["first"]["summary"]["exact"], 380)
            folder.rename(out / "original")
            self.assertEqual(verified(folder, self.server), expected)
            items = examples(out)["examples"]
            self.assertEqual(len(items), 480)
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

    def test_pinned_revision_and_session_cannot_be_substituted(self):
        pins = example_runs(self.server, "pinned")
        verify_records(pins, self.server, "pinned")
        with self.assertRaises(ValueError):
            verify_records(pins, self.server, "snapshot")
        sample = pins["onDemand/source-rust.json"]
        sample["negotiated"] = session_identity("snapshot", "onDemand")
        with self.assertRaises(ValueError):
            verify_records(pins, self.server, "pinned")
        sample["negotiated"] = session_identity("pinned", "onDemand")
        blobs = sample["blobs"]
        self.assertEqual(blobs["source"], blobs["restored"])
        self.assertNotEqual(blobs["absent"], blobs["source"])
        blobs["absent"] = blobs["source"]
        with self.assertRaises(ValueError):
            verify_records(pins, self.server, "pinned")

    def test_missing_extra_and_mislabeled_records_are_rejected(self):
        step = next(i for i, query in isolated(CASES["source-java"]).items() if query.method == "implementation")
        key = f"preload/first/{step}/source-java.json"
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
