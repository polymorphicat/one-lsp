package tsbridge

import (
	"iter"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/microsoft/typescript-go/internal/tspath"
	"github.com/microsoft/typescript-go/internal/vfs"
	"github.com/microsoft/typescript-go/internal/vfs/vfstest"
)

// The compiler probes many missing files while resolving an import. An
// fstest.MapFS miss scans every submitted path for an implicit directory.
// Resolve membership directly; only ReadFile may load a document version.
type FileSet struct {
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
func (f *FileSet) declarationRoots(active string, selected []string) []string {
	if !slices.Contains(selected, active) {
		return nil
	}
	var roots []string
	for _, name := range selected {
		if name != active && f.Contains(name) && tspath.IsDeclarationFileName(name) {
			roots = append(roots, name)
		}
	}
	return roots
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
