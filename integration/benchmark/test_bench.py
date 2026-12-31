import unittest

from bench import matches, point
from fixtures import CASES
from report import check_one, summarize


class ProtocolTest(unittest.TestCase):
    def test_exact_destination(self):
        pos = point("file:///test%20repo/math.go", "func Scale()", "Scale")
        right = {"start": {"line": 0, "character": 5}, "end": {"line": 0, "character": 10}}
        self.assertTrue(
            matches([{"targetUri": "file:///test%20repo/math.go", "targetSelectionRange": right}], pos)
        )
        self.assertFalse(matches([{"uri": "file:///test%20repo/other.go", "range": right}], pos))
        self.assertFalse(
            matches(
                {
                    "uri": "file:///test%20repo/math.go",
                    "range": {"start": right["end"], "end": right["end"]},
                },
                pos,
            )
        )

    def test_edit_is_local(self):
        for lang, case in CASES.items():
            with self.subTest(lang=lang):
                self.assertEqual(case.code.count("7"), 1)
                self.assertNotEqual(case.broken(), case.code + "\n")
                self.assertIn(case.symbol, case.declaration)
                self.assertIn(case.symbol, case.code)

    def test_reject_missing_answers_and_child_processes(self):
        with self.assertRaisesRegex(ValueError, "unexpected child"):
            check_one([dict(side="one", trial=1, language="go", maxProcesses=2)])
        with self.assertRaisesRegex(ValueError, "missing firstDefinitionMs"):
            check_one([dict(side="one", trial=1, language="go", maxProcesses=1)])

    def test_each_checker_must_report_and_clear_the_injected_error(self):
        for language in ("typescript", "javascript", "java", "kotlin", "rust", "c", "cpp"):
            with self.subTest(language=language):
                row = dict(
                    side="one", trial=1, language=language, maxProcesses=1,
                    firstDefinitionMs=1, warmDefinitionMs=1, referencesMs=1,
                    probes=dict(hover=True, signatureHelp=True, documentHighlight=True,
                                selectionRange=True, documentSymbol=True),
                )
                if language == "rust":
                    row["analysis"] = {"engine": "rust-analyzer"}
                with self.assertRaisesRegex(ValueError, "missing errorMs"):
                    check_one([row])
                row["errorMs"] = 1
                with self.assertRaisesRegex(ValueError, "missing clearMs"):
                    check_one([row])
                row["clearMs"] = 1
                check_one([row])

    def test_missing_results_are_visible(self):
        data = [
            {"language": "go", "side": "one", "trial": 1, "firstDefinitionMs": 8},
            {"language": "go", "side": "one", "trial": 2, "definitionMiss": True},
        ]
        rows = "\n".join(summarize(data))
        self.assertIn("8.00 (1/2) / —", rows)
        with self.assertRaises(ValueError):
            list(summarize(data + data))
