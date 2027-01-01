package jar

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"crypto/sha256"
	"fmt"
	"hash/crc32"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/polymorphicat/one-lsp/internal/footprint"
	"github.com/polymorphicat/one-lsp/internal/indexcache"
)

// A classpath holds an archive pointer per class, not open zip readers,
// bytecode or syntax trees. Only requested classes are decompressed.
type Catalog struct {
	classes    map[string]entry
	alternates map[string][]entry
	order      map[string]int
	parts      map[string][]string
}

type entry struct {
	*archive
	region
}

type region struct {
	offset                int64
	size, compressed, crc uint32
	method                uint16
}

type archive struct {
	path   string
	prefix string
	nested *region
}

func New() *Catalog {
	return &Catalog{classes: make(map[string]entry), alternates: map[string][]entry{}, parts: map[string][]string{}}
}

func className(entry string) string {
	if !strings.HasSuffix(entry, ".class") || strings.HasPrefix(entry, "META-INF/") {
		return ""
	}
	entry = strings.TrimPrefix(entry, "BOOT-INF/classes/")
	name := strings.TrimSuffix(entry, ".class")
	// Validate segments in one pass without allocating a split slice per class.
	start := true
	for _, r := range name {
		if r == '/' || r == '$' {
			if start {
				return ""
			}
			start = true
			continue
		}
		if r != '_' && !unicode.IsLetter(r) && (start || !unicode.IsDigit(r)) {
			return ""
		}
		start = false
	}
	if start {
		return ""
	}
	return qualified(name)
}

func locate(f *zip.File, length int64, limit uint64) (region, bool) {
	if f.Flags&1 != 0 || (f.Method != zip.Store && f.Method != zip.Deflate) ||
		f.UncompressedSize64 > limit || f.CompressedSize64 > 2*limit {
		return region{}, false
	}
	offset, err := f.DataOffset()
	if err != nil || offset < 0 || offset > length-int64(f.CompressedSize64) {
		return region{}, false
	}
	return region{offset, uint32(f.UncompressedSize64), uint32(f.CompressedSize64), f.CRC32, f.Method}, true
}

func (c *Catalog) Add(path string) error { return c.AddCached(path, nil) }

// Content identifies a directory. Paths, virtual URIs and the precedence of
// duplicate classes are determined by the current classpath on every load.
func (c *Catalog) AddCached(path string, cache *indexcache.Cache) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	length := info.Size()
	aar := filepath.Ext(path) == ".aar"
	var key indexcache.Key
	if cache != nil && length <= 256<<20 {
		h := sha256.New()
		if _, err := io.CopyN(h, file, length); err != nil {
			return err
		}
		key = indexcache.For("archive-v1:"+filepath.Ext(path), [32]byte(h.Sum(nil)))
	} else {
		cache = nil
	}
	var d directory
	if !cache.Load(indexcache.Archive, key, func(r *indexcache.Decoder) { d.decode(r, length, aar) }) {
		d = directory{}
		if err := d.scan(file, length, aar); err != nil {
			return err
		}
		cache.Save(key, d.encode)
	}
	hash := sha256.Sum256([]byte(fmt.Sprintf("%s:%d:%d:%x", path, length, info.ModTime().UnixNano(), key)))
	a := &archive{path: path, prefix: fmt.Sprintf("one-lsp:/%x/", hash[:12]), nested: d.nested}
	for _, m := range d.modules {
		c.module([]byte(m))
	}
	for _, v := range d.classes {
		if c.classes[v.name].archive == nil {
			c.classes[v.name] = entry{a, v.region}
		} else {
			c.alternates[v.name] = append(c.alternates[v.name], entry{a, v.region})
		}
	}
	return nil
}

func (d *directory) scan(file *os.File, length int64, aar bool) error {
	z, err := zip.NewReader(file, length)
	if err != nil {
		return err
	}
	// Android libraries put bytecode in a single classes.jar. Retain only
	// its location after scanning, without unpacking any files to disk.
	if aar {
		for _, f := range z.File {
			if f.Name != "classes.jar" {
				continue
			}
			loc, ok := locate(f, length, 16<<20)
			if !ok {
				return fmt.Errorf("invalid or oversized classes.jar")
			}
			data, err := loc.read(file)
			if err != nil {
				return err
			}
			length = int64(len(data))
			z, err = zip.NewReader(bytes.NewReader(data), length)
			if err != nil {
				return err
			}
			d.nested = &loc
			break
		}
		if d.nested == nil {
			return fmt.Errorf("no classes.jar in AAR")
		}
	}
	// DataOffset avoids reparsing the entire central directory on each
	// cold navigation, while allowing the reader and descriptor to close.
	for _, f := range z.File {
		if strings.HasPrefix(f.Name, "META-INF/") && strings.HasSuffix(f.Name, ".kotlin_module") {
			if loc, ok := locate(f, length, 1<<20); ok {
				r, err := f.Open()
				if err == nil {
					data, err := io.ReadAll(io.LimitReader(r, int64(loc.size)+1))
					r.Close()
					if err == nil && len(data) == int(loc.size) {
						d.modules = append(d.modules, string(data))
					}
				}
			}
			continue
		}
		name := className(f.Name)
		if name == "" {
			continue
		}
		if loc, ok := locate(f, length, 4<<20); ok {
			d.classes = append(d.classes, classEntry{name, loc})
		}
	}
	return nil
}

