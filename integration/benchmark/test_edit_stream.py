import sys
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

from bench import Client

from edit_stream import edits, revisit, signature
from project_edits import units


class EditStreamTest(unittest.TestCase):
    def test_unique_versions_and_cursor_after_each_character(self):
        fixtures = {
            "typescript": {
                126: "page.promiseIndexes.delete(index);",
                129: "page.cts.cancel();",
            },
            "javascript": {
                63: 'const aIdent = a.module ? a.module.identifier() : "";',
                282: "return this._children.getFromCache(getArray);",
                298: "if (!this._children.has(group)) {",
            },
        }
        for language, sites in fixtures.items():
            with self.subTest(language):
                lines = [""] * max(sites)
                for line, original in sites.items():
                    lines[line - 1] = "\t/* 😀 */ " + original
                stream = list(edits(language, "\r\n".join(lines)))
                self.assertEqual(len(stream), 100)
                self.assertEqual(len(set(src for _, _, src, _ in stream)), 100)
                previous = ""
                for target, length, source, point in stream:
                    line = source.split("\n")[point["line"]]
                    prefix = line.rsplit("(", 1)[0]
                    self.assertTrue(prefix.endswith("." + target[:length]))
                    self.assertEqual(point["character"], units(prefix))
                    if length > 1:
                        self.assertEqual(prefix[:-1], previous)
                    previous = prefix

    def test_unexpected_source_stops_the_run(self):
        with self.assertRaises(ValueError):
            next(edits("typescript", "\n" * 130))

    def test_compare_replies_and_cold_ranks(self):
        stream = dict(steps=[dict(source="a", reply="b")])
        self.assertNotEqual(signature(stream), signature(dict(steps=[dict(source="a", reply="c")])))
        cold = dict(steps=[], completion=[dict(name="node", hit=True, rank=1, count=2)])
        expected = signature(cold)
        cold["completion"][0]["rank"] = 2
        self.assertNotEqual(expected, signature(cold))

    def test_revisit_order_and_repeat_count(self):
        probes = [{"want": name} for name in ("promiseIndexes", "CancellationTokenSource", "cancel")]
        row = {"completion": []}
        spec = {"completion": probes}
        with patch("edit_stream.complete", return_value={"name": "probe", "warmMs": [1] * 5}) as complete:
            revisit(None, spec, row, 2)
            self.assertEqual([(c.args[1], c.args[2]) for c in complete.call_args_list],
                             [(p, 5) for p in probes] * 2)
            self.assertEqual([r["cycle"] for r in row["completion"]], [1, 1, 1, 2, 2, 2])
            with self.assertRaises(ValueError):
                revisit(None, {"completion": probes[::-1]}, row, 1)

    def test_latency_only_session_has_no_sampler(self):
        with tempfile.TemporaryDirectory() as work, tempfile.TemporaryFile() as log, patch("bench.Sample") as sampler:
            c = Client([sys.executable, "-c", "pass"], Path(work), log, monitor=False)
            try:
                self.assertIsNone(c.sample)
            finally:
                c.close()
            sampler.assert_not_called()
            self.assertIsNotNone(c.proc.returncode)
