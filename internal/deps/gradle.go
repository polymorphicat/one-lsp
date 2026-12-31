package deps

import (
	"archive/zip"
	"encoding/json"
	"io"
	"path/filepath"
	"regexp"
	"strings"

	"deps.dev/util/maven"
	"github.com/pelletier/go-toml/v2"
)

type catalog struct {
	Versions  map[string]string
	Libraries map[string]any
	Bundles   map[string][]string
	Plugins   map[string]any
}

var numericGetter = regexp.MustCompile(`\.get([0-9])`)
var normalizeAlias = strings.NewReplacer("-", ".", "_", ".")

func catalogVersion(c catalog, v map[string]any) string {
	if ref, ok := v["version"].(map[string]any); ok {
		k, _ := ref["ref"].(string)
		return c.Versions[k]
	}
	ver, _ := v["version"].(string)
	return ver
}

func (c catalog) aliases() map[string]string {
	aliases := map[string]string{}
	for name, raw := range c.Libraries {
		name = normalizeAlias.Replace(name)
		switch v := raw.(type) {
		case string:
			aliases[name] = v
		case map[string]any:
			mod, _ := v["module"].(string)
			if mod == "" {
				g, _ := v["group"].(string)
				a, _ := v["name"].(string)
				mod = g + ":" + a
			}
			ver := catalogVersion(c, v)
			if ver != "" {
				mod += ":" + ver
			}
			aliases[name] = mod
		}
	}
	return aliases
}

var (
	junitPlatform  = regexp.MustCompile(`\buseJUnitPlatform\s*\(`)
	gradleComments = regexp.MustCompile(`(?s)/\*.*?\*/|//[^\n]*`)
	setting        = regexp.MustCompile(`(?m)^[ \t]*(?:(?:val|var|def)\s+|ext\.)?([\w.-]+)\s*=\s*(?:["']([\w.+-]+)["']|(?:project\.)?(?:findProperty|property)\(\s*["']([\w.-]+)["']\s*\)|([\w.+-]+)[ \t]*$)`)
	includedModule = regexp.MustCompile(`(?m)^\s*include\s*\(?\s*["']:?(\w[\w.-]*)["']`)
	placeholder    = regexp.MustCompile(`\$\{?[\w.-]+\}?`)
	bootPlugin     = regexp.MustCompile(`(?:id\s*\(?\s*["']org\.springframework\.boot["']\s*\)?)\s*version\s+["']?([\w.$+-]+)`)
	pluginAlias    = regexp.MustCompile(`alias\s*\(\s*libs\.plugins\.([\w.]+)\s*\)`)
	kotlinPlugin   = regexp.MustCompile(`(?:kotlin\s*\(\s*["']jvm["']\s*\)|id\s*\(?\s*["']org\.jetbrains\.kotlin\.jvm["']\s*\)?)\s*version\s+["']?([\w.$+-]+)`)
	dependencyLine = regexp.MustCompile(`(?i)\b(?:\w*implementation|\w*api|\w*compileOnly|\w*runtimeOnly|annotationProcessor|mavenBom)\s*(?:\(\s*|\s+)((?:enforced)?platform\s*\(\s*)?(?:["']([^"'\n]+)["']|libs\.([\w.]+)|kotlin\(\s*["']([\w-]+)["']\s*\))`)
)

