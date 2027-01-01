"""CodeNarc controls for the pinned Groovy LS, which returns declaration spans."""
from hashlib import sha256
import re
from urllib.parse import unquote, urlsplit
from pathlib import Path

STATIC = re.compile(r"\b([A-Z]\w*)\.(\w+)\s*\(")
IMPORT = re.compile(r"^import\s+org\.codenarc\.(?:\w+\.)*(\w+)\s*$")
TYPE = re.compile(r"\b(?:class|interface|trait|enum)\s+(\w+)\b")
METHOD = re.compile(r"\bstatic\b[^;{(]*?\b(\w+)\s*\(")


def sites(root, seed):
    """Sample named imports and explicit static method calls in the source tree."""
    files = {}
    for path in root.rglob("*.groovy"):
        if path.stem in files:
            raise ValueError("expected unique primary filenames in the CodeNarc snapshot")
        files[path.stem] = path.read_text(encoding="utf-8")
    methods = {name: {match[1] for line in text.splitlines() for match in METHOD.finditer(line)}
               for name, text in files.items()}
    for path in root.rglob("*.groovy"):
        name = path.relative_to(root).as_posix()
        for line, code in enumerate(files[path.stem].split("\n")):
            if code.lstrip().startswith(("/", "*", "#")):
                continue
            for pattern in (IMPORT, STATIC):
                for match in pattern.finditer(code):
                    if match[1] == path.stem or match[1] not in files:
                        continue
                    if pattern is STATIC and match[2] not in methods[match[1]]:
                        continue
                    offset = len(code[:match.start(match.lastindex)].encode("utf-16-le")) // 2
                    key = f"{seed}/gvy/{name}/{line}/{offset}".encode()
                    yield sha256(key).digest(), name, line, offset, match[match.lastindex]


def declaration(root, value):
    """Return a copy with the native range start projected onto its declared name.

    Inspect only the header at the start of a single internal declaration range.
    Never search other files, inspect the expected target, or adjust One LSP.
    """
    if not isinstance(value, list) or len(value) != 1:
        return value
    item = value[0]
    try:
        uri = urlsplit(item["uri"])
        if uri.scheme != "file" or uri.netloc not in ("", "localhost"):
            return value
        path = Path(unquote(uri.path)).resolve()
        if not path.is_relative_to(root.resolve()) or path.suffix != ".groovy":
            return value
        span = item["range"]
        a, b = span["start"], span["end"]
        if a["line"] < 0 or a["character"] < 0:
            return value
        lines = path.read_text(encoding="utf-8").split("\n")
        for i in range(a["line"], min(b["line"] + 1, a["line"] + 8)):
            start = a["character"] if i == a["line"] else 0
            limit = b["character"] * 2 if i == b["line"] else None
            code = lines[i].encode("utf-16-le")[start * 2:limit].decode("utf-16-le")
            if not code.strip() or code.lstrip().startswith("@"):
                continue
            header = code.partition("{")[0]
            match = TYPE.search(header) or METHOD.search(header)
            if match:
                column = start + len(code[:match.start(1)].encode("utf-16-le")) // 2
                pos = {"line": i, "character": column}
                return [{**item, "range": {**span, "start": pos}}]
            break
    except (TypeError, KeyError, ValueError, IndexError, OSError):
        return value
    return value
