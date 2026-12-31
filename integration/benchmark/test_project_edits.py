import json
from pathlib import Path
import tempfile
import unittest

from edit_results import read_runs, samples, strict_one, summary
from project_edits import HERE, PROJECTS, NATIVE, apply, changed_gaps, mutation, check_items, validate_cases


def edit(a, b, text=" "):
    return {"range": {"start": {"line": 0, "character": a}, "end": {"line": 0, "character": b}},
            "newText": text}


class EditProtocolTest(unittest.TestCase):
    def test_utf16_and_crlf(self):
        source = '😀f( a,b )\r\n'
        replaced, pos = mutation(source, {"line": 1, "from": "a,b", "to": "a,β§"}, True)
        self.assertEqual(replaced, '😀f( a,β )\r\n')
        self.assertEqual(pos, {"line": 0, "character": 8})
        self.assertEqual(apply(source, [edit(8, 9, ""), edit(4, 5, ""), edit(7, 7)]), "😀f(a, b)\r\n")
        whole = edit(0, 0, "rewritten")
        whole["range"]["end"] = dict(line=2147483647, character=2147483647)
        self.assertEqual(apply(source, [whole]), "rewritten")
        for changes in ([edit(1, 3)], [edit(0, 4), edit(3, 4)], [edit(8, 7)], [edit(0, 42)]):
            with self.assertRaises(ValueError):
                apply(source, changes)

    def test_alignment_after_native_line_wrapping(self):
        result = changed_gaps("a = b\nf(x, y)", "a=b\nf(x,    y)",
                              "a =\n   b\nf(x, y)", "a =\n   b\nf(x,    y)")
        self.assertEqual(result, {1: True, 2: True, 7: False})
        self.assertIsNone(changed_gaps("x=y", "x =y", "x = y", "x = z"))

    def test_indentation_is_independent_of_line_endings(self):
        clean, dirty = "a\r\n    b", "a\r\n b"
        self.assertEqual(changed_gaps(clean, dirty, clean, "a\n    b"), {1: True})
        self.assertEqual(changed_gaps(clean, dirty, clean, "a\n b"), {1: False})
        self.assertEqual(changed_gaps(clean, dirty, clean, "a\n\n    b"), {1: False})

    def test_sort_text_exact_names_and_negative_controls(self):
        items = [{"label": "length", "sortText": "a"}, {"label": "len()", "sortText": "0"}]
        case = {"want": "len", "also": ["length"], "absent": ["letters"]}
        check, _ = check_items({"items": items, "isIncomplete": True}, case)
        self.assertTrue(check["hit"])
        self.assertEqual(check["rank"], 1)
        chain = [{"label": "Unwrap().Header()"}]
        self.assertTrue(check_items(chain, {"want": "Unwrap().Header"})[0]["hit"])
        self.assertFalse(check_items(chain, {"want": "Unwrap"})[0]["hit"])
        for reply in ([], None, items[:-1], items + [{"label": "letters"}]):
            self.assertFalse(check_items(reply, case)[0]["hit"])

    def test_cases_have_independent_mutations(self):
        self.assertEqual(set(PROJECTS), set(NATIVE))
        for path in (HERE / "edit_cases").glob("*.json"):
            spec = json.loads(path.read_text())
            validate_cases(path.stem, spec)
            for case in spec["format"]:
                mutation(case["from"], dict(case, line=1))
            for case in spec["completion"]:
                mutation(case["from"], dict(case, line=1), True)

    def test_metrics_do_not_reward_empty_or_non_idempotent_replies(self):
        spec = {"format": [{"name": "indent"}], "completion": [{"name": "member"}]}
        reply = {"hit": True, "firstHit": True, "stable": True, "name": "member", "rank": 1, "warmMs": [3, 2, 4]}
        fmt = {"file": "a", "stable": True, "idempotent": True, "converged": True,
               "sameTokens": True, "edits": [{"name": "indent", "hit": True}], "warmMs": [3]}
        row = {"formatOffered": True, "side": "one", "maxProcesses": 1, "index": {"failed": 0},
               "firstHitMs": 10, "initMs": 9, "peakMiB": 23, "format": [fmt], "completion": [reply]}
        self.assertTrue(strict_one(row, spec))
        other = dict(row, side="native", completion=[dict(reply, hit=False)], format=[dict(fmt, idempotent=False)])
        self.assertFalse(strict_one(other, spec))
        results = summary("go", {"native": [other], "one": [row]}, spec)
        self.assertIsNone(results["one"]["warm"]["p50"])
        self.assertIsNone(results["native"]["formatMs"]["p50"])
        self.assertEqual(results["one"]["ownFormatMs"]["p50"], 3)
        self.assertEqual(samples(range(1, 21)), {"count":20, "p50":10.5, "p95":19})

    def test_incomplete_results_are_not_published(self):
        with tempfile.TemporaryDirectory() as tmp:
            report = Path(tmp) / "report.jsonl"
            report.touch()
            with self.assertRaisesRegex(ValueError, "missing observations"):
                read_runs(report, 1)

    def test_typing_probe_requires_each_prefix_in_order(self):
        spec = {"completion": [{"name": "receiver", "want": "get", "typing": True}], "format": []}
        row = {"maxProcesses": 1, "index": {"failed": 0}, "format": [], "completion": [
            dict(name="receiver", firstHit=True, hit=True, stable=True)]}
        self.assertFalse(strict_one(row, spec))
        for lengths in ([1, 3], [1, 2, 2], [1, 2, 3]):
            row["typing"] = [dict(name="receiver", target="get",
                                  steps=[dict(length=n, hit=True) for n in lengths])]
            self.assertEqual(strict_one(row, spec), lengths == [1, 2, 3])
        row["typing"][0]["steps"][1]["hit"] = False
        self.assertFalse(strict_one(row, spec))

    def test_edit_report_uses_server_versions(self):
        from edit_report import release_label
        groups = {"cpp": {"one": [{"serverVersion": "0.28.0"}], "baseline": [{}]}}
        self.assertEqual(release_label(groups, "one"), " 0.28.0")
        self.assertEqual(release_label(groups, "baseline"), "")
        for extra in [{}, {"serverVersion": "0.27.3"}]:
            groups["groovy"] = {"one": [extra]}
            with self.assertRaisesRegex(ValueError, "inconsistent"):
                release_label(groups, "one")

    def test_published_editing_matrix(self):
        from edit_report import render
        folder = HERE / "results" / "editing-linux-x64"
        paired, stress = folder / "project-edits.jsonl", folder / "edit-memory.jsonl"
        groups = read_runs(paired, 3)
        for lang in PROJECTS:
            spec = json.loads((HERE / "edit_cases" / (lang + ".json")).read_text())
            for row in groups[lang]["one"]:
                self.assertTrue(strict_one(row, spec), (lang, row["trial"]))
        report = render(paired, 3, stress=stress, extended=folder / "edit-memory-extended.jsonl")
        self.assertEqual(report.count('class="edit-detail"'), len(PROJECTS))
        self.assertEqual(report.count('<polyline '), len(PROJECTS) + 2)
        self.assertIn('id="edit-memory"', report)
        self.assertIn('id="navigation-history"', report)
        self.assertNotIn("{{DATA}}", report)
        self.assertNotIn("{{CURRENT_VERSION}}", report)
        self.assertNotIn("{{BASE_VERSION}}", report)
        self.assertNotIn("ONE LSP 0.25.0", report)
