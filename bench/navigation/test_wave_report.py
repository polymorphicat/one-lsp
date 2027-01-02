"""Exercise packaged QA records in memory. Never run servers or download inputs."""
from copy import deepcopy
import json
from pathlib import Path
import sys
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from navigation import wave_report as wave

ROOT = Path(__file__).resolve().parents[1] / "results" / "language-wave"


class WaveReport(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.env = json.loads((ROOT / "environment.json").read_bytes())
        cls.server = cls.env["one"]

    def test_verified_pages(self):
        for name, result in wave.render(ROOT, self.env).items():
            self.assertEqual((ROOT / name).read_text(encoding="utf-8"), result)

    def test_wrong_archive_digest(self):
        env = deepcopy(self.env)
        env["archives"]["projects.json.gz"] = "0" * 64
        with self.assertRaisesRegex(ValueError, "archive"):
            wave.render(ROOT, env)

    def test_missing_project_and_stale_result(self):
        runs = wave.archive(ROOT, "projects")
        removed = runs["onDemand"].pop("ruby")
        with self.assertRaisesRegex(ValueError, "project set"):
            wave.projects(runs, self.server)
        runs["onDemand"]["ruby"] = removed
        rows = removed["rows"]
        absent = next(r for r in rows if r["stage"] == "absent")
        absent["reply"] = deepcopy(rows[0]["reply"])
        with self.assertRaisesRegex(ValueError, "absent"):
            wave.projects(runs, self.server)

    def test_probes_check_locations_exclusions_and_totals(self):
        data = wave.archive(ROOT, "probes")

        def reject(key, mutate):
            entry = deepcopy(data["control"][key])
            mutate(entry)
            with self.assertRaises(ValueError):
                wave.probe(key, entry, self.server, "control")

        reject("ruby", lambda d: d["rows"][0]["reply"]["locations"][0].__setitem__(2, 999))
        reject("julia", lambda d: d["rows"][0].update(status="missing"))
        reject("ruby", lambda d: d["rows"][0]["site"].__setitem__(0, -1))
        reject("swift", lambda d: d["rows"].pop())
        reject("haskell", lambda d: d["advertised"].append("implementation"))
        reject("perl", lambda d: d["byMethod"]["definition"].update(sites=1))

    def test_failed_editor_check_and_missing_lifecycle_mode(self):
        edits = wave.archive(ROOT, "editors")
        edits["distinct"]["swift"]["checks"]["hover"] = False
        with self.assertRaisesRegex(ValueError, "editor check"):
            wave.editors(edits, self.server)
        life = wave.archive(ROOT, "lifecycle")
        removed = life["runs"].pop()
        with self.assertRaisesRegex(ValueError, "missing lifecycle"):
            wave.lifecycle(life, self.server)
        life["runs"].append(removed)
        removed["checkpoints"]["warm"]["hits"] += 1
        with self.assertRaisesRegex(ValueError, "cache counts"):
            wave.lifecycle(life, self.server)
