"""Locked source identities and launch settings shared by the editor-free benchmarks."""
import json
import os
import shutil
from pathlib import Path

HERE = Path(__file__).resolve().parent
LEGACY = HERE.parent / "integration" / "benchmark"


def _json(path):
    return json.loads(path.read_text(encoding="utf-8"))


def _profiles():
    large = _json(LEGACY / "large_cases.json")
    native = _json(LEGACY / "native.json")
    config = HERE / "accuracy" / "config"
    # Disabling build-on-save alone still permits a Zig project build runner.
    # ZLS resolves the compiler from PATH. Keep only the stdlib visible to it.
    zls = shutil.which("zls")
    native.update({
        "groovy": ["groovy-ls-bench"],
        "zig": ["env", "PATH=/dev/null", str(Path(zls).resolve()) if zls else "zls",
                "--config-path", str(config / "zls.json")],
        "lua": ["lua-language-server", "--configpath=" + str(config / "luals.json")],
        "dart": ["dart", "--suppress-analytics", "language-server", "--protocol=lsp"],
    })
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
    anchors["zig"] = {
        "symbol": "tokenToRange", "caller": "src/features/goto.zig", "callLine": 81,
        "target": "src/offsets.zig", "defLine": 467,
        "original": "tokenToRange(&token_handle", "mutant": "tokenToRange(null, &token_handle",
    }
    anchors["lua"] = {
        "symbol": "new", "caller": "kong/plugins/jwt/handler.lua", "callLine": 174,
        "target": "kong/plugins/jwt/jwt_parser.lua", "defLine": 367,
        "original": "new(token)", "mutant": "new(token, false)",
    }
    anchors["dart"] = {
        "symbol": "validateAndNormalizeHostedUrl",
        "caller": "lib/src/authentication/credential.dart", "callLine": 65,
        "target": "lib/src/source/hosted.dart", "defLine": 61,
        "original": "validateAndNormalizeHostedUrl(json['url'] as String)",
        "mutant": "validateAndNormalizeHostedUrl(42)",
    }
    anchors["gvy"] = {
        "symbol": "setPropertyFromString",
        "caller": "org/codenarc/ruleset/PropertiesFileRuleSetConfigurer.groovy", "callLine": 109,
        "target": "org/codenarc/util/PropertyUtil.groovy", "defLine": 34,
        "original": "setPropertyFromString(rule, propertyName, value)",
        "mutant": "setPropertyFromString(rule, propertyName, 'changed')",
    }
    settings = {
        "gvy": (".groovy", (".",), ["groovy-ls-bench", "--version"]),
        "zig": (".zig", ("src",), ["zls", "--version"]),
        "lua": (".lua", ("kong",), ["lua-language-server", "--version"]),
        "dart": (".dart", ("lib",), ["dart", "--version"]),
        "go": (".go", ("pkg", "cmd", "staging/src/k8s.io", "plugin"), ["gopls", "version"]),
        "ts": (".ts", ("src/vs",), ["typescript-language-server", "--version"]),
        "py": (".py", ("django",), ["pyright", "--version"]),
        "rs": (".rs", ("tokio/src", "tokio-stream/src", "tokio-util/src",
                       "tokio-test/src", "tokio-macros/src"), ["rust-analyzer", "--version"]),
    }
    result = {}
    for key, project in _json(HERE / "projects.lock.json").items():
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


def cargo_profile():
    # Match the native analyzer's editor view explicitly. Production builds
    # can disable miri with !miri and can select different target features.
    return {"allFeatures": True, "allTargets": True, "cfgs": ["debug_assertions", "miri", "rust_analyzer"]}


def one_options(languages):
    """Use the same Cargo feature set as the native baseline, including mixed runs."""
    options = {"languages": list(languages), "indexMode": "onDemand"}
    if "rust" in options["languages"]:
        options["cargo"] = cargo_profile()
        options["cfg"] = {"setTest": True}
    return options


def native_options(key):
    """Return a new LSP initializationOptions object for each native process."""
    if key == "zig":
        options = {"enable_build_on_save": False}
        zig = shutil.which("zig")
        if zig:
            directory = Path(zig).resolve().parent
            for lib in (directory / "lib", directory.parent / "lib/zig"):
                if (lib / "std/std.zig").is_file():
                    options["zig_lib_path"] = str(lib)
                    break
        return options
    if key != "rs":
        return {}
    cargo = {**cargo_profile(), "buildScripts": {"enable": False}}
    if os.environ.get("RUST_SRC_PATH"):
        cargo["sysrootSrc"] = os.environ["RUST_SRC_PATH"]
    return {"diagnostics": {"experimental": {"enable": True}}, "checkOnSave": False,
            "cfg": {"setTest": True}, "cargo": cargo, "procMacro": {"enable": False}}
