"""Replay scoring and clangd evidence checks without servers or source checkouts."""
from copy import deepcopy
import json
from pathlib import Path
from tempfile import TemporaryDirectory
import unittest
from unittest.mock import patch

from abseil import PLAN, Client, CppProbe, condition, measure
from supplement import (MODES, abseil, abseil_ok, abseil_profile, abseil_score,
                        abseil_stages, check_environment, check_native)
from verification import NEGATIVE, POSITIVE, assess


def reply(loc=None):
    return {"locations": [[loc[k] for k in ("path", "line", "character")]] if loc else [],
            "external": 0, "duplicates": 0, "malformed": 0}


class AbseilTest(unittest.TestCase):
    def setUp(self):
        self.plan = json.loads(PLAN.read_bytes())
        self.queries = self.plan["queries"]
        self.profile = abseil_profile()
        self.assertEqual(self.profile["inactive"], [45, 46, 47, 48, 90, 95])
        self.header = self.profile["bodies"]["108"]["declaration"]
        self.body = self.queries[108]["definition"]
        self.assertEqual(reply(self.header)["locations"], [["absl/time/internal/cctz/src/time_zone_if.h", 36, 37]])
        self.assertEqual(reply(self.body)["locations"], [["absl/time/internal/cctz/src/time_zone_if.cc", 25, 40]])
        self.rows, regions = [], {q["path"]: [] for q in self.queries}
        for i, q in enumerate(self.queries):
            inactive = i in self.profile["inactive"]
            if inactive:
                start = {"line": q["line"], "character": q["character"]}
                regions[q["path"]].append({"start": start, "end": dict(start, character=q["character"] + 1)})
            row = {k: reply(None if inactive else q["definition"]) for k in POSITIVE}
            row.update({k: reply() for k in NEGATIVE})
            self.rows.append(row)
        self.overlay = {}
        for index, pair in self.profile["bodies"].items():
            self.rows[int(index)].update({k: reply(pair["definition"]) for k in POSITIVE})
            self.overlay[index] = {
                k: dict(definition=reply(pair["declaration" if k == "removed" else "definition"]),
                        declaration=reply(pair["declaration"])) for k in ("opened", "removed", "restored")}
        self.rows[108]["removed"] = reply(self.header)
        self.common = {k: self.profile[k] for k in ("planSha256", "profileSha256")}
        self.common["revision"] = self.plan["revision"]
        self.native = dict(self.common, version=self.plan["version"], inactiveRegions=regions, drift=[108],
                           replies=[reply(q["definition"]) for q in self.queries],
                           overlay={i: dict(steps, initial=steps["removed"]) for i, steps in self.overlay.items()})
        control = reply(self.queries[69]["definition"])
        self.native["overlay"]["69"] = {k: dict(definition=control, declaration=control)
                                         for k in ("initial", "opened", "removed", "restored")}
        self.native["replies"][108] = reply(self.header)
        self.environment = dict(compiler=self.profile["compiler"], flags=self.plan["flags"],
                                extraFlags=self.profile["extraFlags"],
                                symbols={k: sorted(f"observed_{i}" for i in indices)
                                         for k, indices in abseil_stages(self.profile).items()})

    def test_exceptions_only_apply_at_their_exact_site_and_step(self):
        stats = abseil_score(self.queries, self.profile, self.rows, self.overlay)
        self.assertEqual(stats.pop("body"), dict(opened=7, removed=7, restored=7, declaration=21,
                                                 missing=0, wrong=0, errors=0, unstable=0))
        self.assertEqual(stats, dict(activeExact=113, activeMissing=0, inactiveExact=6, editedEmpty=237,
                                     fallbackExact=1, wrong=0, errors=0, unstable=0))
        historical = assess(self.queries, self.rows)
        self.assertEqual((historical["wrong"], historical["falseJump"]), (18, 1))
        for i, step, answer in [(108, "removed", reply()), (108, "removed", reply(self.body)),
                                (108, "initial", reply(self.header)), (108, "absent", reply(self.header)),
                                (0, "removed", reply(self.header)), (0, "initial", reply()),
                                (93, "initial", reply(self.queries[93]["definition"])),
                                (93, "removed", reply(self.profile["bodies"]["93"]["definition"])),
                                (0, "initial", dict(reply(), error="timeout")),
                                (1, "absent", dict(reply(), external=1)), (1, "absent", {"locations": []}),
                                (108, "removed", dict(reply(self.header), duplicates=1)),
                                *[(47, k, reply(self.queries[47]["definition"])) for k in POSITIVE + NEGATIVE]]:
            rows = deepcopy(self.rows)
            rows[i][step] = answer
            self.assertFalse(abseil_ok(abseil_score(self.queries, self.profile, rows, self.overlay), False), (i, step))
        self.rows[0].pop("restored")
        with self.assertRaises(ValueError):
            abseil_score(self.queries, self.profile, self.rows, self.overlay)

    def test_definition_and_declaration_under_body_edits(self):
        for step, method in [("opened", "declaration"), ("removed", "definition"), ("restored", "definition")]:
            overlay = deepcopy(self.overlay)
            overlay["93"][step][method] = reply(self.body)
            stats = abseil_score(self.queries, self.profile, self.rows, overlay)
            self.assertFalse(abseil_ok(stats, False))
        self.overlay["108"]["removed"]["definition"] = reply()
        stats = abseil_score(self.queries, self.profile, self.rows, self.overlay)
        self.assertEqual(stats["body"]["missing"], 1)
        self.assertFalse(abseil_ok(stats, True))
        self.overlay.pop("108")
        with self.assertRaises(ValueError):
            abseil_score(self.queries, self.profile, self.rows, self.overlay)

    def test_measurement_is_isolated_from_the_measured_flags(self):
        with patch("abseil.session") as session, patch("abseil.opened") as opened:
            c = session.return_value.__enter__.return_value
            c.root = PLAN.parent
            measure(self.plan, self.profile, 10)
            self.assertEqual(session.call_args.args[1], ["-I.", "-std=c++17"])
            self.assertNotEqual(session.call_args.args[0], c.root)
            initial, library = (call.args[3] for call in opened.call_args_list)
            self.assertNotIn("#include", initial)
            self.assertEqual([s for s in library.splitlines() if s.startswith("#include")],
                             ["#include <version>", "#include <string_view>"])
            self.assertEqual((initial.count("#if "), library.count("#if ")), (46, 3))
        c = CppProbe.__new__(CppProbe)
        c.root, c.collect_regions = PLAN.parent, False
        c.flags = self.plan["flags"] + self.profile["extraFlags"]
        params = {"initializationOptions": {"indexMode": "preload"}}
        with patch.object(Client, "ask"):
            c.ask("initialize", params)
        self.assertEqual(params["initializationOptions"], {
            "indexMode": "preload", "fallbackFlags": ["-I" + str(c.root), "-std=c++17", *self.profile["extraFlags"]]})

    def test_environment_requires_the_full_probed_inputs(self):
        self.assertEqual(condition("-UABSL_HAVE_THREAD_LOCAL", {}), "!defined(ABSL_HAVE_THREAD_LOCAL)")
        self.assertEqual(condition("-DPROFILE_ATTR_format=1", {"PROFILE_ATTR_": "__has_attribute"}),
                         "defined(__has_attribute) && (__has_attribute(format) == 1)")
        self.assertEqual(len(self.environment["symbols"]["standardLibrary"]), 3)
        for field in ("symbols", "extraFlags", "compiler"):
            env = deepcopy(self.environment)
            if field == "symbols":
                env[field]["initial"][0] = "unexpected_0"
            elif field == "extraFlags":
                env[field][0] = env[field][1]
            else:
                env[field]["version"] = "other platform"
            with self.assertRaises(ValueError):
                check_environment(self.plan, self.profile, env)

    def test_native_activity_and_fallback_are_independently_checked(self):
        for field in ("overlay", "inactiveRegions", "replies"):
            data = deepcopy(self.native)
            if field == "overlay":
                data[field]["108"]["removed"]["definition"] = reply()
            elif field == "inactiveRegions":
                data[field][self.queries[90]["path"]] = []
            else:
                data[field][0] = reply()
            with self.assertRaises(ValueError):
                check_native(self.plan, self.profile, data)

    def test_offline_rescoring_requires_both_profiles_and_modes(self):
        with TemporaryDirectory() as tmp:
            folder = Path(tmp)
            def write(name, data):
                (folder / f"{name}.json").write_text(json.dumps(data))
            write("environment", self.environment)
            write("native", self.native)
            for mode in MODES:
                for prefix, extra in (("", []), ("measured-", self.profile["extraFlags"])):
                    rows = deepcopy(self.rows)
                    if not extra:
                        rows[0].update({k: reply() for k in POSITIVE})
                    data = dict(self.common, mode=mode, binary="digest", flags=self.plan["flags"] + extra,
                                replies=rows, overlay=self.overlay, summary=assess(self.queries, rows),
                                score=abseil_score(self.queries, self.profile, rows, self.overlay))
                    write(prefix + mode, data)
            summary = abseil(folder, "digest")
            self.assertEqual(summary["fallbacks"], [108])
            self.assertEqual(summary["bodyOverrides"], [37, 43, 78, 82, 93, 118])
            self.assertEqual(summary["profiles"]["bare"]["activeMissing"], 1)
            self.assertEqual(summary["profiles"]["measured"]["activeExact"], 113)
            self.assertFalse(abseil_ok(summary["profiles"]["bare"], True))
            # Same bare totals, but a different call is unresolved in each mode.
            bare = json.loads((folder / "preload.json").read_bytes())
            rows = deepcopy(self.rows)
            rows[1].update({k: reply() for k in POSITIVE})
            self.assertEqual(abseil_score(self.queries, self.profile, rows, self.overlay), bare["score"])
            write("preload", dict(bare, replies=rows, summary=assess(self.queries, rows)))
            with self.assertRaises(ValueError):
                abseil(folder, "digest")
            write("preload", bare)
            write("measured-preload", dict(data, flags=data["flags"][:-1]))
            with self.assertRaises(ValueError):
                abseil(folder, "digest")
            data["replies"][0]["initial"] = reply()
            write("measured-preload", data)
            with self.assertRaises(ValueError):
                abseil(folder, "digest")
