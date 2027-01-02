"""Check the real-repository expectations without requiring archive downloads."""
from copy import deepcopy
import json
from pathlib import Path
import sys
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from navigation.repositories import (MODES, REPOS, SITES, identity, methods, requests, result, totals,
                                     validate)
from navigation.sources import PROJECTS


class Repositories(unittest.TestCase):
    def test_each_language_has_a_cross_file_case_and_its_own_control(self):
        languages = [v["language"] for v in REPOS.values()]
        self.assertEqual(len(set(languages)), len(languages))
        self.assertEqual(set(languages), {p.languages[0] for p in PROJECTS.values()})
        self.assertEqual(set(REPOS), set(SITES))
        for key, sites in SITES.items():
            self.assertRegex(REPOS[key]["revision"], "^[a-f0-9]{40}$")
            self.assertRegex(REPOS[key]["treeSha256"], "^[a-f0-9]{64}$")
            self.assertTrue(sites)
            for site in sites:
                self.assertIn("definition", site)
                self.assertIn("declaration", site)
                for method in methods(site):
                    self.assertTrue(site[method])
                    self.assertEqual(len(site[method]), len(set(map(tuple, site[method]))))
                    for name, line, character in site[method]:
                        self.assertNotEqual(name, site["site"][0])
                        self.assertGreaterEqual(min(line, character), 0)
        self.assertEqual(sum(len(list(requests(k))) for k in SITES), 954)

    def test_prototypes_and_implementations_are_independent(self):
        for key in ("c", "cpp"):
            site, = SITES[key]
            self.assertEqual(site["definition"], site["implementation"])
            self.assertNotEqual(site["definition"], site["declaration"])
            for stage in ("original", "absent", "restored"):
                checked = result(site, "definition", stage, "definition", {"locations": site["declaration"]})
                self.assertEqual(checked["status"], "extra" if stage == "absent" else "wrong")
        named_import, constructor = SITES["scala"]
        self.assertEqual(len(named_import["definition"]), 2)
        self.assertEqual(constructor["definition"], named_import["definition"][:1])

    def test_missing_modes_reordered_requests_stale_results_and_wrong_inputs_fail(self):
        key, mode = "cpp", MODES[0]
        rows = []
        for site, first, stage, method in requests(key):
            targets = [] if stage == "absent" else site[method]
            rows.append(result(site, first, stage, method, {"locations": targets}))
        run = {**identity(key, mode), "version": "test", "executableSha256": "test",
               "rows": rows, **totals(rows)}
        server = {"version": "test", "sha256": "test"}
        record = json.loads(json.dumps(run))
        self.assertEqual(len(validate(record, key, mode, server)), 27)
        with self.assertRaises(ValueError):
            validate(record, key, MODES[1], server)
        for patch in ({"treeSha256": "old"}, {"sitesSha256": "old"}, {"summary": {}},
                      {"rows": record["rows"][1:]}, {"rows": record["rows"][::-1]}):
            with self.assertRaises(ValueError):
                validate({**record, **patch}, key, mode, server)
        stale = deepcopy(record)
        stale["rows"][3]["reply"] = stale["rows"][0]["reply"]
        with self.assertRaises(ValueError):
            validate(stale, key, mode, server)