// A module's view shares the ZIP directory with all other views. Only
// per-archive precedence varies, not the per-class data.
func (c *Catalog) View(paths []string) *Catalog {
	v := *c
	v.order = make(map[string]int, len(paths))
	for i, p := range paths {
		if v.order[p] == 0 {
			v.order[p] = i + 1
		}
	}
	return &v
}
func (c *Catalog) find(name string) entry {
	if c == nil {
		return entry{}
	}
	first := c.classes[name]
	if first.archive == nil || c.order == nil {
		return first
	}
	rank := c.order[first.path]
	if rank == 0 {
		first = entry{}
	}
	for _, other := range c.alternates[name] {
		if n := c.order[other.path]; n != 0 && (rank == 0 || n < rank) {
			first, rank = other, n
		}
	}
	return first
}
func (c *Catalog) Len() int             { return len(c.classes) }
func (c *Catalog) Has(name string) bool { return c.find(name).archive != nil }

// HasSimpleName checks the visible class directory, including nested classes,
// without opening archives or resolving the package of an unqualified name.
func (c *Catalog) HasSimpleName(name string) bool {
	if c == nil || name == "" || strings.Contains(name, ".") {
		return false
	}
	suffix := "." + name
	for full := range c.classes {
		if (full == name || strings.HasSuffix(full, suffix)) && c.Has(full) {
			return true
		}
	}
	return false
}

// ArchivePath follows the same source-set order as Load. It is used only
// inside the server and never accepts a client-provided filesystem path.
func (c *Catalog) ArchivePath(name string) string {
	if a := c.find(name).archive; a != nil {
		return a.path
	}
	return ""
}

func (c *Catalog) URI(name string) string {
	if !c.Has(name) {
		return ""
	}
	path := strings.TrimPrefix(c.find(name).prefix, "one-lsp:") + strings.ReplaceAll(name, ".", "/") + ".java"
	return (&url.URL{Scheme: "one-lsp", OmitHost: true, Path: path}).String()
}

// A virtual URI is only a lookup key. Never use client-supplied paths to
// open an archive or extract archive contents to the filesystem.
func (c *Catalog) Name(uri string) string {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "one-lsp" || u.Opaque != "" || u.Host != "" || u.User != nil || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	_, suffix, ok := strings.Cut(strings.TrimPrefix(u.Path, "/"), "/")
	if !ok || !strings.HasSuffix(suffix, ".java") {
		return ""
	}
	name := strings.ReplaceAll(strings.TrimSuffix(suffix, ".java"), "/", ".")
	if !c.Has(name) || c.find(name).prefix+strings.ReplaceAll(name, ".", "/")+".java" != "one-lsp:"+u.Path {
		return ""
	}
	return name
}

func (c *Catalog) Load(name string) (Class, string, error) {
	if !c.Has(name) {
		return Class{}, "", os.ErrNotExist
	}
	a := c.find(name)
	file, err := os.Open(a.path)
	if err != nil {
		return Class{}, "", err
	}
	defer file.Close()
	var src io.ReaderAt = file
	if a.nested != nil {
		data, err := a.nested.read(file)
		if err != nil {
			return Class{}, "", err
		}
		src = bytes.NewReader(data)
	}
	data, err := a.read(src)
	if err != nil {
		return Class{}, "", err
	}
	cls, err := Decode(data)
	if err != nil || cls.Name != name {
		return Class{}, "", errInvalid
	}
	return cls, filepath.Base(a.path), nil
}

func (a region) read(src io.ReaderAt) ([]byte, error) {
	var r io.Reader = io.NewSectionReader(src, a.offset, int64(a.compressed))
	if a.method == zip.Deflate {
		stream := flate.NewReader(r)
		defer stream.Close()
		r = stream
	}
	data := make([]byte, int(a.size)+1)
	n, err := io.ReadFull(r, data)
	if (err != io.ErrUnexpectedEOF && err != io.EOF) || n != int(a.size) || crc32.ChecksumIEEE(data[:n]) != a.crc {
		return nil, errInvalid
	}
	return data[:n], nil
}

// PackageTypes lists only direct matches for a wildcard import. Do not
// hydrate the API cache or open archives to complete class names.
func (c *Catalog) PackageTypes(pkg, prefix string, visit func(string)) {
	base := pkg + "."
	match := base + prefix
	for name := range c.classes {
		if strings.HasPrefix(name, match) && !strings.Contains(name[len(base):], ".") && c.Has(name) {
			visit(name[len(base):])
		}
	}
}

// IndexBytes estimates the retained class directory, not the archive sizes.
// All module views share these maps. The workspace counts them once per root.
func (c *Catalog) IndexBytes() uint64 {
	n := footprint.Entries(c.classes) + footprint.Entries(c.alternates) + footprint.Entries(c.parts)
	for name := range c.classes {
		n += uint64(len(name))
	}
	for _, entries := range c.alternates {
		n += footprint.Slice(entries)
	}
	for pkg, parts := range c.parts {
		n += uint64(len(pkg)) + footprint.Strings(parts)
	}
	return n
}
