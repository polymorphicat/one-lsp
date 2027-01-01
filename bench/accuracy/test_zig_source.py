"""Offline checks for the optional Zig source-only workspace."""
from hashlib import sha256
import json
from pathlib import Path
from tempfile import TemporaryDirectory
import unittest
from unittest.mock import patch

import zig_source as zig


CALL = ["src/main.zig", 1, 2]
TARGET = ["src/lib.zig", 3, 4]
QUERY = {"path": CALL[0], "line": 1, "character": 2,
         "definition": {"path": TARGET[0], "line": 3, "character": 4}}


def reply(*sites):
    return {"locations": list(sites), "malformed": 0, "external": 0, "duplicates": 0}


def row(*sites):
    return {"definition": reply(TARGET), "references": reply(CALL, *sites)}


class ZigSourceTest(unittest.TestCase):
    def test_positions_and_caller_exclusion(self):
        local = ["src/main.zig", 2, 3]
        left, right = ["src/lib.zig", 7, 8], ["src/lib.zig", 7, 9]
        result = zig.compare([QUERY], [row(left, local)], [row(right)], [CALL[0], TARGET[0]])
        self.assertEqual(result["references"], dict(native=3, one=2, matched=1, exact=0))
        self.assertEqual(result["otherFileReferences"], dict(native=1, one=1, matched=0, exact=0))
        self.assertEqual(result["differences"], [{"index": 0, "nativeOnly": [left, local], "oneOnly": [right]}])

    def test_reject_invalid_answers(self):
        for invalid in (row(TARGET), row(CALL), row(["other.zig", 0, 0]), row([TARGET[0], -1, 0]),
                        dict(row(), definition=reply(CALL)), dict(row(), references=reply()),
                        dict(row(), references={"error": "timeout"})):
            with self.subTest(invalid=invalid), self.assertRaises(ValueError):
                zig.compare([QUERY], [row()], [invalid], [CALL[0], TARGET[0]])
        with self.assertRaises(ValueError):
            zig.compare([QUERY], [row()], [], [CALL[0], TARGET[0]])

    def test_offline_identity_and_recomputation(self):
        files = {p: "0" * 64 for p in [CALL[0], TARGET[0], *(f"src/{i}.zig" for i in range(39))]}
        digest = sha256(json.dumps(files, sort_keys=True).encode()).hexdigest()
        one = {"version": "test", "sha256": "1" * 64}
        with TemporaryDirectory() as temp, patch.object(zig, "SOURCE", digest), patch.object(zig, "HERE", Path(temp)):
            root = Path(temp)
            for seed, name in enumerate(zig.PLANS):
                (root / name).mkdir()
                plan = json.dumps({"revision": "test", "seed": seed, "queries": [QUERY]}).encode()
                (root / name / "zig.json").write_bytes(plan)
                trace = {"planSha256": sha256(plan).hexdigest(), "opened": sorted(files), "manifest": files,
                         "native": {"version": zig.VERSION, "sha256": "2" * 64}, "one": one,
                         "replies": {"native": [row()], "one": [row()]}}
                raw = zig.archive(trace)
                self.assertEqual(raw, zig.archive({**trace, "manifest": dict(reversed(files.items()))}))
                (root / f"{name}.json.gz").write_bytes(raw)
                summary = zig.summary(raw, plan, one)
                (root / f"{name}.json").write_text(json.dumps(summary))
            self.assertEqual(zig.verified(root, one)["plans"]["references"]["exact"], 1)
            for changes in ({"planSha256": "stale"}, {"opened": []}, {"manifest": {**files, CALL[0]: "edited"}},
                            {"one": {**one, "sha256": "3" * 64}}, {"native": {**one, "version": "old"}}):
                with self.subTest(changes=changes), self.assertRaises(ValueError):
                    zig.summary(zig.archive({**trace, **changes}), plan, one)
            summary["references"]["matched"] += 1
            (root / "second.json").write_text(json.dumps(summary))
            with self.assertRaises(ValueError):
                zig.verified(root)

    def test_no_ancestor_build_file(self):
        with TemporaryDirectory() as temp:
            root = Path(temp)
            (root / "build.zig").touch()
            with self.assertRaisesRegex(ValueError, "build file"):
                zig.snapshot(root / "isolated")
