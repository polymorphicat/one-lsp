"""Run against the trusted source tree used to publish the report."""
import argparse
from collections import Counter
from copy import deepcopy
import gzip
from hashlib import sha256
import json
import os
from pathlib import Path
import re
import sys
from tempfile import TemporaryDirectory
import unittest

HERE = Path(__file__).resolve().parent
if HERE.name == "navigation" and HERE.parent.name == "bench" and (HERE / "contracts.py").is_file():
    sys.path.insert(0, str(HERE.parent))
    from navigation.archive_depth import (check_base_lifecycle, check_editors, publish, read_contrast,
                                          verify_conditions, verify_contrast, write)
    from navigation.depth import (BUILD, METHODS, Ledger, canonical, load_source, origin,
                                  read_wave, summarize, verified_blobs)
    from navigation.depth_report import chinese, condition_section, english, primary_setting
    SOURCE = HERE.parent.parent
    SNAPSHOT = HERE.parent / "results" / "0.29.0" / "coverage" / "evidence"
    RESULTS = SNAPSHOT if (SNAPSHOT / "environment.json").is_file() else None
else:
    from archive_depth import (check_base_lifecycle, check_editors, publish, read_contrast,
                               verify_conditions, verify_contrast, write)
    from depth import BUILD, METHODS, Ledger, canonical, load_source, origin, read_wave, summarize, verified_blobs
    from depth_report import chinese, condition_section, english, primary_setting
    SOURCE = Path(os.environ["SOURCE"]) if "SOURCE" in os.environ else None
    RESULTS = None

HASH = "a" * 64


def observation(**changes):
    row = dict(scope="real", language="ruby", project="sample/test", revision="b" * 40,
               evidence="observed", site=["read.rb", 1, 8], method="definition",
               expected=[["lib.rb", 2, 3]], mode="onDemand", session="workspace",
               stage="source", reply={"locations": [["lib.rb", 2, 3]]}, serverSha256=HASH)
    row.update(changes)
    return row


def setup_source():
    if not SOURCE:
        raise RuntimeError("supply --source or export SOURCE pointing to trusted One LSP sources")
    return load_source(SOURCE)


class LedgerTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.scorer = setup_source()[4]

    def setUp(self):
        self.db = Ledger(HASH, {"ruby": "Ruby", "swift": "Swift"}, self.scorer.compare)

    def add(self, **changes):
        self.db.add(observation(**changes), imported=True)

    def test_repeats_and_edits(self):
        for mode in ("onDemand", "preload"):
            for stage in ("source", "source", "first", "restored"):
                self.add(mode=mode, stage=stage)
            self.add(mode=mode, stage="absent", expected=[], reply={"locations": []})
        s = summarize(self.db.checked())
        self.assertEqual((s["pairs"], s["positions"], s["methods"], s["zero"], s["sourceRepeats"]),
                         (1, 1, 1, 0, 3))
        self.assertEqual(s["stages"], dict(source=[4, 4], first=[2, 2], restored=[2, 2], absent=[2, 2]))

    def test_only_edited_operation(self):
        self.add()
        self.add(method="implementation", stage="absent", expected=[], reply={"locations": []})
        s = summarize(self.db.checked())
        self.assertEqual((s["pairs"], s["positions"], s["methods"], s["zero"], s["editOnlyKeys"]),
                         (1, 1, 1, 0, 1))

    def test_replays_require_same_position_and_configuration(self):
        self.add()
        self.add(stage="first", mode="preload")
        with self.assertRaises(ValueError):
            self.db.checked()

    def test_cardinality_and_mixed_position(self):
        self.add()
        self.add(method="references", expected=[["b.rb", 1, 3], ["a.rb", 0, 0]],
                 reply={"locations": [["a.rb", 0, 0], ["b.rb", 1, 3]]})
        self.add(method="implementation", expected=[], reply={"locations": []})
        s = summarize(self.db.checked())
        self.assertEqual((s["projects"], s["files"], s["positions"], s["pairs"], s["exactPairs"]),
                         (1, 1, 1, 3, 3))
        self.assertEqual((s["positive"], s["one"], s["many"], s["zero"], s["mixedPositions"]),
                         (2, 1, 1, 1, 1))

    def test_any_bad_source_replay_fails_the_pair(self):
        self.add()
        for bad in ({"error": "failure"}, {"unsupported": True}, {"locations": []},
                    {"locations": [["lib.rb", 2, 3], ["lib.rb", 2, 3]]},
                    {"locations": [["lib.rb", 2, 4]]}, {"locations": [["lib.rb", 2, 3]], "external": 1},
                    {"locations": [["lib.rb", 2, 3]], "malformed": 1}):
            self.add(reply=bad)
        s = summarize(self.db.checked())
        self.assertEqual(s["stages"]["source"], [1, 8])
        self.assertEqual((s["exactPairs"], s["pairs"]), (0, 1))

    def test_edit_failure_does_not_change_original_score(self):
        self.add()
        self.add(stage="absent", expected=[], reply={"error": "failure"})
        s = summarize(self.db.checked())
        self.assertEqual((s["exactPairs"], s["zero"], s["stages"]["absent"]), (1, 0, [0, 1]))

    def test_no_duplicate_credit_via_case_or_revision(self):
        self.add()
        self.add(project="Sample/Test")
        self.assertEqual(len(self.db.checked()), 1)
        with self.assertRaises(ValueError):
            self.add(revision="d" * 40)
        self.add(scope="fixture", project="fixture", revision=HASH)
        with self.assertRaises(ValueError):
            self.add(scope="fixture", project="alias", revision=HASH)

    def test_reject_contradictions_and_invalid_fields(self):
        self.add()
        for change in (dict(serverSha256="c" * 64), dict(language="swift"), dict(expected=[]),
                       dict(site=["../bad", 0, 1]), dict(site=["abs.rb", False, 1]),
                       dict(expected=[["a", 0, 1], ["a", 0, 1]]), dict(method="rename"),
                       dict(stage="absent"), dict(reply={"locations": [], "unknown": 1})):
            with self.subTest(change=change), self.assertRaises(ValueError):
                self.add(**change)

    def test_archive_is_the_evidence(self):
        with TemporaryDirectory() as temp:
            root = Path(temp)
            (root / "jumps").mkdir()
            (root / "jumps" / "ignored.json").write_text('{"wrong": 1}')
            data = gzip.compress(b'{"recorded": 1}', mtime=0)
            path = root / "jumps.json.gz"
            path.write_bytes(data)
            manifest = {"archives": {path.name: sha256(data).hexdigest()}}
            self.assertEqual(verified_blobs(root, manifest, ["jumps"]), {"jumps": {"recorded": 1}})
            path.write_bytes(gzip.compress(b'{"recorded": 2}', mtime=0))
            with self.assertRaises(ValueError):
                verified_blobs(root, manifest, ["jumps"])

    def test_typed_negatives_and_same_location_definition(self):
        for method in ("definition", "declaration", "references"):
            self.add(kind="comment", method=method, expected=[], reply={"locations": []})
        claimed = ["lib.rb", 2, 3]
        self.add(kind="unused", site=claimed, method="definition")
        self.add(kind="unused", site=claimed, method="references", includeDeclaration=False,
                 expected=[], reply={"locations": []})
        s = summarize(self.db.checked())
        self.assertEqual(s["byPositionKind"]["comment"], dict(positions=1, zeroPositions=1, zeroPairs=3))
        self.assertEqual(s["verifiedUnusedPositions"], 1)
        self.assertEqual(s["zeroPositions"], 2)
        self.add(kind="unused", site=claimed, method="references", expected=[], mode="preload",
                 reply={"locations": []})
        self.assertEqual(summarize(self.db.checked())["verifiedUnusedPositions"], 0)

    def test_declaration_without_self_target_cannot_verify_empty_references(self):
        for mode in ("preload", "onDemand"):
            site = ["lib.rb", 2, 3]
            self.add(kind="unused", site=site, method="definition", mode=mode,
                     reply={"locations": [site] if mode == "preload" else []})
            self.add(kind="unused", site=site, method="references", mode=mode,
                     includeDeclaration=False, expected=[], reply={"locations": []})
        result = summarize(self.db.checked())
        self.assertEqual(result["byKind"]["unused-references"], [1, 1])
        self.assertEqual(result["byKind"]["unused-definition"], [0, 1])
        self.assertEqual(result["verifiedUnusedPositions"], 0)

    def test_inactive_branch_is_separate_from_comments_and_uses(self):
        for method in ("definition", "declaration", "implementation"):
            self.add(method=method, kind="inactive", expected=[], reply={"locations": []})
        s = summarize(self.db.checked())
        self.assertEqual(s["byPositionKind"]["inactive"]["zeroPositions"], 1)
        self.assertEqual(s["byKind"]["inactive"], [3, 3])
        self.assertEqual(s["byPositionKind"]["comment"]["zeroPositions"], 0)
        self.assertEqual(s["crossFile"]["pairs"], 0)
        with self.assertRaises(ValueError):
            self.add(kind="inactive")

    def test_invalid_unused_control(self):
        self.add(kind="unused", site=["lib.rb", 2, 3], reply={"unsupported": True})
        self.add(kind="unused", site=["lib.rb", 2, 3], method="references", expected=[], reply={"locations": []})
        self.assertEqual(summarize(self.db.checked())["verifiedUnusedPositions"], 0)
        with self.assertRaises(ValueError):
            self.add(kind="unused", site=["lib.rb", 2, 3], method="references", expected=[],
                     reply={"locations": []}, includeDeclaration=True)
        with self.assertRaises(ValueError):
            self.add(kind="comment")

    def test_cross_file_score_excludes_self_and_comments(self):
        self.add()
        self.add(method="declaration", reply={"locations": []})
        self.add(kind="unused", site=["lib.rb", 2, 3])
        self.add(kind="comment", site=["lib.rb", 6, 5], expected=[], reply={"locations": []})
        grouped = self.db.checked()
        cross = summarize(grouped)["crossFile"]
        self.assertEqual(cross, {"positions": 1, "exactPositions": 0, "pairs": 2, "exactPairs": 1})
        missed = next(r for r in grouped if not r.exact())
        self.assertEqual(missed.discrepancies[0]["missing"], [("lib.rb", 2, 3)])

    def test_contrast_directory_layouts(self):
        rows = [observation(kind=k, evidence="contrast-sample") for k in ("use", "unused")]
        with TemporaryDirectory() as tmp:
            root = Path(tmp)
            for group, cases in (("a", rows[:1]), ("b", rows[1:]), ("combined", rows[::-1])):
                out = root / group / "onDemand"
                out.mkdir(parents=True)
                (out / "sample.jsonl").write_bytes(b"".join(canonical(r) + b"\n" for r in cases))
            split = read_contrast([root / "a", root / "b"])
            joined = read_contrast([root / "combined"])
            self.assertEqual(Counter(map(canonical, split)), Counter(map(canonical, joined)))

    def test_http_settings_bind_both_operations_to_one_primary_control(self):
        source = ["lib/urldata.h", 2, 3]
        counts = [["definition", [source]], ["references", []]]
        ledger = Ledger(HASH, {"c": "C"}, self.scorer.compare)
        for method, targets in counts:
            row = observation(kind="unused", project="curl/curl", language="c", site=source,
                              evidence="contrast-c", method=method, expected=targets, reply={"locations": targets})
            for flags in (None, [], ["-DCURL_DISABLE_HTTP=0"]):
                bad = row if flags is None else dict(row, fallbackFlags=flags)
                with self.assertRaises(ValueError):
                    ledger.add(bad, imported=True)
            ledger.add(dict(row, fallbackFlags=["-UCURL_DISABLE_HTTP"]), imported=True)
        checked = ledger.checked()
        self.assertEqual(summarize(checked)["verifiedUnusedPositions"], 1)
        data = {"cases": [case.export() for case in checked]}
        for zh in (True, False):
            self.assertIn("-UCURL_DISABLE_HTTP", primary_setting(data, zh=zh))
        with self.assertRaises(ValueError):
            self.add(fallbackFlags=["-UCURL_DISABLE_HTTP"])

    def test_condition_grid_is_separate_and_rescored(self):
        if not (setup_source()[0] / "navigation" / "conditions.py").exists():
            self.skipTest("source predates the C settings check")
        from navigation import conditions, contrast
        rows = []
        server = {"sha256": HASH}
        for config, flags in conditions.CONFIGS.items():
            for mode in contrast.MODES:
                for plan in contrast.expectations("c", mode, HASH, conditions.plan(config),
                                                  settings={"fallbackFlags": flags}):
                    reply = {"locations": plan["expected"]}
                    rows.append(dict(plan, configuration=config, reply=reply, verdict="exact"))
        result = verify_conditions(rows[::-1], server)
        self.assertEqual((result["requests"], result["exact"]), (30, 30))
        self.assertEqual([v["active"] for v in result["configurations"]], [False, True, False])
        self.assertEqual([v["http"] for v in result["configurations"]], ["active", "unknown", "inactive"])
        for zh in (True, False):
            section = condition_section({"auxiliary": {"conditions": result}}, zh=zh)
            self.assertIn("30/30", section)
            self.assertIn("trailers_bytes_sent", section)
            self.assertIn("CURL_DISABLE_HTTP=0", section)
        for entry in result["configurations"]:
            self.assertFalse(entry["expected"]["field"]["references"])
            self.assertEqual(bool(entry["expected"]["field"]["definition"]), entry["http"] == "active")
        self.assertEqual(len(self.db.checked()), 0)
        for bad in (rows[:29], [rows[0], *rows[:29]]):
            with self.assertRaises(ValueError):
                verify_conditions(bad, server)
        for changed in (dict(expected=[["changed.h", 1, 1]]), dict(fallbackFlags=[]),
                        dict(mode="not-a-mode"), dict(site=["wrong.c", 3, 2]),
                        dict(serverSha256="b" * 64), dict(verdict="wrong"), dict(reply={"error": True})):
            with self.subTest(changed=changed), self.assertRaises(ValueError):
                verify_conditions([dict(rows[0], **changed), *rows[1:]], server)
        field_ref = next(r for r in rows if r["method"] == "references")
        swapped = [dict(r, includeDeclaration=True) if r is field_ref else r for r in rows]
        with self.assertRaises(ValueError):
            verify_conditions(swapped, server)
        failed = dict(rows[0], reply={"unsupported": True}, verdict="unsupported")
        self.assertEqual(verify_conditions([failed, *rows[1:]], server)["exact"], 29)

    def test_origin(self):
        self.assertEqual(origin("java-kotlin", ["java", "kotlin"], ["A.kt", 0, 0]), ("fixture", "kotlin"))
        self.assertEqual(origin("java-kotlin", ["java", "kotlin"], ["A.java", 0, 0]), ("fixture", "java"))
        for key in BUILD:
            self.assertEqual(origin(key, ["java"], ["unused", 0, 0]), ("build", key))


