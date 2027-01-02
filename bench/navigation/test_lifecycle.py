"""Offline tests for lifecycle oracles. No language server is started."""
import contextlib
import io
import json
from pathlib import Path
import sys
from tempfile import TemporaryDirectory
import unittest
from unittest.mock import AsyncMock, Mock, patch

sys.path.insert(0, str(Path(__file__).resolve().parent))
import verify_lifecycle as lifecycle
from verify_lifecycle import Binding, Failure, Workspace, cache_counts, check_memory, exact, memory_sample


class Oracles(unittest.TestCase):
    def test_every_negative_loses_only_the_selected_reverse_edge(self):
        self.assertEqual(len(set(lifecycle.LANGUAGES)), 10)
        for language in lifecycle.LANGUAGES:
            with self.subTest(language=language):
                b = Binding(language)
                targets, uses = b.expected(False, False)
                self.assertEqual(targets, [b.target])
                self.assertIn(b.call, uses)
                absent, survivors = b.expected(True, True)
                self.assertEqual(absent, [])
                self.assertEqual(set(survivors), set(uses) - {b.call} | {b.target})
                self.assertNotEqual(b.mutant, b.project.files[b.caller])
                self.assertEqual(b.span(b.call, 2), b.span(b.call, 0))

    def test_full_command_and_shifted_reverse_edges(self):
        ps = Binding("powershell")
        self.assertEqual(ps.span("call2", 1)[1:], (9, 0, 9, 10))
        hs = Binding("haskell")
        self.assertEqual(hs.span("signature", 2)[1:], (4, 0, 4, 4))
        self.assertEqual(hs.span("second", 2)[1:], (6, 0, 6, 4))

    def test_wrong_range_duplicate_external_and_bad_shapes(self):
        root = Path(__file__).resolve().parent
        start = {"line": 1, "character": 2}
        span = {"start": start, "end": {"line": 1, "character": 6}}
        hit = {"uri": (root / "a").as_uri(), "range": span}
        expected = [("a", 1, 2, 1, 6)]
        exact(root, [hit], expected, "references")
        exact(root, None, [], "definition")
        for bad in (hit, [hit, hit], [{**hit, "uri": (root.parent / "a").as_uri()}],
                    [{**hit, "range": {**span, "end": start}}], [None], [], [{"range": {}}]):
            with self.assertRaises(Failure):
                exact(root, bad, expected, "references")
        with self.assertRaises(Failure):
            exact(root, [{"uri": "file:///unrelated", "range": span}], [], "definition")

    def test_disk_counters_are_exact(self):
        cache = {"enabled": True, "errors": 0, "files": {"hits": 2, "misses": 1}, "writes": 1, "diskBytes": 8192}
        self.assertEqual(cache_counts({"cache": cache}, 2, 1, 1)["hits"], 2)
        for bad in ({"enabled": False}, {"errors": 1}, {"diskBytes": 0}, {"writes": 2},
                    {"files": {"hits": 3, "misses": 0}}):
            with self.assertRaises(Failure):
                cache_counts({"cache": {**cache, **bad}}, 2, 1, 1)

    def test_process_and_language_coverage_must_both_be_real(self):
        status = {"coverage": "complete", "failed": 0, "loaded": 3, "discovered": 3, "files": 3,
                  "memoryKind": "rss", "memoryBytes": 9, "processMemory": {"rssBytes": 9},
                  "indexMemory": {"sql": {"files": 3, "estimatedBytes": 4}}}
        self.assertEqual(memory_sample(status, "sql", 3), {"rssBytes": 9, "indexBytes": 4})
        for bad in ({"memoryKind": "goHeap"}, {"failed": 1}, {"files": 4}, {"processMemory": {"rssBytes": 0}},
                    {"indexMemory": {"sql": {"files": 1, "estimatedBytes": 4}}}):
            with self.assertRaises(Failure):
                memory_sample({**status, **bad}, "sql", 3)

    def test_repeated_edits_compare_matching_states_and_detect_drift_or_spikes(self):
        def series():
            return [[{"rssBytes": 100, "indexBytes": size} for size in (3000, 100)] for _ in range(8)]

        self.assertEqual(check_memory(series(), 50)["medianRssGrowthBytes"], 0)
        for key, value, rounds in (("rssBytes", 201, [3]), ("rssBytes", 151, [6, 7]), ("indexBytes", 1125, [7])):
            samples = series()
            for i in rounds:
                samples[i][1][key] = value
            with self.assertRaises(Failure):
                check_memory(samples, 50)
        with self.assertRaises(Failure):
            check_memory(series()[:7], 50)

    def test_failure_report_never_copies_local_exception_text(self):
        with TemporaryDirectory() as temp:
            path = Path(temp) / "out.json"
            args = ["probe", "--one-lsp", temp, "--out", str(path)]
            err = io.StringIO()
            with patch.object(sys, "argv", args), patch.object(lifecycle, "run", side_effect=OSError(temp)), \
                    contextlib.redirect_stderr(err):
                self.assertEqual(lifecycle.main(), 1)
            raw = path.read_text()
            self.assertNotIn(temp, raw + err.getvalue())
            self.assertFalse(json.loads(raw)["passed"])


class Transport(unittest.IsolatedAsyncioTestCase):
    async def test_rpc_errors_never_satisfy_a_negative(self):
        for code in ("timeout", "disconnected", -32601, 0):
            server = Mock()
            server.request = AsyncMock(return_value=Mock(error=code, result=None))
            view = Workspace(server, Path.cwd(), Binding("ruby"), {})
            with self.assertRaises(Failure):
                await view.verify(edited=True)
            self.assertEqual(server.request.call_args.args[-1], 10)


if __name__ == "__main__":
    unittest.main()
