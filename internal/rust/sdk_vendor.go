package rust

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/pelletier/go-toml/v2"
	"github.com/polymorphicat/one-lsp/internal/protocol"
	"golang.org/x/mod/semver"
)

const (
	maxSDKFiles = 5000
	maxSDKBytes = 48 << 20
)

// Recent rust-src distributions ship the sources of private SDK dependencies.
// An unresolved backing type (e.g. hashbrown in std::collections::HashMap)
// can prevent inference of generic method arguments in otherwise local code.
// Attach only direct, locked dependencies to their declaring SDK crate.
// They never enter a workspace crate's extern prelude.
func (p *project) addSDKVendors(root string, libs []crate, filesLeft int, bytesLeft int64) {
	sdk, err := os.OpenRoot(root)
	if err != nil {
		return
	}
	defer sdk.Close()
	var lock lockfile
	if toml.Unmarshal(sdkFile(sdk, "Cargo.lock", 4<<20), &lock) != nil || len(lock.Package) == 0 {
		return
	}
	loaded := map[string]string{}
	for _, parent := range libs {
		var m manifest
		if toml.Unmarshal(sdkFile(sdk, filepath.Join(parent.Name, "Cargo.toml"), 1<<20), &m) != nil || m.Package.Name != parent.Name {
			continue
		}
		for _, name := range slices.Sorted(maps.Keys(m.Dependencies)) {
			spec := specFor(m.Dependencies[name])
			requirement, ok := spec["version"].(string)
			if !ok || spec["optional"] == true || spec["path"] != nil || spec["git"] != nil || spec["registry"] != nil ||
				!slices.Contains(stringsOf(spec["features"]), "rustc-dep-of-std") {
				continue
			}
			pin, ok := lock.resolve(m, dependencyName(name, spec), requirement)
			if !ok || !packageName.MatchString(pin.Name) || !semver.IsValid("v"+pin.Version) || len(pin.Checksum) != 64 {
				continue
			}
			key := pin.Name + "-" + pin.Version
			if loaded[key] == "" {
				k, files, size := sdkVendor(sdk, pin, spec, parent.Deps, filesLeft, bytesLeft)
				if k.Root == "" {
					continue
				}
				p.Crates = append(p.Crates, k)
				p.Files = append(p.Files, files...)
				filesLeft -= len(files)
				bytesLeft -= size
				loaded[key] = k.Root
			}
			parent.Deps[name] = loaded[key]
		}
	}
}

func sdkFile(dir *os.Root, name string, limit int64) []byte {
	info, err := dir.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil
	}
	f, err := dir.Open(name)
	if err != nil {
		return nil
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) > limit || !utf8.Valid(data) {
		return nil
	}
	return data
}

// Cargo vendor records the package checksum from Cargo.lock and separate
// digests for the extracted files. Publish a whole verified library or none.
func sdkVendor(sdk *os.Root, pin lockedPackage, spec map[string]any, libs map[string]string, filesLeft int, bytesLeft int64) (crate, []source, int64) {
	base := pin.Name + "-" + pin.Version
	dir, err := sdk.OpenRoot(filepath.Join("vendor", base))
	if err != nil {
		return crate{}, nil, 0
	}
	defer dir.Close()
	var sums struct {
		Package string
		Files   map[string]string
	}
	if json.Unmarshal(sdkFile(dir, ".cargo-checksum.json", 1<<20), &sums) != nil || sums.Package != pin.Checksum {
		return crate{}, nil, 0
	}
	read := func(path string, limit int64) []byte {
		b := sdkFile(dir, filepath.FromSlash(path), limit)
		if b == nil || fmt.Sprintf("%x", sha256.Sum256(b)) != sums.Files[path] {
			return nil
		}
		return b
	}
	var m manifest
	if toml.Unmarshal(read("Cargo.toml", 1<<20), &m) != nil || m.Package.Name != pin.Name || m.Package.Version != pin.Version ||
		m.Lib.Macro || m.Lib.Path != "" && m.Lib.Path != "src/lib.rs" {
		return crate{}, nil, 0
	}
	requests := newFeatureQueue()
	requests.require(base, spec, stringsOf(spec["features"]), nil)
	features, optional, _ := activeFeatures(m, requests.requested[base])
	deps := map[string]string{}
	for name, raw := range m.Dependencies {
		d := specFor(raw)
		if d["optional"] == true && !optional[name] {
			continue
		}
		sdkName, ok := strings.CutPrefix(dependencyName(name, d), "rustc-std-workspace-")
		if !ok || !strings.HasPrefix(libs[sdkName], "/sdk/") {
			return crate{}, nil, 0
		}
		deps[name] = libs[sdkName]
	}
	edition, _ := m.Package.Edition.(string)
	if edition == "" {
		edition = "2015"
	}
	prefix := "/registry/sdk-" + base + "/"
	var files []source
	var size int64
	var lib string
	for _, path := range slices.Sorted(maps.Keys(sums.Files)) {
		if !strings.HasPrefix(path, "src/") || !strings.HasSuffix(path, ".rs") {
			continue
		}
		if len(files) >= filesLeft || !filepath.IsLocal(path) || filepath.ToSlash(filepath.Clean(path)) != path {
			return crate{}, nil, 0
		}
		data := read(path, min(8<<20, bytesLeft-size))
		if data == nil {
			return crate{}, nil, 0
		}
		size += int64(len(data))
		files = append(files, source{Path: prefix + path, URI: protocol.FileURI(filepath.Join(dir.Name(), path)), Text: string(data)})
		if path == "src/lib.rs" {
			lib = prefix + path
		}
	}
	return crate{Name: pin.Name, Edition: edition, Root: lib, Features: features, Deps: deps}, files, size
}
