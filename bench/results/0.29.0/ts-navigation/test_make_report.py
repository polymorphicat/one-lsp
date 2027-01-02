"""Fast checks using only the published numerical record."""
import copy
from pathlib import Path
import unittest

import make_report as report


HERE = Path(__file__).resolve().parent
OUTPUT = HERE


class TestReport(unittest.TestCase):
    def setUp(self):
        self.d = report.read(OUTPUT / "result.json")

    def invalid(self, reseal=True):
        if reseal:
            report.seal(self.d)
        with self.assertRaises(ValueError):
            report.verify(self.d)

    def test_release(self):
        self.assertEqual(self.d["currentVersion"], "0.29.0")
        for name, data in report.render(self.d).items():
            self.assertEqual(data, (OUTPUT / name).read_bytes())
        self.assertEqual(self.d["distinctAddedRanges"], 577)
        self.assertEqual(self.d["agreement"]["A"]["onlyDeclaration"], 264)
        self.assertEqual(self.d["agreement"]["B"]["otherNativeOnly"], 492)
        self.assertEqual(self.d["stats"]["soloA"]["after"]["operations"]["references"]["n"], 300)

    def test_idle_reclamation(self):
        idle = report.read(HERE / "idle.json")
        self.assertEqual(idle["server"]["sha256"], self.d["currentSha256"])
        self.assertEqual(idle["planSha256"], report.PLANS["A"])
        self.assertEqual(idle["sourceSha256"], report.SOURCES["A"])
        rounds = idle["rounds"]
        self.assertEqual(len(rounds), 5)
        self.assertEqual(len({r["rangeSha256"] for r in rounds}), 1)
        for r in rounds:
            self.assertEqual(r["count"], 117)
            self.assertIsNone(r["start"]["project"])
            active, after = r["active"], r["idle"]
            self.assertEqual(active["project"]["trigger"], "references")
            self.assertGreaterEqual(active["project"]["hits"], 1)
            self.assertEqual(active["project"]["idleSeconds"], 15)
            self.assertLessEqual(active["project"]["goSoftLimitBytes"], 2**31)
            self.assertLessEqual(13, after["expiredSeconds"])
            self.assertLessEqual(after["expiredSeconds"], 20)
            self.assertIsNone(after["project"])
            self.assertFalse(after["reclaiming"])
            self.assertGreater(after["gcCycles"], active["gcCycles"])
            self.assertLess(after["rssBytes"], active["rssBytes"] / 2)
            self.assertLess(after["liveBytes"], rounds[0]["idle"]["liveBytes"] + 32 * 2**20)

    def test_frozen_baseline(self):
        self.d["previousSha256"] = "0"*64
        self.invalid()

    def test_wrong_version(self):
        self.d["currentVersion"] = "0.28.0"
        self.invalid()

    def test_current_cannot_repeat_control(self):
        self.d["currentSha256"] = self.d["previousSha256"]
        self.invalid()

    def test_changed_project(self):
        self.d["source"]["revision"] = "1"*40
        self.invalid()

    def test_wrong_or_partial_stats(self):
        self.d["stats"]["cold"]["native"]["operations"]["references"]["p95Ms"] += 3
        self.invalid()

    def test_wrong_status(self):
        inputs = [900, 1000, 1100]
        encoded = dict(n=3, responses=3, valid=2, empty=1, miss=0, errors=0, timeouts=0,
                       validLatency=report.quantiles(inputs), **report.quantiles(inputs))
        with self.assertRaises(ValueError):
            report.check_stats(inputs, encoded)

    def test_short_trial(self):
        self.d["groups"]["serialA"]["before"][2]["us"]["references"].pop()
        self.invalid()

    def test_missing_trial(self):
        self.d["groups"]["soloB"]["after"].pop()
        self.invalid()

    def test_duplicate_trial(self):
        trials = self.d["groups"]["warm"]["before"]
        trials[2] = copy.deepcopy(trials[1])
        with self.assertRaisesRegex(ValueError, "duplicated"):
            report.stats(self.d)

    def test_payload_tampering(self):
        self.d["serialChecks"]["B"][0][4][0] += 1
        self.invalid(False)

    def test_miss_cannot_be_promoted_to_exact(self):
        self.d["serialChecks"]["A"][0][0][7] = 1
        self.invalid()

    def test_reference_range_digest(self):
        record = {"locations": [["m.ts", 2, 7]]}
        # U+10400 is a valid identifier start that occupies two UTF-16 code units.
        record["rangesSha256"] = report.sha(report.serialise([["m.ts", 2, 7, 2, 9]]))
        self.assertEqual(report.canonical_ranges({"symbol": "\U00010400"}, record), {("m.ts", 2, 7, 2, 9)})
        with self.assertRaises(ValueError):
            report.canonical_ranges({"symbol": "x"}, record)

    def test_rss_mismatch(self):
        record = dict(sampleTargetMs=50, samples=2, peakRssMiB=7, steadyWindowMs=[0,100],
                      steadySamples=2, steadyRssMiB=6)
        samples = [dict(atMs=0, rssMiB=5, roots=1), dict(atMs=50, rssMiB=7, roots=1)]
        self.assertEqual(report.memory(record, samples, 50), {"peakMiB": 7, "steadyMiB": 6})
        samples[0]["rssMiB"] = 9
        with self.assertRaises(ValueError):
            report.memory(record, samples, 50)

    def test_nearest_rank(self):
        self.assertEqual(report.quantiles([1000*i for i in range(300, 0, -1)]),
                         {"p50Ms": 150, "p95Ms": 285, "p99Ms": 297})
        self.assertEqual(report.quantiles([1000*j for j in range(33)])["p99Ms"], 32)


if __name__ == "__main__":
    unittest.main()
