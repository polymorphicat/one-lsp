package jvm

import (
	"slices"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/indexcache/sqlite"
)

func javaLabels(t *testing.T, idx *Index, src, marker string, want ...string) {
	t.Helper()
	items := idx.Complete(serviceURI, src, pos(t, src, marker))
	var names []string
	for _, item := range items {
		names = append(names, item.Label)
	}
	if !slices.Equal(names, want) {
		t.Errorf("%s: got %v, want %v", marker, names, want)
	}
}

func TestJavaClassAndInstanceCompletion(t *testing.T) {
	const api = `package api;
	interface Defaults { int readDefault = 3; }
	public class Pair<K, /* value type */ V> implements Defaults {
		public static int readLimit;
		public int readCount;
		public static Pair readEmpty() { return null; }
		public V readValue() { return null; }
		public <V> V readOther() { return null; }
	}`
	const src = `package app;
	import api.Pair;
	class Key { void readKey() {} }
	class Value { void readDetails() {} }
	class Service {
		void consume(Pair<Key, Value> pair) {
			Pair.re();
			pair.readValue().re();
			pair.readOther().re();
		}
	}`
	const uri = "file:///api/Pair.java"
	idx := workspace(t, map[string]string{uri: api, serviceURI: src})
	check := func(idx *Index) {
		javaLabels(t, idx, src, "Pair.re|", "readDefault", "readEmpty", "readLimit")
		javaLabels(t, idx, src, "pair.readValue().re|", "readDetails")
		javaLabels(t, idx, src, "pair.readOther().re|")
	}
	check(idx)

	db, err := sqlite.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cache := indexcache.New(db)
	defer cache.Close()
	key := indexcache.For(uri, [32]byte{})
	idx.Save(uri, cache, key)
	cache.Flush()
	restored := workspace(t, map[string]string{serviceURI: src})
	if !restored.Restore(uri, cache, key) {
		t.Fatal("failed to restore generic declaration")
	}
	check(restored)
}

func TestJavaCollectionResultCompletion(t *testing.T) {
	const src = `package app;
	import java.util.Map;
	import java.util.List;
	import java.util.Optional;
	import java.util.Iterator;
	class Key { void readKey() {} }
	class Value { void readValue() {} }
	class Service {
		void consume(Map<Key, Value> entries, List<? extends Value> items, Optional<Value> opt, Iterator<Value> cursor) {
			for (Map.Entry<Key, Value> entry : entries.entrySet()) {
				entry.getValue().re();
				entry.getKey().re();
				entry.getValue(1).re();
			}
			entries.get(null).re();
			items.get(0).re();
			opt.get().re();
			cursor.next().re();
		}
	}`
	idx := workspace(t, map[string]string{serviceURI: src})
	for _, marker := range []string{"entry.getValue().re|", "entries.get(null).re|", "items.get(0).re|", "opt.get().re|", "cursor.next().re|"} {
		javaLabels(t, idx, src, marker, "readValue")
	}
	javaLabels(t, idx, src, "entry.getKey().re|", "readKey")
	javaLabels(t, idx, src, "entry.getValue(1).re|")

	// Simulate a new editor buffer before the previous parse is replaced.
	const edited = `package app; import java.util.*;
	class List<T> {}
	class Service {
		void consume(List<Value> mine, java.util.List<Key> keys, java.util.List raw, Map<Key, Value> entries) {
			mine.get(0).re();
			keys.get(0).re();
			raw.get(0).re();
			entries.get(null).re();
		}
	}`
	javaLabels(t, idx, edited, "mine.get(0).re|")
	javaLabels(t, idx, edited, "keys.get(0).re|", "readKey")
	javaLabels(t, idx, edited, "raw.get(0).re|")
	javaLabels(t, idx, edited, "entries.get(null).re|", "readValue")
}

