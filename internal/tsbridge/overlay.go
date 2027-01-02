package tsbridge

import (
	"iter"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/microsoft/typescript-go/internal/collections"
	"github.com/microsoft/typescript-go/internal/tsoptions"
	"github.com/microsoft/typescript-go/internal/tspath"
	"github.com/microsoft/typescript-go/internal/vfs"
	"github.com/microsoft/typescript-go/internal/vfs/vfstest"
)

// The compiler probes many missing files while resolving an import. An
// fstest.MapFS miss scans every submitted path for an implicit directory.
// Resolve membership directly; only ReadFile may load a document version.
type FileSet struct {
	// An in-progress project may share completed, immutable TypeScript
	// parses with a bounded definition on this same workspace manifest.
	// No source text is read here and no tree remains here after the build.
	pending  atomic.Pointer[preparedSources]
	files    map[string]string
	entries  map[string]vfs.Entries
	ambient  bool
	metadata func() vfs.FS
}

// NewFileSet takes ownership of the manifest. It contains paths only and
// can be reused until the workspace gains or loses a resolution candidate.
func NewFileSet(files map[string]string) *FileSet {
	entries, declarations := directoryIndex(files)
	return &FileSet{
		files: files, entries: entries, ambient: declarations > 0 && declarations <= maxAmbientFiles,
		// Preserve the compiler adapter's metadata semantics for uncommon
		// operations without sorting the entire workspace on each query.
		metadata: sync.OnceValue(func() vfs.FS { return vfstest.FromMap(files, true) }),
	}
}

func (f *FileSet) Paths() iter.Seq[string] { return maps.Keys(f.files) }

func (f *FileSet) Contains(name string) bool {
	_, ok := f.files[name]
	return ok
}

// Don't add generated SDKs to every keystroke. Beyond this budget keep
// explicit imports and triple-slash references, never an arbitrary subset.
const maxAmbientFiles = 32

// Only the compiler can apply the project's files/include/exclude rules.
// A declaration must belong to the same configured project as the caller.
func (f *FileSet) declarationRoots(active string, project *tsoptions.ParsedCommandLine) []string {
	selected := project.FileNames()
	if !slices.Contains(selected, active) {
		return nil
	}
	var explicit map[string]bool
	if !f.ambient {
		explicit = explicitDeclarations(project)
	}
	var roots []string
	for _, name := range selected {
		if name != active && f.Contains(name) && tspath.IsDeclarationFileName(name) && (f.ambient || explicit[name]) {
			roots = append(roots, name)
			if len(roots) > maxAmbientFiles {
				return nil
			}
		}
	}
	return roots
}

// In a large SDK only admit declarations named literally in files/include.
// The caller intersects these hints with the compiler's actual project so
// neither exclusions nor the config base directory can be bypassed.
func explicitDeclarations(project *tsoptions.ParsedCommandLine) map[string]bool {
	names := map[string]bool{}
	for _, name := range project.LiteralFileNames() {
		if tspath.IsDeclarationFileName(name) {
			names[name] = true
		}
	}
	if raw, ok := project.Raw.(*collections.OrderedMap[string, any]); ok {
		specs, _ := raw.GetOrZero("include").([]any)
		dir := tspath.GetDirectoryPath(project.CompilerOptions().ConfigFilePath)
		for _, spec := range specs {
			name, ok := spec.(string)
			if ok && !strings.ContainsAny(name, "*?") && tspath.IsDeclarationFileName(name) {
				names[tspath.GetNormalizedAbsolutePath(name, dir)] = true
			}
		}
	}
	return names
}

type overlay struct {
	*FileSet
	optionsOnly bool
	read        func(string) (string, bool)
}

func directoryIndex(files map[string]string) (map[string]vfs.Entries, int) {
	declarations := 0
	dirs := make(map[string]vfs.Entries)
	for name := range files {
		if strings.Contains(name, ".d.") && tspath.IsDeclarationFileName(name) {
			declarations++
		}
		file := true
		for {
			dir := tspath.GetDirectoryPath(name)
			if dir == name {
				break
			}
			list, seen := dirs[dir]
			if file {
				list.Files = append(list.Files, tspath.GetBaseFileName(name))
			} else {
				list.Directories = append(list.Directories, tspath.GetBaseFileName(name))
			}
			dirs[dir] = list
			if seen {
				break
			}
			name, file = dir, false
		}
	}
	for _, list := range dirs {
		slices.Sort(list.Files)
		slices.Sort(list.Directories)
	}
	return dirs, declarations
}

func directoryName(dir string) string {
	dir = tspath.NormalizePath(dir)
	if len(dir) > tspath.GetRootLength(dir) {
		dir = tspath.RemoveTrailingDirectorySeparator(dir)
	}
	return dir
}

func (o *overlay) GetAccessibleEntries(dir string) vfs.Entries {
	if o.optionsOnly {
		return vfs.Entries{}
	}
	return o.entries[directoryName(dir)]
}

func (o *overlay) DirectoryExists(dir string) bool {
	_, ok := o.entries[directoryName(dir)]
	return ok
}

func (o *overlay) FileExists(name string) bool {
	return o.Contains(tspath.NormalizePath(name))
}

func (o *overlay) ReadFile(name string) (string, bool) {
	if !o.Contains(name) {
		return "", false
	}
	return o.read(name)
}

func (*overlay) UseCaseSensitiveFileNames() bool { return true }
func (*overlay) Realpath(name string) string     { return tspath.NormalizePath(name) }
func (o *overlay) Stat(name string) vfs.FileInfo { return o.metadata().Stat(name) }
func (o *overlay) WalkDir(root string, fn vfs.WalkDirFunc) error {
	return o.metadata().WalkDir(root, fn)
}
func (*overlay) WriteFile(string, string) error             { return vfs.ErrPermission }
func (*overlay) AppendFile(string, string) error            { return vfs.ErrPermission }
func (*overlay) Remove(string) error                        { return vfs.ErrPermission }
func (*overlay) Chtimes(string, time.Time, time.Time) error { return vfs.ErrPermission }
