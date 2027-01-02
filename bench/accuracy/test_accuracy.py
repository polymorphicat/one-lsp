"""Offline checks. No project checkout, editor, toolchain, or language server is used."""
import json
from pathlib import Path
from tempfile import TemporaryDirectory
import unittest
from unittest.mock import Mock, patch

from plan import audit, candidates, generated_or_constrained, rejected
from probes import Probe, PROJECTS, normalized, point
from run import first_references, pair, validate
from score import metric, summarize
from projects import native_options, one_options, select


def reply(*locations, **flags):
    return {"locations": list(locations), **flags}


def query():
    return {"path": "caller.py", "line": 0, "character": 5, "symbol": "go",
            "definition": {"path": "lib.py", "line": 1, "character": 4}}


class SerialQueries(unittest.TestCase):
    def test_timed_replay_checks_ends_without_changing_untimed_replies(self):
        client = Mock()
        client.request.side_effect = [reply(ranges=[["a", 1, 2, 1, end]]) for end in [3, 5]]
        row = pair(client, {}, 4, [])
        self.assertNotEqual(row["definition"]["rangesSha256"], row["references"]["rangesSha256"])
        self.assertNotIn("ranges", row["definition"])
        client.request.side_effect = [reply(), reply()]
        self.assertEqual(pair(client, {}, 4), {"definition": reply(), "references": reply()})

    def test_references_only_has_no_paired_definition(self):
        client = Mock()
        client.request.return_value = reply(ranges=[["caller.ts", 1, 2, 1, 5]])
        timings = []
        row = pair(client, {}, 12, timings, references_only=True)
        client.request.assert_called_once_with("references", {}, 12, include_ranges=True)
        self.assertEqual(list(row), ["references"])
        self.assertEqual(list(timings[0]), ["references"])
        self.assertIn("rangesSha256", row["references"])

    def test_first_reference_counts_wait_and_retries_only_missing_anchor(self):
        client = Mock()
        valid = reply(("caller.py", 0, 5))
        client.request.side_effect = [reply(), valid]
        log = {"requestMs": []}
        with patch("run.time.monotonic", side_effect=[0, 0, 0, 1, 1, 1.3, 1.3, 2, 2]), patch("run.time.sleep") as nap:
            self.assertEqual(first_references(client, query(), {}, 10, log), {"references": valid})
        self.assertEqual(log["requestMs"], [{"references": 2000}])
        self.assertEqual([a["ready"] for a in log["firstAttempts"]], [False, True])
        self.assertEqual([c.args[0] for c in client.request.call_args_list], ["references"] * 2)
        nap.assert_called_once_with(0.30)

    def test_timings_preserve_answer_order_and_errors(self):
        client = Mock()
        client.request.side_effect = [reply(), reply(error="timeout")]
        timings = []
        with patch("run.time.monotonic", side_effect=[1, 1.25, 2, 6]):
            row = pair(client, {}, 4, timings)
        self.assertEqual(row, {"definition": reply(), "references": reply(error="timeout")})
        self.assertEqual(timings, [{"definition": 250, "references": 4000}])
        self.assertEqual([call.args[0] for call in client.request.call_args_list], list(row))


class Locations(unittest.TestCase):
    def test_selection_and_location_use_repository_relative_utf16_starts(self):
        root = Path("/repo")
        start = {"line": 1, "character": 7}
        results = [
            {"uri": "file:///repo/a%20b.py", "range": {"start": start, "end": start}},
            {"targetUri": "file://localhost/repo/a%20b.py",
             "targetSelectionRange": {"start": start, "end": start},
             "targetRange": {"start": {"line": 1, "character": 0}, "end": start}},
            {"uri": "file:///repo/a%20b.py", "range": {"start": dict(start, line=4), "end": dict(start, line=4)}},
        ]
        self.assertEqual(normalized(root, results), {
            "locations": [("a b.py", 1, 7), ("a b.py", 4, 7)],
            "external": 0, "malformed": 0, "duplicates": 1,
        })
        self.assertEqual(normalized(root, results[0])["locations"], [("a b.py", 1, 7)])
        self.assertEqual(normalized(root, None)["locations"], [])

    def test_external_malformed_and_traversal_are_not_repo_locations(self):
        span = {"start": {"line": 2, "character": 3}, "end": {"line": 2, "character": 4}}
        items = [{"uri": uri, "range": span} for uri in (
            "file:///repo2/y", "file://remote/repo/x", "https://host/repo/y",
            "file:///repo/%2e%2e/secrets",
        )] + [None, {"uri": "file:///repo/x", "range": {"start": {"line": -1, "character": 0}}}]
        self.assertEqual(normalized(Path("/repo"), items), {
            "locations": [], "external": 4, "malformed": 2, "duplicates": 0,
        })

    def test_invalid_response_cannot_pass_for_null(self):
        from probes import validate_response
        base = {"jsonrpc": "2.0", "id": 1}
        validate_response({**base, "result": None})
        valid = {"code": -32003, "message": "test"}
        validate_response({**base, "error": valid})
        for patch in ({}, {"error": {}}, {"error": None}, {"result": None, "error": valid},
                      {"id": True, "result": []}, {"jsonrpc": "1.0", "result": []}):
            with self.assertRaises(ValueError):
                validate_response({**base, **patch})

    def test_reference_timeout_cancels_exact_request(self):
        client = Mock(serial=29)
        client.ask.side_effect = TimeoutError()
        target = point(Path("/repo"), query())
        result = Probe.request(client, "references", target, 4)
        self.assertEqual(result, reply(error="timeout"))
        client.ask.assert_called_once_with(
            "textDocument/references", dict(target, context={"includeDeclaration": False}), 4)
        client.send.assert_called_once_with(method="$/cancelRequest", params={"id": 29})
        self.assertNotIn("context", target)

    def test_rpc_errors_keep_only_the_code(self):
        client = Mock(last_error={"code": -32800, "message": "local details"})
        self.assertEqual(Probe.request(client, "definition", {}, 1), reply(error="rpc", code=-32800))
        client.send.assert_not_called()


