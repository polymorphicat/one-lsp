package rpc

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func write(t *testing.T, root, path, data string) string {
	t.Helper()
	path = filepath.Join(root, path)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestResolution(t *testing.T) {
	caller := &service{Name: "checkout", Namespace: "shop", Workload: "checkout"}
	orders := &service{Name: "orders", Namespace: "shop", Aliases: []string{"orders.internal.example:443"}}
	remote := &service{Name: "orders", Namespace: "other"}
	p := &project{config: config{Services: []*service{caller, orders, remote}, ClusterDomain: "custom.internal"}}
	for _, tc := range []struct {
		via  string
		want *service
	}{
		{"orders", orders}, {"https://orders.internal.example:443", orders},
		{"service:other/orders", remote}, {"orders.other", remote}, {"orders.other.svc", remote},
		{"dns:///orders.other.svc.custom.internal.:8080", remote},
		{"orders.other.svc.cluster.local", nil}, {"orders.unknown", nil},
		{"env:GONE", nil}, {"http://u:p@orders", nil}, {"http://orders/path", nil}, {"orders:65536", nil}, {"orders:", nil},
	} {
		got, _, _ := p.target(caller, tc.via)
		if got != tc.want {
			t.Errorf("%s: %v", tc.via, got)
		}
	}
	remote.Aliases = orders.Aliases
	if got, _, issue := p.target(caller, "orders.internal.example:443"); got != nil || issue == "" {
		t.Fatal("ambiguous alias")
	}
	t.Setenv("ORDERS", "orders.other")
	if got, _, _ := p.target(caller, "env:ORDERS"); got != nil {
		t.Fatal("unexpected ambient environment lookup")
	}
	caller.Env = map[string]string{"ORDERS": "orders"}
	if got, _, _ := p.target(caller, "env:ORDERS"); got != orders {
		t.Fatal("missing configured binding")
	}
	p.overrides = Environment{"shop/checkout": {"ORDERS": "orders.other"}}
	if got, _, _ := p.target(caller, "env:ORDERS"); got != remote {
		t.Fatal("client override ignored")
	}
}
func TestKubernetesBindings(t *testing.T) {
	var d deployment
	err := d.decode([]byte(`kind: ConfigMap
metadata: {name: config}
data: {HOST: "orders:8090"}
---
kind: Deployment
metadata: {name: shop}
spec:
  template:
    spec:
      containers:
        - name: app
          envFrom:
            - configMapRef: {name: config}
              prefix: TEST_
          env:
            - name: HOST
              valueFrom:
                secretKeyRef: {name: hidden, key: addr}
        - name: extra
          env:
            - {name: HOST, value: orders}
---
kind: Secret
metadata: {name: hidden}
data: {addr: unmapped}
`))
	if err != nil {
		t.Fatal(err)
	}
	s := &service{Namespace: "default", Workload: "shop"}
	if _, _, ok := d.value(s, "HOST"); ok {
		t.Fatal("guessed among containers")
	}
	s.Container = "app"
	if _, _, ok := d.value(s, "HOST"); ok {
		t.Fatal("read a secret")
	}
	if val, _, ok := d.value(s, "TEST_HOST"); !ok || val != "orders:8090" {
		t.Fatal(val, ok)
	}
	s.Container = "extra"
	if val, _, ok := d.value(s, "HOST"); !ok || val != "orders" {
		t.Fatal(val, ok)
	}
}

func span(line uint32) protocol.Range {
	return protocol.Range{Start: protocol.Position{Line: line}, End: protocol.Position{Line: line, Character: 3}}
}
func TestGraphRejectsAmbiguityAndReloads(t *testing.T) {
	root := t.TempDir()
	cfg := `{"version":1,"services":[{"name":"a","root":"a","env":{"API":"private.internal.example"}},{"name":"b","root":"b","aliases":["private.internal.example"]}]}`
	conf := write(t, root, ".one-lsp/rpc.json", cfg)
	graph := New(nil)
	graph.Root(root)
	uri := protocol.FileURI(filepath.Join(root, "a", "a.go"))
	dst := protocol.FileURI(filepath.Join(root, "b", "B.kt"))
	caller := File{Notes: []Note{{span(1), 2, "one-lsp:rpc GET /orders/42 via env:API"}}, Calls: []Site{{Range: span(2), Name: "Get"}, {Range: span(2), Name: "build"}}}
	graph.Update(uri, caller)
	get := func() Link {
		report := graph.Report()
		if len(report.Links) != 1 {
			t.Fatal(report)
		}
		data, _ := json.Marshal(report)
		if strings.Contains(string(data), "private.internal.example") {
			t.Fatal("exposed raw configuration")
		}
		return report.Links[0]
	}
	if !strings.Contains(get().Issue, "disambiguate") {
		t.Fatal(get())
	}
	caller.Notes[0].Text += " at Get"
	graph.Update(uri, caller)
	if get().Issue != "no handler for this operation" {
		t.Fatal(get())
	}
	fn := protocol.CallItem{Name: "order", URI: dst, Selection: span(5)}
	graph.Update(dst, File{Routes: routes{"GET /orders/{id}": {fn}, "GET /orders/{name}": {{Name: "other", URI: dst, Selection: span(9)}}}})
	if get().Issue != "ambiguous handler" || get().Handler != nil {
		t.Fatal(get())
	}
	graph.Update(dst, File{Routes: routes{"GET /orders/{id}": {fn}}})
	if get().Handler == nil || get().Handler.Name != "order" {
		t.Fatal(get())
	}
	write(t, root, ".one-lsp/rpc.json", strings.Replace(cfg, `"root":"b"`, `"root":"../b"`, 1))
	if !graph.Changed(conf) || get().Handler != nil || len(graph.Report().Issues) != 1 {
		t.Fatal(graph.Report())
	}
}
func TestSymlinkedManifest(t *testing.T) {
	root := t.TempDir()
	dest := write(t, t.TempDir(), "manifest.yaml", "kind: Service")
	if err := os.Symlink(dest, filepath.Join(root, "deploy.yaml")); err != nil {
		t.Skip(err)
	}
	if _, err := localFile(root, "deploy.yaml"); err == nil {
		t.Fatal("followed symlink")
	}
}
