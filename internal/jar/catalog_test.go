package jar

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/testjar"
)

func TestDecodePublicAPI(t *testing.T) {
	data := testjar.Class("com/example/API", "com/example/Base")
	c, err := Decode(data)
	if err != nil || c.Name != "com.example.API" || len(c.Bases) != 1 || c.Bases[0] != "com.example.Base" || len(c.Members) != 5 {
		t.Fatalf("%+v, %v", c, err)
	}
	for i, want := range []string{
		"public static int VALUE",
		"public java.lang.String getTitle()",
		"public static java.lang.String make(int arg0)",
		"public static int make(java.lang.String arg0)",
		"protected static void join(java.lang.String... arg0)",
	} {
		if got := c.Members[i].Signature(); got != want {
			t.Fatalf("got %s, want %s", got, want)
		}
	}
	for n := 0; n < len(data); n++ {
		if _, err := Decode(data[:n]); err == nil {
			t.Fatalf("accepted truncated class of %d bytes", n)
		}
	}
	for _, desc := range []string{"", "L;", "Lfoo", "[V", "!", "[[["} {
		if descriptor(&desc) != "" {
			t.Errorf("accepted invalid descriptor %q", desc)
		}
	}
}

func TestCatalogLazyReadAndIdentity(t *testing.T) {
	c := New()
	dir := t.TempDir()
	path := filepath.Join(dir, "lib.jar")
	data := testjar.Class("x/Outer$Inner", "java/lang/Object")
	testjar.Write(t, path, map[string][]byte{
		"BOOT-INF/classes/x/Outer$Inner.class": data,
		"x/Bad.class":                          {1, 2},
		"x/Mismatch.class":                     data,
		"metadata.json":                        {},
		"META-INF/versions/17/x/Only.class":    data,
		"module-info.class":                    data,
		"x/Outer$1.class":                      data,
		"x/Huge.class":                         make([]byte, (4<<20)+1),
	})
	if err := c.Add(path); err != nil {
		t.Fatal(err)
	}
	const name = "x.Outer.Inner"
	if c.Len() != 3 || !c.Has(name) {
		t.Fatalf("unexpected catalog %+v", c.classes)
	}
	if !c.HasSimpleName("Inner") || c.HasSimpleName("Outer") || c.HasSimpleName("ner") || c.View(nil).HasSimpleName("Inner") {
		t.Fatal("simple class lookup ignored a name boundary or source-set visibility")
	}
	uri := c.URI(name)
	if c.Name(uri) != name || c.Name("one-lsp:/fake/x/Outer/Inner.java") != "" || c.Name("file:///tmp/lib.jar") != "" || !strings.HasSuffix(uri, "/x/Outer/Inner.java") {
		t.Fatal(uri)
	}
	other := filepath.Join(dir, "other.jar")
	testjar.Write(t, other, map[string][]byte{"x/Outer$Inner.class": {0}})
	if err := c.Add(other); err != nil {
		t.Fatal(err)
	}
	if cls, archive, err := c.Load(name); err != nil || cls.Name != name || archive != "lib.jar" {
		t.Fatal(cls, archive, err)
	}
	for _, bad := range []string{"x.Mismatch", "x.Bad", "missing"} {
		if _, _, err := c.Load(bad); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	a := c.classes[name]
	a.crc++
	c.classes[name] = a
	if _, _, err := c.Load(name); err == nil {
		t.Fatal("ignored checksum mismatch")
	}
}

func TestAndroidLibrary(t *testing.T) {
	c := New()
	dir := t.TempDir()
	inner := filepath.Join(dir, "classes.jar")
	testjar.Write(t, inner, map[string][]byte{"pkg/Lib.class": testjar.Class("pkg/Lib", "java/lang/Object")})
	data, err := os.ReadFile(inner)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "example.aar")
	testjar.Write(t, file, map[string][]byte{"classes.jar": data, "other.jar": {0, 1}})
	if err := c.Add(file); err != nil {
		t.Fatal(err)
	}
	if cls, archive, err := c.Load("pkg.Lib"); err != nil || archive != "example.aar" || cls.Name != "pkg.Lib" {
		t.Fatal(cls, archive, err)
	}
}

func TestUnicodeDocumentURI(t *testing.T) {
	c := New()
	path := filepath.Join(t.TempDir(), "lib.jar")
	testjar.Write(t, path, map[string][]byte{"pkg/中文.class": testjar.Class("pkg/中文", "java/lang/Object")})
	if err := c.Add(path); err != nil {
		t.Fatal(err)
	}
	const name = "pkg.中文"
	uri := c.URI(name)
	raw, err := url.PathUnescape(uri)
	if err != nil || uri == raw || c.Name(uri) != name || c.Name(raw) != name {
		t.Fatal(uri, raw, err)
	}
	for _, bad := range []string{uri + "?x", uri + "#section", strings.Replace(uri, "one-lsp:/", "one-lsp://other/", 1)} {
		if c.Name(bad) != "" {
			t.Fatal(bad)
		}
	}
}
