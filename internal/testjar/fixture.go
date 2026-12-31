// Package testjar builds minimal JVM class fixtures without requiring javac.
package testjar

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// Class emits a public abstract class, one field, a getter, two overloads,
// a varargs method, and a private method. Names use JVM '/' separators.
func Class(name, parent string) []byte {
	var b bytes.Buffer
	word := func(values ...uint16) {
		for _, v := range values {
			b.WriteByte(byte(v >> 8))
			b.WriteByte(byte(v))
		}
	}
	word(0xcafe, 0xbabe, 0, 61)
	pool := []string{name, parent, "VALUE", "I", "getTitle", "()Ljava/lang/String;", "make",
		"(I)Ljava/lang/String;", "(Ljava/lang/String;)I", "join", "([Ljava/lang/String;)V", "hidden", "()V"}
	word(uint16(len(pool) + 3))
	for _, v := range pool {
		b.WriteByte(1)
		word(uint16(len(v)))
		b.WriteString(v)
	}
	b.WriteByte(7)
	word(1)
	b.WriteByte(7)
	word(2)
	word(0x421, 14, 15, 0)
	word(1, 0x19, 3, 4, 0)
	word(5)
	word(0x401, 5, 6, 0)
	word(0x109, 7, 8, 0)
	word(0x109, 7, 9, 0)
	word(0x18c, 10, 11, 0)
	word(0x102, 12, 13, 0)
	word(0)
	return b.Bytes()
}

func Write(t *testing.T, path string, files map[string][]byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for name, data := range files {
		method := uint16(zip.Deflate)
		if len(data)%2 == 0 {
			method = zip.Store
		}
		w, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: method})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0644); err != nil {
		t.Fatal(err)
	}
}
