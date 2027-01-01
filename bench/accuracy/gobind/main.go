package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"go/build"
	"go/importer"
	"go/token"
	"go/types"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"unicode/utf16"
)

// Compare physical, zero-based UTF-16 coordinates, even with //line directives.
func (r *reader) resolve(obj types.Object) (point, error) {
	if obj == nil || !obj.Pos().IsValid() {
		return point{}, errors.New("unresolved use")
	}
	if p, ok := r.locations[obj.Pos()]; ok {
		return p, nil
	}
	pos := r.tokens.PositionFor(obj.Pos(), false)
	var raw []byte
	var err error
	if filepath.IsLocal(pos.Filename) {
		raw, err = r.root.ReadFile(pos.Filename)
	} else {
		rel, e := filepath.Rel(filepath.Join(build.Default.GOROOT, "src"), pos.Filename)
		if e != nil || !filepath.IsLocal(rel) {
			return point{}, errors.New("declaration outside the project or Go SDK")
		}
		raw, err = os.ReadFile(pos.Filename)
		pos.Filename = "GoSDK/" + filepath.ToSlash(rel)
	}
	if err != nil {
		return point{}, err
	}
	line := raw[pos.Offset-pos.Column+1 : pos.Offset]
	p := point{pos.Filename, pos.Line - 1, len(utf16.Encode([]rune(string(line))))}
	r.locations[obj.Pos()] = p
	return p, nil
}

// Internal tests recheck the production type declarations. Compare the same
// named types in their regular package before applying types.Implements.
func (r *reader) receiver(obj types.Object) (types.Type, error) {
	fn, ok := obj.(*types.Func)
	if !ok || fn.Signature().Recv() == nil {
		return nil, nil
	}
	t := types.Unalias(fn.Signature().Recv().Type())
	if p, ok := t.(*types.Pointer); ok {
		t = types.Unalias(p.Elem())
	}
	n, ok := t.(*types.Named)
	if !ok || n.TypeArgs().Len() != 0 {
		return t, nil
	}
	loc, err := r.resolve(n.Obj())
	if err != nil {
		return nil, err
	}
	pkg := r.packages[packageKey{path.Dir(loc.Path), regular}]
	if pkg == nil || pkg == n.Obj().Pkg() {
		return t, nil
	}
	def := pkg.Scope().Lookup(n.Obj().Name())
	if def == nil {
		return t, nil
	}
	other, err := r.resolve(def)
	if err != nil {
		return nil, err
	}
	if other == loc {
		return def.Type(), nil
	}
	return t, nil
}

func implements(candidate types.Type, contract *types.Interface) bool {
	return contract != nil && (types.Implements(candidate, contract) || types.Implements(types.NewPointer(candidate), contract))
}

// A valid instantiation of a generic family is a weaker claim than an exact
// static binding. Always keep it in a separate category.
func family(candidate, contract types.Type) bool {
	a, ok := candidate.(*types.Named)
	if !ok {
		return false
	}
	b, ok := contract.(*types.Named)
	if !ok || a.TypeParams().Len() == 0 || a.TypeParams().Len() != b.TypeArgs().Len() {
		return false
	}
	args := make([]types.Type, b.TypeArgs().Len())
	for i := range args {
		args[i] = b.TypeArgs().At(i)
	}
	concrete, err := types.Instantiate(nil, a.Origin(), args, true)
	if err != nil {
		return false
	}
	iface, _ := contract.Underlying().(*types.Interface)
	return implements(concrete, iface)
}

func relation(x, y types.Type) string {
	if x == nil || y == nil {
		return "other"
	}
	ix, _ := x.Underlying().(*types.Interface)
	iy, _ := y.Underlying().(*types.Interface)
	switch {
	case ix != nil && iy != nil && (implements(x, iy) || implements(y, ix)):
		return "interface-interface"
	case implements(x, iy):
		return "concrete-interface"
	case implements(y, ix):
		return "interface-concrete"
	case iy != nil && family(x, y):
		return "generic-concrete-interface"
	case ix != nil && family(y, x):
		return "generic-interface-concrete"
	default:
		return "other"
	}
}

func (r *reader) check(pr probe) (finding, error) {
	a, b := r.objects[pr.Caller], r.objects[pr.Site]
	caller, err := r.resolve(a)
	if err != nil {
		return finding{}, err
	}
	if caller != pr.Expected {
		return finding{}, fmt.Errorf("unexpected caller binding: %v", caller)
	}
	at, err := r.resolve(b)
	if err != nil {
		return finding{}, err
	}
	if a.Name() != pr.Symbol || b.Name() != pr.Symbol {
		return finding{}, fmt.Errorf("different spelling at %v", pr.Site)
	}
	if at == caller {
		return finding{pr.Site, "same", at}, nil
	}
	x, err := r.receiver(a)
	if err != nil {
		return finding{}, err
	}
	y, err := r.receiver(b)
	if err != nil {
		return finding{}, err
	}
	return finding{pr.Site, relation(x, y), at}, nil
}

type result struct {
	Version  string    `json:"go"`
	OS       string    `json:"os"`
	Arch     string    `json:"arch"`
	Cgo      bool      `json:"cgo"`
	Packages int       `json:"packages"`
	Rows     []finding `json:"rows"`
}

func run(dir string, input io.Reader, out io.Writer) error {
	var probes []probe
	if err := json.NewDecoder(input).Decode(&probes); err != nil {
		return err
	}
	if len(probes) == 0 {
		return errors.New("empty sample")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	fset := token.NewFileSet()
	r := reader{root: root, tokens: fset, sdk: importer.ForCompiler(fset, "source", nil),
		modules: map[string]string{}, packages: map[packageKey]*types.Package{},
		wanted: map[string]map[int]point{}, objects: map[point]types.Object{}, locations: map[token.Pos]point{}}
	if err := r.prepare(probes); err != nil {
		return err
	}
	rows := make([]finding, len(probes))
	for i, pr := range probes {
		rows[i], err = r.check(pr)
		if err != nil {
			return fmt.Errorf("probe %d (%s): %w", i, pr.Symbol, err)
		}
	}
	return json.NewEncoder(out).Encode(result{
		runtime.Version(), runtime.GOOS, runtime.GOARCH, build.Default.CgoEnabled, len(r.packages), rows})
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: gobind CHECKOUT < probes.json")
		os.Exit(2)
	}
	if err := run(os.Args[1], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
