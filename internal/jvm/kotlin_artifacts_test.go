package jvm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/jar"
)

// ONE_LSP_KOTLIN_JARS is a path list of published Okio, kotlinx.serialization
// core and JSON JVM artifacts, and the Kotlin standard library.
func TestPublishedKotlinLibraries(t *testing.T) {
	paths := filepath.SplitList(os.Getenv("ONE_LSP_KOTLIN_JARS"))
	if len(paths) == 0 {
		t.Skip("set ONE_LSP_KOTLIN_JARS")
	}
	cat := jar.New()
	for _, path := range paths {
		if err := cat.Add(path); err != nil {
			t.Fatal(err)
		}
	}
	const src = `package demo
import okio.Source
import okio.buffer
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.buildJsonObject
import kotlin.collections.listOfNotNull
fun buffered(source: Source) = source.buffer()
fun field(element: JsonElement) = element.jsonObject
fun objectValue() = buildJsonObject { }
fun names() = listOfNotNull("one", null, "two")
`
	idx := workspace(t, map[string]string{userURI: src})
	idx.SetClasspath("file:///src", cat)
	for _, tc := range []struct{ mark, want string }{
		{"source.|buffer", "okio.Source.buffer(): okio.BufferedSource"},
		{"element.|jsonObject", "JsonElement.jsonObject: kotlinx.serialization.json.JsonObject"},
		{"= |buildJsonObject", "buildJsonObject("},
		{"= |listOfNotNull", "listOfNotNull(vararg"},
	} {
		t.Run(tc.mark, func(t *testing.T) {
			at := pos(t, src, tc.mark)
			got := idx.Definition(userURI, at)
			if len(got) != 1 || !strings.HasSuffix(got[0].URI, ".kt") {
				t.Fatalf("expected Kotlin declaration: %v", got)
			}
			text, ok := idx.ReadClass(got[0].URI)
			if !ok {
				t.Fatal("missing signature")
			}
			line := strings.Split(text, "\n")[got[0].Range.Start.Line]
			if strings.HasPrefix(got[0].URI, sourcePrefix) {
				// A local source attachment has original imports and formatting.
				// Check its mapping back to the same Kotlin metadata signature.
				h := idx.Hover(got[0].URI, got[0].Range.Start)
				if h == nil || !strings.Contains(h.Contents, tc.want) {
					t.Fatal("source does not map to signature", line, h)
				}
			} else if !strings.Contains(line, tc.want) {
				t.Fatal(line)
			}
			t.Log(line)
		})
	}
}