class BaseLifecycleEvidence(unittest.TestCase):
    """Synthetic records stay in test memory and temporary directories."""

    @classmethod
    def setUpClass(cls):
        cls.bench = setup_source()[0]
        from navigation.verify_base_lifecycle import BaseBinding, CASES
        cls.server = {"version": "0.29.0", "sha256": HASH}
        checkpoints = dict(cold=(0, 2, 2), warm=(2, 0, 0), dirty=(2, 0, 0), discarded=(4, 0, 0),
                           saved=(4, 0, 1), isolated=(0, 2, 2), restart=(1, 1, 1),
                           watched=(2, 1, 1), unchanged=(2, 1, 1), restored=(3, 1, 1))
        cls.capture = dict(passed=True, system="Linux", machine="x86_64", python="3.12.14",
                           rounds=24, caseTimeoutSeconds=90, maxRssGrowthMiB=32, executableSha256=HASH, runs=[])
        for language in CASES:
            digest = BaseBinding(language).project.digest
            for mode in ("onDemand", "preload"):
                samples = [[dict(rssBytes=1024, indexBytes=48) for _ in range(2)] for _ in range(24)]
                cls.capture["runs"].append(dict(
                    language=language, mode=mode, version="0.29.0", stage="passed", verifiedRequests=128,
                    verifiedEmpty=28, caseSha256=digest, cleanExits=3, sqlite=dict(quickCheck=True, records=4),
                    memory=dict(samples=samples, medianRssGrowthBytes=0.0, peakRssBytes=1024),
                    checkpoints={k: dict(hits=h, misses=m, writes=w, diskBytes=200, rssBytes=1024, indexBytes=48)
                                 for k, (h, m, w) in checkpoints.items()}))

    def test_base_capture_is_separate_and_source_bound(self):
        with TemporaryDirectory() as tmp:
            out = Path(tmp) / "evidence"
            with self.assertRaisesRegex(ValueError, "missing TAG-base-life"):
                publish(SOURCE, Path(tmp), "sample", self.server, out, [], require_base_life=True)
            self.assertFalse(out.exists())
            write(self.bench, out, {"base-lifecycle": self.capture}, self.server)
            env = json.loads((out / "environment.json").read_bytes())
            self.assertIn("bench/navigation/verify_base_lifecycle.py", env["sources"])
            raw = verified_blobs(out, env, ["base-lifecycle"])
            profiles, stores = check_base_lifecycle(raw["base-lifecycle"], self.server)
            self.assertEqual(len(profiles), 17)
            self.assertEqual(stores.keys(), profiles.keys())
            for k, runs in profiles.items():
                self.assertEqual(runs, {"onDemand": [128, 28, 24], "preload": [128, 28, 24]})
                self.assertEqual(stores[k], {"onDemand": 4, "preload": 4})

    def test_reject_missing_duplicate_or_changed_base_runs(self):
        for key, value in (("executableSha256", "b" * 64), ("rounds", 8), ("passed", False),
                           ("runs", self.capture["runs"][:-1]), ("runs", self.capture["runs"][1:] * 2)):
            with self.subTest(key=key), self.assertRaises(ValueError):
                check_base_lifecycle({**self.capture, key: value}, self.server)
        for key, value in (("verifiedRequests", 127), ("verifiedEmpty", 27), ("cleanExits", 2),
                           ("stage", "sqlite"), ("version", "0.28.0"), ("caseSha256", HASH),
                           ("sqlite", {}), ("sqlite", {"quickCheck": False, "records": 4}),
                           ("sqlite", {"quickCheck": True, "records": 3})):
            case = deepcopy(self.capture)
            case["runs"][0][key] = value
            with self.subTest(key=key), self.assertRaises(ValueError):
                check_base_lifecycle(case, self.server)

    def test_recompute_checkpoints_and_memory_limits(self):
        for mutate in (lambda r: r["checkpoints"].pop("warm"),
                       lambda r: r["checkpoints"]["saved"].update(writes=0),
                       lambda r: r["memory"]["samples"].pop(),
                       lambda r: r["memory"].update(peakRssBytes=1025),
                       lambda r: r["memory"]["samples"][-1][1].update(indexBytes=2048),
                       lambda r: r["memory"]["samples"][-1][0].update(rssBytes=80 << 20)):
            case = deepcopy(self.capture)
            mutate(case["runs"][0])
            with self.assertRaises(ValueError):
                check_base_lifecycle(case, self.server)


class WaveTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.bench, cls.contract, _, cls.repo, _, _ = setup_source()
        cls.data = read_wave(SOURCE, results=RESULTS)
        if cls.data["additionalResponses"]:
            # The manifest comparison covers the regular replay only. Imported
            # case totals are checked against the separately archived observations.
            cls.baseline = read_wave(SOURCE, results=RESULTS, include_supplement=False)
        else:
            cls.baseline = cls.data

    def test_independent_manifest_totals(self):
        repo = self.repo
        data = self.baseline["totals"]
        sites = [(k, row) for k, rows in repo.SITES.items() for row in rows]
        pairs = [(k, tuple(row["site"]), m) for k, row in sites for m in repo.methods(row)]
        self.assertEqual(data["real"]["pairs"], len(set(pairs)))
        self.assertEqual(data["real"]["files"], len({(k, pos[0]) for k, pos, m in pairs}))
        self.assertEqual(data["real"]["positions"], len({(k, pos) for k, pos, m in pairs}))
        self.assertEqual(data["real"]["zero"], sum(not row[m] for k, row in sites for m in repo.methods(row)))
        self.assertEqual(data["real"]["stages"]["source"][1],
                         2 * sum(len(repo.methods(row)) ** 2 for k, row in sites))
        for scope in ("fixture", "build"):
            fixtures = [v for k, v in self.contract.CASES.items() if (k in BUILD) == (scope == "build")]
            count = sum(len(v.queries) for v in fixtures)
            self.assertEqual(data[scope]["projects"], len(fixtures))
            self.assertEqual(data[scope]["pairs"], count)
            self.assertEqual(data[scope]["stages"]["first"][1], count * 6)
            for stage in ("absent", "restored"):
                self.assertEqual(data[scope]["stages"][stage][1], 6 * sum(
                    step == stage for f in fixtures for step, _ in self.contract.edits(f)))

    def test_known_wave_and_total_conservation(self):
        data = self.data
        self.assertEqual(len(data["profiles"]), 27)
        for group in data["profiles"].values():
            self.assertEqual(len(group["core"]), 5)
            for corpus in ("real", "fixture"):
                s = group[corpus]
                self.assertEqual(s["positive"] + s["zero"], s["pairs"])
                self.assertEqual(s["one"] + s["many"], s["positive"])
                self.assertEqual(len(s["byMethod"]), len(METHODS))
                self.assertEqual(sum(sum(v) for v in s["exactByMethod"].values()), s["exactPairs"])
        data = self.baseline
        if data["server"]["sha256"] == "f65c24a09355fb5e44d12a660d937bbc5163051bbbb02a78f00a560b7a01079b":
            for scope, expected in (("real", (27, 39, 47, 120, 0, 118, 2)),
                                    ("fixture", (44, 74, 365, 543, 50, 361, 132)),
                                    ("build", (5, 5, 18, 31, 8, 20, 3))):
                self.assertEqual(tuple(data["totals"][scope][k] for k in
                                 ("projects", "files", "positions", "pairs", "zero", "one", "many")), expected)

    def test_editor_schedules(self):
        full = self.data["evidenceFormat"] == "navigation-depth-v1"
        editor = self.data["auxiliary"]["editors"]
        self.assertEqual(len(editor), 27 if full else 10)
        for runs in editor.values():
            self.assertEqual(runs, dict(cycle=[25, 25, 120], distinct=[25, 25, 120]))
        results = RESULTS or self.bench / "results" / "language-wave"
        archive = json.loads(gzip.decompress((results / "editors.json.gz").read_bytes()))
        wave = setup_source()[-1]
        validate = (lambda d: check_editors(d, self.data["server"], wave)) if full else (
            lambda d: wave.editors(d, self.data["server"]))
        for field, bad in (("sha256", "0" * 64), ("wrongTargets", 1), ("peakProcesses", 2),
                           ("editCycles", 1), ("distinctEdits", False)):
            copy = deepcopy(archive)
            copy["distinct"]["ruby"][field] = bad
            with self.assertRaises(ValueError):
                validate(copy)
        if full:
            for lang in ("go", "clojure"):
                copy = deepcopy(archive)
                copy["cycle"][lang]["checks"]["repeat"] = False
                with self.assertRaises(ValueError):
                    validate(copy)
                copy = deepcopy(archive)
                copy["distinct"][lang]["samples"][5]["index"] += 17
                with self.assertRaises(ValueError):
                    validate(copy)

    def test_lifecycle_is_counted_only_when_archived(self):
        data = self.data
        aux = data["auxiliary"]
        base = "base-lifecycle.json.gz" in data["archiveSha256"]
        self.assertEqual(len(aux["lifecycle"]), 27 if base else 10)
        self.assertEqual(len(aux.get("lifecycleSQLite", {})), 17 if base else 0)
        for runs in aux["lifecycle"].values():
            self.assertEqual(runs, {"onDemand": [128, 28, 24], "preload": [128, 28, 24]})
        text = english(data)
        self.assertIn(f"Lifecycle evidence covers {len(aux['lifecycle'])}/27 languages", text)
        self.assertIn(f"Post-exit SQLite checks cover {17 if base else 0}/27 languages", text)
        if base:
            self.assertIn("6,912", text)
            self.assertIn("1,512", text)
        if data["server"]["version"] == "0.29.0":
            self.assertIn("all 27 languages by default", text)

    def test_contrast_plan_when_present(self):
        if not (self.bench / "navigation" / "contrast.json").is_file():
            self.assertEqual(self.data["contrastRequests"], 0)
            return
        from navigation import contrast
        server = self.data["server"]
        plan = [p for mode in contrast.MODES for k, cases in contrast.CASES.items()
                for p in contrast.expectations(k, mode, server["sha256"], cases)]
        self.assertEqual(verify_contrast(plan[::-1], server), len(plan))
        for invalid in (plan[1:], plan + plan[:1], [dict(plan[0], site=["changed.go", 0, 0]), *plan[1:]]):
            with self.assertRaises(ValueError):
                verify_contrast(invalid, server)
        http = next(r for r in plan if r["evidence"] == "contrast-c" and r["kind"] == "unused")
        self.assertEqual(http["fallbackFlags"], ["-UCURL_DISABLE_HTTP"])
        without = [{key: val for key, val in request.items() if key != "fallbackFlags"} for request in plan]
        with self.assertRaises(ValueError):
            verify_contrast(without, server)
        if self.data["contrastRequests"]:
            self.assertEqual(self.data["contrastRequests"], len(plan))

    def test_self_contained_presentation(self):
        page = chinese(self.data)
        payload = json.loads(re.search(r'<script id="rows" type="application/json">(.*?)</script>', page)[1])
        self.assertEqual(len(payload), 27)
        portable = json.loads(canonical(self.data))
        self.assertEqual(chinese(portable), page)
        self.assertEqual(english(portable), english(self.data))
        if "conditions" in self.data["auxiliary"]:
            self.assertIn("C 条件编译对照", page)
            self.assertIn("C compilation settings", english(self.data))
            self.assertEqual(self.data["auxiliary"]["conditions"]["requests"], 30)
        self.assertNotIn("<script src", page)
        self.assertNotIn("file://", page)
        self.assertNotIn(str(self.bench), english(self.data))
        self.assertNotIn(str(self.bench), page)
        for name, profile in self.data["profiles"].items():
            row = payload[self.data["languages"][name]]
            self.assertEqual(len(row["cases"]), profile["real"]["pairs"] + profile["fixture"]["pairs"])

    def test_import_preserves_raw_failures(self):
        server = self.data["server"]["sha256"]
        row = observation(serverSha256=server, expected=[], reply={"locations": []})
        bad = dict(row, mode="preload", reply={"error": "withheld message"})
        with TemporaryDirectory() as tmp:
            path = Path(tmp) / "replies.jsonl"
            path.write_bytes(canonical(row) + b"\n" + canonical(bad) + b"\n")
            data = read_wave(SOURCE, [path], results=RESULTS)
            self.assertIn(sha256(path.read_bytes()).hexdigest(), data["additionalSha256"])
            self.assertNotIn(b"withheld message", canonical(data))
            self.assertEqual(data["totals"]["real"]["pairs"], self.data["totals"]["real"]["pairs"] + 1)
            self.assertEqual(data["totals"]["real"]["exactPairs"], self.data["totals"]["real"]["exactPairs"])


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--source", type=Path, default=SOURCE, required=SOURCE is None)
    parser.add_argument("--results", type=Path, default=RESULTS)
    args = parser.parse_args()
    SOURCE, RESULTS = args.source, args.results
    unittest.main(argv=["test_depth.py"])