class Sampling(unittest.TestCase):
    def test_profile_subsets_preserve_order_and_do_not_share_options(self):
        self.assertEqual(list(select(["py", "rs"])), ["py", "rs"])
        self.assertEqual(select([]), {})
        with self.assertRaises(KeyError):
            select(["unknown"])
        self.assertNotIn("cargo", one_options(["go", "typescript"]))
        self.assertEqual(one_options(["rust"])["cfg"], native_options("rs")["cfg"])
        self.assertTrue(one_options(["go", "rust"])["cargo"]["allTargets"])
        self.assertEqual(one_options(["go", "rust"])["cargo"]["cfgs"], native_options("rs")["cargo"]["cfgs"])
        self.assertEqual(one_options(["rust"])["cargo"]["allFeatures"], native_options("rs")["cargo"]["allFeatures"])
        native_options("rs")["cargo"]["allFeatures"] = False
        self.assertTrue(native_options("rs")["cargo"]["allFeatures"])

    def test_explicit_preload_survives_the_default_profile(self):
        from unittest.mock import patch
        from probes import Client
        probe = object.__new__(Probe)
        probe.native_key, probe.lang = None, "rust"
        params = {"initializationOptions": {"indexMode": "preload", "disableIndexCache": True}}
        with patch.object(Client, "ask"):
            probe.ask("initialize", params)
        options = params["initializationOptions"]
        self.assertEqual(options["indexMode"], "preload")
        self.assertTrue(options["disableIndexCache"])
        self.assertTrue(options["cargo"]["allFeatures"])

    def test_new_profiles_disable_build_and_third_party_setup(self):
        command = PROJECTS["zig"]["native"]
        self.assertEqual(command[:2], ["env", "PATH=/dev/null"])
        self.assertFalse(native_options("zig")["enable_build_on_save"])
        self.assertFalse(json.loads(Path(command[-1]).read_text())["enable_build_on_save"])
        config = Path(PROJECTS["lua"]["native"][-1].removeprefix("--configpath="))
        self.assertEqual(json.loads(config.read_text())["workspace.checkThirdParty"], "Disable")
        self.assertIn("--suppress-analytics", PROJECTS["dart"]["native"])

    def test_seeded_candidates_follow_lexical_rules_and_utf16_offsets(self):
        with TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "django").mkdir()
            (root / "django/a.py").write_text("def hello():\n  # skip()\n'🐱' go()\nabc()\n", encoding="utf-8")
            first = sorted(candidates(root, "py", 9))
            self.assertEqual(first, sorted(candidates(root, "py", 9)))
            self.assertNotEqual(first, sorted(candidates(root, "py", 10)))
            self.assertEqual(sorted(x[1:] for x in first),
                             [("django/a.py", 2, 5, "go"), ("django/a.py", 3, 0, "abc")])

    def test_seed_audit_detects_reordered_and_out_of_sample_calls(self):
        with TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "django").mkdir()
            (root / "django/a.py").write_text("first()\nsecond()\nthird()", encoding="utf-8")
            ordered = [dict(zip(("path", "line", "character", "symbol"), candidate[1:]))
                       for candidate in sorted(candidates(root, "py", 21))]
            plan = {"queries": [ordered[0], ordered[2]], "seed": 21, "rejected": {"external": 1},
                    "requested": 2, "limit": 3}
            self.assertEqual(audit(root, "py", plan), 3)
            with self.assertRaises(ValueError):
                audit(root, "py", dict(plan, queries=list(reversed(plan["queries"]))))
            with self.assertRaises(ValueError):
                audit(root, "py", dict(plan, rejected={}))

    def test_go_skips_generated_and_target_specific_sources(self):
        def skipped(file, text="package example"):
            return generated_or_constrained(Path(file), text, {"windows", "arm64"})
        self.assertFalse(skipped("code_test.go"))
        self.assertTrue(skipped("platform_windows_test.go"))
        self.assertTrue(skipped("platform_arm64.go"))
        self.assertTrue(skipped("x.go", "//go:build foo"))
        self.assertTrue(skipped("x.go", "// +build foo"))
        self.assertTrue(skipped("x.go", "// Code generated by X. DO NOT EDIT."))

    def test_plan_admits_unique_cross_file_targets_only(self):
        target = ("lib.py", 1, 4)
        other = ("other.py", 1, 4)
        self.assertIsNone(rejected(reply(target), "caller.py", set()))
        for data, reason in (
            (reply(error="timeout"), "timeout"), (reply(malformed=1), "malformed"),
            (reply(external=1), "external"), (reply(), "unresolved"),
            (reply(target, other), "ambiguous"), (reply(("caller.py", 3, 4)), "sameFile"),
            (reply(target), "duplicate"),
        ):
            with self.subTest(reason=reason):
                self.assertEqual(rejected(data, "caller.py", {target}), reason)

    def test_plan_replay_refuses_stale_inputs_and_untrusted_paths(self):
        plan = dict(PROJECTS["py"], requested=1, queries=[query()])
        with TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "caller.py").write_text("'🐱' go()", encoding="utf-8")
            (root / "lib.py").write_text("\ndef go(): pass", encoding="utf-8")
            self.assertEqual(len(validate(root, "py", plan)), 64)
            (root / "caller.py").write_text("     changed()", encoding="utf-8")
            with self.assertRaisesRegex(ValueError, "caller"):
                validate(root, "py", plan)
            plan["queries"][0]["path"] = "../outside.py"
            with self.assertRaisesRegex(ValueError, "relative"):
                validate(root, "py", plan)


