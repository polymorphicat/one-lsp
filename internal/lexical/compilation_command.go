package lexical

import (
	"path/filepath"
	"strings"
)

// Compile commands are untrusted project data. Only the literal arguments
// needed for indexing are interpreted. Never run a command or expand a
// response file, environment variable, wildcard or command substitution.
type compileCommand struct {
	Directory string   `json:"directory"`
	File      string   `json:"file"`
	Arguments []string `json:"arguments"`
	Command   string   `json:"command"`
}

// Clang's JSON format prefers an argument vector. CMake also emits simple
// shell-quoted command strings. Reject other shell syntax without guessing.
func compileWords(command string) []string {
	if len(command) > 64<<10 || strings.ContainsAny(command, "\n\r\x00") {
		return nil
	}
	var args []string
	var token strings.Builder
	var quote byte
	started := false
	for i := 0; i < len(command); i++ {
		c := command[i]
		switch {
		case c == quote:
			quote = 0
		case quote == '\'':
			token.WriteByte(c)
		case c == '\\':
			i++
			if i == len(command) || !strings.ContainsRune(" \t\\\"'\x60$", rune(command[i])) {
				return nil
			}
			token.WriteByte(command[i])
		case c == '$' || c == '\x60':
			return nil
		case quote != 0:
			token.WriteByte(c)
		case c == '"' || c == '\'':
			quote = c
		case c == ' ' || c == '\t':
			if started {
				args = append(args, token.String())
				token.Reset()
				started = false
			}
			continue
		case strings.ContainsRune(";|&<>*?[]()~#", rune(c)):
			return nil
		default:
			token.WriteByte(c)
		}
		started = true
	}
	if quote != 0 {
		return nil
	}
	if started {
		args = append(args, token.String())
	}
	return args
}

func compilerPath(dir, path string) string {
	path = filepath.FromSlash(path)
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(dir, path)
}

func (command *compileCommand) flags(dir string) *nativeFlags {
	args := command.Arguments
	if args == nil {
		args = compileWords(command.Command)
	}
	if len(args) < 2 || args[0] == "" || strings.ContainsAny(args[0], "=\r\n\x00") {
		return nil
	}
	for _, arg := range args {
		switch {
		case strings.HasPrefix(arg, "@"), strings.HasPrefix(arg, "-include"),
			strings.HasPrefix(arg, "-imacros"), strings.HasPrefix(arg, "-iquote"),
			strings.HasPrefix(arg, "-isystem"), strings.HasPrefix(arg, "-idirafter"),
			strings.HasPrefix(arg, "-Wp,"), strings.HasPrefix(arg, "-X"),
			arg == "--", arg == "-I-":
			return nil
		}
	}
	profile, err := parseNativeFlags(args[1:])
	if err != nil {
		return nil
	}
	for i, path := range profile.dirs {
		profile.dirs[i] = compilerPath(dir, path)
	}
	// With an explicit command, don't guess root/include or a CMake target
	// when the actual search list is empty. Quoted local files still work.
	profile.uncertainDirs = len(profile.dirs) == 0
	return profile
}
