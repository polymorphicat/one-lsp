// Package rpc joins explicitly marked call sites to handlers using a local
// deployment model. No DNS, Kubernetes API, shell or application is invoked.
package rpc

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type Environment map[string]map[string]string

type config struct {
	Version       int        `json:"version"`
	ClusterDomain string     `json:"clusterDomain"`
	Services      []*service `json:"services"`
	Manifests     []string   `json:"manifests"`
}
type service struct {
	Name      string            `json:"name"`
	Namespace string            `json:"namespace"`
	Root      string            `json:"root"`
	Workload  string            `json:"workload"`
	Container string            `json:"container"`
	Aliases   []string          `json:"aliases"`
	Env       map[string]string `json:"env"`
}

func (s *service) id() string { return s.Namespace + "/" + s.Name }

type project struct {
	config
	kube          deployment
	overrides     Environment
	paths         map[string]bool
	issue         string
	bindings      []binding
	bindingIssues []string
}

var label = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)
var variable = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func localFile(root, name string) ([]byte, error) {
	if !filepath.IsLocal(name) {
		return nil, fmt.Errorf("expected a relative file")
	}
	// Reject symlinked inputs, including symlinks in intermediate directories.
	path := root
	for _, part := range strings.Split(filepath.Clean(name), string(filepath.Separator)) {
		path = filepath.Join(path, part)
		st, err := os.Lstat(path)
		if err != nil {
			return nil, err
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("symlinked input")
		}
	}
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 2<<20 {
		return nil, fmt.Errorf("invalid or oversized input")
	}
	return os.ReadFile(path)
}
func inside(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
}
func (p *project) read(root string) {
	data, err := localFile(root, filepath.Join(".one-lsp", "rpc.json"))
	if os.IsNotExist(err) {
		return
	}
	p.issue = "cannot read .one-lsp/rpc.json"
	if err != nil {
		return
	}
	p.issue = "invalid .one-lsp/rpc.json (expected version 1)"
	if strictJSON(data, &p.config) != nil || p.Version != 1 || len(p.Services) == 0 {
		return
	}
	if p.ClusterDomain == "" {
		p.ClusterDomain = "cluster.local"
	}
	p.ClusterDomain = strings.ToLower(strings.TrimSuffix(p.ClusterDomain, "."))
	ids, roots := map[string]bool{}, map[string]bool{}
	for _, s := range p.Services {
		if s == nil {
			return
		}
		if s.Namespace == "" {
			s.Namespace = "default"
		}
		if s.Workload == "" {
			s.Workload = s.Name
		}
		if !label.MatchString(s.Name) || !label.MatchString(s.Namespace) || !filepath.IsLocal(s.Root) {
			return
		}
		s.Root = filepath.Join(root, s.Root)
		if ids[s.id()] || roots[s.Root] {
			p.issue = "duplicate service or source root"
			return
		}
		ids[s.id()] = true
		roots[s.Root] = true
	}
	slices.SortFunc(p.Services, func(a, b *service) int { return len(b.Root) - len(a.Root) })
	for _, name := range p.Manifests {
		if !filepath.IsLocal(name) {
			return
		}
		p.paths[filepath.Join(root, name)] = true
	}
	for _, name := range p.Manifests {
		data, err := localFile(root, name)
		if err != nil || p.kube.decode(data) != nil {
			p.issue = "invalid or inaccessible manifest " + name
			return
		}
	}
	p.issue = ""
}
func (p *project) owner(path string) *service {
	for _, s := range p.Services {
		if inside(s.Root, path) {
			return s
		}
	}
	return nil
}

type address struct{ host, port string }

func endpoint(raw string) (address, bool) {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "dns:///") {
		raw = strings.TrimPrefix(raw, "dns:///")
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || strings.HasSuffix(u.Host, ":") || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery || (u.Path != "" && u.Path != "/") {
		return address{}, false
	}
	switch u.Scheme {
	case "http", "https", "grpc", "grpcs":
	default:
		return address{}, false
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if net.ParseIP(host) == nil {
		for _, part := range strings.Split(host, ".") {
			if !label.MatchString(part) {
				return address{}, false
			}
		}
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return address{}, false
		}
	}
	return address{host, u.Port()}, true
}

func (p *project) target(caller *service, via string) (*service, []string, string) {
	var trace []string
	if strings.HasPrefix(via, "service:") {
		id := strings.TrimPrefix(via, "service:")
		for _, s := range p.Services {
			if s.id() == id {
				return s, []string{"explicit service binding"}, ""
			}
		}
		return nil, nil, "unknown service binding"
	}
	if strings.HasPrefix(via, "env:") {
		name := strings.TrimPrefix(via, "env:")
		if !variable.MatchString(name) {
			return nil, nil, "invalid environment key"
		}
		val, ok := p.overrides[caller.id()][name]
		origin := "client override"
		if !ok {
			val, ok = caller.Env[name]
			origin = "rpc.json"
		}
		if !ok {
			val, origin, ok = p.kube.value(caller, name)
		}
		if !ok {
			return nil, nil, "missing or ambiguous environment binding for " + name
		}
		trace = append(trace, name+" from "+origin)
		via = val
	} else {
		trace = append(trace, "literal endpoint")
	}
	addr, ok := endpoint(via)
	if !ok {
		return nil, trace, "expected a host and optional port without credentials, query or path"
	}
	var matches []*service
	for _, s := range p.Services {
		for _, alias := range s.Aliases {
			if a, ok := endpoint(alias); ok && a.host == addr.host && (a.port == "" || a.port == addr.port) {
				matches = append(matches, s)
				break
			}
		}
	}
	if len(matches) == 0 {
		host := strings.TrimSuffix(addr.host, ".svc."+p.ClusterDomain)
		parts := strings.Split(host, ".")
		if len(parts) == 3 && parts[2] == "svc" {
			parts = parts[:2]
		}
		ns := caller.Namespace
		switch len(parts) {
		case 1:
		case 2:
			ns = parts[1]
		default:
			return nil, trace, "unmapped DNS name"
		}
		id := ns + "/" + parts[0]
		if svc, ok := p.kube.services[id]; ok {
			if !svc.accepts(addr.port) {
				return nil, trace, "Kubernetes Service port mismatch"
			}
			trace = append(trace, "Kubernetes Service "+id)
			// Count every matching workload, including those with no local code.
			// A partial checkout must not make a multi-backend service look unique.
			backend := ""
			for workload, pod := range p.kube.workloads {
				if !strings.HasPrefix(workload, ns+"/") || !svc.matches(pod) {
					continue
				}
				if backend != "" {
					return nil, trace, "multiple matching Kubernetes workloads"
				}
				backend = workload
			}
			for _, s := range p.Services {
				if s.Namespace+"/"+s.Workload == backend {
					matches = append(matches, s)
				}
			}
		} else {
			for _, s := range p.Services {
				if s.id() == id {
					matches = append(matches, s)
				}
			}
			trace = append(trace, "namespace and DNS name")
		}
	} else {
		trace = append(trace, "configured DNS alias")
	}
	if len(matches) == 0 {
		return nil, trace, "no matching workspace service"
	}
	if len(matches) > 1 {
		return nil, trace, "multiple matching services"
	}
	return matches[0], trace, ""
}
