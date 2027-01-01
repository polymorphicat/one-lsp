package lexical

import (
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/indexcache/sqlite"
)

func TestDartTypeDefinitionDistinguishesValuesAndCallables(t *testing.T) {
	const api = "file:///app/image.dart"
	const main = "file:///app/main.dart"
	const model = `class Image {
  Image();
  Image.named();
  factory Image.copy() => Image();
  Image paint() => this;
  static Image make() => Image();
  Image get current => this;
}
class Tray {
  final Image first;
  Tray(this.first);
}
typedef Picture = Image;
typedef Maker = Image Function();
Image create() => Image();
Image get supplied => Image();
`
	const app = `import 'image.dart' as lib;
void test(lib.Image img, lib.Tray tray, lib.Picture pic, lib.Maker builder) {
  final plain = lib.Image();
  final named = lib.Image.named();
  final factoryValue = lib.Image.copy();
  final built = lib.Image.make();
  final free = lib.create();
  final method = img.paint();
  final fromField = tray.first;
  final fromGetter = img.current;
  final top = lib.supplied;
  final bound = img.paint;
  final tear = lib.create;
  final reference = lib.Image.named;
  final constructor = lib.Image.new;
  final classObject = lib.Image;
  final alias = lib.Picture();
  final applied = builder();
  final missing = unknown();
  print([plain, named, factoryValue, built, free, method, fromField, fromGetter,
    top, bound, tear, reference, constructor, classObject, alias, pic, builder, applied, missing]);
}
`
	idx := New("/app")
	dartPut(t, idx, api, model)
	dartPut(t, idx, main, app)
	check := func(idx *Index, src string, getter bool) {
		t.Helper()
		lookup := func(uri, text, fragment string, want bool) {
			t.Helper()
			got := idx.DartTypeDefinition(uri, dartAt(t, text, fragment), nil)
			if !want {
				if len(got) != 0 {
					t.Errorf("%q unexpectedly returned %v", fragment, got)
				}
				return
			}
			if len(got) != 1 || got[0].URI != api || got[0].Range.Start != dartAt(t, src, "Image {") {
				t.Errorf("%q: %v, want Image", fragment, got)
			}
		}
		for _, part := range []string{"Image img", "img, lib", "Image();", "Image.named()", "first;", "supplied;", "plain,", "named,", "factoryValue,", "built,", "free,", "method,", "fromField,", "top,", "alias,", "pic, builder", "applied,"} {
			lookup(main, app, part, true)
		}
		for _, part := range []string{"named();", "copy();", "make();", "create();", "paint();", "paint;", "create;", "named;", "new;", "Picture();", "Maker builder", "builder();", "bound,", "tear,", "reference,", "constructor,", "classObject,", "builder, applied", "missing]"} {
			lookup(main, app, part, false)
		}
		lookup(main, app, "current;", getter)
		lookup(main, app, "fromGetter,", getter)
		for _, part := range []string{"Image();", "Image.named();", "first;"} {
			lookup(api, src, part, true)
		}
		for _, part := range []string{"Image {", "named();", "copy()", "make()", "paint()", "current", "create()", "supplied", "Picture ="} {
			lookup(api, src, part, false)
		}
	}
	check(idx, model, true)
	db, err := sqlite.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cache := indexcache.New(db)
	defer cache.Close()
	for i, uri := range []string{api, main} {
		idx.Save(uri, cache, indexcache.Key{byte(i + 1)})
	}
	cache.Flush()
	restored := New("/app")
	for i, uri := range []string{api, main} {
		if !restored.Restore(uri, cache, indexcache.Key{byte(i + 1)}) {
			t.Fatal("cache", uri)
		}
	}
	check(restored, model, true)
	method := strings.Replace(model, "get current", "current()", 1)
	dartPut(t, restored, api, method)
	check(restored, method, false)
	dartPut(t, restored, api, model)
	check(restored, model, true)
}
