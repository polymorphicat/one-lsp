"""Locked source identities and launch settings shared by the editor-free benchmarks."""
import json
import os
from pathlib import Path

HERE = Path(__file__).resolve().parent
LEGACY = HERE.parent / "integration" / "benchmark"


def _json(path):
    return json.loads(path.read_text(encoding="utf-8"))


def _profiles():
    large = _json(LEGACY / "large_cases.json")
    native = _json(LEGACY / "native.json")
    anchors = {
        key: {name: large[key][name] for name in
              ("caller", "callLine", "target", "defLine", "symbol", "original", "mutant")}
        for key in ("go", "ts", "rs")
    }
    anchors["py"] = {
        "symbol": "iri_to_uri",
        "caller": "django/http/response.py", "callLine": 636,
        "target": "django/utils/encoding.py", "defLine": 107,
        "original": "iri_to_uri(redirect_to)", "mutant": "iri_to_uri('changed')",
    }
    settings = {
        "go": (".go", ("pkg", "cmd", "staging/src/k8s.io", "plugin"), ["gopls", "version"]),
        "ts": (".ts", ("src/vs",), ["typescript-language-server", "--version"]),
        "py": (".py", ("django",), ["pyright", "--version"]),
        "rs": (".rs", ("tokio/src", "tokio-stream/src", "tokio-util/src",
                       "tokio-test/src", "tokio-macros/src"), ["rust-analyzer", "--version"]),
    }
    result = {}
    for key, project in _json(HERE / "projects.lock.json").items():
        if key not in settings:
            continue
        extension, scopes, version = settings[key]
        result[key] = {
            **project, **anchors[key], "extension": extension, "scopes": scopes,
            "native": native[project["language"]], "version": version,
        }
    return result


PROJECTS = _profiles()


def select(keys=None):
    """Return profiles in requested order. Unknown project IDs are errors."""
    return {key: PROJECTS[key] for key in (PROJECTS if keys is None else keys)}


def native_options(key):
    """Return a new LSP initializationOptions object for each native process."""
    if key != "rs":
        return {}
    cargo = {"allFeatures": True, "buildScripts": {"enable": False}}
    if os.environ.get("RUST_SRC_PATH"):
        cargo["sysrootSrc"] = os.environ["RUST_SRC_PATH"]
    return {"diagnostics": {"experimental": {"enable": True}}, "checkOnSave": False,
            "cargo": cargo, "procMacro": {"enable": False}}
