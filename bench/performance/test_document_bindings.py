"""Offline checks for the TypeScript document symbol replay."""
from copy import deepcopy
import unittest

from verify_document_bindings import document_bindings, expected_bindings


def span(line, column, end_line, end_column):
    return {"start": {"line": line, "character": column},
            "end": {"line": end_line, "character": end_column}}


class DocumentBindingsTests(unittest.TestCase):
    def setUp(self):
        text = "🌱 Box\n  item()\n  item"
        paths = [(("Box", 5, 0, 3), ("item", 6, 1, 2)),
                 (("Box", 5, 0, 3), ("item", 7, 2, 2))]
        self.expected = expected_bindings(text, paths)
        self.symbol = {
            "name": "Box", "kind": 5, "range": span(0, 0, 2, 6), "selectionRange": span(0, 3, 0, 6),
            "children": [
                {"name": "item", "kind": 6, "range": span(1, 2, 1, 8), "selectionRange": span(1, 2, 1, 6)},
                {"name": "item", "kind": 7, "range": span(2, 2, 2, 6), "selectionRange": span(2, 2, 2, 6)},
            ],
        }

    def test_order_and_declaration_delimiters_do_not_change_token_identity(self):
        self.symbol["children"].reverse()
        self.symbol["children"][1]["range"] = span(1, 2, 1, 6)
        self.assertEqual(document_bindings([self.symbol], self.expected), self.expected)
        with self.assertRaises(ValueError):
            expected_bindings("🌱 Box", [(("Box", 5, 0, 2),)])

    def test_missing_extra_and_duplicated_names(self):
        method, field = self.symbol["children"]
        for children in ([method], [method, method], [method, field, field]):
            actual = document_bindings([{**self.symbol, "children": children}], self.expected)
            self.assertNotEqual(actual, self.expected)
        # A different name must not hide an extra occupant of a pinned selection.
        extra = {**field, "name": "other"}
        self.assertNotEqual(document_bindings([self.symbol, extra], self.expected), self.expected)

    def test_wrong_parent_kind_or_selection(self):
        for parent, patch in ((True, {"name": "Bag"}), (True, {"kind": 11}),
                              (False, {"kind": 7}), (False, {"selectionRange": span(1, 2, 1, 8)})):
            root = deepcopy(self.symbol)
            node = root if parent else root["children"][0]
            node.update(patch)
            self.assertNotEqual(document_bindings([root], self.expected), self.expected)

    def test_malformed_hierarchy_and_outside_selection(self):
        for patch in ({"children": {}}, {"range": span(1, 0, 2, 6)},
                      {"selectionRange": span(0, 3, 0, 3)}, {"kind": True}):
            with self.assertRaises(ValueError):
                document_bindings([{**self.symbol, **patch}], self.expected)


if __name__ == "__main__":
    unittest.main()
