"""Offline checks for trace construction, scoring, stdio and memory statistics."""
import asyncio
from pathlib import Path
import sys
import tempfile
from time import monotonic
from types import SimpleNamespace
import unittest

from workload import DECLARATIONS, Trace, changes, classify, full_identifier, ordered_files
from metrics import Memory, counts, percentiles
from transport import Reply, Server, environment


CALL = {"path": "use.py", "line": 2, "character": 7, "symbol": "jump",
        "definition": {"path": "target.py", "line": 1, "character": 4}}


def location(item):
    start = {key: item[key] for key in ("line", "character")}
    return {"uri": "file:///root/" + item["path"], "range": {"start": start, "end": start}}


class TraceTests(unittest.TestCase):
    def test_reference_only_verifies_readiness_identity_and_every_range(self):
        from copy import deepcopy
        from compare_navigation import only_reference_samples
        site = [CALL[k] for k in ("path", "line", "character")]
        answer = {"references": {"locations": [site], "rangesSha256": "1" * 64}}
        run = dict(profile="references-only", planSha256="plan", sourceSha256="source", timeout=90,
                   server={"version": "A"}, requestMs=[{"references": 322.0}], replies=[answer],
                   firstReplyFromLaunchMs=400, firstAttempts=[{"ms": 20, "sites": 0, "ready": False},
                                                            {"ms": 2, "sites": 1, "ready": True}])
        paired = deepcopy({**run, "server": {**run["server"], "startupAnchor": True}})
        self.assertEqual(only_reference_samples(run, paired, [CALL]), [{"ms": 322.0, "status": "valid"}])
        wrong = deepcopy(answer)
        wrong["references"]["rangesSha256"] = "2" * 64
        for invalid in ({"requestMs": [{"references": 2}]}, {"profile": "serial"}, {"replies": [wrong]},
                        {"replies": [{"definition": {}, **answer}]}, {"firstAttempts": []},
                        {"firstReplyFromLaunchMs": 12}, {"server": {"version": "B"}},
                        {"sourceSha256": "other"}, {"planSha256": "other"}):
            with self.assertRaises(ValueError):
                only_reference_samples({**run, **invalid}, paired, [CALL])
        with self.assertRaisesRegex(ValueError, "its caller"):
            only_reference_samples(run, paired, [{**CALL, "line": 42}])

    def test_closed_index_stability_is_independent_of_gc_timing(self):
        from verify_references import stable_after_close
        states = [dict(loaded=4, tsIndexBytes=1800, hintBytes=256, liveBytes=n, rssBytes=n*2)
                  for n in (7200, 9200, 8300)]
        self.assertTrue(stable_after_close(states))
        self.assertFalse(stable_after_close(states[:2]))
        for field in ("loaded", "tsIndexBytes", "hintBytes"):
            growth = {**states[-1], field: states[-1][field] + 1}
            self.assertFalse(stable_after_close([*states, growth]))
        self.assertFalse(stable_after_close([{**s, "tsIndexBytes": 0} for s in states]))

    def test_unsaved_reference_edits_preserve_columns_and_other_ranges(self):
        from verify_references import check_change, renamed
        q = {**CALL, "line": 0, "character": 5}
        value = renamed("🐈 x.jump(); jump()", q)
        self.assertEqual(value[:4], "🐈 x.")
        self.assertEqual(value[8:], "(); jump()")
        self.assertNotEqual(value[4:8], "jump")
        with self.assertRaises(ValueError):
            renamed("🐈 x.call(); jump()", q)
        first = ("use.py", 0, 5, 0, 9)
        second = ("use.py", 0, 13, 0, 17)
        check_change(q, [first, second], [second])
        for bad in ([], [first, second], [second[:-1] + (18,)]):
            with self.assertRaises(ValueError):
                check_change(q, [first, second], bad)

    def test_open_both_sides_without_duplicates(self):
        same_target = {**CALL, "path": "more.py"}
        self.assertEqual(list(ordered_files([CALL, same_target, CALL])),
                         ["use.py", "target.py", "more.py"])

    def test_typescript_identifier_includes_prefix_at_utf16_position(self):
        q = dict(CALL, path="test.ts", character=6)
        actual = full_identifier("🌿.x.$jump()", q)
        self.assertEqual(actual, dict(q, character=5, symbol="$jump", sampledCharacter=6))
        self.assertIs(full_identifier("🌿.x.aJump()", q), q)
        for column, expected in [(5, "valid"), (6, "miss")]:
            hits = [location(dict(q, character=column))]
            out = classify(Path("/root"), "references", actual, Reply(0, 1, hits, None))
            self.assertEqual(out["status"], expected)

    def test_incremental_and_full_sync_produce_the_same_buffer(self):
        for key in DECLARATIONS:
            original = "-- 🌿\nreturn M\n" if key == "lua" else "🙂\n"
            text = original
            for number in range(1, 51):
                name, patch = changes(key, original, number, True)
                start = patch["range"]["start"]["line"]
                end = patch["range"]["end"]["line"]
                lines = text.splitlines(keepends=True)
                text = "".join(lines[:start]) + patch["text"] + "".join(lines[end:])
                _, full = changes(key, original, number, False)
                self.assertEqual(text, full["text"])
                self.assertEqual(text.count(name), 1)
                if key == "lua":
                    self.assertTrue(text.endswith("return M\n"))

    def status(self, method, result, error=None):
        return classify(Path("/root"), method, CALL, Reply(0, 1, result, error))["status"]

    def test_first_definition_must_match_exact_file_and_position(self):
        target = CALL["definition"]
        loc = location(target)
        self.assertEqual(self.status("definition", loc), "valid")
        self.assertEqual(self.status("definition", [{
            "targetUri": loc["uri"], "targetRange": loc["range"], "targetSelectionRange": loc["range"],
        }]), "valid")
        for wrong in (CALL, dict(target, character=0), dict(target, path="other.py")):
            self.assertEqual(self.status("definition", [location(wrong)]), "miss")
        for extra in (loc, location(CALL), {}, dict(loc, uri="file:///outside.ts")):
            self.assertEqual(self.status("definition", [loc, extra]), "miss")
        self.assertEqual(self.status("definition", None), "empty")
        self.assertEqual(self.status("definition", None, -32601), "error")
        self.assertEqual(self.status("definition", [], "timeout"), "timeout")

    def test_reference_must_include_known_use(self):
        self.assertEqual(self.status("references", [location(CALL["definition"])]), "miss")
        self.assertEqual(self.status("references", [location(CALL)]), "valid")

    def test_reference_digest_preserves_positions_ends_and_duplicates(self):
        def digest(items):
            reply = Reply(0, 1, items, None)
            return classify(Path("/root"), "references", CALL, reply)["rangesSha256"]

        a, b = location(CALL), location(CALL["definition"])
        original = digest([a, b])
        self.assertEqual(original, digest([b, a]))
        self.assertNotEqual(original, digest([a, b, b]))
        self.assertNotEqual(original, digest([a, location({**CALL, "line": 3})]))
        b["range"]["end"] = {"line": 1, "character": 8}
        self.assertNotEqual(original, digest([a, b]))

    def test_symbol_queries_check_scope_and_current_marker(self):
        item = {"name": "jump", "location": location(CALL)}
        self.assertEqual(self.status("documentSymbol", [item]), "valid")
        self.assertEqual(self.status("workspaceSymbol", [item]), "miss")
        self.assertEqual(self.status("workspaceSymbol", [{
            "name": "Type.jump()", "location": location(CALL["definition"]),
        }]), "valid")
        self.assertEqual(self.status("edit", [item]), "valid")
        self.assertEqual(self.status("edit", [dict(item, name="old")]), "miss")
        self.assertEqual(self.status("edit", []), "empty")

    def test_symbol_target_needs_an_exact_token_range_and_retains_duplicates(self):
        from verify_symbols import declaration_ranks
        root = Path("/root")
        loc = location(CALL["definition"])
        loc["range"]["end"] = {"line": 1, "character": 8}
        hit = {"name": "jump", "location": loc}
        other = {"name": "jump", "location": location(dict(CALL["definition"], line=30))}
        foreign = {"name": "jump", "location": dict(loc, uri="file:///outside/target.py")}
        self.assertEqual(declaration_ranks(root, CALL, [other, hit, foreign]), [2])
        self.assertEqual(declaration_ranks(root, CALL, [hit, hit]), [1, 2])
        self.assertEqual(declaration_ranks(root, CALL, [foreign, other, dict(hit, name="prefixjump")]), [])
        loc["range"]["end"]["character"] = 7
        self.assertEqual(declaration_ranks(root, CALL, [hit]), [])
        self.assertEqual(declaration_ranks(root, dict(CALL, symbol="a𐐀"), [dict(hit, name="a𐐀")]), [1])

    def test_prioritize_exact_names_over_case_and_substrings(self):
        from verify_symbols import exact_prefix
        exact, case, substring = [{"name": name} for name in ("set", "Set", "reset")]
        self.assertEqual(exact_prefix("set", [exact, exact, case, substring]), 2)
        for rows in ([substring, exact], [case, exact], [substring, case]):
            with self.assertRaises(ValueError):
                exact_prefix("set", rows)

    def test_percentiles_include_empty_results_and_keep_failures_visible(self):
        result = counts([{"status": status, "ms": ms} for status, ms in (
            ("valid", 8), ("miss", 3), ("empty", 1), ("error", 4), ("timeout", 100))])
        self.assertEqual(result["p50Ms"], 3)
        self.assertEqual(result["validLatency"]["p50Ms"], 8)
        self.assertEqual([result[k] for k in ("n", "responses", "errors", "timeouts")],
                         [5, 3, 1, 1])
        self.assertIsNone(counts([{"status":"empty", "ms":2}])["validLatency"]["p50Ms"])
        self.assertEqual(percentiles(range(1, 101)), {"p50Ms":50,"p95Ms":95,"p99Ms":99})

    def test_steady_window_excludes_partial_process_trees_and_peak(self):
        sampler = Memory(0)
        sampler.thread = type("Stopped", (), {"join": lambda self: None})()
        sampler.parents = [object(), object()]
        sampler.samples = [
            {"atMs": at, "rssMiB": rss, "roots": roots, "processes": roots + 1}
            for at, rss, roots in ((1, 100, 2), (2, 80, 2), (3, 50, 2), (4, 1, 1), (5, 99, 2))
        ]
        stats = sampler.finish(0.002, 0.005)
        self.assertEqual(stats["peakRssMiB"], 100)
        self.assertEqual(stats["steadyRssMiB"], 65)
        self.assertEqual(stats["steadySamples"], 2)

    def test_only_the_matching_pair_shares_application_state(self):
        with tempfile.TemporaryDirectory() as path:
            root = Path(path)
            cold = environment(root / "one")
            probe = Path(cold["ONE_LSP_INDEX_CACHE"]) / "sentinel"
            probe.write_text("cold")
            self.assertTrue(probe.exists())
            self.assertEqual(cold["HOME"], environment(root / "one")["HOME"])
            self.assertEqual(list(Path(environment(root / "native")["ONE_LSP_INDEX_CACHE"]).iterdir()), [])


