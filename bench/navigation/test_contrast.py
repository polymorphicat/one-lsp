"""Offline checks of supplemental collection and executable identity. No server is launched."""
from contextlib import contextmanager, redirect_stderr, redirect_stdout
from copy import deepcopy
from hashlib import sha256
from io import StringIO
import json
from pathlib import Path
import sys
from tempfile import TemporaryDirectory
from types import SimpleNamespace
import unittest
from unittest.mock import Mock, patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from navigation import conditions, contrast, replay


def case(kind):
    return deepcopy(next(row for row in contrast.CASES["c"] if row["kind"] == kind))


class ContrastTests(unittest.TestCase):
    def setUp(self):
        folder = TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.base = Path(folder.name).resolve()
        self.binary = self.base / "binary"
        self.binary.write_bytes(b"fixture only")
        self.root = self.base / "inputs" / "c"
        self.root.mkdir(parents=True)
        self.identity = replay.binary_identity(self.binary)

    def replace_binary(self):
        other = self.base / "replacement"
        other.write_bytes(self.binary.read_bytes())
        other.replace(self.binary)

    def test_sha_and_replacement_during_hash(self):
        self.assertEqual(self.identity[1], sha256(b"fixture only").hexdigest())
        digest = replay.file_digest

        def replacement(stream, algorithm):
            self.replace_binary()
            return digest(stream, algorithm)

        with patch.object(replay, "file_digest", side_effect=replacement):
            with self.assertRaisesRegex(ValueError, "changed while hashing"):
                replay.binary_identity(self.binary)
        # Identical bytes on another inode must still invalidate the original stamp.
        stamp, same_digest = replay.binary_identity(self.binary)
        self.assertNotEqual(stamp, self.identity[0])
        self.assertEqual(same_digest, self.identity[1])

    def test_replay_uses_stamp_even_when_digest_is_cached(self):
        key = next(iter(replay.CASES))
        self.replace_binary()
        with patch.object(replay, "session") as session, patch.object(replay, "save") as save:
            with self.assertRaisesRegex(ValueError, "changed before replay"):
                replay.run_case(key, [str(self.binary)], {}, self.base, identity=self.identity)
            session.assert_not_called()
            save.assert_not_called()

    def test_replay_replacement_after_start_suppresses_output(self):
        key = next(iter(replay.CASES))
        client = SimpleNamespace(info={"version": "test"}, negotiated={})
        with patch.object(replay, "session") as session, patch.object(replay, "execute", return_value=[]), \
                patch.object(replay, "save") as save:
            session.return_value.__enter__.return_value = (client, [])
            with self.assertRaisesRegex(ValueError, "changed during replay"):
                replay.run_case(key, [str(self.binary)], {}, self.base, identity=self.identity,
                                ready=lambda *_: self.replace_binary())
            save.assert_not_called()

    def test_incomplete_or_duplicate_controls(self):
        use, unused, comment, inactive = [case(k) for k in ("use", "unused", "comment", "inactive")]
        invalid = [
            [], [use, use], [dict(use, site=contrast.SITES["c"][0]["site"])],
            [dict(use, definition=[])], [dict(use, definition=[use["site"]])],
            [dict(use, definition=use["definition"] * 2)], [dict(use, reply={})],
            [dict(use, site=["../wrong.c", 0, 1])], [dict(use, definition=[["a.h", True, 0]])],
            [dict(unused, definition=[])], [dict(unused, definition=use["definition"])],
            [dict(unused, references=[unused["site"]])], [dict(comment, definition=use["definition"])],
            [dict(inactive, implementation=use["implementation"])],
        ]
        for row, drop in ((inactive, "implementation"), (comment, "references"), (unused, "definition"),
                          (unused, "references"), (use, "site"), (use, "symbol")):
            invalid.append([{k: v for k, v in row.items() if k != drop}])
        for rows in invalid:
            with self.subTest(rows=rows), self.assertRaises(ValueError):
                contrast.validate("c", rows)
        with self.assertRaises(ValueError):
            contrast.validate("go", [inactive])

    def invoke(self, module, output, *args):
        argv = ["suite", "--one-lsp", str(self.binary), "--sources", str(self.root.parent),
                "--out", str(output), *args]
        with patch.object(sys, "argv", argv), patch.object(contrast.signal, "signal"), \
                patch.object(module, "verify"), redirect_stdout(StringIO()), redirect_stderr(StringIO()):
            return module.main()

    def test_duplicate_cli_selectors_and_empty_selection_never_run(self):
        for args in (("--projects", "c", "c"), ("--modes", "preload", "preload"),
                     ("--kinds", "use", "use"), ("--projects", "go", "--kinds", "inactive")):
            with self.subTest(args=args), patch.object(contrast, "run") as run:
                with self.assertRaises(SystemExit):
                    self.invoke(contrast, self.base / "result", *args)
                run.assert_not_called()

    def test_collector_rejects_changed_replies_before_output(self):
        def broken(root, key, mode, binary, digest, rows, *, settings):
            plan = contrast.expectations(key, mode, digest, rows, settings=settings)
            batch = [dict(r, reply={"locations": r["expected"]}) for r in plan]
            if fault == "truncated":
                return batch[:-1]
            if fault == "duplicate":
                return [batch[0], *batch[:-1]]
            if fault == "changed":
                batch[0]["mode"] = "unknown"
            if fault == "missing":
                del batch[0]["reply"]
            if fault == "replaced":
                self.replace_binary()
            return batch

        for module in (contrast, conditions):
            for fault in ("truncated", "duplicate", "changed", "missing", "replaced"):
                output = self.base / "records"
                with self.subTest(module=module.__name__, fault=fault), patch.object(contrast, "run", broken):
                    with self.assertRaises(ValueError):
                        self.invoke(module, output, *(("--projects", "c") if module is contrast else ()))
                self.assertFalse(output.exists())

    def test_definition_and_references_are_separate_requests(self):
        unused = case("unused")
        pos = unused["site"]
        at = {"line": pos[1], "character": pos[2]}
        location = {"uri": (self.root / pos[0]).as_uri(), "range": {"start": at, "end": at}}
        for response, verdict in (([], "exact"), ([location], "extra"), (location, "invalid")):
            client = SimpleNamespace(root=self.root, native_key=None, last_error=None, documents=set(),
                                     ask=Mock(side_effect=[[location], response]))
            client.request = replay.NavigationClient.request.__get__(client)
            with patch.object(contrast, "session") as session, patch.object(contrast, "read", return_value=""), \
                    patch.object(contrast, "opened") as opened:
                session.return_value.__enter__.return_value = (client, ["definition", "references"])
                rows = contrast.capture(self.root, "c", "onDemand", self.binary, self.identity, [unused])
            self.assertEqual([c.args[0] for c in client.ask.call_args_list],
                             ["textDocument/definition", "textDocument/references"])
            self.assertEqual(client.ask.call_args_list[1].args[1]["context"], {"includeDeclaration": False})
            self.assertEqual([contrast.compare(r["expected"], r["reply"])["status"] for r in rows],
                             ["exact", verdict])
            opened.assert_called_once()

    def test_unadvertised_reference_fails_even_with_exact_definition(self):
        client = SimpleNamespace(documents=set(), request=Mock(return_value={"locations": [case("unused")["site"]]}))
        output = self.base / "results"
        with patch.object(contrast, "session") as session, patch.object(contrast, "read", return_value=""), \
                patch.object(contrast, "opened"):
            session.return_value.__enter__.return_value = (client, ["definition"])
            code = self.invoke(contrast, output, "--projects", "c", "--kinds", "unused", "--modes", "onDemand")
        self.assertEqual(code, 1)
        records = [json.loads(row) for row in (output / "onDemand/c.jsonl").read_text().splitlines()]
        self.assertTrue(records[-1]["reply"]["unsupported"])
        self.assertEqual(client.request.call_count, 1)

    def test_only_the_primary_http_field_gets_explicit_flags(self):
        calls = []

        @contextmanager
        def session(command, root, tmp, fixture, settings):
            client = SimpleNamespace(documents=set(), request=Mock(return_value={"locations": []}))
            calls.append((settings, client))
            yield client, contrast.METHODS

        cases = [case("inactive"), case("unused"), case("comment")]
        with patch.object(contrast, "session", session), patch.object(contrast, "read", return_value=""), \
                patch.object(contrast, "opened"):
            rows = contrast.capture(self.root, "c", "preload", self.binary, self.identity, cases)
        self.assertEqual([s.get("fallbackFlags") for s, _ in calls], [None, ["-UCURL_DISABLE_HTTP"], None])
        self.assertEqual([c.request.call_count for _, c in calls], [3, 2, 3])
        for row in rows:
            self.assertEqual(row.get("fallbackFlags"), ["-UCURL_DISABLE_HTTP"] if row["kind"] == "unused" else None)

    def test_c_matrix_runs_both_sites_in_each_unchanged_session(self):
        calls = []

        @contextmanager
        def session(command, root, tmp, fixture, settings):
            client = SimpleNamespace(documents=set(), request=Mock(return_value={"locations": []}))
            calls.append((settings, client))
            yield client, contrast.METHODS

        before = deepcopy(contrast.CASES["c"])
        output = self.base / "conditions.json"
        with patch.object(contrast, "session", session), patch.object(contrast, "read", return_value=""), \
                patch.object(contrast, "opened"):
            self.assertEqual(self.invoke(conditions, output), 1)
        rows = json.loads(output.read_bytes())
        self.assertEqual(len(rows), 30)
        self.assertEqual(len(calls), 6)
        self.assertEqual(len({(s["indexMode"], tuple(s["fallbackFlags"])) for s, _ in calls}), 6)
        for settings, client in calls:
            self.assertEqual(len(client.documents), 2)
            self.assertEqual(client.request.call_count, 5)
            group = [r for r in rows if r["mode"] == settings["indexMode"]
                     and r["fallbackFlags"] == settings["fallbackFlags"]]
            self.assertEqual(len(group), 5)
            config = group[0]["configuration"]
            self.assertEqual([r["kind"] for r in group[:3]], ["use" if config == "enabled" else "inactive"] * 3)
            self.assertEqual([r["kind"] for r in group[3:]],
                             [{"disabled": "unused", "enabled": "unknown", "ftp-disabled": "inactive"}[config]] * 2)
            self.assertEqual([r["method"] for r in group],
                             ["definition", "declaration", "implementation", "definition", "references"])
            self.assertEqual([bool(r["expected"]) for r in group],
                             [config == "enabled"] * 3 + [config == "disabled", False])
            self.assertFalse(group[-1]["includeDeclaration"])
        self.assertEqual(before, contrast.CASES["c"])
        with self.assertRaises(ValueError):
            conditions.plan("unknown")


if __name__ == "__main__":
    unittest.main()
