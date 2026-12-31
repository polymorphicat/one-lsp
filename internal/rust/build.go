package rust

import (
	"regexp"
	"strconv"
	"strings"
)

// A deliberately closed subset: one entry point containing unconditional
// println! calls with literal Cargo instructions. Reject the entire file if
// any part could change the output (including macro shadowing or control flow).
// No host environment or filesystem participates in extraction.
type buildOutput struct {
	Cfg []string          `json:"cfg,omitempty"`
	Env map[string]string `json:"env,omitempty"`
}

var (
	buildStart = regexp.MustCompile(`^fn\s+main\s*\(\s*\)\s*\{`)
	buildPrint = regexp.MustCompile(`^println\s*!\s*\(\s*("([^"\\{}\r\n]|\\")*"|r#"[^{}\r\n]*?"#)\s*\)\s*;`)
	buildCfg   = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z_0-9]*(="[a-zA-Z0-9_.+-]*")?$`)
	buildKey   = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)
)

func skipBuildSpace(text string) string {
	for {
		text = strings.TrimLeft(text, " \r\n\t")
		if !strings.HasPrefix(text, "//") {
			return text
		}
		_, text, _ = strings.Cut(text, "\n")
	}
}

func literalBuild(text string) *buildOutput {
	if len(text) > 64<<10 || strings.ContainsRune(text, 0) {
		return nil
	}
	text = skipBuildSpace(text)
	start := buildStart.FindString(text)
	if start == "" {
		return nil
	}
	text = text[len(start):]
	out := &buildOutput{}
	for i := 0; i <= 128; i++ {
		text = skipBuildSpace(text)
		if strings.HasPrefix(text, "}") && skipBuildSpace(text[1:]) == "" {
			return out
		}
		match := buildPrint.FindStringSubmatch(text)
		if match == nil {
			return nil
		}
		text = text[len(match[0]):]
		raw := match[1]
		var line string
		if strings.HasPrefix(raw, "r#") {
			line = raw[3 : len(raw)-2]
			if strings.Contains(line, `"#`) {
				return nil
			}
		} else {
			var err error
			line, err = strconv.Unquote(raw)
			if err != nil {
				return nil
			}
		}
		instruction, ok := strings.CutPrefix(line, "cargo:")
		if !ok {
			return nil
		}
		key, value, ok := strings.Cut(strings.TrimPrefix(instruction, ":"), "=")
		if !ok {
			return nil
		}
		switch key {
		case "rustc-cfg":
			name, _, _ := strings.Cut(value, "=")
			if !buildCfg.MatchString(value) || strings.HasPrefix(name, "target_") {
				return nil
			}
			switch name {
			case "feature", "test", "debug_assertions", "panic", "unix", "windows", "proc_macro":
				return nil
			}
			out.Cfg = append(out.Cfg, value)
		case "rustc-env":
			name, v, ok := strings.Cut(value, "=")
			if !ok || !buildKey.MatchString(name) || name == "OUT_DIR" || strings.HasPrefix(name, "CARGO_") {
				return nil
			}
			if out.Env == nil {
				out.Env = map[string]string{}
			}
			out.Env[name] = v
		case "rerun-if-changed", "rerun-if-env-changed", "rustc-check-cfg", "warning":
			// These do not alter the compilation inputs.
		default:
			return nil
		}
	}
	return nil
}