# A real child replies in reverse order, requests folders and ignores one ID.
ECHO = r"""
import json,sys
def send(message):
    data = json.dumps(dict(message,jsonrpc="2.0")).encode()
    sys.stdout.buffer.write(b"Content-Length: %d\r\n\r\n" % len(data) + data)
    sys.stdout.buffer.flush()
while True:
    header=sys.stdin.buffer.readline()
    if not header: break
    sys.stdin.buffer.readline()
    msg=json.loads(sys.stdin.buffer.read(int(header.split(b":")[1])))
    method=msg.get("method")
    if method=="initialize":
        init=msg["id"]
        send({"id":init,"method":"workspace/workspaceFolders"})
    if method is None:
        assert len(msg["result"])==2
        send({"id":init,"result":{"capabilities":{"textDocumentSync":{"change":2}}}})
    if method=="wait": pending=msg["id"]
    if method=="ready":
        send({"id":msg["id"],"result":2})
        send({"id":pending,"result":1})
    if method=="hang": continue
    if method=="$/cancelRequest":
        send({"id":msg["params"]["id"],"result":"late"})
    if method=="shutdown": send({"id":msg["id"],"result":None})
    if method=="exit": break
"""


class PairedReplayTests(unittest.TestCase):
    def test_stability_includes_range_ends_across_all_trials(self):
        from compare_navigation import unstable_queries
        first = dict(definition={"rangesSha256": "a"}, references={"rangesSha256": "b"})
        second = dict(definition={"rangesSha256": "d"}, references={"rangesSha256": "e"})
        changed = {**second, "references": {"rangesSha256": "f"}}
        self.assertEqual(unstable_queries([first, second] * 3, 2),
                         {"definition": [], "references": []})
        rows = [first, second, first, changed, first, second]
        self.assertEqual(unstable_queries(rows, 2), {"definition": [], "references": [1]})
        with self.assertRaises(ValueError):
            unstable_queries(rows[:-1], 2)

    def test_serial_trials_cannot_shift_timings_or_mix_servers(self):
        from compare_navigation import pool_serial
        trial = dict(server={"version": "A"}, planSha256="p", sourceSha256="s", timeout=90,
                     replies=["site"], requestMs=[5])
        later = {**trial, "replies": ["next"], "requestMs": [17]}
        both = pool_serial(iter([trial, later]), 1)
        self.assertEqual(both["replies"], ["site", "next"])
        self.assertEqual(both["requestMs"], [5, 17])
        self.assertEqual(trial["requestMs"], [5])
        for change in (dict(server={"version": "B"}), dict(timeout=100), dict(sourceSha256="t"),
                       dict(planSha256="p2"), dict(requestMs=[]), dict(replies=[])):
            with self.subTest(change=change), self.assertRaises(ValueError):
                pool_serial([trial, {**later, **change}], 1)
        with self.assertRaises(ValueError):
            pool_serial([{**trial, "requestMs": []}, {**later, "requestMs": [5, 17]}], 1)

    def test_reference_gains_require_all_old_ranges_and_native_confirmation(self):
        from compare_navigation import verified_reference_gain
        from probes import range_digest

        def reply(*lines):
            return {"locations": [["a.ts", n, 1] for n in lines],
                    "rangesSha256": range_digest([("a.ts", n, 1, n, 5) for n in lines])}

        old, new, native = reply(1, 3), reply(1, 2, 3), reply(1, 2, 3, 4)
        self.assertEqual(verified_reference_gain(CALL, old, new, native), [("a.ts", 2, 1, 2, 5)])
        self.assertEqual(verified_reference_gain(CALL, old, new, dict(native, external=3)),
                         [("a.ts", 2, 1, 2, 5)])
        with self.assertRaises(ValueError):
            verified_reference_gain(CALL, old, new, dict(old, external=3))
        for candidate in [reply(2, 3), reply(1, 2, 3, 5), reply(1, 2, 2, 3),
                          dict(new, rangesSha256="a" * 64), dict(new, external=1),
                          dict(new, duplicates=1), dict(new, malformed=1)]:
            with self.assertRaises(ValueError):
                verified_reference_gain(CALL, old, candidate, native)
        for bad in [dict(old, rangesSha256="b" * 64), dict(native, rangesSha256="b" * 64)]:
            with self.assertRaises(ValueError):
                verified_reference_gain(CALL, bad, new, native)
            with self.assertRaises(ValueError):
                verified_reference_gain(CALL, old, new, bad)

    def test_native_extra_declaration_is_counted_separately(self):
        from compare_navigation import reference_start_sets

        def row(*locations):
            return {"references": {"locations": locations}}

        use = ["use.py", 2, 7]
        decl = ["target.py", 1, 4]
        another = ["target.py", 8, 4]
        got = reference_start_sets([CALL] * 5, [row(use)] * 5,
                                   [row(use), row(decl, use), row(decl), row(use, another),
                                    row(use, decl, another)])
        self.assertEqual(got, {"same": 1, "onlyExtraNativeDeclaration": 1, "other": 3})

    def test_paired_replay_checks_locations_and_order(self):
        from compare_navigation import check_answers, navigation
        event = {"method": "references", "index": 0, "batch": 1, "results": 2, "status": "valid",
                 "external": 0, "duplicates": 0, "malformed": 0, "rangesSha256": "a" * 64}
        expected = list(navigation({"events": [event]}))
        matches = {"references": 0}
        for change in ({"rangesSha256": "b" * 64}, {"index": 1}, {"batch": 2}, {"status": "miss"},
                       {"rangesSha256": ""}, {"duplicates": 1}, {"malformed": 1}):
            with self.subTest(change=change), self.assertRaises(ValueError):
                check_answers(expected, {"events": [{**event, **change}]}, "test", matches)
        self.assertEqual(matches["references"], 0)
        check_answers(expected, {"events": [event]}, "test", matches)
        self.assertEqual(matches["references"], 1)

    def test_proven_reference_change_cannot_move_between_positions_or_trials(self):
        from compare_navigation import check_answers, navigation
        event = {"method": "references", "index": 2, "batch": 1, "results": 2, "status": "valid",
                 "external": 0, "duplicates": 0, "malformed": 0, "rangesSha256": "a" * 64}
        new = dict(event, results=3, rangesSha256="b" * 64)
        before = list(navigation({"events": [event]}))
        proved = {2: (before[0][1], next(navigation({"events": [new]}))[1])}
        matches = {"references": 0}
        check_answers(before, {"events": [new]}, "test", matches, gains=proved)
        self.assertEqual(matches["references"], 0)
        for answer in (event, dict(new, results=2), dict(new, index=1), dict(new, duplicates=1)):
            with self.assertRaises(ValueError):
                check_answers(before, {"events": [answer]}, "test", matches, gains=proved)
        with self.assertRaises(ValueError):
            check_answers(before, {"events": [event]}, "test", matches, native=True, gains=proved)

    def test_builds_run_on_same_platform_with_different_binaries(self):
        from compare_navigation import check_servers
        version = {"platform": ["Linux", "x86_64"], "sha256": "1" * 64}
        runs = {"before": {"one": version}, "after": {"one": version}, "native": {"ts": version}}
        with self.assertRaises(ValueError):
            check_servers(runs)
        runs["after"] = {"one": {**version, "sha256": "a" * 64}}
        check_servers(runs)
        runs["native"] = {"ts": {"platform": ["Linux", "aarch64"]}}
        with self.assertRaises(ValueError):
            check_servers(runs)

    def test_serial_timings_require_every_validated_answer(self):
        from compare_navigation import serial_answers
        methods = ["definition", "references"]
        reply = {"rangesSha256": "a" * 64, "locations": []}
        timings = {"definition": 0.0, "references": 12.5}
        run = {"replies": [dict.fromkeys(methods, reply)], "requestMs": [timings]}
        self.assertEqual(list(serial_answers(run, 1)), [(op, reply, timings[op]) for op in methods])
        for bad in [{**run, "requestMs": []}, {**run, "requestMs": [dict(timings, references=-1)]},
                    {**run, "replies": [dict.fromkeys(methods, dict(reply, malformed=1))]}]:
            with self.assertRaises(ValueError):
                list(serial_answers(bad, 1))

    def test_first_lookups_reset_on_restart(self):
        from compare_navigation import split
        trace = {"events": [{"method": "definition", "status": "valid", "index": index, "ms": latency}
                            for index, latency in [(1, 25), (2, 100), (1, 3), (2, 4)]]}
        result = split([trace, trace], "definition")
        self.assertEqual(result["first"]["n"], 4)
        self.assertEqual(result["first"]["p95Ms"], 100)
        self.assertEqual(result["repeat"]["p95Ms"], 4)


