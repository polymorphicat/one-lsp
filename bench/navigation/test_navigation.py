"""Offline invariants for the handwritten jump contracts."""
from pathlib import Path
import sys
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from navigation.cases import CASES, definition, fixture
from navigation.supplement import ADDITIONAL
from navigation.boundaries import BOUNDARIES
from navigation.contracts import LANGUAGE_CASES
from navigation.contracts import isolated
from navigation.scoring import by_operation, compare, passed, summary
from navigation.replay import execute
from navigation.sources import METHODS, PROJECTS, ROOT, read_project
from probes import normalized


A = ("a.go", 2, 3)
B = ("b.go", 1, 1)
OTHER = ("c.go", 1, 1)


class ExactSetTests(unittest.TestCase):
    def status(self, targets, *returned, **flags):
        return compare(targets, {"locations": list(returned), **flags})["status"]

    def test_one_and_many_are_different_contracts(self):
        self.assertEqual(self.status([A], A), "exact")
        self.assertEqual(self.status([A], B), "wrong")
        self.assertEqual(self.status([A], A, B), "extra")
        self.assertEqual(self.status([A, B], B, A), "exact")
        self.assertEqual(self.status([A, B], A), "partial")
        self.assertEqual(self.status([A, B], B, OTHER), "wrong")
        self.assertEqual(self.status([A, B], A, B, OTHER), "extra")
        self.assertEqual(self.status([A, B]), "empty")

    def test_empty_is_valid_only_for_a_successful_negative(self):
        self.assertEqual(self.status([]), "exact")
        self.assertEqual(self.status([], A), "extra")
        self.assertEqual(self.status([], external=1), "extra")
        self.assertEqual(self.status([], external=-1), "invalid")
        self.assertEqual(self.status([], error="timeout"), "error")
        self.assertEqual(self.status([], unsupported=True), "unsupported")
        self.assertEqual(self.status([], malformed=1), "invalid")
        self.assertEqual(compare([], {})["status"], "invalid")
        self.assertEqual(self.status([A], A, duplicates=1), "invalid")
        self.assertEqual(self.status([A], A, A), "invalid")
        self.assertEqual(self.status([A], A, external=1), "extra")

    def test_coordinates_and_location_links(self):
        root = Path(__file__).resolve().parent
        uri = (root / "a.go").as_uri()
        selection = {"start": {"line": 2, "character": 3}, "end": {"line": 2, "character": 4}}
        outer = {"start": {"line": 2, "character": 0}, "end": {"line": 3, "character": 0}}
        link = {"targetUri": uri, "targetRange": outer, "targetSelectionRange": selection}
        result = normalized(root, [link])
        self.assertEqual(compare([A], result)["status"], "exact")
        location = {"uri": uri, "range": selection}
        self.assertEqual(compare([A], normalized(root, [link, location]))["status"], "invalid")
        self.assertEqual(compare([A], normalized(root, [{"uri": uri, "range": outer}]))["status"], "wrong")
        self.assertEqual(compare([], normalized(root, [None]))["status"], "invalid")
        for bad in ({"uri": uri, "range": {"start": selection["start"]}},
                    {"uri": uri, "range": {**selection, "end": outer["start"]}},
                    {**link, "targetRange": {**outer, "end": selection["start"]}}):
            self.assertEqual(compare([A], normalized(root, [bad]))["status"], "invalid")
        for bad in ({}, "", None, [None], [["a", False, 1]], [["a", 1]]):
            self.assertEqual(compare([], {"locations": bad})["status"], "invalid")

    def test_unadvertised_never_earns_credit(self):
        unsupported = {"unsupported": True, "locations": []}
        answer = {"locations": [A]}
        rows = [
            {"method": "definition", "reply": answer, **compare([A], answer)},
            {"method": "implementation", "reply": unsupported, **compare([], unsupported)},
        ]
        self.assertEqual(summary(rows)["exact"], 1)
        self.assertEqual(by_operation(rows)["implementation/zero"]["unsupported"], 1)
        self.assertTrue(passed(rows, False))
        self.assertFalse(passed(rows, True))
        self.assertFalse(passed(rows[1:], False))
        self.assertFalse(passed([], False))

    def test_utf16_markers_and_ambiguous_oracles(self):
        model = fixture(["typescript"], {"index.ts": "/*🍏*/ «use»f()"}, [])
        self.assertEqual(model.tokens["use"], ("index.ts", 0, 7))
        with self.assertRaises(ValueError):
            fixture(["go"], {"../up.go": "var x int"}, [])
        with self.assertRaises(ValueError):
            fixture(["go"], {"x.go": "«x»a «x»b"}, [])
        with self.assertRaises(KeyError):
            fixture(["go"], {"x.go": "«x»a"}, [definition("x", "missing")])
        with self.assertRaises(ValueError):
            fixture(["go"], {"x.go": "«x»a"}, [definition("x", "x", "x")])

    def test_same_token_different_commands_and_overlay_counts(self):
        cases = CASES["go"]
        expected = {q.method: q.targets for q in cases.queries if q.at == "call"}
        self.assertEqual(expected["definition"], ("prototype",))
        self.assertEqual(expected["implementation"], ("redMethod", "blueMethod"))

        class SilentClient:
            root = Path(__file__).resolve().parent

            def __init__(self):
                self.documents = set()
                self.latest = {}
                self.sent = []

            def send(self, method, params):
                self.sent.append((method, params))

        for group, count in ((CASES, 109), (ADDITIONAL, 25), (BOUNDARIES, 16), (LANGUAGE_CASES, 26), (PROJECTS, 538)):
            n = 0
            for item in group.values():
                client = SilentClient()
                rows = execute(client, item, [])
                n += len(rows)
                self.assertTrue(all(r["status"] == "unsupported" for r in rows))
                changes = [p for m, p in client.sent if m == "textDocument/didChange"]
                if group is PROJECTS:
                    self.assertEqual([p["textDocument"]["version"] for p in changes], [2, 3])
                    self.assertEqual([r["method"] for r in rows if r["stage"] == "absent"],
                                     list(item.mutation.empty))
                    target = item.files[item.tokens[item.mutation.at][0]]
                    self.assertNotEqual(changes[0]["contentChanges"][0]["text"], target)
                    self.assertEqual(changes[1]["contentChanges"][0]["text"], target)
                    self.assertEqual(rows[-1]["stage"], "restored")
                for attempt, query in isolated(item).items():
                    fresh = SilentClient()
                    check = execute(fresh, item, [], first=attempt)
                    self.assertEqual([(r["method"], r["at"]) for r in check], [(query.method, query.at)])
                    self.assertEqual([m for m, _ in fresh.sent], ["textDocument/didOpen"])
                if "unused" in item.tokens:
                    self.assertEqual([p["textDocument"]["version"] for p in changes], [2, 3])
                    self.assertEqual([r["stage"] for r in rows[-2:]], ["absent", "restored"])
                    self.assertEqual(changes[1]["contentChanges"][0]["text"], item.files[item.tokens["call"][0]])
            self.assertEqual(n, count)

    def test_raw_projects_cover_each_language_and_wrong_spelling(self):
        from navigation.contracts import edits
        from navigation.scoring import cardinality
        import re

        expected = {"go", "java", "kotlin", "groovy", "scala", "typescript", "javascript", "python",
                    "c", "cpp", "csharp", "rust", "php", "lua", "dart", "zig", "shellscript",
                    "clojure", "elixir", "haskell", "julia", "perl", "powershell", "r", "ruby", "sql", "swift"}
        builds = {"cmake-include": "cpp", "maven-property": "java", "gradle-task": "groovy",
                  "gradle-kts-task": "kotlin"}
        self.assertEqual(set(PROJECTS), {"source-" + key for key in expected | {"kts"} | set(builds)})
        for key, case in PROJECTS.items():
            language = key.removeprefix("source-")
            if language in builds:
                self.assertEqual(case.languages, (builds[language],))
                self.assertEqual(case.methods, ("definition", "declaration"))
                changes = list(edits(case))
                self.assertEqual([(stage, q.method, len(q.targets)) for stage, q in changes],
                                 [(stage, m, n) for stage, n in [("absent", 0), ("restored", 1)]
                                  for m in case.methods])
                self.assertTrue(any(case.mutation.after in text for name, text in case.files.items()
                                    if name != case.tokens[case.mutation.at][0]), key)
                continue
            self.assertEqual(case.languages, ("kotlin" if language == "kts" else language,))
            self.assertEqual({q.method for q in case.queries}, set(METHODS))
            all_queries = [*case.queries, *(q for _, q in edits(case))]
            self.assertEqual({cardinality(q.targets) for q in all_queries}, {"zero", "one", "many"})
            self.assertTrue(any(q.method == "definition" and case.tokens[q.at][0] != case.tokens[t][0]
                                for q in case.queries for t in q.targets), key)
            wrong_name = re.compile(r"\b" + re.escape(case.mutation.after) + r"\b")
            self.assertTrue(any(wrong_name.search(text) for name, text in case.files.items()
                                if name != case.tokens[case.mutation.at][0]), key)

    def test_source_manifest_fails_on_stale_coordinates_and_duplicate_sites(self):
        import json
        import shutil
        import tempfile

        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp) / "go"
            shutil.copytree(ROOT / "go", root)
            original = read_project(root)
            file = root / "caller.go"
            source = file.read_text()
            file.write_text(source + "// A new revision\n")
            self.assertNotEqual(read_project(root).digest, original.digest)
            file.write_text(source.replace("brush.Draw", "other.Draw"))
            with self.assertRaisesRegex(ValueError, "stale source token"):
                read_project(root)
            file.write_text(source)
            manifest = root / "case.json"
            spec = json.loads(manifest.read_text())
            spec["checks"][0].append(spec["checks"][0][-1])
            manifest.write_text(json.dumps(spec))
            with self.assertRaisesRegex(ValueError, "invalid query"):
                read_project(root)

    def test_all_five_methods_have_negative_unique_and_set_cases(self):
        from navigation.contracts import CASES as fixtures, edits
        from navigation.replay import COMMANDS
        from navigation.scoring import cardinality

        covered = set()
        for item in fixtures.values():
            for q in (*item.queries, *(query for _, query in edits(item))):
                covered.add((q.method, cardinality(item.expected(q))))
        required = {(method, count) for method in COMMANDS for count in ("zero", "one", "many")}
        self.assertEqual(covered, required)

    def test_recheck_recomputes_oracle_and_rejects_stale_metadata(self):
        from copy import deepcopy
        from navigation.contracts import check_rows, edits, fingerprint, options_for, session_identity

        key, mode = "go", "onDemand"
        fixture = CASES[key]
        server = {"version": "test", "sha256": "digest"}
        cases = [("source", q) for q in fixture.queries] + list(edits(fixture))
        rows = []
        for stage, query in cases:
            expected = fixture.expected(query)
            reply = {"locations": sorted(expected)}
            rows.append({
                "stage": stage, "site": fixture.tokens[query.at],
                "method": query.method, "at": query.at, "label": query.label,
                "advertised": True, "reply": reply, **compare(expected, reply),
            })
        good = {
            "key": key, "caseSha256": fingerprint(key), "version": "test", "executableSha256": "digest",
            "session": "workspace", "negotiated": session_identity("workspace", mode),
            "advertised": sorted({q.method for _, q in cases}), "options": options_for(key, mode),
            "rows": rows, "summary": summary(rows), "byOperation": by_operation(rows),
        }
        self.assertEqual(check_rows(good, key, mode, server), rows)
        for change in ({"version": "old"}, {"executableSha256": "different"},
                       {"caseSha256": "stale"}, {"rows": rows[:-1]}, {"first": "definition"},
                       {"options": options_for(key, "preload")}, {"summary": {}},
                       {"negotiated": {"indexMode": "preload"}}, {"session": "snapshot"}):
            with self.assertRaises(ValueError):
                check_rows({**good, **change}, key, mode, server)
        fake = deepcopy(good)
        # Mutating both sides of the JSON file must not change the oracle.
        fake["rows"][-2].update(reply={"locations": [A]}, expected=[A])
        with self.assertRaises(ValueError):
            check_rows(fake, key, mode, server)
