package lexical

import (
	"path/filepath"
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"
)

// Commands are case-insensitive. Variable names are case-sensitive and live
// in a separate namespace. Do not evaluate generator expressions or execute
// included files. Only literal paths can become edges in the manifest.
func (b *builder) cmake(n *ts.Node, s *scope) {
	switch n.Kind() {
	case "function_def", "macro_def":
		s = &scope{parent: s}
	case "normal_command", "function_command", "macro_command":
		if n.Kind() == "normal_command" {
			cmd := n.NamedChild(0)
			b.use(cmd, s, "cmd:"+strings.ToLower(b.text(cmd)), "")
		}
		if n.NamedChildCount() < 2 {
			return
		}
		cmd := n.NamedChild(0)
		args := n.NamedChild(1)
		if args.Kind() != "argument_list" || args.NamedChildCount() == 0 {
			return
		}
		arg := args.NamedChild(0)
		if arg.Kind() != "argument" {
			return
		}
		raw := strings.Trim(b.text(arg), "\"")
		name := strings.ToLower(b.text(cmd))
		if s == b.top && !n.HasError() {
			switch name {
			case "target_include_directories", "add_library", "add_executable":
				// Only use target hints in a directory with one target. Do
				// not merge paths belonging to unrelated targets.
				if b.cmakeTarget != "" && b.cmakeTarget != raw {
					b.cmakeTarget = ambiguous
				} else {
					b.cmakeTarget = raw
				}
				if name == "target_include_directories" {
					b.includeArguments(args, true)
				}
			case "include_directories":
				b.includeArguments(args, false)
			}
		}
		if n.Kind() != "normal_command" {
			name = strings.TrimSuffix(n.Kind(), "_command")
		}
		if !strings.ContainsAny(raw, "$;\\") && raw != "" {
			switch name {
			case "include":
				b.module(arg, raw)
			case "add_subdirectory":
				b.module(arg, filepath.Join(raw, "CMakeLists.txt"))
			case "function", "macro":
				key := "cmd:" + strings.ToLower(raw)
				b.define(arg, b.top, 12, key)
				b.top.put(key, b.exports[key])
			case "set", "option":
				if arg.NamedChild(0) != nil && arg.NamedChild(0).Kind() == "unquoted_argument" {
					key := "var:" + raw
					b.define(arg, s, 13, "")
					t := s.names[raw]
					s.put(key, t)
					if s == b.top {
						b.exports[key] = t
					}
				}
			}
		}
	case "variable":
		if n.Parent().Kind() == "normal_var" {
			key := "var:" + b.text(n)
			if t, ok := s.lookup(key); ok {
				b.reference(n, t)
			} else {
				b.reference(n, binding{module: included, name: key})
			}
		}
		return
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		b.cmake(n.NamedChild(i), s)
	}
}

// Store only source-relative strings. Shared cached files must not capture
// any root paths or target bindings from the current session.
func (b *builder) includeArguments(args *ts.Node, target bool) {
	enabled := !target
	for i := uint(0); i < args.NamedChildCount(); i++ {
		arg := args.NamedChild(i)
		if arg.Kind() != "argument" || target && i == 0 {
			continue
		}
		dir := strings.Trim(b.text(arg), "\"")
		switch dir {
		case "SYSTEM", "AFTER", "BEFORE":
			continue
		case "INTERFACE", "PRIVATE", "PUBLIC":
			enabled = dir != "INTERFACE"
			continue
		}
		if !enabled || dir == "" || len(dir) > 4096 || strings.ContainsAny(dir, ";\\\x00") {
			continue
		}
		if target {
			b.targetDirs = append(b.targetDirs, dir)
		} else {
			b.includeDirs = append(b.includeDirs, dir)
		}
	}
}

// Only consult the CMakeLists files supplied by the same workspace.
func (idx *Index) NativeConfigs(path string, load func(string)) {
	if Family(path) != "native" {
		return
	}
	dir := filepath.Dir(path)
	root := idx.root(dir)
	walkConfigs(dir, root, load)
}

func walkConfigs(dir, root string, load func(string)) {
	if root == "" {
		return
	}
	for {
		load(filepath.Join(dir, "CMakeLists.txt"))
		if dir == root || filepath.Dir(dir) == dir {
			break
		}
		dir = filepath.Dir(dir)
	}
}

func (idx *Index) headerDirs(f *file, root string) []string {
	if dirs, ok := idx.includePaths[f.dir]; ok {
		return dirs
	}
	var dirs []string
	walkConfigs(f.dir, root, func(path string) {
		cfg := idx.files[path]
		if cfg == nil {
			return
		}
		for _, raw := range cfg.includeDirs {
			if len(dirs) >= 128 {
				break
			}
			base := cfg.dir
			for _, prefix := range []string{"${PROJECT_SOURCE_DIR}", "${CMAKE_SOURCE_DIR}", "${CMAKE_CURRENT_SOURCE_DIR}", "${CMAKE_CURRENT_LIST_DIR}"} {
				if raw == prefix || strings.HasPrefix(raw, prefix+"/") {
					if prefix == "${PROJECT_SOURCE_DIR}" || prefix == "${CMAKE_SOURCE_DIR}" {
						base = root
					}
					raw = strings.TrimPrefix(strings.TrimPrefix(raw, prefix), "/")
					break
				}
			}
			if strings.Contains(raw, "$") || filepath.IsAbs(raw) {
				continue
			}
			if dir := filepath.Join(base, raw); idx.root(dir) == root {
				dirs = append(dirs, dir)
			}
		}
	})
	if idx.includePaths == nil {
		idx.includePaths = make(map[string][]string)
	}
	idx.includePaths[f.dir] = dirs
	return dirs
}
