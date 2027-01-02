package lexical

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
)

// Mark complete tokens, including Clojure punctuation. The prefix of a
// qualified symbol and its var deliberately have distinct selection ranges.
func clojurePut(t *testing.T, idx *Index, uri, src string) map[string]protocol.Location {
	t.Helper()
	markers := regexp.MustCompile(`«(\w+)»([^\s/()\[\]{},";]+)`)
	offsets := map[string][2]int{}
	var text strings.Builder
	last := 0
	for _, m := range markers.FindAllStringSubmatchIndex(src, -1) {
		key := src[m[2]:m[3]]
		text.WriteString(src[last:m[0]])
		start := text.Len()
		text.WriteString(src[m[4]:m[5]])
		offsets[key] = [2]int{start, text.Len()}
		last = m[1]
	}
	text.WriteString(src[last:])
	clean := []byte(text.String())
	if err := idx.Update(uri, clean); err != nil {
		t.Fatal(err)
	}
	if idx.Partial(uri) {
		t.Fatalf("invalid source %s: %v", uri, idx.Problems(uri))
	}
	at := syntax.Positions(clean)
	sites := map[string]protocol.Location{}
	for key, pair := range offsets {
		sites[key] = protocol.Location{URI: uri, Range: protocol.Range{Start: at(pair[0]), End: at(pair[1])}}
	}
	return sites
}

func clojureJump(t *testing.T, idx *Index, site, dest protocol.Location, function bool) {
	t.Helper()
	if site.URI == "" || dest.URI == "" {
		t.Fatal("missing marker")
	}
	want := []protocol.Location{dest}
	if got := idx.Definition(site.URI, site.Range.Start); !slices.Equal(got, want) {
		t.Fatalf("definition at %v: got %v, want %v", site, got, want)
	}
	if !function {
		want = nil
	}
	if got := idx.ClojureImplementation(site.URI, site.Range.Start); !slices.Equal(got, want) {
		t.Fatalf("implementation at %v: got %v, want %v", site, got, want)
	}
}

func clojureRefs(t *testing.T, idx *Index, decl protocol.Location, want ...protocol.Location) {
	t.Helper()
	got := idx.References(t.Context(), decl.URI, decl.Range.Start, false)
	sortLocations(want)
	if !slices.Equal(got, want) {
		t.Fatalf("references to %v: got %v, want %v", decl, got, want)
	}
}

func TestClojureRequireReferencesAndShadowing(t *testing.T) {
	const app = "file:///project/caller.clj"
	idx := New(protocol.FilePath("file:///project"))
	caller := clojurePut(t, idx, app, `(ns paint.caller
  (:require [«lib»paint.ink :as «alias»p :refer [«import»draw! size]]))
(defn sketch [«arg»p]
  (let [«local»draw! (fn [«param»x] [«use»x «capture»p])]
    [(«shadow»draw! 1) "🍏" («prefix»p/«qualified»draw! «value»p) «n»size]))
(«bare»draw! 2)
(«ns»paint.ink/«full»draw! 3)
#_(p/draw! 4)
'(draw! 5)
(comment (draw! 6))
(quote (p/draw! 7))
:draw!`)
	lib := clojurePut(t, idx, "file:///project/unrelated_name.cljc", `(ns «name»paint.ink)
(def «value»size 3)
(defn «fn»draw! "Draw a sample" {:added "1"} [brush] [brush size])`)
	clojurePut(t, idx, "file:///project/other.clj", "(ns noise) (defn draw! [v] v)")
	for _, key := range []string{"import", "qualified", "bare", "full"} {
		clojureJump(t, idx, caller[key], lib["fn"], true)
	}
	clojureJump(t, idx, caller["n"], lib["value"], false)
	clojureJump(t, idx, caller["lib"], lib["name"], false)
	clojureJump(t, idx, caller["prefix"], caller["alias"], false)
	clojureJump(t, idx, caller["shadow"], caller["local"], false)
	clojureJump(t, idx, caller["use"], caller["param"], false)
	clojureRefs(t, idx, lib["fn"], caller["import"], caller["qualified"], caller["bare"], caller["full"])
	clojureRefs(t, idx, lib["name"], caller["lib"], caller["ns"])
	clojureRefs(t, idx, caller["alias"], caller["prefix"])
	clojureRefs(t, idx, caller["arg"], caller["capture"], caller["value"])
	at := caller["qualified"].Range.Start
	if idx.ScopeAt(protocol.FilePath(app), at) != Namespace || idx.LookupName(protocol.FilePath(app), at) != "draw!" {
		t.Fatal("cold namespace search requires the original var spelling")
	}
}

