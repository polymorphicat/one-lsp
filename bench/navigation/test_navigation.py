"""Offline invariants for the handwritten jump contracts."""
from pathlib import Path
import sys
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from navigation.cases import CASES, definition, fixture
from navigation.supplement import ADDITIONAL
from navigation.boundaries import BOUNDARIES
from navigation.scoring import by_operation, compare, passed, summary
from navigation.replay import execute
from probes import normalized


A = ("a.go", 2, 3)
B = ("b.go", 1, 1)
OTHER = ("c.go", 1, 1)


class ExactSetTests(unittest.TestCase):
    def status(self, targets, *returned, **flags):
        return compare(targets, {"locations": returned, **flags})["status"]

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
        selection = {"start": {"line": 2, "character": 3}}
        outer = {"start": {"line": 2, "character": 0}}
        link = {"targetUri": uri, "targetRange": outer, "targetSelectionRange": selection}
        result = normalized(root, [link])
        self.assertEqual(compare([A], result)["status"], "exact")
        location = {"uri": uri, "range": selection}
        self.assertEqual(compare([A], normalized(root, [link, location]))["status"], "invalid")
        self.assertEqual(compare([A], normalized(root, [{"uri": uri, "range": outer}]))["status"], "wrong")
        self.assertEqual(compare([], normalized(root, [None]))["status"], "invalid")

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

        for group, count in ((CASES, 109), (ADDITIONAL, 25), (BOUNDARIES, 16)):
            n = 0
            for item in group.values():
                client = SilentClient()
                rows = execute(client, item, [])
                n += len(rows)
                self.assertTrue(all(r["status"] == "unsupported" for r in rows))
                changes = [p for m, p in client.sent if m == "textDocument/didChange"]
                if "unused" in item.tokens:
                    self.assertEqual([p["textDocument"]["version"] for p in changes], [2, 3])
                    self.assertEqual([r["stage"] for r in rows[-2:]], ["absent", "restored"])
                    self.assertEqual(changes[1]["contentChanges"][0]["text"], item.files[item.tokens["call"][0]])
            self.assertEqual(n, count)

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
        from navigation.contracts import check_rows, edits, fingerprint, options_for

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
            "advertised": sorted({q.method for _, q in cases}), "options": options_for(key, mode),
            "rows": rows, "summary": summary(rows), "byOperation": by_operation(rows),
        }
        self.assertEqual(check_rows(good, key, mode, server), rows)
        for change in ({"version": "old"}, {"executableSha256": "different"},
                       {"caseSha256": "stale"}, {"rows": rows[:-1]},
                       {"options": options_for(key, "preload")}, {"summary": {}}):
            with self.assertRaises(ValueError):
                check_rows({**good, **change}, key, mode, server)
        fake = deepcopy(good)
        # Mutating both sides of the JSON file must not change the oracle.
        fake["rows"][-2].update(reply={"locations": [A]}, expected=[A])
        with self.assertRaises(ValueError):
            check_rows(fake, key, mode, server)
