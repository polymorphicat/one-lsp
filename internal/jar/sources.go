package jar

import (
	"archive/zip"
	"os"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/polymorphicat/one-lsp/internal/deps"
)

// VisitSources reads only named source files from the classpath-selected
// archive. Nothing is extracted or downloaded. The caller checks declarations
// because several source sets can use the same filename. Return whether
// an archive was present. Do not cache a miss before it is downloaded.
func (c *Catalog) VisitSources(name, filename string, visit func([]byte) bool) bool {
	a := c.find(name).archive
	if a == nil || filename == "" || strings.ContainsAny(filename, "/\\") ||
		(!strings.HasSuffix(filename, ".java") && !strings.HasSuffix(filename, ".kt")) {
		return false
	}
	p := deps.SourceArchive(a.path)
	if p == "" {
		return false
	}
	visitArchive(p, filename, visit)
	return true
}

func visitArchive(p, filename string, visit func([]byte) bool) {
	stat, err := os.Lstat(p)
	if err != nil || !stat.Mode().IsRegular() || stat.Size() > 64<<20 {
		return
	}
	file, err := os.Open(p)
	if err != nil {
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !os.SameFile(stat, info) || info.Size() > 64<<20 {
		return
	}
	z, err := zip.NewReader(file, info.Size())
	if err != nil {
		return
	}
	var candidates []*zip.File
	for _, f := range z.File {
		if path.Base(f.Name) != filename || !f.Mode().IsRegular() {
			continue
		}
		candidates = append(candidates, f)
		if len(candidates) > 16 {
			return
		}
	}
	// Prefer the JVM implementation to the common expect declaration.
	rank := func(f *zip.File) int {
		switch {
		case strings.HasPrefix(f.Name, "jvmMain/"):
			return 0
		case strings.HasPrefix(f.Name, "commonMain/"):
			return 2
		default:
			return 1
		}
	}
	slices.SortStableFunc(candidates, func(a, b *zip.File) int { return rank(a) - rank(b) })
	budget := uint32(4 << 20)
	for _, f := range candidates {
		r, ok := locate(f, info.Size(), 1<<20)
		if !ok || r.size > budget {
			continue
		}
		budget -= r.size
		data, err := r.read(file)
		if err == nil && utf8.Valid(data) && visit(data) {
			return
		}
	}
}