func TestClojureSequentialLetAndArities(t *testing.T) {
	idx := New()
	s := clojurePut(t, idx, "file:///paint.clj", `(ns paint)
(defn- «fn»mix
  ([^String «first»x] («rec»mix «forward»x 1))
  ([«second»x & «rest»more]
   (let [«a»x ; a binding sees the outer value in its initializer
         (str «outer»x)
         «b»x #_discarded (str «prior»x «items»more)]
     (fn [«nested»y] [«inner»x «use»y]))))
(«call»mix "red")`)
	clojureJump(t, idx, s["call"], s["fn"], true)
	clojureJump(t, idx, s["rec"], s["fn"], true)
	for from, to := range map[string]string{"forward": "first", "outer": "second", "prior": "a", "inner": "b", "items": "rest", "use": "nested"} {
		clojureJump(t, idx, s[from], s[to], false)
		clojureRefs(t, idx, s[to], s[from])
	}
}

func TestClojureConditionalBinding(t *testing.T) {
	idx := New()
	s := clojurePut(t, idx, "file:///branch.clj", `(defn choose [«outer»value]
  (if-let [«inner»value (first «input»value)]
    «yes»value
    «no»value))`)
	clojureJump(t, idx, s["yes"], s["inner"], false)
	clojureJump(t, idx, s["no"], s["outer"], false)
	clojureRefs(t, idx, s["outer"], s["input"], s["no"])
	clojureRefs(t, idx, s["inner"], s["yes"])
}

func TestClojureNoGuessedTargets(t *testing.T) {
	const caller = "file:///project/caller.cljc"
	idx := New()
	clojurePut(t, idx, "file:///project/lib.clj", `(ns paint.ink)
(defn draw [] 1)
(defn- erase [] 2)
(defn ^:private blend [] 3)
(defn hidden {:private true} [] 4)
(def ^{:private true} ink 5)
#?(:clj (defn conditional [] 6))
(defn twice [] 7)
(defn twice [] 8)`)
	clojurePut(t, idx, "file:///project/noise.clj", "(ns noise) (defn draw [] 9)")
	for _, code := range []string{
		"(ns app) (paint.ink/«q»draw)",
		"(ns app) («q»draw)",
		"(ns app (:require [paint.ink :as p])) («q»draw)",
		"(ns app (:require [paint.ink :as p])) (other/«q»draw)",
		"(ns app (:require [paint.ink :as p] [noise :as p])) (p/«q»draw)",
		"(ns app (:require [paint.ink :refer [draw]] [noise :refer [draw]])) («q»draw)",
		"(ns app (:require [paint.ink :refer :all])) («q»draw)",
		"(ns app (:require [paint.ink :refer [draw] :rename {draw foo}])) («q»draw)",
		"(ns app (:require [paint.ink :as p])) (p/«q»erase)",
		"(ns app (:require [paint.ink :as p])) (p/«q»blend)",
		"(ns app (:require [paint.ink :as p])) (p/«q»hidden)",
		"(ns app (:require [paint.ink :as p])) p/«q»ink",
		"(ns app (:require [paint.ink :as p])) (p/«q»twice)",
		"(ns app (:require [paint.ink :as p])) (p/«q»conditional)",
		"(ns app (:require #?(:clj [paint.ink :as p]))) (p/«q»draw)",
		"(ns app (:require [paint.ink :as p] #?(:clj [noise :as p]))) (p/«q»draw)",
		"(ns app) (require '[paint.ink :as p]) (p/«q»draw)",
		"(ns app (:require [paint.ink :as p])) (in-ns 'other) (p/«q»draw)",
		"(ns app) («q»draw) (defn draw [] 1)",
		"(defn draw (unknown x)) («q»draw)",
		"(defn draw []) («q»draw)",
		"(defn draw [] 1) (defn draw [] 2) («q»draw)",
		"(defn draw [] 1) (let [{:keys [draw]} {}] («q»draw))",
		"(defn draw [] 1) (defn f [[draw]] («q»draw))",
	} {
		at, ok := clojurePut(t, idx, caller, code)["q"]
		if !ok {
			t.Fatal("missing marker", code)
		}
		if hits := idx.Definition(caller, at.Range.Start); len(hits) != 0 {
			t.Errorf("%s resolved to %v", code, hits)
		}
		if hits := idx.ClojureImplementation(caller, at.Range.Start); len(hits) != 0 {
			t.Errorf("%s returned an implementation %v", code, hits)
		}
	}
}

