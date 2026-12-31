// Command rust-notices appends licenses from a locked cargo metadata graph.
// It runs from the repository root during packaging, without network access.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type crate struct {
	Name, Version, License, Repository, Source string
	Manifest                                   string `json:"manifest_path"`
}

// These crates publish SPDX expressions but omit their license texts.
// Keep the upstream grants offline. Unknown omissions must stop packaging.
func fallback(p crate) string {
	switch {
	case p.Name == "pulldown-cmark-to-cmark" && p.License == "Apache-2.0":
		return "Rust-LICENSE-APACHE"
	case strings.HasPrefix(p.Name, "ra-ap-rustc_") && strings.Contains(p.License, "MIT"):
		return "Rust-LICENSE-MIT"
	case p.License == "MIT OR Apache-2.0" && (strings.HasPrefix(p.Name, "ra_ap_") || p.Name == "la-arena" || p.Name == "line-index" || p.Name == "perf-event" || p.Name == "perf-event-open-sys"):
		return "rust-analyzer-LICENSE-MIT"
	default:
		return ""
	}
}

func main() {
	var metadata struct{ Packages []crate }
	if err := json.NewDecoder(os.Stdin).Decode(&metadata); err != nil {
		panic(err)
	}
	seen := map[string]string{}
	printFile := func(name, path string) {
		b, err := os.ReadFile(path)
		if err != nil {
			panic(err)
		}
		if len(b) == 0 {
			panic("empty license for " + name)
		}
		file := filepath.Base(path)
		if first, ok := seen[string(b)]; ok {
			fmt.Printf("%s as reproduced above for %s\n", file, first)
			return
		}
		seen[string(b)] = name
		fmt.Printf("%s\n%s\n", file, b)
	}
	fmt.Println("\nRust standard library (MIT OR Apache-2.0)\nhttps://www.rust-lang.org/policies/licenses")
	printFile("Rust standard library", "scripts/licenses/Rust-LICENSE-MIT")
	printFile("Rust standard library", "scripts/licenses/Rust-LICENSE-APACHE")
	for _, pkg := range metadata.Packages {
		if pkg.Source == "" {
			continue
		}
		name := pkg.Name + " " + pkg.Version
		fmt.Printf("\n%s (%s)\nhttps://crates.io/crates/%s/%s\n", name, pkg.License, pkg.Name, pkg.Version)
		if pkg.Repository != "" {
			fmt.Println(pkg.Repository)
		}
		dir := filepath.Dir(pkg.Manifest)
		entries, err := os.ReadDir(dir)
		if err != nil {
			panic(err)
		}
		hasLicense := false
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			file := strings.ToUpper(entry.Name())
			switch {
			case strings.HasPrefix(file, "LICENSE"), strings.HasPrefix(file, "COPYING"):
				hasLicense = true
			case strings.HasPrefix(file, "NOTICE"), strings.HasPrefix(file, "COPYRIGHT"):
			default:
				continue
			}
			printFile(name, filepath.Join(dir, entry.Name()))
		}
		if !hasLicense {
			file := fallback(pkg)
			if file == "" {
				panic("missing license text for " + name)
			}
			printFile(name, filepath.Join("scripts/licenses", file))
		}
	}
}
