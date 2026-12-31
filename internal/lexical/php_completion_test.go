package lexical

import (
	"slices"
	"strings"
	"testing"
)

func TestPHPCompletionChains(t *testing.T) {
	const entry = "file:///src/Client.php"
	const api = "file:///src/Model.php"
	const model = `<?php namespace Data;
use Catalog\Book as Item;
trait FindsBooks { public function find(int $id): ?Item {} }
class Library extends Collection {
    use FindsBooks;
    public static function open(): static {}
    public function __construct(public readonly ?Item $featured, private Item $secret) {}
    public function select(): self {}
    public Item|null $book;
    /** @var Item */
    private $documented;
    /** @return Item */
    public function suggested() {}
    private function internal(): Item {}
}
class Collection {
    public function size(): int {}
    protected function metadata(): Item {}
    private function hidden(): Item {}
}`
	const books = `<?php namespace Catalog;
class Book {
    public string $title;
    public function titleCase() {}
    protected function titleProtected() {}
    private function titlePrivate() {}
    public static function titleStatic() {}
}
class Album { public function titleTrack() {} }`
	const template = `<?php namespace App;
use Data\Library as Store;
class Client extends Store {
	private ?Store $shop;
	public function run(?Store $lib, $unknown) {
		echo '📖'; %s;
	}
}`
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, map[string]string{
			entry: strings.Replace(template, "%s", "return", 1),
			api:   model, "file:///src/Books.php": books,
			"file:///other/Books.php": books,
			"file:///src/Other.php":   `<?php namespace App; class Book { public function titleWrong() {} }`,
		}, cached)
		check := func(expr string, want ...string) {
			t.Helper()
			code := strings.Replace(template, "%s", expr, 1)
			before, after, ok := strings.Cut(code, "§")
			if !ok {
				t.Fatal("missing cursor")
			}
			var got []string
			for _, item := range idx.Complete(entry, before+after, renamePosition(before)) {
				got = append(got, item.Label)
			}
			if !slices.Equal(got, want) {
				t.Errorf("cached=%v %s: got %v, want %v", cached, expr, got, want)
			}
		}
		check("$lib?->featured?->ti§", "title", "titleCase")
		check("Store::open()->select()->book->ti§", "title", "titleCase")
		check("$this->shop?->find(count([1, 2]))?->ti§", "title", "titleCase")
		check("$this->metadata()->ti§", "title", "titleCase")
		check("(new Store())->featured->ti§", "title", "titleCase")
		check("$lib->§", "__construct", "book", "featured", "find", "select", "size", "suggested")
		check("$lib->suggested()->ti§", "title", "titleCase")
		check("Store::§", "open")
		check("$lib->secret->ti§")
		check("$lib->internal()->ti§")
		check("$lib->size()->ti§")
		check("$this->hidden()->ti§")
		check("$lib->open()->ti§")
		check("$unknown->ti§")
		check("$lib = null; $lib->se§")
		check("/* $lib->se§ */ return")
		if err := idx.Update(api, []byte(strings.Replace(model, `Catalog\Book`, `Catalog\Album`, 1))); err != nil {
			t.Fatal(err)
		}
		check("$lib?->featured?->ti§", "titleTrack")
		if err := idx.Update("file:///src/Conflict.php", []byte(model)); err != nil {
			t.Fatal(err)
		}
		check("$lib->featured->ti§")
	}
}
