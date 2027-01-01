"""Offline controls for the CodeNarc native comparison."""
from pathlib import Path
from tempfile import TemporaryDirectory
import unittest

from groovy_control import sites
from probes import groovy_definition, normalized


class GroovyControlTest(unittest.TestCase):
    def setUp(self):
        temp = TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name).resolve()
        self.api = self.root / "Maths.groovy"
        self.api.write_text("@CompileStatic\nfinal class Maths {\n    static int sum(int x) { return x }\n}\n")

    def span(self, line, col, end, last):
        return {"uri": self.api.as_uri(), "range": {
            "start": {"line": line, "character": col}, "end": {"line": end, "character": last}}}

    def test_only_project_the_header_and_retain_the_original_location(self):
        values = [self.span(0, 0, 3, 1)]
        cls = groovy_definition(self.root, values)
        self.assertEqual(cls["locations"], [("Maths.groovy", 1, 12)])
        self.assertEqual(cls["nativeLocations"], [("Maths.groovy", 0, 0)])
        self.assertEqual(normalized(self.root, values)["locations"], cls["nativeLocations"])
        method = groovy_definition(self.root, [self.span(2, 4, 2, 38)])
        self.assertEqual(method["locations"], [("Maths.groovy", 2, 15)])
        self.assertEqual(method["nativeLocations"], [("Maths.groovy", 2, 4)])

    def test_never_search_for_a_name_outside_the_span(self):
        for values in ([], [self.span(1, 0, 1, 12)], [self.span(2, 4, 2, 8)],
                       [self.span(1, 0, 3, 1), self.span(2, 4, 2, 24)],
                       [{"uri": "file:///external.groovy"}], [None]):
            reply = groovy_definition(self.root, values)
            self.assertEqual(reply["locations"], reply["nativeLocations"])

    def test_seeded_imports_and_static_calls(self):
        (self.root / "App.groovy").write_text(
            "import org.codenarc.Maths\nMaths.sum(2)\nMaths.unknown()\n// Maths.sum(5)\n")
        items = sorted(sites(self.root, 123))
        self.assertEqual(items, sorted(sites(self.root, 123)))
        self.assertEqual(sorted(item[1:] for item in items), [
            ("App.groovy", 0, 20, "Maths"), ("App.groovy", 1, 6, "sum")])
