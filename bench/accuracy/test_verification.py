"""A fast wrong result or an incomplete response must not count as a hit."""
from copy import deepcopy
import unittest

from verification import (NEGATIVE, POSITIVE, assess, assess_outline, exact, mutation, reference_probes,
                          review_probes, roundtrip_probes, safe, shifted_starts)


class VerificationTest(unittest.TestCase):
    target = {"path": "types/api.ts", "line": 3, "character": 1}
    call = {"path": "call.ts", "definition": target, "symbol": "apply", "line": 1, "character": 7}

    def setUp(self):
        self.row = {k: {"locations": [["types/api.ts", 3, 1]]} for k in POSITIVE}
        self.row.update({k: {"locations": []} for k in NEGATIVE})

    def test_shifted_reference_starts_preserve_query_file_and_line(self):
        def rows(*positions):
            return [{"references": {"locations": sites}} for sites in positions]

        dot, name = ("caller.dart", 0, 2), ("caller.dart", 0, 3)
        self.assertEqual(shifted_starts(rows([dot]), rows([name])), 1)
        for candidate in [rows([dot, name]), rows([("other.dart", 0, 3)]),
                          rows([("caller.dart", 1, 3)]), rows([("caller.dart", 0, 4)])]:
            self.assertEqual(shifted_starts(rows([dot]), candidate), 0)
        self.assertEqual(shifted_starts(rows([dot], []), rows([], [name])), 0)
        broken = rows([dot])
        broken[0]["references"]["error"] = "timeout"
        self.assertEqual(shifted_starts(broken, rows([name])), 0)

    def test_outline_requires_exact_token_and_repeatable_body(self):
        # The target of an alias can have a different name than the use.
        base = {"name": "𝛂", "token": "𝛂", "selection": [[3, 1], [3, 3]],
                "extent": [[3, 0], [7, 1]]}
        row = {"path": self.target["path"], "initial": [base], "removed": 0,
               "restored": [deepcopy(base)]}
        valid = lambda r: assess_outline([self.call], [r])["passed"] == 1
        self.assertTrue(valid(row))
        for patch in ({"path": "unrelated.ts"}, {"removed": 1}, {"restored": []},
                      {"initial": [], "restored": []},
                      {"initial": [base, base], "restored": [base, base]}):
            self.assertFalse(valid({**row, **patch}))
        for patch in ({"extent": base["selection"]}, {"extent": [[3, 2], [7, 1]]},
                      {"name": "member"}, {"token": "wrong"},
                      {"selection": [[3, 0], [3, 2]]}, {"selection": [[3, 1], [3, 2]]}):
            sym = {**base, **patch}
            self.assertFalse(valid({**row, "initial": [sym], "restored": [sym]}))
        with self.assertRaises(ValueError):
            assess_outline([self.call], [])

    def test_mutation_uses_utf16_not_bytes_or_first_occurrence(self):
        before = "apply\n'🌻';x.apply() // apply"
        result = mutation(before, self.call, 0)
        self.assertEqual(mutation(before, self.call, 0), result)
        self.assertTrue(result.startswith("apply\n'🌻';x.oneLspAbsent"))
        self.assertTrue(result.endswith("() // apply"))
        with self.assertRaises(ValueError):
            mutation(before.replace(".apply", ".other"), self.call, 0)

    def test_contextual_method_requires_the_single_surviving_declaration(self):
        from hashlib import sha256
        import json
        from pathlib import Path
        from verification import check_routes, edit_targets

        blob = (Path(__file__).parent / "second" / "ts.json").read_bytes()
        plan = json.loads(blob)
        digest = sha256(blob).hexdigest()
        expected = edit_targets(plan, digest)
        site = {"path": "src/vs/workbench/api/test/browser/extHostApiCommands.test.ts",
                "line": 1364, "character": 3}
        interface = {"path": "src/vs/workbench/services/userDataProfile/common/userDataProfile.ts",
                     "line": 125, "character": 1}
        self.assertEqual(expected, {(57, "removed"): interface, (93, "removed"): site, (93, "absent"): site})
        for bad in [dict(plan, revision="changed"), dict(plan, queries=plan["queries"][::-1])]:
            with self.assertRaises(ValueError):
                edit_targets(bad, digest)
        with self.assertRaises(ValueError):
            edit_targets(plan, "0" * 64)

        edited = {(0, step): site for step in NEGATIVE}
        target = [site["path"], site["line"], site["character"]]
        for step in NEGATIVE:
            self.row[step]["locations"] = [target]
        result = assess([self.call], [self.row], edited)
        self.assertEqual(result["assumingAllEditsEmpty"]["falseJump"], 2)
        self.assertEqual(result["exactAll"], 1)
        self.assertTrue(safe(result))
        self.assertEqual(check_routes([self.call], [self.row], [], edited), {"positive": 5, "negative": 0})
        other = ["elsewhere.ts", 3, 1]
        for step in NEGATIVE:
            for locations in ([], [other], [target, other], [other, target], [target, target]):
                row = {**self.row, step: {"locations": locations}}
                self.assertFalse(safe(assess([self.call], [row], edited)))
                with self.assertRaises(ValueError):
                    check_routes([self.call], [row], [], edited)

    def test_missing_is_not_success_and_does_not_hide_unstable_results(self):
        result = assess([self.call], [self.row])
        self.assertTrue(safe(result))
        self.assertEqual(result["exactAll"], 1)
        self.row["initial"]["locations"] = []
        self.assertFalse(safe(assess([self.call], [self.row])))
        for k in POSITIVE:
            self.row[k]["locations"] = []
        result = assess([self.call], [self.row])
        self.assertTrue(safe(result))
        self.assertEqual((result["unresolved"], result["exactAll"], result["total"]), (3, 0, 1))

    def test_no_wrong_locations_empty_errors_or_unscored_cases(self):
        for stage in (*POSITIVE, *NEGATIVE):
            for patch in ({"locations": [["elsewhere.ts", 3, 1]]},
                          {"locations": [["types/api.ts", 3, 2]]},
                          {"external": 1}, {"duplicates": 1}, {"malformed": 1}, {"error": "timeout"}):
                row = deepcopy(self.row)
                row[stage].update(patch)
                self.assertFalse(safe(assess([self.call], [row])), (stage, patch))
        with self.assertRaises(ValueError):
            assess([self.call], [])
        del self.row["absent"]
        with self.assertRaises(ValueError):
            assess([self.call], [self.row])

    def test_expected_destination_plus_another_definition_is_wrong(self):
        answer = self.row["initial"]
        answer["locations"].append(["types/other.ts", 3, 1])
        self.assertFalse(exact(answer, self.target))
        self.assertEqual(assess([self.call], [self.row])["wrong"], 1)
        self.assertFalse(exact({"locations": [], "error": "not implemented"}))

    def test_roundtrip_requires_the_caller_and_keeps_other_sites(self):
        caller = [self.call[k] for k in ("path", "line", "character")]
        other = ["second.ts", 1, 5]
        items = roundtrip_probes([self.call], [{"references": {"locations": [other, caller]}}])
        self.assertEqual(len(items), 2)
        self.assertEqual(items[0]["expected"], self.call["definition"])
        for bad in ({"locations": [other]}, {"locations": [caller], "malformed": 1},
                    {"locations": [caller], "duplicates": 1}, {"error": "timeout"}):
            with self.assertRaises(ValueError):
                roundtrip_probes([self.call], [{"references": bad}])

    def test_reverse_lookup_keeps_per_query_identity_and_counts_disagreement(self):
        native = [{"references": {"locations": [["a.py", 2, 0]]}}] * 2
        one = [{"references": {"locations": [["a.py", 2, 0], ["b.py", 3, 0]]}}] * 2
        probes = reference_probes([self.call, self.call], native, one)
        self.assertEqual([p["query"] for p in probes], [0, 1])
        rows = [{"probe": probes[0], "reply": self.row["initial"]},
                {"probe": probes[1], "reply": {"locations": [["other.py", 0, 0]]}}]
        counts = review_probes(probes, rows)
        self.assertEqual((counts["total"], counts["confirmed"], counts["different"]), (2, 1, 1))
        for bad in [rows[:-1], rows[::-1]]:
            with self.assertRaises(ValueError):
                review_probes(probes, bad)
        for label, value in (("empty", {}), ("errors", {"error": "rpc"}),
                             ("external", {"external": 1}), ("ambiguous", {"duplicates": 1})):
            rows[0]["reply"] = {"locations": [], **value}
            self.assertEqual(review_probes(probes, rows)[label], 1)

    def test_coverage_rejects_a_consistent_miss_or_a_wrong_module(self):
        from verification import check_routes, strict_module_paths
        no_hit = {"locations": []}
        replies = [{"definition": no_hit}]
        external = strict_module_paths([self.call], replies)
        self.assertEqual(external, [0])
        with self.assertRaises(ValueError):
            check_routes([self.call], [self.row], external)
        self.assertEqual(check_routes([self.call], [self.row], []), {"positive": 3, "negative": 2})
        missing = {stage: no_hit for stage in self.row}
        self.assertTrue(safe(assess([self.call], [missing])))
        with self.assertRaises(ValueError):
            check_routes([self.call], [missing], [])
        self.assertEqual(check_routes([self.call], [missing], external), {"positive": 0, "negative": 5})
        with self.assertRaises(ValueError):
            strict_module_paths([self.call], [{"definition": {"locations": [["wrong.lua", 0, 0]]}}])

    def test_lua_wrapper_requires_independent_manifest_evidence(self):
        from lua_modules import module_evidence
        from pathlib import Path
        from tempfile import TemporaryDirectory
        with TemporaryDirectory() as tmp:
            root = Path(tmp)
            query = {"path": "client.lua", "definition": {"path": "tools/api.lua"}, "line": 1, "character": 9}
            (root / "client.lua").write_text('local x = require "api"\nreturn x.run()')
            with self.assertRaises(ValueError):
                module_evidence(root, query)
            (root / "demo.rockspec").write_text('["tools.api"] = "tools/api.lua",')
            self.assertEqual(module_evidence(root, query)["mappedName"], "tools.api")
            (root / "api.lua").touch()
            with self.assertRaises(ValueError):
                module_evidence(root, query)