func TestJavaInheritedGenericCompletion(t *testing.T) {
	const api = `package api;
	public interface Pair<K, V> {
		K key();
		V value();
		<V> V shadow();
		V lookup(String name);
	}`
	const middle = `package lib;
	import api.Pair;
	public interface Swapped<A, B> extends Pair<B, /* result */ A> {}`
	const impl = `package lib;
	import data.Record;
	public abstract class Adapter<U, W> implements Swapped<U, W> {
		public Record lookup(int index) { return null; }
	}`
	const fixed = `package lib;
	import data.Record;
	public abstract class Fixed extends Adapter<Record, app.Key> {}`
	const src = `package app;
	import lib.Adapter;
	import lib.Fixed;
	public class Key { void readKey() {} }
	class Record { void readLocal() {} }
	class Service {
		void consume(Adapter<Record, Key> adapter, Fixed fixed) {
			adapter.key().re();
			adapter.value().re();
			adapter.lookup("id").re();
			adapter.lookup(0).re();
			adapter.lookup(unknown).re();
			adapter.shadow().re();
			fixed.value().re();
		}
	}`
	const apiURI = "file:///api/Pair.java"
	const middleURI = "file:///lib/Swapped.java"
	const implURI = "file:///lib/Adapter.java"
	sources := map[string]string{
		serviceURI: src, apiURI: api, middleURI: middle, implURI: impl,
		"file:///lib/Fixed.java":   fixed,
		"file:///data/Record.java": "package data; public class Record { public void readData() {} }",
	}
	idx := workspace(t, sources)
	check := func(idx *Index) {
		javaLabels(t, idx, src, "adapter.key().re|", "readKey")
		javaLabels(t, idx, src, "adapter.value().re|", "readLocal")
		javaLabels(t, idx, src, `adapter.lookup("id").re|`, "readLocal")
		javaLabels(t, idx, src, "adapter.lookup(0).re|", "readData")
		javaLabels(t, idx, src, "adapter.lookup(unknown).re|")
		javaLabels(t, idx, src, "adapter.shadow().re|")
		javaLabels(t, idx, src, "fixed.value().re|", "readData")
	}
	check(idx)

	db, err := sqlite.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cache := indexcache.New(db)
	defer cache.Close()
	for uri := range sources {
		idx.Save(uri, cache, indexcache.For(uri, [32]byte{}))
	}
	cache.Flush()
	restored := New()
	for uri := range sources {
		if !restored.Restore(uri, cache, indexcache.For(uri, [32]byte{})) {
			t.Fatalf("failed to restore %s", uri)
		}
	}
	check(restored)
}

func TestJavaInheritedGenericUnknown(t *testing.T) {
	const src = `package app;
	class T { void readUnrelated() {} }
	class Item { void readItem() {} }
	interface Source<T> { T get(); <T> T other(); }
	interface Child<X> extends Source<X> {}
	interface Unresolved<X> extends Source<Missing> {}
	interface Left extends Source<Item> {}
	interface Right extends Source<T> {}
	interface Both extends Left, Right {}
	interface Cycle extends Other, Left {}
	interface Other extends Cycle {}
	class Service {
		void use(Child raw, Child<? super Item> lower, Child<Item> valid, Unresolved<Item> missing, Both diamond, Cycle cyclic) {
			raw.get().re();
			lower.get().re();
			valid.other().re();
			missing.get().re();
			diamond.get().re();
			cyclic.get().re();
		}
		<T> void generic(Child<T> variable) { variable.get().re(); }
	}`
	idx := workspace(t, map[string]string{serviceURI: src})
	for _, marker := range []string{
		"raw.get().re|", "lower.get().re|", "valid.other().re|", "missing.get().re|",
		"diamond.get().re|", "cyclic.get().re|", "variable.get().re|",
	} {
		javaLabels(t, idx, src, marker)
	}
}

func TestJavaInheritedGenericEdits(t *testing.T) {
	const libURI = "file:///api/Source.java"
	const base = `package api;
	class First { void readFirst() {} }
	class Second { void readSecond() {} }
	interface Source<T> { T get(); }
	interface Left extends Source<First> {}
	interface Right extends Source<First> {}
	`
	const src = `package api;
	class Service {
		void use(Combined both) { both.get().re(); }
	}`
	idx := workspace(t, map[string]string{serviceURI: src, libURI: base + "interface Combined extends Left, Right {}"})
	javaLabels(t, idx, src, "both.get().re|", "readFirst")
	if err := idx.Update(libURI, []byte(base+"interface Combined extends Source<Second> {}")); err != nil {
		t.Fatal(err)
	}
	javaLabels(t, idx, src, "both.get().re|", "readSecond")
}
