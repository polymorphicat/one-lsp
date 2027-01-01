"""Small offline fixtures for the independent Kubernetes reference check."""
from copy import deepcopy
import gzip
from hashlib import sha256
from pathlib import Path
from tempfile import TemporaryDirectory
import unittest
from unittest.mock import patch

from go_bindings import RESULT, Pair, encode, inspect_impact, locations, pairs, probes, score, verified


def location(name):
    return {"path": name, "line": 0, "character": 1}


def sites(*names):
    return {"locations": [[name, 0, 1] for name in names], "external": 0, "malformed": 0, "duplicates": 0}


class Bindings(unittest.TestCase):
    def setUp(self):
        self.direct = sites("client.go", "test.go")
        self.native = sites("test.go", "interface.go", "generic.go")
        q = {**location("client.go"), "symbol": "Fetch", "definition": location("decl.go")}
        self.pairs = [Pair("a", q, locations(self.direct), locations(self.native))]
        self.impact = {"a": {"scope": "workspace", "incomplete": True, "direct": self.direct,
                             "associatedDeclarations": sites("type.go"),
                             "associatedCalls": sites("interface.go", "other.go")}}
        sites_in_order = ["client.go", "generic.go", "interface.go", "other.go", "test.go"]
        relations = ["same", "generic-concrete-interface", "concrete-interface", "interface-interface", "same"]
        self.rows = [
            {"site": location(name), "relation": rel, "declaration": location("decl.go" if rel == "same" else "type.go")}
            for name, rel in zip(sites_in_order, relations, strict=True)
        ]

    def test_relations_do_not_change_direct_references(self):
        calls = inspect_impact(self.pairs, self.impact)
        jobs = list(probes(self.pairs, calls))
        self.assertEqual([p["site"]["path"] for p in jobs],
                         ["client.go", "generic.go", "interface.go", "other.go", "test.go"])
        report = score(self.pairs, self.impact, self.rows)
        self.assertEqual(report["direct"], 2)
        self.assertEqual(report["common"], 1)
        self.assertEqual(report["nativeOnly"], 2)
        self.assertEqual(report["onlyOne"], 1)
        self.assertEqual(report["nativeInImpact"], 1)
        self.assertEqual(report["onlyImpact"], 1)
        self.assertEqual(report["generic-concrete-interface"], 1)
        self.assertEqual(report["incomplete"], 1)

    def test_reject_partial_or_inconsistent_checks(self):
        with self.assertRaises(ValueError):
            score(self.pairs, {}, self.rows)
        for change in ({"direct": sites("client.go")}, {"associatedCalls": sites("client.go")},
                       {"associatedCalls": sites("test.go", "test.go")}, {"scope": "file"},
                       {"incomplete": 1}):
            with self.subTest(change=change), self.assertRaises(ValueError):
                score(self.pairs, {"a": {**self.impact["a"], **change}}, self.rows)
        for index, relation in ((0, "concrete-interface"), (2, "same"), (3, "other")):
            rows = deepcopy(self.rows)
            rows[index].update(relation=relation, declaration=location("type.go"))
            with self.subTest(index=index), self.assertRaises(ValueError):
                score(self.pairs, self.impact, rows)
        for partial in (self.rows[:-1], self.rows + self.rows[-1:], list(reversed(self.rows))):
            with self.assertRaises(ValueError):
                score(self.pairs, self.impact, partial)

    def test_replay_checks_both_seeds_and_probe_identity(self):
        with TemporaryDirectory() as temp, patch("go_bindings.HERE", Path(temp)):
            base = Path(temp)
            meta = {"one": {"sha256": "binary"}, "tools": {"native": {"go": "gopls"}, "go": "go1"}}
            plan = encode({"queries": [self.pairs[0].query]})
            stamp = dict(planSha256=sha256(plan).hexdigest(), sourceSha256="source")
            direct = dict(stamp, server=meta["one"], replies=[{"references": self.direct}])
            native = dict(stamp, server={"version": "gopls"}, replies=[{"references": self.native}])
            impact = {}
            for seed, path in (("plans", base), ("second", base / "second")):
                (base / seed).mkdir()
                (base / seed / "go.json").write_bytes(plan)
                replies = path / "accuracy/raw"
                replies.mkdir(parents=True)
                (replies / "go-one.json.gz").write_bytes(gzip.compress(encode(direct)))
                (replies / "go-native.json.gz").write_bytes(gzip.compress(encode(native)))
                impact[seed + "-0"] = self.impact["a"]
            samples = list(pairs(base, meta))
            digest = sha256(encode(list(probes(samples, inspect_impact(samples, impact))))).hexdigest()
            rows = self.rows * 2
            types = dict(rows=rows, go="go1", arch="amd64", os="linux", cgo=True, packages=5)
            totals = score(samples, impact, rows)
            evidence = dict(impact=impact, types=types, server=meta["one"], probesSha256=digest, totals=totals)

            def check(**update):
                (base / RESULT).write_bytes(gzip.compress(encode(dict(evidence, **update))))
                return verified(base, meta)

            self.assertEqual(check()["direct"], 4)
            for change in (dict(types=dict(types, go="different")), dict(server={}),
                           dict(probesSha256="stale"), dict(totals=dict(totals, onlyOne=0))):
                with self.subTest(change=change), self.assertRaises(ValueError):
                    check(**change)
            (base / "second/go.json").write_bytes(plan + b"\n")
            with self.assertRaises(ValueError):
                check()

    def test_optional_without_results(self):
        with TemporaryDirectory() as temp:
            self.assertIsNone(verified(Path(temp), {}))

    def test_malformed_locations(self):
        for result in (sites("x", "x"), sites("../x"), sites("/x"), dict(sites(), error="timeout"),
                       dict(sites(), external=1), dict(sites("x"), duplicates=1)):
            with self.subTest(result=result), self.assertRaises(ValueError):
                locations(result)
