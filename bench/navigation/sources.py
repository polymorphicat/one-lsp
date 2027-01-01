"""Read exact, reviewable UTF-16 positions from small source projects."""
from dataclasses import dataclass
from hashlib import sha256
import json
from pathlib import Path
import re

from .cases import Fixture, Query

ROOT = Path(__file__).resolve().parent / "testdata"
METHODS = ("definition", "declaration", "typeDefinition", "implementation", "references")
WORD = re.compile(r"[$a-zA-Z_][$a-zA-Z0-9_]*")


@dataclass(frozen=True)
class Mutation:
    at: str
    before: str
    after: str
    empty: tuple[str, ...]
    restore: tuple[str, ...] = ("definition",)


@dataclass
class Project(Fixture):
    mutation: Mutation
    digest: str

    @property
    def methods(self):
        return tuple(dict.fromkeys(q.method for q in self.queries))


def prefix(line, column):
    if type(column) is not int or column < 0:
        raise ValueError(f"invalid UTF-16 column {column}")
    return line.encode("utf-16-le")[:column * 2].decode("utf-16-le")


def read_project(root):
    raw = (root / "case.json").read_bytes()
    spec = json.loads(raw)
    digest = sha256(raw)
    files = {}
    for name in spec["files"]:
        path = root / name
        if (Path(name).is_absolute() or not path.resolve().is_relative_to(root.resolve()) or "\\" in name
                or path.relative_to(root).as_posix() != name or name in files or ".." in path.parts):
            raise ValueError(f"{root.name}: invalid source path {name}")
        data = path.read_bytes()
        digest.update(sha256(data).digest())
        files[name] = data.decode("utf-8")

    tokens = {}
    for tag, (name, line, column, spelling) in spec["tokens"].items():
        if type(line) is not int or line < 0:
            raise ValueError(f"{root.name}: invalid line for {tag}")
        text = files[name].splitlines()[line]
        start = len(prefix(text, column))
        found = WORD.match(text, start)
        previous = text[start - 1] if start else ""
        inside = WORD.fullmatch(previous) and not (previous == "$" and name.endswith(".sh"))
        if not found or found[0] != spelling or inside:
            raise ValueError(f"{root.name}: stale source token {tag}")
        tokens[tag] = (name, line, column)

    queries, seen = [], set()
    for method, source, *targets in spec["checks"]:
        key = (method, tokens[source])
        if (method not in METHODS or key in seen
                or len({tokens[t] for t in targets}) != len(targets)):
            raise ValueError(f"{root.name}: invalid query {method} at {source}")
        seen.add(key)
        queries.append(Query(method, source, tuple(targets), f"{method} at {source}"))
    edit = spec["mutation"]
    at = edit["at"]
    mutation = Mutation(at, spec["tokens"][at][3], edit["replace"], tuple(edit["empty"]),
                        tuple(edit.get("restore", ["definition"])))
    bound = {q.method for q in queries if q.at == at and q.targets}
    if (not WORD.fullmatch(mutation.after) or mutation.before == mutation.after
            or not mutation.empty or not set(mutation.empty) <= set(METHODS)
            or len(mutation.empty) != len(set(mutation.empty))
            or not mutation.restore or not set(mutation.restore) <= bound or "definition" not in bound
            or len(mutation.restore) != len(set(mutation.restore))):
        raise ValueError(f"{root.name}: invalid edit at {at}")
    return Project(tuple(spec["languages"]), files, tokens, tuple(queries), mutation, digest.hexdigest())


PROJECTS = {f"source-{p.parent.name}": read_project(p.parent) for p in sorted(ROOT.glob("*/case.json"))}