func TestClojureReplacingNamespace(t *testing.T) {
	const a, b = "file:///project/a/", "file:///project/b/"
	const source = "(ns paint.ink) (defn «fn»draw [] 1)"
	idx := New(protocol.FilePath(a), protocol.FilePath(b))
	site := clojurePut(t, idx, a+"use.clj", "(ns app (:require [paint.ink :as p])) (p/«call»draw)")["call"]
	def := clojurePut(t, idx, a+"one.clj", source)["fn"]
	clojurePut(t, idx, b+"one.clj", source)
	clojureJump(t, idx, site, def, true)
	clojurePut(t, idx, a+"two.clj", source)
	if got := idx.Definition(site.URI, site.Range.Start); len(got) != 0 {
		t.Fatal("conflicting definitions", got)
	}
	idx.Remove(a + "two.clj")
	clojureJump(t, idx, site, def, true)
	clojurePut(t, idx, a+"one.clj", "(ns paint.other) (defn draw [] 1)")
	if got := idx.Definition(site.URI, site.Range.Start); len(got) != 0 {
		t.Fatal("stale namespace or cross-root binding", got)
	}
}

func TestClojureTestDeclaration(t *testing.T) {
	const uri = "file:///src/check.clj"
	for _, tc := range []struct {
		spec, invocation string
		recognized       bool
	}{
		{"[clojure.test :refer [deftest is]]", "deftest", true},
		{"[clojure.test :as t]", "t/deftest", true},
		{"[clojure.test]", "clojure.test/deftest", true},
		{"[other :refer [deftest]]", "deftest", false},
		{"[other :as t]", "t/deftest", false},
		{"[clojure.test :as t]", "deftest", false},
		{"[clojure.test :refer [deftest]] [other :refer [deftest]]", "deftest", false},
	} {
		before := "(ns check (:require " + tc.spec + "))\n(def label 3)\n(" + tc.invocation + " "
		body := before + "example (inc label) (dec label))\n"
		idx := namespaceProject(t, map[string]string{uri: body + "(example)"}, true)
		for _, at := range []protocol.Position{renamePosition(before), renamePosition(body + "(")} {
			got := idx.Definition(uri, at)
			if tc.recognized && (len(got) != 1 || got[0].Range.Start != renamePosition(before)) || !tc.recognized && len(got) != 0 {
				t.Errorf("%s at %+v: %+v", body, at, got)
			}
		}
		if refs := idx.References(t.Context(), uri, protocol.Position{Line: 1, Character: 5}, false); len(refs) != 2 {
			t.Errorf("body %+v", refs)
		}
	}
}
