import json
import tempfile
import time
import unittest
from pathlib import Path
from types import SimpleNamespace

from large import CASES, declaration, errors_at, flags_for, initialize, inputs, jump, open_body, type_errors
from large_audit import candidates
from large_native_sessions import Group, measure
from large_check import BASE, check_audit, check_cold, load
from single_memory import fingerprint, locations, navigate, verify_edits, verify_references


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

    def test_configured_references_preserve_the_full_cpp_sample(self):
        case = CASES["cpp"]
        expected = json.loads(Path(__file__).with_name("additional_spans.json").read_text())["cpp"]
        row = next(r for r in load(BASE / "audit.jsonl") if r["project"] == "cpp")
        spans = sorted(p["at"] + [p["at"][1], p["at"][2] + len(case["symbol"])]
                       for p in row["points"] if p["expected"])
        self.assertEqual(fingerprint(spans), {k: expected[k] for k in ("count", "sha256")})
        inactive = case["inactive"]["configured"]
        active = [s for s in spans if s[:3] not in inactive]
        self.assertEqual((len(spans), len(active), len(inactive)), (10, 8, 2))
        self.assertEqual(fingerprint(active), case["configuredReferences"])

    def test_edits_query_the_prototype_and_reject_inactive_references(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory).resolve()
            case = dict(caller="use.cc", target="body.cc", declaration="api.h",
                        callLine=1, defLine=1, declLine=1, symbol="shade", original="shade(1)")
            (root / "use.cc").write_text("shade(1)")
            (root / "api.h").write_text("int shade(int value);")
            (root / "body.cc").write_text("int shade(int v){return v;}")
            data = inputs(root, case)
            pos = data[3]["position"]
            hit = {"uri": data[3]["textDocument"]["uri"],
                   "range": {"start": pos, "end": {**pos, "character": 5}}}
            inactive = {**hit, "uri": (root / "off.cc").as_uri()}

            def ask(method, params, limit):
                if method == "oneLsp/status":
                    return dict(loaded=3, processMemory=dict(rssBytes=1, goLastGCLiveBytes=1, gcCycles=1))
                self.assertEqual(method, "textDocument/references")
                self.assertEqual(params["textDocument"]["uri"], (root / "api.h").as_uri())
                return next(responses)

            client = SimpleNamespace(root=root, ask=ask, latest={}, send=lambda **msg: None)
            check = dict(at=["off.cc", 1, 1], checks=0, hits=0)
            row = dict(loaded=3, inactiveReferences=[check])
            responses = iter([[hit], [], [hit]])
            verify_edits(client, row, case, data, 1)
            self.assertEqual((check["checks"], check["hits"]), (3, 0))
            responses = iter([[hit], [inactive], [hit]])
            with self.assertRaisesRegex(AssertionError, "inactive reference"):
                verify_edits(client, row, case, data, 1)
            self.assertEqual(check["hits"], 1)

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

    def test_distinct_definition_and_declaration_are_exact(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory).resolve()
            case = dict(caller="use.cc", target="body.cc", declaration="api.h",
                        callLine=1, defLine=1, declLine=1, symbol="shade",
                        language="cpp", original="shade(1)", mutant='shade("bad")')
            (root / "use.cc").write_text("int f() { return /* 🚲 */ shade(1); }")
            (root / "api.h").write_text("int shade(int value);")
            (root / "body.cc").write_text("/* 🚲 */ int shade(int v) {return v;}")
            data = inputs(root, case)
            use, body = data[3:]
            _, header = declaration(root, case, data)
            self.assertEqual(body["position"], {"line": 0, "character": 13})
            self.assertEqual(header["position"], {"line": 0, "character": 4})
            log, replies = [], {}
            client = SimpleNamespace(root=root, send=lambda **msg: log.append(msg),
                                     ask=lambda method, point, limit: replies.get(method))
            open_body(client, case, data)
            self.assertEqual(log[0]["params"]["textDocument"]["uri"], (root / "body.cc").as_uri())

            def location(point):
                return {"uri": point["textDocument"]["uri"], "range": {"start": point["position"]}}

            for method, expected, wrong in [("definition", body, header), ("declaration", header, body)]:
                key = "textDocument/" + method
                good = location(expected)
                for reply in (None, [location(wrong)], [good, good], [good, location(wrong)]):
                    replies[key] = reply
                    self.assertFalse(jump(client, use, expected, method, evidence=[]))
                replies[key] = [{"targetUri": good["uri"], "targetSelectionRange": good["range"]}]
                self.assertTrue(jump(client, use, expected, method, evidence=[]))
                replies[key] = [{"uri": good["uri"], "range": {"start": {"line": 0, "character": 0},
                                  "end": {"line": 0, "character": 90}}}]
                self.assertFalse(jump(client, use, expected, method, evidence=[]))

    def test_shared_flags_and_pinned_callers(self):
        for name in ("c", "cpp"):
            case = CASES[name]
            for profile in ("default", "configured"):
                requests = []
                for side in ("one", "native"):
                    client = SimpleNamespace(root=Path("/project"), folder={}, send=lambda **msg: None,
                                             ask=lambda op, params, limit: requests.append(params))
                    initialize(client, case["language"], side, "onDemand", flags=flags_for(case, profile))
                first, second = [p["initializationOptions"]["fallbackFlags"] for p in requests]
                self.assertEqual(first, second)
                self.assertIn("-I/project", first)
                for flag in case["featureFlags"]:
                    self.assertEqual(flag in first, profile == "configured")
            self.assertNotEqual(case["target"], case["declaration"])

    def test_current_cold_requires_six_bodies_and_a_prototype(self):
        row = next(r for r in load(BASE.parent / "parity-batch-1/cold.jsonl") if r["project"] == "c")
        case = CASES["c"]
        header, body = ["lib/warnless.h", 40, 5], ["lib/warnless.c", 129, 5]
        row["declarationHit"] = True
        row["navigation"] = {"caller": ["lib/escape.c", 196, 17], "definition": body,
                             "declaration": header, "openedBody": True, "profile": "configured",
                             "flags": flags_for(case, "configured"), "definitions": [[body]] * 6,
                             "declarations": [[header]], "references": [["lib/escape.c", 196, 17]]}
        for side in ("one", "native"):
            row["side"] = side
            opts = dict(strict=True, projects=["c"], side=side, current=True)
            check_cold([row], **opts)
            for key, wrong in [("definitions", [[header]] * 6), ("declarations", [[body]]),
                               ("caller", ["lib/escape.c", 196, 18])]:
                corrupt = dict(row, navigation={**row["navigation"], key: wrong})
                with self.assertRaises(ValueError):
                    check_cold([corrupt], **opts)

    def test_audit_rejects_header_only_f12_and_inactive_hits(self):
        row = next(r for r in load(BASE.parent / "parity-batch-1/audit.jsonl") if r["project"] == "c")
        case = CASES["c"]
        header, body = ["lib/warnless.h", 40, 5], ["lib/warnless.c", 129, 5]
        row.update(revision=case["revision"], positive=[4, 4, 4], negative=[7, 0, 0],
                   positiveDeclarations=4, negativeDeclarations=0, returnedLocations=[])
        row["navigation"] = {"caller": ["lib/escape.c", 196, 17], "definition": body,
                             "declaration": header, "openedBody": True, "profile": "default",
                             "flags": flags_for(case, "default")}
        for point in row["points"]:
            active = point["at"] not in case["inactive"]["default"]
            point.update(active=active, expected=active, definition=active, declaration=active,
                         reverse=active, definitionTargets=[body] if active else [],
                         declarationTargets=[header] if active else [])
            if active:
                row["returnedLocations"].append(point["at"])
        opts = dict(strict=True, projects=["c"], current=True)
        check_audit([row], **opts)
        for active in (False, True):
            point = next(p for p in row["points"] if p["active"] == active)
            point["definitionTargets"] = [header]
            with self.assertRaisesRegex(ValueError, "wrong definition"):
                check_audit([row], **opts)
            point["definitionTargets"] = [body] if active else []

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