class Scores(unittest.TestCase):
    def test_missing_extra_wrong_and_duplicate_locations_are_scored_per_query(self):
        a, b, c = ("caller.py", 0, 5), ("caller.py", 2, 5), ("lib.py", 0, 4)
        control = [reply(a, b), reply(c), reply(a)]
        candidate = [reply(a, c, c), reply(a), reply(a)]
        row = self.score(control, candidate)
        self.assertEqual((row["expected"], row["returned"], row["matched"]), (4, 4, 2))
        self.assertEqual((row["precision"], row["recall"], row["exact"]), (0.5, 0.5, 1))
        self.assertEqual(row["hit"], 2)
        other = self.score(control, candidate, other_files=True)
        self.assertEqual((other["expected"], other["returned"], other["matched"]), (1, 1, 0))

    def test_macro_recall_weights_each_nonempty_symbol_equally(self):
        common = [("caller.py", i, 0) for i in range(9)]
        row = self.score([reply(*common), reply(common[0]), reply()],
                         [reply(*common), reply(), reply()])
        self.assertEqual((row["recall"], row["macroRecall"]), (0.9, 0.5))

    def test_timeout_and_empty_sets_do_not_create_credit(self):
        a = ("caller.py", 0, 5)
        native = [reply(a), reply(), reply(error="timeout"), reply(malformed=1)]
        one = [reply(error="timeout"), reply(), reply(a), reply(a)]
        row = self.score(native, one)
        self.assertEqual((row["scored"], row["expected"], row["returned"]), (2, 1, 0))
        self.assertEqual((row["precision"], row["recall"]), (None, 0.0))
        self.assertEqual((row["exact"], row["exactNonempty"], row["hit"]), (1, 0, 0))
        self.assertEqual((row["nativeTimeouts"], row["oneTimeouts"], row["nativeMalformed"]), (1, 1, 1))
        self.assertIsNone(self.score([reply()], [reply()])["recall"])

    def test_mismatched_plans_or_truncated_replies_cannot_be_averaged(self):
        run = {"planSha256": "a", "sourceSha256": "b", "timeout": 90}
        for key in run:
            with self.subTest(key=key), self.assertRaisesRegex(ValueError, key):
                summarize({}, run, dict(run, **{key: None}))
        with self.assertRaises(ValueError):
            self.score([reply(), reply()], [reply()])

    @staticmethod
    def score(reference, actual, other_files=False):
        return metric({"queries": [query()] * len(reference)},
                      [{"references": r} for r in reference],
                      [{"references": r} for r in actual], "references", other_files)


if __name__ == "__main__":
    unittest.main()