class ProtocolTests(unittest.IsolatedAsyncioTestCase):
    async def test_concurrent_reads_cancellation_and_bidirectional_ids(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            client = await Server.launch([sys.executable, "-c", ECHO],
                                         {"go":root, "py":root}, root / "state")
            try:
                ack = await client.initialize({"go":{"language":"go"}, "py":{"language":"python"}}, True, 4)
                self.assertIsNone(ack.error)
                self.assertEqual(client.sync, "incremental")
                self.assertEqual((await client.request("hang", {}, .02)).error, "timeout")
                first, second = await asyncio.gather(client.request("wait", {}, 3),
                                                      client.request("ready", {}, 3))
                self.assertEqual((first.result, second.result), (1, 2))
                self.assertLessEqual(second.end, first.end)
                self.assertFalse(client.pending)
            finally:
                await client.close()
            self.assertIsNotNone(client.process.returncode)


    async def test_mixed_load_round_robins_and_requires_visible_edits(self):
        class Observer:
            sync = "incremental"

            def __init__(self):
                self.docs = []
                self.calls = []
                self.edits = []
                self.busy = self.peak = 0

            def send(self, method, params):
                if method == "textDocument/didOpen":
                    self.docs.append(params["textDocument"]["uri"])
                if method == "textDocument/didChange":
                    change, = params["contentChanges"]
                    self.edits.append(change["text"])

            async def request(self, method, params, limit):
                self.calls.append((method, params))
                self.busy += 1
                self.peak = max(self.peak, self.busy)
                await asyncio.sleep(0)
                self.busy -= 1
                result = []
                if method == "textDocument/documentSymbol":
                    name = self.edits[-1].split()[1].split("(")[0] if self.edits else "initial"
                    result = [{"name":name,"range":{},"selectionRange":{}}]
                return Reply(monotonic(), monotonic(), result)

        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            keys = ("go", "py")
            clients = {key: Observer() for key in keys}
            files = [(key, item) for i in range(10) for key in keys
                     for item in ["use.py" if i == 0 else "target.py" if i == 1 else f"other{i}"]]
            for key, path in files:
                (root / key).mkdir(exist_ok=True)
                (root / key / path).write_text("original\n")
            plan = {"inputs":clients, "queries":{k:[CALL] for k in keys}, "files":files}
            args = SimpleNamespace(sources=root, edits=50, requests=100, concurrency=8,
                                   timeout=1, edit_timeout=1)
            trace = Trace(args, plan, clients, monotonic())
            await trace.run()
            self.assertEqual(len(trace.events), 450 + len(keys))
            barriers = trace.events[:len(keys)]
            self.assertEqual({r["project"] for r in barriers}, set(keys))
            self.assertTrue(all(r["method"] == "openBarrier" and r["status"] == "valid" for r in barriers))
            for client in clients.values():
                self.assertEqual(len(set(client.docs)), 10)
                self.assertEqual(len(set(client.edits)), 25)
                self.assertEqual(client.peak, 4)
                for method, part in [("definition", "use.py"), ("references", "target.py")]:
                    positions = [p for m, p in client.calls if m == "textDocument/" + method]
                    self.assertEqual(len(positions), 50)
                    self.assertTrue(all(p["textDocument"]["uri"].endswith("/" + part) for p in positions))
            self.assertTrue(all((root / k / path).read_text() == "original\n" for k, path in files))
            self.assertEqual(sum(e["status"] == "valid" and e["method"] == "edit"
                                 for e in trace.events), 50)


if __name__ == "__main__":
    unittest.main()