// Parse only declarative dependencies; there is no Gradle or shell evaluation.
func gradleProject(path string, src []byte, c catalog, properties []byte) (maven.Project, []string) {
	var issues []string
	unresolved := func(value string) { issues = append(issues, path+": unresolved Gradle dependency "+value) }
	p := maven.Project{ProjectKey: key{GroupID: "local", ArtifactID: maven.String(filepath.Base(filepath.Dir(path))), Version: "0"}}
	text := gradleComments.ReplaceAllString(string(src), "")
	vars := settings(string(properties) + "\n" + text)
	aliases := c.aliases()
	version := func(v string) string {
		if vars[v] != "" {
			return vars[v]
		}
		return v
	}
	kotlinVersion := c.Versions["kotlin"]
	if m := kotlinPlugin.FindStringSubmatch(text); m != nil {
		kotlinVersion = version(m[1])
	}
	for _, m := range pluginAlias.FindAllStringSubmatch(text, -1) {
		for name, raw := range c.Plugins {
			if normalizeAlias.Replace(name) != m[1] {
				continue
			}
			v, _ := raw.(map[string]any)
			switch v["id"] {
			case "org.springframework.boot":
				if ver := catalogVersion(c, v); ver != "" {
					p.DependencyManagement.Dependencies = append(p.DependencyManagement.Dependencies, maven.Dependency{GroupID: "org.springframework.boot", ArtifactID: "spring-boot-dependencies", Version: maven.String(ver), Type: "pom", Scope: "import"})
				}
			case "org.jetbrains.kotlin.jvm":
				kotlinVersion = catalogVersion(c, v)
			}
		}
	}
	add := func(spec string, bom bool) {
		spec = placeholder.ReplaceAllStringFunc(spec, func(v string) string {
			if val := vars[strings.Trim(v, "${}")]; val != "" {
				return val
			}
			return v
		})
		if strings.Contains(spec, "$") {
			unresolved(spec)
			return
		}
		parts := strings.Split(spec, ":")
		if len(parts) < 2 || len(parts) > 3 {
			unresolved(spec)
			return
		}
		d := maven.Dependency{GroupID: maven.String(parts[0]), ArtifactID: maven.String(parts[1])}
		if strings.HasPrefix(parts[0], "org.jetbrains.kotlin") && (strings.Contains(parts[1], "-wasm-") || strings.HasSuffix(parts[1], "-js")) {
			return
		}
		if len(parts) == 3 {
			d.Version = maven.String(parts[2])
		} else if d.GroupID == "org.jetbrains.kotlin" {
			d.Version = maven.String(kotlinVersion)
		}
		if bom {
			d.Scope = "import"
			d.Type = "pom"
			p.DependencyManagement.Dependencies = append(p.DependencyManagement.Dependencies, d)
		} else {
			p.Dependencies = append(p.Dependencies, d)
		}
	}
	if m := bootPlugin.FindStringSubmatch(text); m != nil {
		add("org.springframework.boot:spring-boot-dependencies:"+version(m[1]), true)
	}
	for _, m := range dependencyLine.FindAllStringSubmatch(text, -1) {
		spec := m[2]
		if m[3] != "" {
			alias := strings.TrimSuffix(m[3], ".get")
			// Numeric catalog segments use a generated getter, e.g. libs.guava.get24().
			if aliases[alias] == "" {
				alias = numericGetter.ReplaceAllString(alias, ".$1")
			}
			if bundle, ok := strings.CutPrefix(alias, "bundles."); ok {
				found := false
				for k, items := range c.Bundles {
					if normalizeAlias.Replace(k) == bundle {
						found = true
						for _, item := range items {
							alias := normalizeAlias.Replace(item)
							if coord := aliases[alias]; coord != "" {
								add(coord, false)
							} else {
								unresolved("libs." + alias)
							}
						}
					}
				}
				if !found {
					unresolved("libs." + alias)
				}
				continue
			}
			spec = aliases[alias]
			if spec == "" {
				unresolved("libs." + alias)
				continue
			}
		} else if m[4] != "" {
			if strings.HasSuffix(m[4], "-common") {
				continue
			}
			spec = "org.jetbrains.kotlin:kotlin-" + m[4]
		}
		add(spec, m[1] != "" || strings.HasPrefix(m[0], "mavenBom"))
	}
	// Kotlin's Gradle plugin supplies the test adapter. The common JVM
	// library contains the assertions, the adapter contains the Test alias.
	if junitPlatform.MatchString(text) {
		for _, d := range p.Dependencies {
			if d.GroupID == "org.jetbrains.kotlin" && d.ArtifactID == "kotlin-test" {
				d.ArtifactID = "kotlin-test-junit5"
				p.Dependencies = append(p.Dependencies, d)
				break
			}
		}
	}
	return p, issues
}

func readCatalog(data []byte) (catalog, error) {
	var c catalog
	err := toml.Unmarshal(data, &c)
	return c, err
}

func settings(text string) map[string]string {
	vars := map[string]string{}
	for _, m := range setting.FindAllStringSubmatch(text, -1) {
		switch {
		case m[3] != "":
			vars[m[1]] = vars[m[3]]
		case m[2] != "":
			vars[m[1]] = m[2]
		default:
			vars[m[1]] = m[4]
		}
	}
	return vars
}

// A build may refer to its own subprojects by published coordinates, for
// example from integration tests using the current SNAPSHOT.
func gradleSources(root string, props []byte) map[key]bool {
	modules := map[key]bool{}
	values := settings(string(props))
	for _, file := range []string{"settings.gradle", "settings.gradle.kts"} {
		src := gradleComments.ReplaceAll(read(filepath.Join(root, file)), nil)
		for _, match := range includedModule.FindAllSubmatch(src, -1) {
			k := key{GroupID: maven.String(values["group"]), ArtifactID: maven.String(match[1]), Version: maven.String(values["version"])}
			if valid(k) {
				modules[k] = true
			}
		}
	}
	return modules
}

// Gradle's local cache may only contain the JVM variant and a .module
// redirect. Read coordinates only, ignoring build-supplied URLs.
func (g *graph) variant(k key) key {
	if !g.gradle || strings.HasSuffix(string(k.ArtifactID), "-jvm") {
		return k
	}
	if v, ok := g.variants[k]; ok {
		return v
	}
	target := k
	if file := g.repo.find(artifact{k, "module"}); file != "" {
		var module struct {
			Variants []struct {
				Attributes map[string]any
				Available  struct{ Group, Module, Version maven.String } `json:"available-at"`
			}
		}
		if json.Unmarshal(read(file), &module) == nil {
			for _, v := range module.Variants {
				if v.Attributes["org.jetbrains.kotlin.platform.type"] == "jvm" {
					a := v.Available
					if next := (key{GroupID: a.Group, ArtifactID: a.Module, Version: a.Version}); valid(next) {
						target = next
					}
					// The ordinary JVM variant may already live in this JAR.
					// Later capability-specific redirects are not defaults.
					break
				}
			}
		}
	}
	g.variants[k] = target
	return target
}

// Published Kotlin Multiplatform metadata archives have no JVM bytecode.
// For Maven-style caches use the conventional -jvm sibling only when the
// metadata actually advertises that target.
func hasJVMTarget(path string) bool {
	z, err := zip.OpenReader(path)
	if err != nil {
		return false
	}
	defer z.Close()
	for _, f := range z.File {
		if f.Name != "META-INF/kotlin-project-structure-metadata.json" || f.UncompressedSize64 > 1<<20 {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return false
		}
		defer r.Close()
		var meta struct {
			ProjectStructure struct{ Variants []struct{ Name string } }
		}
		if json.NewDecoder(io.LimitReader(r, 1<<20)).Decode(&meta) != nil {
			return false
		}
		for _, v := range meta.ProjectStructure.Variants {
			if v.Name == "jvmApiElements" {
				return true
			}
		}
	}
	return false
}
