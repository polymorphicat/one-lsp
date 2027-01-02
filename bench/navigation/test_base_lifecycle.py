"""Offline checks for the original-language lifecycle fixtures and report."""
import contextlib
import io
import json
from pathlib import Path
import re
import sqlite3
import sys
from tempfile import TemporaryDirectory
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parent))
import verify_base_lifecycle as base
from navigation.sources import prefix
from navigation.verify_lifecycle import LANGUAGES


class BaseOracles(unittest.TestCase):
    def test_each_fixture_has_a_real_negative_and_an_unaffected_repeated_use(self):
        self.assertEqual(len(base.CASES), 17)
        self.assertEqual(len(set(base.CASES) | set(LANGUAGES)), 27)
        fingerprints = set()
        for language in base.CASES:
            with self.subTest(language=language):
                b = base.BaseBinding(language)
                p = b.project
                fingerprints.add(p.digest)
                self.assertEqual(p.languages, (language,))
                self.assertEqual(len(p.files), 2)
                self.assertEqual(b.expected(False, False), (["target"], ["call", "other"]))
                self.assertEqual(b.expected(True, True), ([], ["other", "target"]))
                self.assertEqual(b.span("call", 2), b.span("call", 0))
                self.assertEqual(b.span("target", 2)[1], b.span("target", 0)[1] + 2)
                for tag in ("target", "call", "other"):
                    file, line, col, endline, endcol = b.span(tag, 0)
                    self.assertEqual(line, endline)
                    text = p.files[file].splitlines()[line]
                    self.assertEqual(prefix(text, endcol)[len(prefix(text, col)):], p.mutation.before)
                self.assertEqual(b.mutant.replace(p.mutation.after, p.mutation.before), p.files[b.caller])
                self.assertEqual(len(re.findall(r"\b" + p.mutation.before + r"\b", b.mutant)), 1)
        self.assertEqual(len(fingerprints), 17)

    def test_marker_column_counts_utf16_units(self):
        b = base.BaseBinding("python")
        text = b.project.files[b.caller].splitlines()[1]
        self.assertEqual(b.span("call", 0)[2], text.index("tint") + 1)

    def test_sqlite_oracle_rejects_missing_empty_duplicate_and_unexpected_rows(self):
        with TemporaryDirectory() as temp:
            file = Path(temp).resolve() / "index.sqlite3"
            with self.assertRaises(base.Failure):
                base.check_store(file, 4)
            self.assertFalse(file.exists())
            with contextlib.closing(sqlite3.connect(file)) as db:
                db.execute("CREATE TABLE records(key BLOB, value BLOB)")
                db.executemany("INSERT INTO records VALUES(?,?)", [(bytes([k]), b"data") for k in range(4)])
                db.commit()
                self.assertEqual(base.check_store(file, 4), {"quickCheck": True, "records": 4})
                with self.assertRaises(base.Failure):
                    base.check_store(file, 3)
                for sql in ("UPDATE records SET key=x'00'", "UPDATE records SET value=x''"):
                    db.execute(sql)
                    db.commit()
                    with self.assertRaises(base.Failure):
                        base.check_store(file, 4)
                    db.execute("DELETE FROM records")
                    db.executemany("INSERT INTO records VALUES(?,?)", [(bytes([k]), b"data") for k in range(4)])
                    db.commit()

    def test_failure_never_counts_as_an_empty_result_or_discloses_a_path(self):
        with TemporaryDirectory() as temp:
            path = Path(temp) / "summary.json"
            argv = ["probe", "--one-lsp", __file__, "--out", str(path),
                    "--languages", "go", "python", "--modes", "onDemand", "--rounds", "8"]
            capture = io.StringIO()
            with patch.object(sys, "argv", argv), patch.object(base, "lifecycle", side_effect=OSError(temp)), \
                    contextlib.redirect_stdout(capture):
                self.assertEqual(base.main(), 1)
            raw = path.read_text()
            self.assertNotIn(temp, raw + capture.getvalue())
            report = json.loads(raw)
            self.assertFalse(report["passed"])
            self.assertEqual([r["failure"] for r in report["runs"]], ["OSError", "OSError"])
            self.assertTrue(all(r["verifiedEmpty"] == 0 for r in report["runs"]))


if __name__ == "__main__":
    unittest.main()
